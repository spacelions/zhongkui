// Package github talks to GitHub over its REST API. It sends what the flows
// give it and reports what GitHub answers; it decides nothing.
//
// A Client calls the API at the address it is built with, which GitHub
// Actions puts in GITHUB_API_URL. An empty address means GitHub's public
// one, https://api.github.com, and trailing slashes are dropped. Each call
// checks its settings before it gets the token, so a bad one sends nothing:
// the client was made with New, the repository is owner/name, and the
// address is an http or https one with a host, without a query or a
// fragment, and without an @ anywhere, as an address with a user or a
// password has one. A refused address is not repeated in the error, since it
// can hold a password. A repository that is refused gives an error that
// wraps ErrRepository, so the caller can say where the value came from.
//
// The token is the one in GITHUB_TOKEN, when that is set and not empty, and
// otherwise the one that gh auth token prints for the host that is called:
// the address's host name without the port, where GitHub's public
// api.github.com is github.com to gh. zk tells gh the host in GH_HOST, in
// place of any the user has set. So one server never gets another's login
// from gh, and without a login for the host nothing is sent. The first call
// that needs the token gets it, and the Client and its copies keep it; a
// failure is not kept.
// gh runs in its own process group, which is killed when the context is
// canceled, and gets no time limit: it may be renewing an expiring login,
// and killing it then can lose the login. In CI, the workflow mints a
// short-lived GitHub App token and passes it in GITHUB_TOKEN, so zk never
// signs App JWTs or handles the App's private key. The token goes into the
// Authorization header and nowhere else: never into a log or an error, and
// neither does anything that gh prints. Where a server repeats the token in
// its answer, the error has *** in its place.
//
// Every request asks for API version 2026-03-10 and sends its body as
// JSON. Each request gives up after 30 seconds, so a stalled connection
// cannot hang zk, and reads GitHub's whole answer, so the next call
// through the same Client can reuse the connection. A call whose answer
// cannot be read to its end fails with that error, even after 201 Created,
// and so does one whose value cannot be sent as JSON. When GitHub answers
// with a status other than the one the call expects, the error gives the
// status and the message from GitHub's JSON reply, if it has one.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// apiVersion is the REST API version that every request asks for.
const apiVersion = "2026-03-10"

// timeout is how long a request may take, answer included.
const timeout = 30 * time.Second

// defaultBaseURL is the address of GitHub's public API.
const defaultBaseURL = "https://api.github.com"

// ErrRepository is wrapped by the error for a repository that is missing or
// not owner/name.
var ErrRepository = errors.New("is not a repository like owner/name")

// repositoryPattern matches owner/name. Neither part may be empty or made of
// dots only, since that would change the path of the request: each needs a
// character other than a dot.
var repositoryPattern = regexp.MustCompile(
	`^\.*[\w-][\w.-]*/\.*[\w-][\w.-]*$`,
)

// addressPattern matches an http or https address that a request may go to.
// It needs a host: http://:8080 has a port and no host, and would reach the
// local machine. It has no query and no fragment, and no @ anywhere, since an
// address with a user or a password always has one. Anything else that is
// wrong, Go finds when it builds the request.
var addressPattern = regexp.MustCompile(`(?i)^https?://[^:/?#@][^?#@]*$`)

// Client calls GitHub's REST API. New makes one; the calls of a Client that
// New did not make return an error.
type Client struct {
	baseURL string
	http    *http.Client
	// token is a pointer, so that copies of a Client share one token.
	token *tokenSource
}

// New returns a client for the API at baseURL, the value of GITHUB_API_URL.
// An empty value means GitHub's public address. New does not check the
// value: each call does, so a bad one stops only the commands that call
// GitHub.
func New(baseURL string) Client {
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	return Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: timeout},
		token:   &tokenSource{},
	}
}

// post sends body, as JSON, to path under the repository repo, and fails
// unless GitHub answers 201 Created and the whole answer can be read. It
// gets the token only once the settings are known to be good.
func (c Client) post(
	ctx context.Context, repo, path string, body any,
) (err error) {
	if c.http == nil {
		return errors.New("the GitHub client was not made with New")
	}
	if !repositoryPattern.MatchString(repo) {
		return fmt.Errorf("%q %w", repo, ErrRepository)
	}
	data, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encoding the request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+"/repos/"+repo+path, bytes.NewReader(data))
	// Neither the error nor the address is repeated: either can hold a
	// password.
	if err != nil || !addressPattern.MatchString(c.baseURL) {
		return errors.New(
			"GITHUB_API_URL is not a web address like " + defaultBaseURL,
		)
	}
	token, err := c.token.get(ctx, req.URL.Hostname())
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-GitHub-Api-Version", apiVersion)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() {
		// Read the rest of the answer, so that the next call can reuse the
		// connection.
		_, rest := io.Copy(io.Discard, resp.Body)
		broken := errors.Join(rest, resp.Body.Close())
		err = errors.Join(err, redact(broken, token))
	}()
	if resp.StatusCode != http.StatusCreated {
		return redact(failure(resp), token)
	}
	return nil
}

// redact returns err, an error made from what the server answered, which may
// repeat the token. An error that holds it is replaced by one with *** in its
// place, and any other is returned as it is.
func redact(err error, token string) error {
	if err == nil || !strings.Contains(err.Error(), token) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), token, "***"))
}

// failure describes resp, an answer the call did not expect: its status,
// and the message in GitHub's JSON reply when there is one.
func failure(resp *http.Response) error {
	var reply struct {
		Message string `json:"message"`
	}
	err := json.NewDecoder(resp.Body).Decode(&reply)
	if err != nil || reply.Message == "" {
		return errors.New(resp.Status)
	}
	return fmt.Errorf("%s: %s", resp.Status, reply.Message)
}
