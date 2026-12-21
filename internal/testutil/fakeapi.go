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
// answers each with the same status and body, until Respond changes them:
// Respond can also give answers that change from one request to the next,
// in the order the requests come. It needs no *testing.T, so testscript
// commands, which get none, use it as well as Go tests. It is safe for
// concurrent use.
type FakeAPI struct {
	mu sync.Mutex
	// answers holds the answers to the next requests, one each; the last
	// one answers every request after them too. It is never empty.
	answers  []Answer
	requests []Request
}

// Answer is what FakeAPI answers a request with.
type Answer struct {
	Status int
	Body   string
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
	return &FakeAPI{answers: []Answer{{Status: status, Body: body}}}
}

// Respond makes f answer the next request with first, and the ones after
// it with rest, one answer per request in the order given, then every
// request after them with the last answer as well. Taking first apart
// makes a call without an answer fail to compile.
func (f *FakeAPI) Respond(first Answer, rest ...Answer) {
	answers := append([]Answer{first}, rest...)
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answers = answers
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
	answer := f.answers[0]
	if len(f.answers) > 1 {
		f.answers = f.answers[1:]
	}
	f.mu.Unlock()
	w.WriteHeader(answer.Status)
	_, _ = io.WriteString(w, answer.Body)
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
