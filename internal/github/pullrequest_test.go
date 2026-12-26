package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
)

// page is GitHub's answer with one page of open pull requests.
func page(info, nodes string) string {
	return `{"data":{"repository":{"pullRequests":{"pageInfo":` + info +
		`,"nodes":` + nodes + `}}}}`
}

// node is one pull request of GitHub's, whose ID is id.
func node(id string) string {
	return `{"id":"` + id + `","number":1,` +
		`"repository":{"nameWithOwner":"o/r"}}`
}

// ids returns the IDs of pullRequests.
func ids(pullRequests []PullRequest) []string {
	var all []string
	for _, p := range pullRequests {
		all = append(all, p.ID)
	}
	return all
}

// TestOpenPullRequestsPages checks that each page is asked for with the cursor
// of the one before, and that all the questions get the token once between
// them, as two repositories' questions do.
func TestOpenPullRequestsPages(t *testing.T) {
	log := fakeGh(t, "token-from-gh")
	api, client := fakeGitHub(t, http.StatusOK, page("{}", "[]"))
	api.RespondOnce(http.StatusOK,
		page(`{"hasNextPage":true,"endCursor":"next"}`, "["+node("a")+"]"))
	api.RespondOnce(http.StatusOK, page("{}", "["+node("b")+"]"))
	pullRequests, err := client.OpenPullRequests(t.Context(), "o/r")
	if err != nil || !slices.Equal(ids(pullRequests), []string{"a", "b"}) {
		t.Fatalf("OpenPullRequests: %q, %v", ids(pullRequests), err)
	}
	if _, err := client.OpenPullRequests(t.Context(), "o/s"); err != nil {
		t.Fatal(err)
	}
	var variables []string
	for _, r := range api.Take() {
		var sent struct {
			Variables json.RawMessage `json:"variables"`
		}
		if err := json.Unmarshal(r.Body, &sent); err != nil {
			t.Fatal(err)
		}
		variables = append(variables, string(sent.Variables))
	}
	want := []string{
		`{"name":"r","owner":"o"}`,
		`{"after":"next","name":"r","owner":"o"}`,
		`{"name":"s","owner":"o"}`,
	}
	if !slices.Equal(variables, want) {
		t.Errorf("GitHub got %q, want %q", variables, want)
	}
	checkLog(t, log, ghLog)
}

// TestQueryRenewed checks that a refused question is asked once more with a
// new token.
func TestQueryRenewed(t *testing.T) {
	log := fakeGh(t, "old-token new-token")
	api, client := fakeGitHub(t, http.StatusOK, page("{}", "[]"))
	api.RespondOnce(http.StatusUnauthorized, refusedBody)
	if _, err := client.OpenPullRequests(t.Context(), "o/r"); err != nil {
		t.Fatal(err)
	}
	checkSent(t, api, "old-token", "new-token")
	checkLog(t, log, ghLog+ghLog)
}

// TestQueryBadSettings checks that a bad repository, address or client is an
// error before any request, and before the token.
func TestQueryBadSettings(t *testing.T) {
	log := fakeGh(t, "token-from-gh")
	api, client := fakeGitHub(t, http.StatusOK, page("{}", "[]"))
	for _, repository := range []string{"", "o", "o/..", "o/r/s"} {
		_, err := client.OpenPullRequests(t.Context(), repository)
		if !errors.Is(err, ErrRepository) {
			t.Errorf("OpenPullRequests(%q): %v", repository, err)
		}
	}
	for _, bad := range []Client{New("ftp://user:secret@host"), {}} {
		_, err := bad.OpenPullRequests(t.Context(), "o/r")
		_, byID := bad.PullRequestsByID(t.Context(), []string{"a"})
		for _, err := range []error{err, byID} {
			if err == nil || strings.Contains(err.Error(), "secret") {
				t.Errorf("a bad client: %v", err)
			}
		}
	}
	if requests := api.Take(); len(requests) != 0 {
		t.Errorf("GitHub got %d requests, want none", len(requests))
	}
	if _, err := client.OpenPullRequests(t.Context(), "o/r"); err != nil {
		t.Fatal(err)
	}
	checkLog(t, log, ghLog)
}

