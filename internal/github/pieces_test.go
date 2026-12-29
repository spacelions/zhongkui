package github

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/uptrace/bun"

	"github.com/spacelions/zhongkui/internal/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/github/internal/response"
	"github.com/spacelions/zhongkui/internal/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestReviewChecksFirst checks that a review for a repository that is not
// owner/name is refused before any token is fetched.
func TestReviewChecksFirst(t *testing.T) {
	posted, err := NewReviewCommand("http://127.0.0.1:9").Run(
		t.Context(), "not a repository", 1, "abc", "body",
	)
	if !errors.Is(err, ErrRepository) || posted != (Posted{}) {
		t.Error(posted, err)
	}
}

// TestReviewCommand checks that a review is posted with gh's token, not the
// one of the environment, carries its commit and body, and returns the
// review that GitHub created.
func TestReviewCommand(t *testing.T) {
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
	posted, err := NewReviewCommand(server.URL).Run(
		t.Context(), "o/r", 7, commit, "the review",
	)
	if err != nil ||
		posted != (Posted{ID: 80, URL: "https://github.com/o/r/pull/7#r80"}) {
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
  "isCrossRepository": true,
  "repository": {"nameWithOwner": "o/r"}, "author": {"login": "ann"},
  "comments": {"totalCount": 2, "nodes": [{
    "createdAt": "2026-01-03T00:00:00Z", "path": "a.go", "line": 4,
    "body": "Comment", "author": {"login": "bob"}, "url": "https://c"}]},
  "reviews": {"totalCount": 2, "nodes": [{
    "submittedAt": "2026-01-04T00:00:00Z", "state": "COMMENTED",
    "body": "Review", "author": {"login": "cy"}, "id": "R1",
    "url": "https://r", "commit": {"oid": "reviewed"},
    "viewerDidAuthor": true,
    "comments": {"totalCount": 1, "nodes": [{
      "createdAt": "2026-01-05T00:00:00Z", "path": "b.go", "line": 5,
      "body": "Inline", "author": {"login": "cy"}, "url": "https://i"}]}}, {
    "state": "PENDING", "body": "Draft", "author": {"login": "zk"},
    "id": "R2", "viewerDidAuthor": true}]},
  "commits": {"nodes": [{"commit": {
    "oid": "head", "url": "https://h", "messageHeadline": "Headline",
    "committedDate": "2026-01-06T00:00:00Z",
    "author": {"name": "Ann", "user": {"login": "ann"}},
    "statusCheckRollup": {"contexts": {"totalCount": 2, "nodes": [{
      "name": "Tests", "status": "COMPLETED", "conclusion": "SUCCESS",
      "startedAt": "2026-01-07T00:00:00Z",
      "completedAt": "2026-01-08T00:00:00Z",
      "createdAt": "2026-01-07T00:00:00Z", "permalink": "https://t",
      "databaseId": 9,
      "checkSuite": {"app": {"slug": "actions", "databaseId": 15}}
    }, {
      "context": "ci/old", "state": "PENDING",
      "createdAt": "2026-01-09T00:00:00Z", "targetUrl": "https://o"
    }]}}}}]}
}`

// TestPullRequestsQuery checks that a kept pull request and main's metadata
// are read back in zk's words with nothing lost.
func TestPullRequestsQuery(t *testing.T) {
	ctx := t.Context()
	var kept response.GitHubPullRequest
	if err := json.Unmarshal([]byte(stored), &kept); err != nil {
		t.Fatal(err)
	}
	writes, err := storage.Keep([]response.GitHubPullRequest{kept}, nil,
		time.Now(), nil, map[string]mainbranch.Summary{"o/r": {
			SHA: "main", SettingsStatus: "present", SettingsText: "text",
			RulesStatus:    "known",
			RequiredChecks: []mainbranch.RequiredCheck{{Name: "Tests", AppID: 15}},
		}})
	s, openErr := store.Open(ctx, t.TempDir())
	if err = errors.Join(err, openErr); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.KeepPoll(ctx, store.GitHub, store.Poll{},
		writes...); err != nil {
		t.Fatal(err)
	}
	query := NewPullRequestsQuery()
	err = s.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		openBranches, oneBranches := MainBranches{}, MainBranches{}
		open, err := query.OpenWithMainBranches(openBranches)(
			ctx, db, []string{"o/r"},
		)
		one, found, oneErr := query.OneWithMainBranch(oneBranches)(
			ctx, db, "o/r", 7,
		)
		if err = errors.Join(err, oneErr); err != nil || !found ||
			len(open) != 1 {
			t.Fatal(open, found, err)
		}
		filled(t, "PullRequest", reflect.ValueOf(open[0]))
		if !reflect.DeepEqual(open[0], wantPullRequest()) ||
			!reflect.DeepEqual(one, open[0]) {
			t.Errorf("got\n%+v\nwant\n%+v", open[0], wantPullRequest())
		}
		branch := openBranches.Of("O/R")
		filled(t, "MainBranch", reflect.ValueOf(branch))
		if !reflect.DeepEqual(branch, wantMainBranch) ||
			!reflect.DeepEqual(oneBranches, openBranches) {
			t.Errorf("main branches: %+v, %+v", openBranches, oneBranches)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestMainBranchOfAnyCase checks that a main branch kept under another case
// of its repository's name still says how the required checks stand, through
// every read.
func TestMainBranchOfAnyCase(t *testing.T) {
	ctx := t.Context()
	var kept response.GitHubPullRequest
	if err := json.Unmarshal([]byte(stored), &kept); err != nil {
		t.Fatal(err)
	}
	writes, err := storage.Keep([]response.GitHubPullRequest{kept}, nil,
		time.Now(), nil, map[string]mainbranch.Summary{"O/R": {
			SHA: "main", RulesStatus: "known",
			RequiredChecks: []mainbranch.RequiredCheck{{Name: "Tests", AppID: 15}},
		}})
	s, openErr := store.Open(ctx, t.TempDir())
	if err = errors.Join(err, openErr); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.KeepPoll(ctx, store.GitHub, store.Poll{},
		writes...); err != nil {
		t.Fatal(err)
	}
	want := []RequiredCheckOutcome{{Name: "Tests", Outcome: CheckPassed}}
	err = s.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		open, err := NewPullRequestsQuery().Open(ctx, db, []string{"o/r"})
		if err != nil || len(open) != 1 ||
			!reflect.DeepEqual(open[0].RequiredChecks, want) {
			t.Error(open, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestBrokenMainBranches checks that main metadata that does not decode
// fails the reads of the pull requests.
func TestBrokenMainBranches(t *testing.T) {
	ctx := t.Context()
	var kept response.GitHubPullRequest
	if err := json.Unmarshal([]byte(stored), &kept); err != nil {
		t.Fatal(err)
	}
	writes, err := storage.Keep([]response.GitHubPullRequest{kept}, nil,
		time.Now(), nil, nil)
	s, openErr := store.Open(ctx, t.TempDir())
	if err = errors.Join(err, openErr); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	broken := store.Does(store.Queries().NewRaw(
		`update github_polls set value = 'x' where name = 'main_branches'`,
	))
	writes = append(writes, broken)
	if err := s.KeepPoll(ctx, store.GitHub, store.Poll{},
		writes...); err != nil {
		t.Fatal(err)
	}
	query := NewPullRequestsQuery()
	err = s.Read(ctx, func(ctx context.Context, db bun.IDB) error {
		_, openErr := query.OpenWithMainBranches(MainBranches{})(
			ctx, db, []string{"o/r"},
		)
		_, _, oneErr := query.OneWithMainBranch(MainBranches{})(
			ctx, db, "o/r", 7,
		)
		if openErr == nil || oneErr == nil {
			t.Error("no error:", openErr, oneErr)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// wantMainBranch is the stored main branch of o/r in zk's words.
var wantMainBranch = MainBranch{
	SHA: "main", Settings: SettingsPresent, SettingsText: "text",
	Rules: RulesKnown,
}

// wantPullRequest is the stored pull request in zk's words.
func wantPullRequest() PullRequest {
	day := func(d int) time.Time {
		return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC)
	}
	four, five := 4, 5
	return PullRequest{
		Repository: "o/r", Number: 7, Title: "Title", URL: "https://p/7",
		Body: "Body", State: PullRequestOpen, Draft: true, Author: "ann",
		Head:      "head",
		Additions: 1, Deletions: 2, ChangedFiles: 3, CreatedAt: day(1),
		UpdatedAt: day(2), Origin: OriginFork, CutShort: []string{"comments"},
		Comments: []Comment{{
			Author: "bob", Body: "Comment", Path: "a.go", Line: &four,
			URL: "https://c", CreatedAt: day(3),
		}},
		Reviews: []Review{{
			ID: "R1", Author: "cy", State: "COMMENTED", Body: "Review",
			URL: "https://r", SubmittedAt: day(4), Commit: "reviewed",
			Ours: true, Comments: []Comment{{
				Author: "cy", Body: "Inline", Path: "b.go", Line: &five,
				URL: "https://i", CreatedAt: day(5),
			}},
		}, {
			// A draft that zk's account wrote is not one it submitted.
			ID: "R2", Author: "zk", State: "PENDING", Body: "Draft",
		}},
		RequiredChecks: []RequiredCheckOutcome{
			{Name: "Tests", Outcome: CheckPassed},
		},
		Commits: []Commit{{
			SHA: "head", URL: "https://h", Headline: "Headline",
			CommittedAt: day(6), AuthorLogin: "ann", AuthorName: "Ann",
			Checks: []Check{{
				Kind: CheckRun, Name: "Tests", App: "actions", AppID: 15,
				Status: "COMPLETED", Conclusion: "SUCCESS",
				CompletedAt: day(8), CreatedAt: day(7), URL: "https://t",
			}, {
				Kind: CheckStatus, Name: "ci/old", State: "PENDING",
				CreatedAt: day(9), URL: "https://o",
			}},
		}},
	}
}

// checkedWhole are the fields that the tests compare whole, as some of
// their fields are zero by meaning: a check that passed has no Text.
var checkedWhole = map[string]bool{"PullRequest.RequiredChecks": true}

// filled fails for each field of vs that is zero in all of them, reading
// every element of each list, so that a field that zk's words gain is read
// too.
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
	for i := range flat[0].NumField() {
		fields := make([]reflect.Value, 0, len(flat))
		for _, v := range flat {
			fields = append(fields, v.Field(i))
		}
		filled(t, path+"."+flat[0].Type().Field(i).Name, fields...)
	}
}

// TestStates checks that a pull request's state crosses the door only as one
// of the four that zk knows.
func TestStates(t *testing.T) {
	for state, want := range map[string]PullRequestState{
		"OPEN": PullRequestOpen, "MERGED": PullRequestMerged,
		"CLOSED": PullRequestClosed, "GONE": PullRequestGone,
		"open": "", "SOMETHING_NEW": "", "": "",
	} {
		if got := translatedState(state); got != want {
			t.Errorf("%q: %q, want %q", state, got, want)
		}
	}
}
