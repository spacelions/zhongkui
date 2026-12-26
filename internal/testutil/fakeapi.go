package testutil

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
)

// FakeAPI is an http.Handler that stands in for an HTTP API: a test wraps
// it in httptest.NewServer, points the real client at the server's URL,
// and reads back the requests it received. It records every request and
// answers each with the same status and body, until Respond or Redirect
// changes them; RespondOnce queues an answer for one request, ahead of that
// one. It needs no *testing.T, so testscript commands, which get none, use it
// as well as Go tests. It is safe for concurrent use.
type FakeAPI struct {
	mu     sync.Mutex
	answer reply
	// once holds the answers that are given once each, in turn, before answer.
	once     []reply
	requests []Request
}

// reply is what FakeAPI answers a request with.
type reply struct {
	status int
	body   string
	// location is the Location header, which a redirect has, or "" for none.
	location string
}

// Request is a request that FakeAPI received.
type Request struct {
	Method string
	// URI is the request's target as sent: the path, and the query if any.
	URI    string
	Header http.Header
	Body   []byte
}

// NewFakeAPI returns a FakeAPI that answers with status and body.
func NewFakeAPI(status int, body string) *FakeAPI {
	return &FakeAPI{answer: reply{status: status, body: body}}
}

// Respond makes f answer every later request with status and body.
func (f *FakeAPI) Respond(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer = reply{status: status, body: body}
}

// Redirect makes f answer every later request with status and body, and with
// location in the Location header.
func (f *FakeAPI) Redirect(status int, location, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answer = reply{status: status, body: body, location: location}
}

// RespondOnce makes f answer one request with status and body: the next one,
// or the one after those that earlier calls queued answers for.
func (f *FakeAPI) RespondOnce(status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.once = append(f.once, reply{status: status, body: body})
}

// Take returns the requests that f received since the last Take, oldest
// first, and forgets them.
func (f *FakeAPI) Take() []Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	requests := f.requests
	f.requests = nil
	return requests
}

// ServeHTTP records r and answers it.
func (f *FakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.requests = append(f.requests, Request{
		Method: r.Method,
		URI:    r.RequestURI,
		Header: r.Header.Clone(),
		Body:   body,
	})
	answer := f.answer
	if len(f.once) > 0 {
		answer, f.once = f.once[0], f.once[1:]
	}
	f.mu.Unlock()
	if answer.location != "" {
		w.Header().Set("Location", answer.location)
	}
	w.WriteHeader(answer.status)
	_, _ = io.WriteString(w, answer.body)
}

// String returns r as tests compare it: the method and the URI, then the
// Authorization header, then the body. A body that is one JSON document is
// indented, with its keys sorted, so the order a client wrote them in does
// not matter; any other body comes as it was sent.
func (r Request) String() string {
	head := fmt.Sprintf("%s %s\nAuthorization: %s\n",
		r.Method, r.URI, r.Header.Get("Authorization"))
	if body, ok := indented(r.Body); ok {
		return head + body
	}
	return head + string(r.Body)
}

// indented returns data indented, with its keys sorted, and whether data is
// one JSON document with nothing after it.
func indented(data []byte) (string, bool) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	var doc any
	if decoder.Decode(&doc) != nil ||
		!errors.Is(decoder.Decode(new(any)), io.EOF) {
		return "", false
	}
	var b strings.Builder
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	// What the decoder read always encodes again.
	_ = encoder.Encode(doc)
	return b.String(), true
}
