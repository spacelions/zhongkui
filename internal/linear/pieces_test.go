package linear

import (
	"context"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestUserQuery checks that Of sends the key it is handed and returns whose
// it is, and that a refused key gives ErrRefused.
func TestUserQuery(t *testing.T) {
	api := testutil.NewFakeAPI(200, `{"data":{"viewer":{"name":"Ada"}}}`)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	query := NewUserQuery(server.URL)
	user, err := query.Of(t.Context(), "a-key")
	requests := api.Take()
	if err != nil || user != (User{Name: "Ada"}) || len(requests) != 1 ||
		requests[0].Header.Get("Authorization") != "a-key" {
		t.Errorf("Of = %v, %v, requests %v", user, err, requests)
	}
	api.Respond(401, "{}")
	if _, err := query.Of(t.Context(), "a-key"); !errors.Is(err, ErrRefused) {
		t.Errorf("Of a refused key: %v, want ErrRefused", err)
	}
}

// TestProjectsQuery checks that All and Linking each get the key with the
// function they were made with, send it, and return Linear's projects.
func TestProjectsQuery(t *testing.T) {
	api := testutil.NewFakeAPI(200, "{}")
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	gets := 0
	query := NewProjectsQuery(server.URL,
		func(context.Context) (string, error) {
			gets++
			return "a-key", nil
		})
	api.RespondOnce(200, list(`{"id":"p","name":"n"}`, last))
	all, err := query.All(t.Context())
	if err != nil || len(all) != 1 || all[0] != (Project{"p", "n"}) {
		t.Errorf("All = %v, %v", all, err)
	}
	api.RespondOnce(200, list(
		`{"issue":{"id":"a","project":{"id":"p","name":"n"}}}`, last,
	))
	linking, err := query.Linking(t.Context(), "o/r")
	if err != nil || len(linking) != 1 || linking["a"] != (Project{"p", "n"}) {
		t.Errorf("Linking = %v, %v", linking, err)
	}
	requests := api.Take()
	if gets != 2 || len(requests) != 2 {
		t.Fatalf("%d keys got for requests %v", gets, requests)
	}
	for _, r := range requests {
		if r.Header.Get("Authorization") != "a-key" {
			t.Errorf("request without the key: %v", r)
		}
	}
}

// TestProjectsQueryWithoutKey checks that the key function's error is
// returned as it is and nothing is sent, and that a ProjectsQuery not made
// with NewProjectsQuery returns an error instead of panicking.
func TestProjectsQueryWithoutKey(t *testing.T) {
	api := testutil.NewFakeAPI(200, "{}")
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	none := errors.New("no Linear key")
	query := NewProjectsQuery(server.URL,
		func(context.Context) (string, error) { return "", none })
	_, allErr := query.All(t.Context())
	_, linkingErr := query.Linking(t.Context(), "o/r")
	if !errors.Is(allErr, none) || !errors.Is(linkingErr, none) {
		t.Errorf("All: %v, Linking: %v", allErr, linkingErr)
	}
	if requests := api.Take(); len(requests) != 0 {
		t.Errorf("requests without a key: %v", requests)
	}
	const want = "the Linear projects query was not made with NewProjectsQuery"
	_, allErr = ProjectsQuery{}.All(t.Context())
	_, linkingErr = ProjectsQuery{}.Linking(t.Context(), "o/r")
	if allErr == nil || allErr.Error() != want ||
		linkingErr == nil || linkingErr.Error() != want {
		t.Errorf("zero ProjectsQuery: %v, %v", allErr, linkingErr)
	}
}