// TestOpenPullRequestsNotWhole checks the error for each answer that is not a
// whole list of the open pull requests. No list comes with any.
func TestOpenPullRequestsNotWhole(t *testing.T) {
	const doing = "asking GitHub for the pull requests of o/r: "
	const unnamed = "the answer has a pull request without an ID, " +
		"a number or a repository"
	next := `{"hasNextPage":true,"endCursor":"same"}`
	for name, c := range map[string]struct{ answer, want string }{
		"not JSON": {"<html>", doing + "the answer is not GitHub's JSON"},
		"no repository": {
			`{"data":{}}`,
			"GitHub has no repository o/r that this login can read",
		},
		"not found": {
			`{"data":{"repository":null},"errors":[{"type":"NOT_FOUND"}]}`,
			"GitHub has no repository o/r that this login can read",
		},
		"not found beside another": {
			`{"data":{"repository":null},"errors":[{"type":"NOT_FOUND"},` +
				`{"type":"FORBIDDEN","message":"not yours"}]}`,
			doing + "not yours",
		},
		"an error with a type only": {
			`{"errors":[{"type":"RATE_LIMITED"}]}`, doing + "RATE_LIMITED",
		},
		"an empty error": {
			`{"errors":[{}]}`, doing + "an unnamed error",
		},
		"no list": {
			`{"data":{"repository":{}}}`, doing + "the answer has no list",
		},
		"no nodes": {page("{}", "null"), doing + "the answer has no list"},
		"a null": {
			page("{}", "[null]"), doing + "the answer's list has a null",
		},
		"no ID": {page("{}", `[{"number":1}]`), doing + unnamed},
		"no number": {
			page("{}", `[{"id":"a","repository":{"nameWithOwner":"o/r"}}]`),
			doing + unnamed,
		},
		"a bad repository": {
			page("{}", `[{"id":"a","number":1,`+
				`"repository":{"nameWithOwner":"o"}}]`),
			doing + unnamed,
		},
		"no cursor": {
			page(`{"hasNextPage":true}`, "[]"),
			doing + "the answer's next page has no new cursor",
		},
		"the same cursor": {
			page(next, "[]"),
			doing + "the answer's next page has no new cursor",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", testToken)
			_, client := fakeGitHub(t, http.StatusOK, c.answer)
			pullRequests, err := client.OpenPullRequests(t.Context(), "o/r")
			if err == nil || err.Error() != c.want || pullRequests != nil {
				t.Errorf("OpenPullRequests: %v, %v; want %q", pullRequests, err, c.want)
			}
		})
	}
}

// TestPullRequestsByID checks that IDs are asked ten at a time, and that one
// that GitHub does not return is left out.
func TestPullRequestsByID(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	api, client := fakeGitHub(t, http.StatusOK, `{"data":{"nodes":[null]},`+
		`"errors":[{"type":"NOT_FOUND"}]}`)
	api.RespondOnce(http.StatusOK, `{"data":{"nodes":[`+node("p0")+`,null]}}`)
	var asked []string
	for i := range 11 {
		asked = append(asked, fmt.Sprintf("p%d", i))
	}
	pullRequests, err := client.PullRequestsByID(t.Context(), asked)
	if err != nil || !slices.Equal(ids(pullRequests), []string{"p0"}) {
		t.Fatalf("PullRequestsByID: %q, %v", ids(pullRequests), err)
	}
	var sizes []int
	for _, r := range api.Take() {
		var sent struct {
			Variables struct {
				IDs []string `json:"ids"`
			} `json:"variables"`
		}
		if err := json.Unmarshal(r.Body, &sent); err != nil {
			t.Fatal(err)
		}
		sizes = append(sizes, len(sent.Variables.IDs))
	}
	if !slices.Equal(sizes, []int{10, 1}) {
		t.Errorf("GitHub was asked for %v IDs, want 10 and then 1", sizes)
	}
}

// TestPullRequestsByIDNotWhole checks that an answer by ID without a list, or
// with a pull request that is not whole, is an error.
func TestPullRequestsByIDNotWhole(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	for answer, want := range map[string]string{
		`{"data":{}}`: "asking GitHub for pull requests: " +
			"the answer has no list",
		`{"data":{"nodes":[{}]}}`: "asking GitHub for pull requests: the " +
			"answer has a pull request without an ID, a number or a repository",
	} {
		_, client := fakeGitHub(t, http.StatusOK, answer)
		_, err := client.PullRequestsByID(t.Context(), []string{"a"})
		if err == nil || err.Error() != want {
			t.Errorf("PullRequestsByID: %v; want %q", err, want)
		}
	}
}
