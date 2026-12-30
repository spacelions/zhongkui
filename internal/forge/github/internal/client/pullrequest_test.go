package client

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

	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// page is GitHub's response with one page of open pull requests, and no recent
// ones.
func page(info, nodes string) string {
	return pages(info, nodes, "{}", "[]")
}

// pages is GitHub's response with a page of open pull requests and one of
// recent ones.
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
func ids(pullRequests []response.GitHubPullRequest) []string {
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
	responses := []string{
		pages(more("o1"), "[]", more("r1"), "["+updated("a", 30)+"]"),
		pages(more("o2"), "[]", more("r2"),
			"["+updated("b", 20)+","+updated("c", 10)+"]"),
		pages(more("o3"), "[]", more("r2"), "["+updated("c", 10)+"]"),
		pages("{}", "[]", more("r2"), "["+updated("c", 10)+"]"),
	}
	api, client := fakeGitHub(t, http.StatusOK, "{}")
	for _, body := range responses {
		api.RespondOnce(http.StatusOK, body)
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
	api.RespondOnce(http.StatusOK, responses[0])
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
		body := page("{}", `[{"id":"p","commits":{"nodes":[{"commit":`+
			of+`}]}`+strings.ReplaceAll(rest, "COMMIT", of)+`}]`)
		_, client := fakeGitHub(t, http.StatusOK, body)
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

// TestMarksNotWhole checks the error for each response that is not a whole list
// of the pull requests. No marks come with any.
func TestMarksNotWhole(t *testing.T) {
	const doing = "asking GitHub for the pull requests of o/r: "
	const unnamed = "the response has a pull request without an ID"
	next := `{"hasNextPage":true,"endCursor":"same"}`
	for name, c := range map[string]struct{ body, want string }{
		"not JSON": {"<html>", doing + "the response is not GitHub's JSON"},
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
			`{"data":{"repository":{}}}`, doing + "the response has no list",
		},
		"no nodes": {page("{}", "null"), doing + "the response has no list"},
		"a null": {
			page("{}", "[null]"), doing + "the response's list has a null",
		},
		"no ID": {page("{}", `[{"number":1}]`), doing + unnamed},
		"no recent list": {
			`{"data":{"repository":{"open":{"nodes":[]}}}}`,
			doing + "the response has no list",
		},
		"no recent nodes": {
			pages("{}", "[]", "{}", "null"), doing + "the response has no list",
		},
		"a recent null": {
			pages("{}", "[]", "{}", "[null]"),
			doing + "the response's list has a null",
		},
		"a recent one without an ID": {
			pages("{}", "[]", "{}", "[{}]"), doing + unnamed,
		},
		"a recent page with no cursor": {
			pages("{}", "[]", `{"hasNextPage":true}`, "[]"),
			doing + "the response's next page has no new cursor",
		},
		"no cursor": {
			page(`{"hasNextPage":true}`, "[]"),
			doing + "the response's next page has no new cursor",
		},
		"the same cursor": {
			page(next, "[]"),
			doing + "the response's next page has no new cursor",
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("GITHUB_TOKEN", testToken)
			_, client := fakeGitHub(t, http.StatusOK, c.body)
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

// TestPullRequestsByIDNotWhole checks that a response by ID without a list, or
// with a pull request that is not whole, is an error.
func TestPullRequestsByIDNotWhole(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	const unnamed = "asking GitHub for pull requests: the response has a pull " +
		"request without an ID, a number or a repository"
	for body, want := range map[string]string{
		`{"data":{}}`: "asking GitHub for pull requests: " +
			"the response has no list",
		`{"data":{"nodes":[{}]}}`:           unnamed,
		`{"data":{"nodes":[{"number":1}]}}`: unnamed,
		`{"data":{"nodes":[{"id":"a",` +
			`"repository":{"nameWithOwner":"o/r"}}]}}`: unnamed,
		`{"data":{"nodes":[{"id":"a","number":1,` +
			`"repository":{"nameWithOwner":"o"}}]}}`: unnamed,
	} {
		_, client := fakeGitHub(t, http.StatusOK, body)
		_, err := client.PullRequestsByID(t.Context(), []string{"a"})
		if err == nil || err.Error() != want {
			t.Errorf("PullRequestsByID: %v; want %q", err, want)
		}
	}
}

// mainResponse builds a marks GraphQL response with a main ref block and open
// pull request nodes.
func mainResponse(mainJSON, openNodes string) string {
	return `{"data":{"repository":{"main":` + mainJSON +
		`,"open":{"pageInfo":{},"nodes":[` + openNodes +
		`]},"recent":{"pageInfo":{},"nodes":[]}}}}`
}

// TestMainBranchAndVersionedMarks checks main pin, settings status,
// rulesets, classic branch protection, truncation and versioned mark behavior.
func TestMainBranchAndVersionedMarks(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	sha1 := strings.Repeat("a", 40)
	sha2 := strings.Repeat("b", 40)
	const cfgText = "[roles.acceptance]\nvendor = \"gemini\"\n"
	blob := `{"type":"blob","oid":"b1","object":{"oid":"b2","text":"` +
		strings.ReplaceAll(strings.ReplaceAll(cfgText, `"`, `\"`), "\n", `\n`) +
		`","isBinary":false,"isTruncated":false}}`

	// Rulesets + classic branch protection, unsorted and with duplicates.
	rulesA := `{"totalCount":2,"pageInfo":{"hasNextPage":false},"nodes":[` +
		`{"type":"PULL_REQUEST","parameters":{}},` +
		`{"type":"REQUIRED_STATUS_CHECKS","parameters":{"requiredStatusChecks":[` +
		`{"context":"Tests","integrationId":15368},` +
		`{"context":"Protected files","integrationId":6324361},` +
		`{"context":"Any","integrationId":null},` +
		`{"context":"Neg","integrationId":-1}]}}]}`
	bpA := `{"requiresStatusChecks":true,` +
		`"requiredStatusChecks":[` +
		`{"context":"Tests","app":{"databaseId":15368}},` +
		`{"context":"Classic","app":{"databaseId":99}},` +
		`{"context":"ClassicAny","app":null}],` +
		`"requiredStatusCheckContexts":["Classic","LegacyOnly"]}`
	mainA := `{"target":{"oid":"` + sha1 + `","settings":` + blob + `},` +
		`"rules":` + rulesA + `,"branchProtectionRule":` + bpA + `}`

	_, client := fakeGitHub(t, http.StatusOK, mainResponse(mainA, `{"id":"p1"}`))
	marksA, gotMain, err := client.pullRequestMarks(
		t.Context(), "o/r", time.Time{},
	)
	if err != nil {
		t.Fatal(err)
	}
	wantChecks := []mainbranch.RequiredCheck{
		{Name: "Any", AppID: 0},
		{Name: "Classic", AppID: 99},
		{Name: "ClassicAny", AppID: 0},
		{Name: "LegacyOnly", AppID: 0},
		{Name: "Neg", AppID: 0},
		{Name: "Protected files", AppID: 6324361},
		{Name: "Tests", AppID: 15368},
	}
	if gotMain.SHA != sha1 ||
		gotMain.SettingsStatus != mainbranch.SettingsPresent ||
		gotMain.SettingsBlobID != "b2" || gotMain.SettingsText != cfgText ||
		gotMain.RulesStatus != mainbranch.RulesKnown ||
		!slices.Equal(gotMain.RequiredChecks, wantChecks) {
		t.Fatalf("gotMain = %+v", gotMain)
	}
	if !strings.Contains(marksA["p1"], `"v":2`) {
		t.Errorf("mark missing version: %s", marksA["p1"])
	}

	// Moving main SHA alone (same settings blob & same rules in different
	// order) keeps the exact same mark!
	rulesReordered := `{"totalCount":1,"pageInfo":{"hasNextPage":false},` +
		`"nodes":[{"type":"REQUIRED_STATUS_CHECKS","parameters":{` +
		`"requiredStatusChecks":[` +
		`{"context":"LegacyOnly","integrationId":null},` +
		`{"context":"Protected files","integrationId":6324361},` +
		`{"context":"Tests","integrationId":15368},` +
		`{"context":"Any","integrationId":0},` +
		`{"context":"Neg","integrationId":null},` +
		`{"context":"Classic","integrationId":99},` +
		`{"context":"ClassicAny","integrationId":null}]}}]}`
	mainMoved := `{"target":{"oid":"` + sha2 + `","settings":` + blob + `},` +
		`"rules":` + rulesReordered + `,"branchProtectionRule":null,` +
		`"refUpdateRule":{"requiredStatusCheckContexts":[]}}`
	_, client2 := fakeGitHub(
		t, http.StatusOK, mainResponse(mainMoved, `{"id":"p1"}`),
	)
	marksMoved, gotMoved, err := client2.pullRequestMarks(
		t.Context(), "o/r", time.Time{},
	)
	if err != nil || gotMoved.SHA != sha2 || marksMoved["p1"] != marksA["p1"] {
		t.Errorf("moved main: sha=%q mark match=%v err=%v",
			gotMoved.SHA, marksMoved["p1"] == marksA["p1"], err)
	}

	// Changing settings blob ID or required check changes the mark.
	blobNew := `{"type":"blob","oid":"b3","object":{"text":"x"}}`
	mainSettingsChanged := `{"target":{"oid":"` + sha2 + `","settings":` +
		blobNew + `},"rules":` + rulesReordered + `}`
	_, client3 := fakeGitHub(
		t, http.StatusOK, mainResponse(mainSettingsChanged, `{"id":"p1"}`),
	)
	marksSettings, gotSettings, err := client3.pullRequestMarks(
		t.Context(), "o/r", time.Time{},
	)
	if err != nil || gotSettings.SettingsBlobID != "b3" ||
		marksSettings["p1"] == marksA["p1"] {
		t.Errorf("settings change did not change mark: %+v", gotSettings)
	}

	// Cover every settings & rules status edge case.
	cases := []struct {
		name     string
		mainJSON string
		wantSet  mainbranch.SettingsStatus
		wantRule mainbranch.RulesStatus
		wantLen  int
	}{
		{
			"null main", "null",
			mainbranch.SettingsUnknown, mainbranch.RulesUnknown, 0,
		},
		{
			"empty target", `{"target":{}}`,
			mainbranch.SettingsUnknown, mainbranch.RulesUnknown, 0,
		},
		{
			"missing settings & known empty rules",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":0,"nodes":[]},` +
				`"branchProtectionRule":{"requiresStatusChecks":false}}`,
			mainbranch.SettingsMissing, mainbranch.RulesKnown, 0,
		},
		{
			"omitted settings & missing rules",
			`{"target":{"oid":"` + sha1 + `"}}`,
			mainbranch.SettingsUnknown, mainbranch.RulesUnknown, 0,
		},
		{
			"settings not object",
			`{"target":{"oid":"` + sha1 + `","settings":"bad"},` +
				`"rules":{"totalCount":0,"nodes":[]}}`,
			mainbranch.SettingsUnreadable, mainbranch.RulesKnown, 0,
		},
		{
			"settings directory",
			`{"target":{"oid":"` + sha1 + `","settings":{"type":"tree","oid":"x"}},` +
				`"rules":{"totalCount":0,"nodes":[]}}`,
			mainbranch.SettingsUnreadable, mainbranch.RulesKnown, 0,
		},
		{
			"settings binary",
			`{"target":{"oid":"` + sha1 + `","settings":{"type":"blob","oid":"x",` +
				`"object":{"oid":"x","text":"a","isBinary":true}}},` +
				`"rules":{"totalCount":0,"nodes":[]}}`,
			mainbranch.SettingsUnreadable, mainbranch.RulesKnown, 0,
		},
		{
			"settings truncated",
			`{"target":{"oid":"` + sha1 + `","settings":{"type":"blob","oid":"x",` +
				`"object":{"oid":"x","text":"a","isTruncated":true}}},` +
				`"rules":{"totalCount":0,"nodes":[]}}`,
			mainbranch.SettingsUnreadable, mainbranch.RulesKnown, 0,
		},
		{
			"settings missing oid",
			`{"target":{"oid":"` + sha1 + `","settings":{"type":"blob",` +
				`"object":{"text":"a"}}},` +
				`"rules":{"totalCount":0,"nodes":[]}}`,
			mainbranch.SettingsUnreadable, mainbranch.RulesKnown, 0,
		},
		{
			"rules truncated via pageInfo",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":1,"pageInfo":{"hasNextPage":true},"nodes":[{}]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesTruncated, 0,
		},
		{
			"rules truncated via totalCount",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":5,"nodes":[]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesTruncated, 0,
		},
		{
			"rules nil node",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":1,"nodes":[null]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesUnknown, 0,
		},
		{
			"required checks missing parameters",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":1,"nodes":[{"type":"REQUIRED_STATUS_CHECKS"}]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesUnknown, 0,
		},
		{
			"required checks empty context",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":1,"nodes":[{"type":"REQUIRED_STATUS_CHECKS",` +
				`"parameters":{"requiredStatusChecks":[{"context":""}]}}]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesUnknown, 0,
		},
		{
			"classic protection unreadable via refUpdateRule",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":0,"nodes":[]},` +
				`"branchProtectionRule":null,` +
				`"refUpdateRule":{"requiredStatusCheckContexts":["ci"]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesUnknown, 0,
		},
		{
			"classic protection requires checks with nil lists",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":0,"nodes":[]},` +
				`"branchProtectionRule":{"requiresStatusChecks":true}}`,
			mainbranch.SettingsMissing, mainbranch.RulesUnknown, 0,
		},
		{
			"classic protection empty check context",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":0,"nodes":[]},` +
				`"branchProtectionRule":{"requiresStatusChecks":true,` +
				`"requiredStatusChecks":[{"context":""}]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesUnknown, 0,
		},
		{
			"classic protection contexts only with empty name",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":0,"nodes":[]},` +
				`"branchProtectionRule":{"requiresStatusChecks":true,` +
				`"requiredStatusCheckContexts":[""]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesUnknown, 0,
		},
		{
			"classic protection contexts only valid",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":0,"nodes":[]},` +
				`"branchProtectionRule":{"requiresStatusChecks":true,` +
				`"requiredStatusCheckContexts":["ci"]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesKnown, 1,
		},
		{
			"classic protection checks without legacy contexts",
			`{"target":{"oid":"` + sha1 + `","settings":null},` +
				`"rules":{"totalCount":0,"nodes":[]},` +
				`"branchProtectionRule":{"requiresStatusChecks":true,` +
				`"requiredStatusChecks":[{"context":"ci","app":{"databaseId":15368}}]}}`,
			mainbranch.SettingsMissing, mainbranch.RulesKnown, 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, c := fakeGitHub(
				t, http.StatusOK, mainResponse(tc.mainJSON, `{"id":"p1"}`),
			)
			_, m, err := c.pullRequestMarks(t.Context(), "o/r", time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if m.SettingsStatus != tc.wantSet ||
				m.RulesStatus != tc.wantRule ||
				len(m.RequiredChecks) != tc.wantLen {
				t.Errorf("got %+v; want settings=%q rules=%q len=%d",
					m, tc.wantSet, tc.wantRule, tc.wantLen)
			}
		})
	}
}

// TestQueryMainPinAndIncompleteRefresh checks that Query updates Result.Main
// when cached bodies are reused and refreshes legacy or incomplete open pull
// requests.
func TestQueryMainPinAndIncompleteRefresh(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	sha1 := strings.Repeat("a", 40)
	sha2 := strings.Repeat("b", 40)
	main1 := `{"target":{"oid":"` + sha1 + `","settings":null},` +
		`"rules":{"totalCount":0,"nodes":[]}}`
	main2 := `{"target":{"oid":"` + sha2 + `","settings":null},` +
		`"rules":{"totalCount":0,"nodes":[]}}`

	api, client := fakeGitHub(t, http.StatusOK, mainResponse(main1, `{"id":"p1"}`))
	firstMarks, err := client.PullRequestMarks(t.Context(), "o/r", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	api.Take()

	// Cached pull request with IsCrossRepository != nil and matching mark: main
	// moves to sha2, body is NOT re-fetched, Result.Main gets sha2.
	notFork := false
	cachedComplete := response.GitHubPullRequest{
		ID: "p1", Number: 1, State: "OPEN", HeadRefOID: "abc",
		Repository:        response.GitHubRepository{NameWithOwner: "O/R"},
		IsCrossRepository: &notFork,
		Commits: response.GitHubList[response.GitHubHeadCommit]{
			Nodes: []response.GitHubHeadCommit{{}},
		},
	}
	api.RespondOnce(http.StatusOK, mainResponse(main2, `{"id":"p1"}`))
	ans, err := client.Query(t.Context(), Poll{
		Repositories: []string{"O/R"},
		Watched:      map[string]bool{"o/r": true},
		Seen:         firstMarks,
		Open:         []response.GitHubPullRequest{cachedComplete},
	})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Main["o/r"].SHA != sha2 || len(ans.PullRequests) != 0 ||
		len(api.Take()) != 1 {
		t.Fatalf("cached reuse: main=%+v pull requests=%d",
			ans.Main["o/r"], len(ans.PullRequests))
	}

	// Legacy cached pull request (IsCrossRepository == nil) with matching mark
	// IS refreshed once main is known.
	legacyPullRequest := response.GitHubPullRequest{
		ID: "p1", Number: 1, State: "OPEN",
		Repository: response.GitHubRepository{NameWithOwner: "O/R"},
	}
	api.RespondOnce(http.StatusOK, mainResponse(main2, `{"id":"p1"}`))
	api.RespondOnce(http.StatusOK, `{"data":{"nodes":[`+
		`{"id":"p1","number":1,"state":"OPEN","isCrossRepository":false,`+
		`"repository":{"nameWithOwner":"O/R"}}]}}`)
	ans, err = client.Query(t.Context(), Poll{
		Repositories: []string{"O/R"},
		Watched:      map[string]bool{"o/r": true},
		Seen:         firstMarks,
		Open:         []response.GitHubPullRequest{legacyPullRequest},
	})
	if err != nil || len(ans.PullRequests) != 1 ||
		ans.PullRequests[0].IsCrossRepository == nil ||
		*ans.PullRequests[0].IsCrossRepository {
		t.Fatalf("legacy refresh: %+v, %v", ans.PullRequests, err)
	}
}

// TestPullRequestOriginReviewsChecksAndTruncation checks decoding of the new
// GitHubPullRequest fields and TruncatedLists reporting.
func TestPullRequestOriginReviewsChecksAndTruncation(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", testToken)
	body := `{"data":{"nodes":[{` +
		`"id":"p1","number":7,"state":"OPEN","isCrossRepository":true,` +
		`"repository":{"nameWithOwner":"o/r"},` +
		`"comments":{"totalCount":2,"pageInfo":{"hasPreviousPage":true},` +
		`"nodes":[{"id":"c1","body":"hi"}]},` +
		`"reviews":{"totalCount":2,"pageInfo":{"hasPreviousPage":true},` +
		`"nodes":[{"id":"r1","state":"COMMENTED","viewerDidAuthor":true,` +
		`"commit":{"oid":"deadbeef"},"body":"ok",` +
		`"comments":{"totalCount":1,"pageInfo":{"hasPreviousPage":true},` +
		`"nodes":[{"id":"rc1","body":"nit"}]}}]},` +
		`"commits":{"nodes":[{"commit":{"statusCheckRollup":{"contexts":{` +
		`"totalCount":2,"pageInfo":{"hasPreviousPage":true},"nodes":[` +
		`{"name":"Lint","status":"COMPLETED","conclusion":"SUCCESS",` +
		`"databaseId":500,"checkSuite":{"app":{"slug":"github-actions",` +
		`"databaseId":15368}}}]}}}}]}` +
		`}]}}`
	_, client := fakeGitHub(t, http.StatusOK, body)
	pullRequests, err := client.PullRequestsByID(t.Context(), []string{"p1"})
	if err != nil || len(pullRequests) != 1 {
		t.Fatalf("PullRequestsByID = %v, %v", pullRequests, err)
	}
	p := pullRequests[0]
	if p.IsCrossRepository == nil || !*p.IsCrossRepository {
		t.Errorf("IsCrossRepository = %v", p.IsCrossRepository)
	}
	r := p.Reviews.Nodes[0]
	if !r.ViewerDidAuthor || r.Commit == nil || r.Commit.OID != "deadbeef" {
		t.Errorf("review = %+v", r)
	}
	chk := p.Commits.Nodes[0].Commit.StatusCheckRollup.Contexts.Nodes[0]
	if chk.DatabaseID != 500 || chk.CheckSuite.App.DatabaseID != 15368 {
		t.Errorf("check = %+v", chk)
	}
	wantCut := []string{"checks", "reviews", "review comments", "comments"}
	if got := pullrequest.TruncatedLists(p); !slices.Equal(got, wantCut) {
		t.Errorf("TruncatedLists = %q, want %q", got, wantCut)
	}
	// Clean pull request has no truncated lists.
	clean := response.GitHubPullRequest{
		Reviews: response.GitHubList[response.GitHubReview]{
			TotalCount: 1, Nodes: []response.GitHubReview{{}},
		},
	}
	if got := pullrequest.TruncatedLists(clean); len(got) != 0 {
		t.Errorf("clean TruncatedLists = %q", got)
	}
}
