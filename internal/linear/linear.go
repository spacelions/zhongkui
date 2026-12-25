// Package linear talks to Linear over its GraphQL API. It asks one thing,
// whose key this is, and decides nothing beyond telling a refused key from
// other failures.
//
// A Client calls the API at the address it is built with, the value of
// LINEAR_API_URL. An empty address means Linear's own,
// https://api.linear.app, and trailing slashes are dropped. Unlike other API
// clients, it does not get its token itself: each call is handed the key,
// since zk auth checks keys from more than one place. Each call checks its
// settings before the key is sent anywhere: the client was made with New, the
// key is not empty, and the address is one that internal/httpapi takes.
//
// The key goes into the Authorization header and nowhere else: never into a
// log or an error. Where Linear repeats it, in an error or in the user's
// name, *** stands in its place. A request gives up after 30 seconds.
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

// asking starts every error from asking Linear whose key it is, but a
// refusal.
const asking = "asking Linear whose key it is"

// ErrRefused means that Linear refused the key as unauthorized.
var ErrRefused = errors.New("the key was refused by Linear")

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

// answer is what Linear answers, a refusal included.
type answer struct {
	Data struct {
		Viewer struct {
			Name string `json:"name"`
		} `json:"viewer"`
	} `json:"data"`
	Errors []struct {
		Message string `json:"message"`
	} `json:"errors"`
}

// Viewer returns the user that key belongs to. A key that Linear refuses
// gives ErrRefused.
func (c Client) Viewer(ctx context.Context, key string) (User, error) {
	if c.http == nil {
		return User{}, errors.New("the Linear client was not made with New")
	}
	if key == "" {
		return User{}, errors.New("no Linear key was given")
	}
	if _, err := httpapi.Host(c.baseURL); err != nil {
		return User{}, fmt.Errorf(
			"LINEAR_API_URL %w like %s", err, defaultBaseURL,
		)
	}
	data, err := c.post(ctx, key)
	status, refused := errors.AsType[*httpapi.StatusError](err)
	if refused && status.Code == http.StatusUnauthorized {
		return User{}, ErrRefused
	}
	if err != nil {
		return User{}, fmt.Errorf("%s: %w", asking, err)
	}
	return user(data, key)
}

// post asks Linear for the viewer's name.
func (c Client) post(ctx context.Context, key string) ([]byte, error) {
	header := http.Header{}
	// A personal API key goes as it is, without Bearer.
	header.Set("Authorization", key)
	return httpapi.Post(ctx, c.http, httpapi.Call{
		Address: c.baseURL,
		Path:    "/graphql",
		Header:  header,
		Body:    map[string]string{"query": "{ viewer { name } }"},
		Token:   key,
		Status:  http.StatusOK,
		Message: message,
	})
}

// user reads the user from data, the answer to a request with key.
func user(data []byte, key string) (User, error) {
	var reply answer
	if err := json.Unmarshal(data, &reply); err != nil {
		return User{}, errors.New(asking + ": the answer is not Linear's JSON")
	}
	if len(reply.Errors) > 0 {
		return User{}, errors.New(
			asking + ": " + httpapi.Mask(reply.Errors[0].Message, key),
		)
	}
	name := reply.Data.Viewer.Name
	if name == "" {
		return User{}, errors.New(asking + ": the answer names no user")
	}
	return User{Name: httpapi.Mask(name, key)}, nil
}

// message returns the first message in Linear's errors, or "" when there is
// none.
func message(data []byte) string {
	var reply answer
	err := json.Unmarshal(data, &reply)
	if err != nil || len(reply.Errors) == 0 {
		return ""
	}
	return reply.Errors[0].Message
}
