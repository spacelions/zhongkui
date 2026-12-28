// Package linear talks to Linear over its GraphQL API. It asks whose a key is,
// what projects there are, which issues link a repository's pull requests, and
// for issues, and it only reads: there is no code for a mutation. It decides
// nothing beyond telling a refused key from other failures, and an answer that
// is not whole from one that is.
//
// A Client calls the API at the address it is built with, the value of
// LINEAR_API_URL. An empty address means Linear's own,
// https://api.linear.app, and trailing slashes are dropped. Unlike other API
// clients, it does not get its token itself: each call is handed the key,
// since zk auth checks keys from more than one place. So is UserQuery's, zk
// auth's piece, while ProjectsQuery, zk dashboard add's, gets the key each
// time it asks, with the Key that cmd/zk made it with. Each call checks its
// settings before the key is sent anywhere: the client was made with New, the
// key is not empty, and the address is one that internal/httpapi takes.
//
// No redirect is followed: the error for one wraps ErrRedirect.
//
// The key goes into the Authorization header and nowhere else: never into a
// log or an error. Where Linear repeats it, in an error or in an answer,
// internal/httpapi puts *** in its place before this package reads it. A
// request gives up after 30 seconds.
package linear

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/spacelions/zhongkui/internal/httpapi"
)

// defaultBaseURL is the address of Linear's public API.
const defaultBaseURL = "https://api.linear.app"

// ErrRefused means that Linear refused the key as unauthorized.
var ErrRefused = errors.New("the key was refused by Linear")

// ErrRedirect is wrapped by the error for a redirect from Linear.
var ErrRedirect = httpapi.ErrRedirect

// Client calls Linear's API. New makes one; the calls of a Client that New did
// not make return an error.
type Client struct {
	baseURL string
	http    *http.Client
}

// User is the user that a key belongs to. It holds the name only: zk auth
// login's output goes on public pull requests.
type User struct {
	Name string
}

// New returns a client for the API at baseURL, the value of LINEAR_API_URL.
// New does not check the value: each call does, so a bad one stops only the
// commands that call Linear.
func New(baseURL string) Client {
	if baseURL == "" {
		baseURL = defaultBaseURL
	}
	return Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    &http.Client{Timeout: httpapi.Timeout},
	}
}

// question is one of zk's questions to Linear.
type question struct {
	// doing starts every error from asking it, but a refusal.
	doing     string
	query     string
	variables map[string]any
}

// errorList is how Linear says what went wrong, in a refusal and in an answer
// with status 200 too.
type errorList []struct {
	Message string `json:"message"`
}

// ask sends q with key, and decodes the data of Linear's answer into data.
// A key that Linear refuses gives ErrRefused.
func (c Client) ask(
	ctx context.Context, key string, q question, data any,
) error {
	if c.http == nil {
		return errors.New("the Linear client was not made with New")
	}
	if key == "" {
		return errors.New("no Linear key was given")
	}
	if _, err := httpapi.Host(c.baseURL); err != nil {
		return fmt.Errorf("LINEAR_API_URL %w like %s", err, defaultBaseURL)
	}
	answer, err := c.post(ctx, key, q)
	status, refused := errors.AsType[*httpapi.StatusError](err)
	if refused && status.Code == http.StatusUnauthorized {
		return ErrRefused
	}
	if err != nil {
		return fmt.Errorf("%s: %w", q.doing, err)
	}
	reply := struct {
		Data any `json:"data"`
	}{Data: data}
	if err := json.Unmarshal(answer, &reply); err != nil {
		return errors.New(q.doing + ": the answer is not Linear's JSON")
	}
	return nil
}

// post sends q to Linear.
func (c Client) post(
	ctx context.Context, key string, q question,
) ([]byte, error) {
	header := http.Header{}
	// A personal API key goes as it is, without Bearer.
	header.Set("Authorization", key)
	return httpapi.Post(ctx, c.http, httpapi.Call{
		Address: c.baseURL,
		Path:    "/graphql",
		Header:  header,
		Body: struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables,omitempty"`
		}{q.query, q.variables},
		Token:   key,
		Status:  http.StatusOK,
		Message: message,
		Refused: refused,
	})
}

// Viewer returns the user that key belongs to. A key that Linear refuses
// gives ErrRefused.
func (c Client) Viewer(ctx context.Context, key string) (User, error) {
	q := question{
		doing: "asking Linear whose key it is", query: "{ viewer { name } }",
	}
	var data struct {
		Viewer struct {
			Name string `json:"name"`
		} `json:"viewer"`
	}
	if err := c.ask(ctx, key, q, &data); err != nil {
		return User{}, err
	}
	if data.Viewer.Name == "" {
		return User{}, errors.New(q.doing + ": the answer names no user")
	}
	return User{Name: data.Viewer.Name}, nil
}

// message returns the first message in Linear's errors, or "" when there is
// none.
func message(answer []byte) string {
	text, _ := refused(answer)
	return text
}

// refused returns the first message in Linear's errors, and whether there is
// an error at all.
func refused(answer []byte) (string, bool) {
	var reply struct {
		Errors errorList `json:"errors"`
	}
	err := json.Unmarshal(answer, &reply)
	if err != nil || len(reply.Errors) == 0 {
		return "", false
	}
	return reply.Errors[0].Message, true
}
