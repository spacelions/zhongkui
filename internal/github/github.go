// Package github talks to GitHub over its REST API. It sends what the flows
// give it and reports what GitHub answers; it decides nothing.
//
// A Client calls the API at the base URL it is built with, which GitHub
// Actions puts in GITHUB_API_URL, such as https://api.github.com. There is
// no default, so nothing reaches GitHub unless a URL is given. Each call
// reads its token from GITHUB_TOKEN when it is made, and fails before
// sending anything when the variable is not set or empty. In CI, the
// workflow mints a short-lived GitHub App token and passes it there, so zk
// never signs App JWTs or handles the App's private key. The token goes
// into the Authorization header and nowhere else: never into a log or an
// error.
//
// Every request asks for API version 2026-03-10 and sends its body as
// JSON. Each call gives up after 30 seconds, so a stalled connection
// cannot hang zk, and reads GitHub's whole answer, so the next call
// through the same Client can reuse the connection. When GitHub answers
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
	"os"
	"time"
)

// apiVersion is the REST API version that every request asks for.
const apiVersion = "2026-03-10"

// timeout is how long a call may take, answer included.
const timeout = 30 * time.Second

// Client calls GitHub's REST API.
type Client struct {
	baseURL string
	http    *http.Client
}

// New returns a client for the API at baseURL, given without a trailing
// slash.
func New(baseURL string) Client {
	return Client{baseURL: baseURL, http: &http.Client{Timeout: timeout}}
}

// envToken returns the token in GITHUB_TOKEN.
func envToken() (string, error) {
	t := os.Getenv("GITHUB_TOKEN")
	if t == "" {
		return "", errors.New("GITHUB_TOKEN is not set")
	}
	return t, nil
}

// post sends body to the API's path with token, and fails unless GitHub
// answers 201 Created.
func (c Client) post(
	ctx context.Context, token, path string, body []byte,
) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		c.baseURL+path, bytes.NewReader(body))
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
		// connection. The answer is in by now: errors here change nothing.
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
	}()
	if resp.StatusCode != http.StatusCreated {
		return failure(resp)
	}
	return nil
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
