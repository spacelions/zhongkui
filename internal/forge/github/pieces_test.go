package github

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/client"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestReviewChecksFirst checks that a review for a repository that is not
// owner/name is refused before any token is fetched.
func TestReviewChecksFirst(t *testing.T) {
	posted, err := client.NewForService("http://127.0.0.1:9").CreateReview(
		t.Context(), "not a repository", 1, "abc", "body",
	)
	if !errors.Is(err, client.ErrRepository) ||
		posted != (client.GitHubCreatedReview{}) {
		t.Error(posted, err)
	}
}

// TestCreateReview checks that a review is posted with gh's token, not the
// one of the environment, carries its commit and body, and returns the
// review that GitHub created.
func TestCreateReview(t *testing.T) {
	t.Setenv("GITHUB_TOKEN", "token-from-env")
	t.Setenv("WORK", t.TempDir())
	t.Setenv("FAKE_GH_TOKEN", "token-from-gh")
	t.Setenv("FAKE_GH_HOSTS", "127.0.0.1")
	testutil.FakeProgram(t, "gh", testutil.FakeGh)
	api := testutil.NewFakeAPI(http.StatusOK,
		`{"id": 80, "html_url": "https://github.com/o/r/pull/7#r80"}`)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	commit := strings.Repeat("a", 40)
	posted, err := client.NewForService(server.URL).CreateReview(
		t.Context(), "o/r", 7, commit, "the review",
	)
	if err != nil ||
		posted != (client.GitHubCreatedReview{
			ID: 80, URL: "https://github.com/o/r/pull/7#r80",
		}) {
		t.Fatal(posted, err)
	}
	requests := api.Take()
	if len(requests) != 1 {
		t.Fatalf("GitHub got %d requests", len(requests))
	}
	got := requests[0].String()
	for _, want := range []string{
		"POST /repos/o/r/pulls/7/reviews", "Bearer token-from-gh",
		`"commit_id": "` + commit + `"`, `"body": "the review"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("GitHub got:\n%s\nwant %q in it", got, want)
		}
	}
}

// stored is a pull request as GitHub returns it, with every field that zk
// reads set.
const stored = `{
  "id": "P1", "number": 7, "title": "Title", "url": "https://p/7",
  "body": "Body", "state": "OPEN", "isDraft": true,
  "updatedAt": "2026-01-02T00:00:00Z", "createdAt": "2026-01-01T00:00:00Z",
  "headRefOid": "head", "additions": 1, "deletions": 2, "changedFiles": 3,
  "isCrossRepository": true, "mergeable": "MERGEABLE",
  "repository": {"nameWithOwner": "o/r"}, "author": {"login": "ann"},
  "timelineItems": {"nodes": [{"actor": {"login": "eve"}, "createdAt": "2026-01-10T00:00:00Z", "url": "https://ev"}]},
  "comments": {"totalCount": 2, "nodes": [{
    "id": "C1", "createdAt": "2026-01-03T00:00:00Z", "path": "a.go", "line": 4,
    "body": "Comment", "author": {"login": "bob"}, "url": "https://c"}]},
  "reviews": {"totalCount": 2, "nodes": [{
    "submittedAt": "2026-01-04T00:00:00Z", "state": "COMMENTED",
    "body": "Review", "author": {"login": "cy"}, "id": "R1",
    "url": "https://r", "commit": {"oid": "reviewed"},
    "viewerDidAuthor": true,
    "comments": {"totalCount": 1, "nodes": [{
      "id": "RC1", "createdAt": "2026-01-05T00:00:00Z", "path": "b.go", "line": 5,
      "body": "Inline", "author": {"login": "cy"}, "url": "https://i"}]}}, {
    "state": "PENDING", "body": "Draft", "author": {"login": "zk"},
    "id": "R2", "viewerDidAuthor": true}]},
  "mergeCommit": {"statusCheckRollup": {"contexts": {"nodes": [{
    "id": "MK1", "name": "Main", "status": "COMPLETED", "conclusion": "SUCCESS",
    "startedAt": "2026-01-07T00:00:00Z", "completedAt": "2026-01-08T00:00:00Z",
    "createdAt": "2026-01-07T00:00:00Z", "permalink": "https://m",
    "databaseId": 11, "checkSuite": {"app": {"slug": "actions", "databaseId": 15}}
  }]}}},
  "commits": {"nodes": [{"commit": {
    "oid": "head", "url": "https://h", "messageHeadline": "Headline",
    "committedDate": "2026-01-06T00:00:00Z",
    "author": {"name": "Ann", "user": {"login": "ann"}},
    "statusCheckRollup": {"contexts": {"totalCount": 2, "nodes": [{
      "id": "K1", "name": "Tests", "status": "COMPLETED", "conclusion": "SUCCESS",
      "startedAt": "2026-01-07T00:00:00Z",
      "completedAt": "2026-01-08T00:00:00Z",
      "createdAt": "2026-01-07T00:00:00Z", "permalink": "https://t",
      "databaseId": 9,
      "checkSuite": {"app": {"slug": "actions", "databaseId": 15}}
    }, {
      "id": "K2", "context": "ci/old", "state": "PENDING",
      "createdAt": "2026-01-09T00:00:00Z", "targetUrl": "https://o"
    }]}}}}]}
}`

// keptBy returns the store in home, which keeps the pull request stored and
// these main branches, as the poll does.
func keptBy(
	t *testing.T, home string, branches map[string]mainbranch.Summary,
) store.Store {
	t.Helper()
	var kept response.GitHubPullRequest
	if err := json.Unmarshal([]byte(stored), &kept); err != nil {
		t.Fatal(err)
	}
	return keeping(t, home, client.Result{
		PullRequests: []response.GitHubPullRequest{kept}, Main: branches,
	})
}

// keeping returns the store in home, which keeps what result brings, as the
// poll does.
func keeping(t *testing.T, home string, result client.Result) store.Store {
	t.Helper()
	s := store.New(home)
	err := s.Open(t.Context())
	if err == nil {
		err = storage.Keep(t.Context(), s, result, nil, time.Now())
	}
	t.Cleanup(func() { _ = s.Close() })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// run makes each statement on the database in home, past the store.
func run(t *testing.T, home string, statements ...string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// TestPullRequestsQuery checks that a kept pull request and main's metadata
// are read back in zk's words with nothing lost, one pull request whatever
// the case of its repository, and none that is not kept.
func TestPullRequestsQuery(t *testing.T) {
	ctx := t.Context()
	query := NewPullRequests(keptBy(t, t.TempDir(),
		map[string]mainbranch.Summary{
			"o/r": {
				SHA: "main", SettingsStatus: "present", SettingsText: "text",
				RulesStatus:    "known",
				RequiredChecks: []mainbranch.RequiredCheck{{Name: "Tests", AppID: 15}},
			},
		}))
	open, err := query.Open(ctx, []string{"o/r"})
	one, found, oneErr := query.One(ctx, "O/R", 7)
	branches, branchesErr := query.MainBranches(ctx)
	if err = errors.Join(err, oneErr, branchesErr); err != nil || !found ||
		len(open) != 1 {
		t.Fatal(open, found, err)
	}
	filled(t, "PullRequest", reflect.ValueOf(open[0]))
	if !reflect.DeepEqual(open[0], wantPullRequest(t)) ||
		!reflect.DeepEqual(one, open[0]) {
		t.Errorf("got\n%+v\nwant\n%+v", open[0], wantPullRequest(t))
	}
	branch := branches.Of("O/R")
	filled(t, "MainBranch", reflect.ValueOf(branch))
	if !reflect.DeepEqual(branch, mustWantMainBranch(t)) {
		t.Errorf("main branches: %+v", branches)
	}
	missing, found, err := query.One(ctx, "o/r", 9)
	if err != nil || found || !reflect.DeepEqual(missing, forge.PullRequest{}) {
		t.Error("a pull request that is not kept:", missing, found, err)
	}
}

// TestClosedPullRequest checks that a kept pull request that is no longer
// open is left out of the open ones but read back on its own, with its state.
func TestClosedPullRequest(t *testing.T) {
	ctx := t.Context()
	var merged response.GitHubPullRequest
	if err := json.Unmarshal([]byte(stored), &merged); err != nil {
		t.Fatal(err)
	}
	merged.ID, merged.Number, merged.State = "PR_merged", 8, "MERGED"
	query := NewPullRequests(keeping(t, t.TempDir(), client.Result{
		PullRequests: []response.GitHubPullRequest{merged},
	}))
	open, err := query.Open(ctx, []string{"o/r"})
	one, found, oneErr := query.One(ctx, "o/r", 8)
	if err = errors.Join(err, oneErr); err != nil || len(open) != 0 ||
		!found || one.State() != forge.PullRequestMerged {
		t.Error(open, one.State(), found, err)
	}
}

// TestMainBranchOfAnyCase checks that a main branch kept under another case
// of its repository's name still says how the required checks stand, through
// every read.
func TestMainBranchOfAnyCase(t *testing.T) {
	ctx := t.Context()
	query := NewPullRequests(keptBy(t, t.TempDir(),
		map[string]mainbranch.Summary{
			"O/R": {
				SHA: "main", RulesStatus: "known",
				RequiredChecks: []mainbranch.RequiredCheck{{Name: "Tests", AppID: 15}},
			},
		}))
	wantOutcome, err := forge.NewRequiredCheckOutcome(
		"Tests", forge.CheckPassed, "", false, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	want := []forge.RequiredCheckOutcome{wantOutcome}
	open, err := query.Open(ctx, []string{"o/r"})
	one, _, oneErr := query.One(ctx, "o/r", 7)
	branches, branchesErr := query.MainBranches(ctx)
	if err = errors.Join(err, oneErr, branchesErr); err != nil ||
		len(open) != 1 || !reflect.DeepEqual(open[0].RequiredChecks(), want) ||
		!reflect.DeepEqual(one.RequiredChecks(), want) ||
		branches.Of("o/r").SHA() != "main" {
		t.Error(open, one, branches, err)
	}
}

// TestBrokenMainBranches checks that main metadata that does not decode
// fails each read, and that a read of no repository does not ask the
// database.
func TestBrokenMainBranches(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	s := keptBy(t, home, nil)
	run(t, home,
		`update github_polls set value = 'x' where name = 'main_branches'`)
	query := NewPullRequests(s)
	_, openErr := query.Open(ctx, []string{"o/r"})
	_, _, oneErr := query.One(ctx, "o/r", 7)
	_, branchesErr := query.MainBranches(ctx)
	if openErr == nil || oneErr == nil || branchesErr == nil {
		t.Error("no error:", openErr, oneErr, branchesErr)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if open, err := query.Open(ctx, nil); open != nil || err != nil {
		t.Error("a read of no repository:", open, err)
	}
}

// mustWantMainBranch is the stored main branch of o/r in zk's words.
func mustWantMainBranch(t *testing.T) forge.MainBranch {
	t.Helper()
	req, err := forge.NewRequiredCheck("Tests", 15)
	if err != nil {
		t.Fatal(err)
	}
	mb, err := forge.NewMainBranch(forge.MainBranchInput{
		SHA: "main", Settings: forge.SettingsPresent, SettingsText: "text",
		Rules: forge.RulesKnown, RequiredChecks: []forge.RequiredCheck{req},
	})
	if err != nil {
		t.Fatal(err)
	}
	return mb
}

// wantPullRequest is the stored pull request in zk's words.
func wantPullRequest(t *testing.T) forge.PullRequest {
	t.Helper()
	day := func(d int) time.Time {
		return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC)
	}
	four, five := 4, 5
	cl := forge.NewClosure("eve", day(10), "https://ev")
	c1, err := forge.NewComment(forge.CommentInput{
		ID: "C1", Author: "bob", Body: "Comment", Path: "a.go", Line: &four,
		URL: "https://c", CreatedAt: day(3),
	})
	if err != nil {
		t.Fatal(err)
	}
	inline, err := forge.NewComment(forge.CommentInput{
		ID: "RC1", Author: "cy", Body: "Inline", Path: "b.go", Line: &five,
		URL: "https://i", CreatedAt: day(5),
	})
	if err != nil {
		t.Fatal(err)
	}
	r1, err := forge.NewReview(forge.ReviewInput{
		ID: "R1", Author: "cy", StateText: "COMMENTED", Body: "Review",
		URL: "https://r", SubmittedAt: day(4), Commit: "reviewed",
		Ours: true, CommentOnly: true, Comments: []forge.Comment{inline},
	})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := forge.NewReview(forge.ReviewInput{
		// A draft that zk's account wrote is not one it submitted.
		ID: "R2", Author: "zk", StateText: "PENDING", Body: "Draft",
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := forge.NewRequiredCheckOutcome(
		"Tests", forge.CheckPassed, "", false, false,
	)
	if err != nil {
		t.Fatal(err)
	}
	mk1, err := forge.NewCheck(forge.CheckInput{
		ID: "MK1", Name: "Main", Kind: forge.CheckRun,
		Attempt: forge.AttemptPassed, Reported: "SUCCESS",
		ResultText: "success",
		Text: "CheckRun (app=actions id=15): " +
			"status=COMPLETED conclusion=SUCCESS",
		Who: "actions", SourceID: 15, RunID: 11,
		StartedAt: day(7), CompletedAt: day(8), CreatedAt: day(7), URL: "https://m",
	})
	if err != nil {
		t.Fatal(err)
	}
	k1, err := forge.NewCheck(forge.CheckInput{
		ID: "K1", Name: "Tests", Kind: forge.CheckRun,
		Attempt: forge.AttemptPassed, Reported: "SUCCESS",
		ResultText: "success",
		Text: "CheckRun (app=actions id=15): " +
			"status=COMPLETED conclusion=SUCCESS",
		Who: "actions", SourceID: 15, RunID: 9,
		StartedAt: day(7), CompletedAt: day(8), CreatedAt: day(7), URL: "https://t",
	})
	if err != nil {
		t.Fatal(err)
	}
	k2, err := forge.NewCheck(forge.CheckInput{
		ID: "K2", Name: "ci/old", Kind: forge.CheckStatus,
		Attempt: forge.AttemptPending, ResultText: "pending",
		Text: "StatusContext: state=PENDING", CreatedAt: day(9), URL: "https://o",
	})
	if err != nil {
		t.Fatal(err)
	}
	commit, err := forge.NewCommit(forge.CommitInput{
		SHA: "head", URL: "https://h", Headline: "Headline",
		CommittedAt: day(6), AuthorLogin: "ann", AuthorName: "Ann",
		Checks: []forge.Check{k1, k2},
	})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := forge.NewPullRequest(forge.PullRequestInput{
		RemoteID: "P1", Repository: "o/r", Number: 7, Title: "Title",
		URL: "https://p/7", Body: "Body", State: forge.PullRequestOpen,
		Draft: true, Author: "ann", Head: "head", Additions: 1, Deletions: 2,
		ChangedFiles: 3, CreatedAt: day(1), UpdatedAt: day(2),
		Origin: forge.OriginFork, Mergeable: forge.MergeableClean, Closure: &cl,
		CutShort:          []forge.List{forge.ListComments},
		Comments:          []forge.Comment{c1},
		Reviews:           []forge.Review{r1, r2},
		RequiredChecks:    []forge.RequiredCheckOutcome{req},
		Commits:           []forge.Commit{commit},
		MergeCommitChecks: []forge.Check{mk1},
	})
	if err != nil {
		t.Fatal(err)
	}
	return pr
}

// Tests is CheckPassed, so unclear/finished-only fields are zero here.
var checkedWhole = map[string]bool{
	"PullRequest.RequiredChecks.AllPassed":         true,
	"PullRequest.RequiredChecks.AllPassedOrFailed": true,
	"PullRequest.RequiredChecks.Text":              true,
}

var skipMethods = map[string]bool{
	"IsZero": true, "Key": true, "ClosedReason": true, "AsGone": true,
}

// filled fails for each exported getter of vs that is zero in all of them,
// reading every element of each list, so that a field that zk's words gain
// is read too.
func filled(t *testing.T, path string, vs ...reflect.Value) {
	t.Helper()
	if checkedWhole[path] {
		return
	}
	var flat []reflect.Value
	for _, v := range vs {
		switch v.Kind() {
		case reflect.Pointer:
			if !v.IsNil() {
				flat = append(flat, v.Elem())
			}
		case reflect.Slice:
			for i := range v.Len() {
				flat = append(flat, v.Index(i))
			}
		default:
			flat = append(flat, v)
		}
	}
	if !slices.ContainsFunc(flat, func(v reflect.Value) bool {
		return !v.IsZero()
	}) {
		t.Errorf("%s is not read", path)
		return
	}
	if flat[0].Kind() != reflect.Struct ||
		flat[0].Type() == reflect.TypeFor[time.Time]() {
		return
	}
	typ := flat[0].Type()
	for i := range typ.NumMethod() {
		m := typ.Method(i)
		if !m.IsExported() || skipMethods[m.Name] ||
			m.Type.NumIn() != 1 || m.Type.NumOut() != 1 {
			continue
		}
		values := make([]reflect.Value, 0, len(flat))
		for _, v := range flat {
			values = append(values, v.Method(i).Call(nil)[0])
		}
		filled(t, path+"."+m.Name, values...)
	}
}

// TestStates checks that a stored pull request's state crosses into forge
// as one of the four zk knows, mapping legacy raw "GONE" via translateStored.
func TestStates(t *testing.T) {
	for state, want := range map[string]forge.PullRequestState{
		"OPEN": "open", "MERGED": "merged", "CLOSED": "closed", "GONE": "gone",
		"open": "", "SOMETHING_NEW": "", "": "",
	} {
		built, err := translateStored(response.GitHubPullRequest{
			Repository: response.GitHubRepository{NameWithOwner: "o/r"},
			Number:     1, State: state,
		})
		if err != nil || built.State() != want {
			t.Errorf("%q: %q err=%v, want %q", state, built.State(), err, want)
		}
	}
}

// TestCutShort checks that each list that the service cut short crosses the
// door as one of zk's.
func TestCutShort(t *testing.T) {
	var p response.GitHubPullRequest
	err := json.Unmarshal([]byte(`{
		"repository": {"nameWithOwner": "o/r"},
		"number": 1,
		"comments": {"totalCount": 1},
		"reviews": {"totalCount": 2, "nodes": [{"comments": {"totalCount": 1}}]},
		"commits": {"nodes": [{"commit": {"statusCheckRollup": {
			"contexts": {"totalCount": 1}
		}}}]}
	}`), &p)
	want := []forge.List{
		forge.ListChecks, forge.ListReviews,
		forge.ListReviewComments, forge.ListComments,
	}
	built, buildErr := translateStored(p)
	if err = errors.Join(err, buildErr); err != nil ||
		!slices.Equal(built.CutShort(), want) {
		t.Error(built.CutShort(), err)
	}
}

// TestPollFailure checks that a poll that got no response tells, in zk's
// words, when GitHub said to ask again, whether to back off, and a redirect,
// and that a refusal to read does neither.
func TestPollFailure(t *testing.T) {
	t.Setenv("WORK", t.TempDir())
	t.Setenv("FAKE_GH_TOKEN", "token-from-gh")
	t.Setenv("FAKE_GH_HOSTS", "127.0.0.1")
	testutil.FakeProgram(t, "gh", testutil.FakeGh)
	for name, c := range map[string]struct {
		status int
		// wait is GitHub's Retry-After, and reason a part of the failure's.
		wait, reason        string
		backOff, redirected bool
	}{
		"limited":       {status: 429, reason: "429", backOff: true},
		"broken":        {status: 502, reason: "502", backOff: true},
		"forbidden":     {status: 403, reason: "403"},
		"asked to wait": {status: 429, wait: "90", reason: "429", backOff: true},
		"redirected":    {status: 301, reason: "redirect", redirected: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := keeping(t, t.TempDir(), client.Result{})
			api := testutil.NewFakeAPI(c.status, `{"message":"no"}`)
			if c.redirected {
				api.Redirect(c.status, "https://example.com/graphql", `{}`)
			}
			api.Header("Retry-After", c.wait)
			server := httptest.NewServer(api)
			t.Cleanup(server.Close)
			before := time.Now()
			failure, err := NewPoll(server.URL, s).Run(t.Context(),
				forge.Poll{Repositories: []string{"o/r"}, Asked: before})
			if err != nil || failure == nil ||
				!strings.Contains(failure.Reason, c.reason) ||
				failure.BackOff != c.backOff ||
				failure.Redirected != c.redirected ||
				failure.Until.IsZero() != (c.wait == "") {
				t.Fatal(failure, err)
			}
			if c.wait != "" && (failure.Until.Before(before.Add(90*time.Second)) ||
				failure.Until.After(time.Now().Add(90*time.Second))) {
				t.Error("asked to wait until", failure.Until)
			}
		})
	}
}
