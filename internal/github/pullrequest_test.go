package github

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// page is GitHub's answer with one page of open pull requests, and no recent
// ones.
func page(info, nodes string) string {
	return pages(info, nodes, "{}", "[]")
}

// pages is GitHub's answer with a page of open pull requests and one of recent
// ones.
func pages(openInfo, open, recentInfo, recent string) string {
	return `{"data":{"repository":{"open":{"pageInfo":` + openInfo +
		`,"nodes":` + open + `},"recent":{"pageInfo":` + recentInfo +
		`,"nodes":` + recent + `}}}}`
}

// variablesSent returns the variables of each question that api got.
func variablesSent(t *testing.T, api *testutil.FakeAPI) []string {
	t.Helper()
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
	return variables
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

// marked returns the IDs that marks has, in their order.
func marked(marks map[string]string) []string {
	return slices.Sorted(maps.Keys(marks))
}

// TestMarksPages checks that each page is asked for with the cursor of the one
// before, and that all the questions get the token once between them, as two
// repositories' questions do.
func TestMarksPages(t *testing.T) {
	log := fakeGh(t, "token-from-gh")
	api, client := fakeGitHub(t, http.StatusOK, page("{}", "[]"))
	api.RespondOnce(http.StatusOK,
		page(`{"hasNextPage":true,"endCursor":"next"}`, "["+node("a")+"]"))
	api.RespondOnce(http.StatusOK, page("{}", "["+node("b")+"]"))
	marks, err := client.PullRequestMarks(t.Context(), "o/r", time.Time{})
	if err != nil || !slices.Equal(marked(marks), []string{"a", "b"}) {
		t.Fatalf("PullRequestMarks: %q, %v", marked(marks), err)
	}
	_, err = client.PullRequestMarks(t.Context(), "o/s", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		`{"name":"r","owner":"o"}`,
		`{"name":"r","open":"next","owner":"o"}`,
		`{"name":"s","owner":"o"}`,
	}
	if variables := variablesSent(t, api); !slices.Equal(variables, want) {
		t.Errorf("GitHub got %q, want %q", variables, want)
	}
	checkLog(t, log, ghLog)
}

// updated is a recent pull request, which changed in the minute of the hour.
func updated(id string, minute int) string {
	return fmt.Sprintf(`{"id":%q,"updatedAt":"2026-01-01T00:%02d:00Z"}`,
		id, minute)
}

// TestMarksSince checks that the recent pull requests are asked for page after
// page as far back as the time given, and only one page without one, and that
// a list that is through keeps its cursor while the other goes on.
func TestMarksSince(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	since := time.Date(2026, 1, 1, 0, 10, 0, 0, time.UTC)
	more := func(cursor string) string {
		return `{"hasNextPage":true,"endCursor":"` + cursor + `"}`
	}
	answers := []string{
		pages(more("o1"), "[]", more("r1"), "["+updated("a", 30)+"]"),
		pages(more("o2"), "[]", more("r2"),
			"["+updated("b", 20)+","+updated("c", 10)+"]"),
		pages(more("o3"), "[]", more("r2"), "["+updated("c", 10)+"]"),
		pages("{}", "[]", more("r2"), "["+updated("c", 10)+"]"),
	}
	api, client := fakeGitHub(t, http.StatusOK, "{}")
	for _, answer := range answers {
		api.RespondOnce(http.StatusOK, answer)
	}
	marks, err := client.PullRequestMarks(t.Context(), "o/r", since)
	if err != nil || !slices.Equal(marked(marks), []string{"a", "b", "c"}) {
		t.Fatalf("PullRequestMarks: %q, %v", marked(marks), err)
	}
	want := []string{
		`{"name":"r","owner":"o"}`,
		`{"name":"r","open":"o1","owner":"o","recent":"r1"}`,
		`{"name":"r","open":"o2","owner":"o","recent":"r1"}`,
		`{"name":"r","open":"o3","owner":"o","recent":"r1"}`,
	}
	if variables := variablesSent(t, api); !slices.Equal(variables, want) {
		t.Errorf("GitHub got %q, want %q", variables, want)
	}
	api.RespondOnce(http.StatusOK, answers[0])
	api.RespondOnce(http.StatusOK, page("{}", "[]"))
	marks, err = client.PullRequestMarks(t.Context(), "o/r", time.Time{})
	if err != nil || !slices.Equal(marked(marks), []string{"a"}) {
		t.Fatalf("with no time: %q, %v", marked(marks), err)
	}
	// Only the open ones go on.
	want = []string{
		`{"name":"r","owner":"o"}`, `{"name":"r","open":"o1","owner":"o"}`,
	}
	if variables := variablesSent(t, api); !slices.Equal(variables, want) {
		t.Errorf("with no time, GitHub got %q, want %q", variables, want)
	}
}

// TestMarkStays checks that a mark is the same however GitHub orders the
// counts, and whether it says nothing or null about the merge commit, and that
// it changes with the pull request.
func TestMarkStays(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	const (
		a      = `{"state":"SUCCESS","count":1}`
		b      = `{"state":"FAILURE","count":2}`
		commit = `{"statusCheckRollup":{"contexts":{` +
			`"checkRunCountsByState":[%s],"statusContextCountsByState":[%s]}}}`
	)
	mark := func(counts, rest string) string {
		t.Helper()
		of := fmt.Sprintf(commit, counts, counts)
		answer := page("{}", `[{"id":"p","commits":{"nodes":[{"commit":`+
			of+`}]}`+strings.ReplaceAll(rest, "COMMIT", of)+`}]`)
		_, client := fakeGitHub(t, http.StatusOK, answer)
		marks, err := client.PullRequestMarks(t.Context(), "o/r", time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		return marks["p"]
	}
	same := mark(a+","+b, "")
	if got := mark(b+","+a, `,"mergeCommit":null`); got != same {
		t.Errorf("in another order: %s, want %s", got, same)
	}
	merged := mark(a+","+b, `,"mergeCommit":COMMIT`)
	if got := mark(b+","+a, `,"mergeCommit":COMMIT`); got != merged {
		t.Errorf("a merge commit in another order: %s, want %s", got, merged)
	}
	for _, rest := range []string{
		`,"state":"MERGED"`, `,"isDraft":true`, `,"headRefOid":"x"`,
		`,"updatedAt":"2026-01-01T00:00:00Z"`, `,"mergeable":"CONFLICTING"`,
		`,"mergeStateStatus":"BEHIND"`, `,"mergeCommit":COMMIT`,
	} {
		if got := mark(a+","+b, rest); got == same {
			t.Errorf("%s does not change the mark", rest)
		}
	}
	if got := mark(a, ""); got == same {
		t.Error("fewer checks do not change the mark")
	}
	_, client := fakeGitHub(t, http.StatusOK, page("{}",
		`[{"id":"p","commits":{"nodes":[{"commit":{}}]}}]`))
	marks, err := client.PullRequestMarks(t.Context(), "o/r", time.Time{})
	if err != nil || marks["p"] == "" || marks["p"] == same {
		t.Error("a commit without checks:", marks, err)
	}
}

// TestQueryRenewed checks that a refused question is asked once more with a
// new token.
func TestQueryRenewed(t *testing.T) {
	log := fakeGh(t, "old-token new-token")
	api, client := fakeGitHub(t, http.StatusOK, page("{}", "[]"))
	api.RespondOnce(http.StatusUnauthorized, refusedBody)
	_, err := client.PullRequestMarks(t.Context(), "o/r", time.Time{})
	if err != nil {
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
		_, err := client.PullRequestMarks(t.Context(), repository, time.Time{})
		if !errors.Is(err, ErrRepository) {
			t.Errorf("PullRequestMarks(%q): %v", repository, err)
		}
	}
	for _, bad := range []Client{New("ftp://user:secret@host"), {}} {
		_, err := bad.PullRequestMarks(t.Context(), "o/r", time.Time{})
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
	_, err := client.PullRequestMarks(t.Context(), "o/r", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	checkLog(t, log, ghLog)
}

// TestMarksNotWhole checks the error for each answer that is not a whole list
// of the pull requests. No marks come with any.
func TestMarksNotWhole(t *testing.T) {
	const doing = "asking GitHub for the pull requests of o/r: "
	const unnamed = "the answer has a pull request without an ID"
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
		"no recent list": {
			`{"data":{"repository":{"open":{"nodes":[]}}}}`,
			doing + "the answer has no list",
		},
		"no recent nodes": {
			pages("{}", "[]", "{}", "null"), doing + "the answer has no list",
		},
		"a recent null": {
			pages("{}", "[]", "{}", "[null]"),
			doing + "the answer's list has a null",
		},
		"a recent one without an ID": {
			pages("{}", "[]", "{}", "[{}]"), doing + unnamed,
		},
		"a recent page with no cursor": {
			pages("{}", "[]", `{"hasNextPage":true}`, "[]"),
			doing + "the answer's next page has no new cursor",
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
			since := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			marks, err := client.PullRequestMarks(t.Context(), "o/r", since)
			if err == nil || err.Error() != c.want || marks != nil {
				t.Errorf("PullRequestMarks: %v, %v; want %q", marks, err, c.want)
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
	const unnamed = "asking GitHub for pull requests: the answer has a pull " +
		"request without an ID, a number or a repository"
	for answer, want := range map[string]string{
		`{"data":{}}`: "asking GitHub for pull requests: " +
			"the answer has no list",
		`{"data":{"nodes":[{}]}}`:           unnamed,
		`{"data":{"nodes":[{"number":1}]}}`: unnamed,
		`{"data":{"nodes":[{"id":"a",` +
			`"repository":{"nameWithOwner":"o/r"}}]}}`: unnamed,
		`{"data":{"nodes":[{"id":"a","number":1,` +
			`"repository":{"nameWithOwner":"o"}}]}}`: unnamed,
	} {
		_, client := fakeGitHub(t, http.StatusOK, answer)
		_, err := client.PullRequestsByID(t.Context(), []string{"a"})
		if err == nil || err.Error() != want {
			t.Errorf("PullRequestsByID: %v; want %q", err, want)
		}
	}
}
