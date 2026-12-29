// Package httpapi is what the clients of HTTP APIs share: it checks an
// address, sends a request, reads the whole answer, hides the token and turns
// a refusal into an error that gives its status and, when the server says it,
// when to ask again. It belongs to no outside system and decides nothing. A
// client keeps what is its own: its setting's name and public address, its
// arguments, its headers, the status it expects, where its service puts the
// message in an error answer, and its token.
//
// An address is an http or https one with a host, without a query or a
// fragment, and without an @ anywhere, as an address with a user or a
// password has one. A refused address is not repeated in the error, since it
// can hold a password. Nothing is sent to it.
//
// The token is hidden in the answer that Post returns and in every error made
// from what the server answered or from sending the request: a server may
// repeat it, and *** stands in its place. So it is gone before a client
// decodes the answer.
//
// No redirect is followed, whatever the http.Client says: nothing is sent to
// where it points. Go would take the Authorization header along to another
// port of the same host, also from https to http, and would turn a POST into
// a GET. The error for one wraps ErrRedirect and gives the status.
//
// The whole answer is read, so the next call through the same http.Client can
// reuse the connection. A call whose answer cannot be read to its end fails
// with that error, even when the status was the expected one.
package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Timeout is how long a request may take, answer included. A client gives it
// to its http.Client.
const Timeout = 30 * time.Second

// ErrAddress is the error for an address that no request may go to. A client
// puts its setting's name before it.
var ErrAddress = errors.New("is not a web address")

// ErrRedirect is wrapped by the error for an answer that redirects the
// request, which Post does not follow.
var ErrRedirect = errors.New("HTTP redirect not followed")

// addressPattern matches an http or https address that a request may go to.
// It needs a host: http://:8080 has a port and no host, and would reach the
// local machine. It has no query and no fragment, and no @ anywhere, since an
// address with a user or a password always has one. Anything else that is
// wrong, Go finds when it parses the address.
var addressPattern = regexp.MustCompile(`(?i)^https?://[^:/?#@][^?#@]*$`)

// Call is one POST request and the answer that it expects.
type Call struct {
	// Address is the API's address, and Path is what follows it.
	Address string
	Path    string
	// Header holds the headers besides Content-Type, which is always JSON.
	Header http.Header
	// Body is the value that is sent as JSON.
	Body any
	// Token is hidden in the errors. It is never empty: the header that holds
	// it is the client's own.
	Token string
	// Status is the answer's status when the call succeeds.
	Status int
	// Message returns the message in an answer that has another status, or ""
	// when there is none.
	Message func(answer []byte) string
	// Refused returns the message of an error that an answer with the expected
	// status carries, and whether it carries one. It may be nil.
	Refused func(answer []byte) (string, bool)
}

// StatusError is the error for an answer that has another status than the
// call expects, or that carries an error all the same.
type StatusError struct {
	// Code is the answer's status code.
	Code int
	// text is the status and the message, or the message alone for an answer
	// with the expected status, with the token hidden.
	text    string
	retryAt time.Time
}

func (e *StatusError) Error() string { return e.text }

// StatusCode returns the answer's status code.
func (e *StatusError) StatusCode() int { return e.Code }

// RetryAt returns when the answer says that the server may be asked again, or
// the zero time when it does not say.
func (e *StatusError) RetryAt() time.Time { return e.retryAt }

// Wait reads the refusal in err, when it holds a *StatusError: until is when
// the server said to ask again, or the zero time, and backOff is whether to
// wait longer each time, as after a limit on requests (429) or a server error
// (500 and above).
func Wait(err error) (until time.Time, backOff bool) {
	status, ok := errors.AsType[*StatusError](err)
	if !ok {
		return time.Time{}, false
	}
	return status.retryAt, status.Code == http.StatusTooManyRequests ||
		status.Code >= http.StatusInternalServerError
}

