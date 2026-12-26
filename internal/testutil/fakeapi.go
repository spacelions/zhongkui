package testutil

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// FakeAPI is an http.Handler that stands in for an HTTP API: a test wraps
// it in httptest.NewServer, points the real client at the server's URL,
// and reads back the requests it received. It records every request and
// answers each with the same status and body, until Respond or Redirect
// changes them; On sets an answer for the requests whose body holds a text,
// ahead of that one, and RespondOnce queues an answer for one request, ahead of
// both. Header adds a header to every answer, Hold keeps the answers back until
// Release, and Wait waits for requests to come. It needs no *testing.T, so
// testscript commands, which get none, use it as well as Go tests. It is safe
// for concurrent use.
type FakeAPI struct {
	mu     sync.Mutex
	answer reply
	// once holds the answers that are given once each, in turn, before the
	// others.
	once []reply
	// matched holds the answers to requests with a text, the newest last.
	matched  []matched
	header   http.Header
	requests []Request
	// held, when not nil, is closed as the answers may go.
	held chan struct{}
}

// matched is the answer to a request whose body holds text.
type matched struct {
	text   string
	answer reply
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

// On makes f answer with status and body every later request whose body holds
// text, until On names that text again. Of the texts that a body holds, the one
// named last counts.
func (f *FakeAPI) On(text string, status int, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.matched = slices.DeleteFunc(f.matched, func(m matched) bool {
		return m.text == text
	})
	f.matched = append(f.matched,
		matched{text, reply{status: status, body: body}})
}

// Header makes f send the header name with value in every later answer, and
// no such header when value is "".
func (f *FakeAPI) Header(name, value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.header == nil {
		f.header = http.Header{}
	}
	f.header.Del(name)
	if value != "" {
		f.header.Set(name, value)
	}
}

// Hold makes f keep its answers back, until Release.
func (f *FakeAPI) Hold() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held == nil {
		f.held = make(chan struct{})
	}
}

// Release lets the answers that Hold keeps back go, and the later ones.
func (f *FakeAPI) Release() {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.held != nil {
		close(f.held)
		f.held = nil
	}
}

// Wait returns once count requests have come since the last Take, and reports
// whether they did before ctx was done.
func (f *FakeAPI) Wait(ctx context.Context, count int) bool {
	for f.untaken() < count {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Millisecond):
		}
	}
	return true
}

// untaken returns how many requests have come since the last Take.
func (f *FakeAPI) untaken() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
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
	held := f.held
	f.mu.Unlock()
	if held != nil {
		select {
		case <-held:
		case <-r.Context().Done():
			return
		}
	}
	answer, header := f.pick(body)
	maps.Copy(w.Header(), header)
	if answer.location != "" {
		w.Header().Set("Location", answer.location)
	}
	w.WriteHeader(answer.status)
	_, _ = io.WriteString(w, answer.body)
}

// pick returns the answer to a request with body, and the headers to send.
func (f *FakeAPI) pick(body []byte) (reply, http.Header) {
	f.mu.Lock()
	defer f.mu.Unlock()
	answer := f.answer
	for _, m := range f.matched {
		if bytes.Contains(body, []byte(m.text)) {
			answer = m.answer
		}
	}
	if len(f.once) > 0 {
		answer, f.once = f.once[0], f.once[1:]
	}
	return answer, f.header.Clone()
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
