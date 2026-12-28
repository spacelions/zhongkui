// Package github talks to GitHub over its REST and GraphQL APIs. It sends what
// the flows give it, asks what they ask, and reports what GitHub answers; it
// decides nothing beyond telling an answer that is not whole from one that is.
// What it asks over GraphQL are queries only: there is no code for a mutation.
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
// The token is the one in GITHUB_TOKEN, when that is set and not blank, and
// otherwise the one that gh auth token prints for the host that is called:
// the address's host name without the port, where GitHub's public
// api.github.com is github.com to gh. zk tells gh the host in GH_HOST, in
// place of any the user has set. So one server never gets another's login
// from gh, and without a login for the host nothing is sent. The first call
// that needs the token gets it, and the Client and its copies keep it until
// GitHub refuses it as unauthorized (401); a failure is not kept. The call
// that was refused then gets the token once more and, when it is a new one,
// tries again, once. The same token, as GITHUB_TOKEN always is, is not sent
// again. No expiry time is read or kept. The client of NewForService reads no
// token from the environment, and runs gh without the variables that hold one.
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
// JSON, through internal/httpapi, which checks the address, reads the whole
// answer and hides the token. Each request gives up after 30 seconds, so a
// stalled connection cannot hang zk. A call whose answer cannot be read to
// its end fails with that error, even after 201 Created, and so does one
// whose value cannot be sent as JSON. When GitHub answers with a status other
// than the one the call expects, the error gives the status and the message
// from GitHub's JSON reply, if it has one. No redirect is followed, such as
// the one for a repository that was renamed: the error for one wraps
// ErrRedirect.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/spacelions/zhongkui/internal/httpapi"
)

// apiVersion is the REST API version that every request asks for.
const apiVersion = "2026-03-10"

// defaultBaseURL is the address of GitHub's public API.
const defaultBaseURL = "https://api.github.com"

// ErrRepository is wrapped by the error for a repository that is missing or
// not owner/name.
var ErrRepository = errors.New("is not a repository like owner/name")

// ErrRedirect is wrapped by the error for a redirect from GitHub.
var ErrRedirect = httpapi.ErrRedirect

// repositoryPattern matches owner/name. Neither part may be empty or made of
// dots only, since that would change the path of the request: each needs a
// character other than a dot.
var repositoryPattern = regexp.MustCompile(
	`^\.*[\w-][\w.-]*/\.*[\w-][\w.-]*$`,
)

// Client calls GitHub's REST and GraphQL APIs. New makes one; the calls of a
// Client that New did not make return an error.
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
		http:    &http.Client{Timeout: httpapi.Timeout},
		token:   &tokenSource{},
	}
}

// post sends body, as JSON, to path under the repository repo, and returns
// the answer when GitHub answers with status and the whole answer can be read.
func (c Client) post(
	ctx context.Context, repo, path string, status int, body any,
) ([]byte, error) {
	if !repositoryPattern.MatchString(repo) {
		return nil, fmt.Errorf("%q %w", repo, ErrRepository)
	}
	return c.call(ctx, httpapi.Call{
		Path:    "/repos/" + repo + path,
		Body:    body,
		Status:  status,
		Message: message,
	})
}

// call makes call at the client's address, and returns the answer. It gets the
// token only once the settings are known to be good. When GitHub refuses the
// token as unauthorized, it gets the token once more and, when it is a new
// one, sends the request once more. GitHub did not act on a refused request,
// so sending it again cannot create anything twice.
func (c Client) call(
	ctx context.Context, call httpapi.Call,
) ([]byte, error) {
	if c.http == nil {
		return nil, errors.New("the GitHub client was not made with New")
	}
	host, err := httpapi.Host(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf(
			"GITHUB_API_URL %w like %s", err, defaultBaseURL,
		)
	}
	call.Address = c.baseURL
	token, err := c.token.get(ctx, host)
	if err != nil {
		return nil, err
	}
	answer, refusal := c.send(ctx, call, token)
	if !unauthorized(refusal) {
		return answer, refusal
	}
	renewed, err := c.token.renew(ctx, host, token)
	if err != nil {
		return nil, fmt.Errorf("%w; getting the token again: %w", refusal, err)
	}
	if renewed == token {
		return nil, refusal
	}
	return c.send(ctx, call, renewed)
}

// unauthorized reports whether err is GitHub's refusal of the token.
func unauthorized(err error) bool {
	status, ok := errors.AsType[*httpapi.StatusError](err)
	return ok && status.Code == http.StatusUnauthorized
}

// send makes call with token.
func (c Client) send(
	ctx context.Context, call httpapi.Call, token string,
) ([]byte, error) {
	call.Token = token
	call.Header = http.Header{}
	call.Header.Set("Accept", "application/vnd.github+json")
	call.Header.Set("Authorization", "Bearer "+token)
	call.Header.Set("X-GitHub-Api-Version", apiVersion)
	return httpapi.Post(ctx, c.http, call)
}

// message returns the message in GitHub's JSON reply, or "" when there is
// none.
func message(answer []byte) string {
	var reply struct {
		Message string `json:"message"`
	}
	err := json.NewDecoder(bytes.NewReader(answer)).Decode(&reply)
	if err != nil {
		return ""
	}
	return reply.Message
}