// retryAt reads when header says that the server may be asked again: after
// the seconds in Retry-After, or at the time in X-RateLimit-Reset when no
// request remains. A value that is not a number, names no time after now, or is
// more than a day ahead, says nothing.
func retryAt(header http.Header, now time.Time) time.Time {
	const day = 24 * time.Hour
	after, err := strconv.ParseInt(header.Get("Retry-After"), 10, 64)
	if err == nil && after > 0 && after <= int64(day/time.Second) {
		return now.Add(time.Duration(after) * time.Second)
	}
	if header.Get("X-RateLimit-Remaining") != "0" {
		return time.Time{}
	}
	reset, err := strconv.ParseInt(header.Get("X-RateLimit-Reset"), 10, 64)
	// The bounds are on the number: a huge one wraps around in a time.
	from := now.Unix()
	if err != nil || reset <= from || reset > from+int64(day/time.Second) {
		return time.Time{}
	}
	return time.Unix(reset, 0)
}

// Host returns the host name, without the port, of an address that a request
// may go to. For any other address it returns ErrAddress.
func Host(address string) (string, error) {
	// Go's error is dropped: it can repeat the address.
	u, err := url.Parse(address)
	if err != nil || !addressPattern.MatchString(address) {
		return "", ErrAddress
	}
	return u.Hostname(), nil
}

// mask returns text with *** in place of token, which must not be empty.
func mask(text, token string) string {
	return strings.ReplaceAll(text, token, "***")
}

// Post makes call through client, and returns the answer, without the token,
// when it has the status that the call expects and carries no error. Any other
// answer gives a *StatusError, and a redirect one that wraps ErrRedirect too.
func Post(
	ctx context.Context, client *http.Client, call Call,
) ([]byte, error) {
	if _, err := Host(call.Address); err != nil {
		return nil, err
	}
	data, err := json.Marshal(call.Body)
	if err != nil {
		return nil, fmt.Errorf("encoding the request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		call.Address+call.Path, bytes.NewReader(data))
	if err != nil {
		return nil, ErrAddress
	}
	maps.Copy(req.Header, call.Header)
	req.Header.Set("Content-Type", "application/json")
	// A copy, so that the rule holds for every client that is handed in.
	direct := *client
	direct.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	resp, err := direct.Do(req)
	if err != nil {
		return nil, maskError(err, call.Token)
	}
	answer, err := io.ReadAll(resp.Body)
	broken := maskError(errors.Join(err, resp.Body.Close()), call.Token)
	if resp.StatusCode != call.Status {
		return nil, errors.Join(refusal(resp, answer, call), broken)
	}
	if broken != nil {
		return nil, broken
	}
	return carried(resp, []byte(mask(string(answer), call.Token)), call)
}

// carried returns answer, which has the expected status, unless the call finds
// an error in it.
func carried(resp *http.Response, answer []byte, call Call) ([]byte, error) {
	if call.Refused == nil {
		return answer, nil
	}
	message, refused := call.Refused(answer)
	if !refused {
		return answer, nil
	}
	return nil, &StatusError{
		Code: resp.StatusCode, text: mask(message, call.Token),
		retryAt: retryAt(resp.Header, time.Now()),
	}
}

// refusal describes resp, an answer the call did not expect: its status, and
// the message in it when there is one.
func refusal(resp *http.Response, answer []byte, call Call) error {
	text := resp.Status
	if message := call.Message(answer); message != "" {
		text += ": " + message
	}
	status := &StatusError{
		Code: resp.StatusCode, text: mask(text, call.Token),
		retryAt: retryAt(resp.Header, time.Now()),
	}
	if redirects(resp.StatusCode) {
		return fmt.Errorf("%w: %w", ErrRedirect, status)
	}
	return status
}

// redirects reports whether an answer with code asks for the request to be
// sent to another address: the statuses that Go would follow.
func redirects(code int) bool {
	switch code {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// maskError returns err, which may repeat the token. An error that holds it is
// replaced by one with *** in its place, and any other is returned as it is,
// so that errors.Is still finds its cause.
func maskError(err error, token string) error {
	if err == nil || !strings.Contains(err.Error(), token) {
		return err
	}
	return errors.New(mask(err.Error(), token))
}
