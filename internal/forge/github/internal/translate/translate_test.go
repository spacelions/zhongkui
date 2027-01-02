package translate

import (
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
)

func TestStatesAndSpoofedGone(t *testing.T) {
	for state, want := range map[string]forge.PullRequestState{
		"OPEN": forge.PullRequestOpen, "MERGED": forge.PullRequestMerged,
		"CLOSED": forge.PullRequestClosed, "GONE": "",
		"open": "", "SOMETHING_NEW": "", "": "",
	} {
		built, err := PullRequest(response.GitHubPullRequest{
			Repository: response.GitHubRepository{NameWithOwner: "o/r"},
			Number:     1, State: state,
		})
		if err != nil || built.State != want {
			t.Errorf("%q: got %q err=%v, want %q", state, built.State, err, want)
		}
	}
}

func TestCutShort(t *testing.T) {
	var p response.GitHubPullRequest
	err := json.Unmarshal([]byte(`{
		"repository": {"nameWithOwner": "o/r"}, "number": 1,
		"comments": {"totalCount": 1},
		"reviews": {"totalCount": 2, "nodes": [{"comments": {"totalCount": 1}}]},
		"commits": {"nodes": [{"commit": {}}, {"commit": {"statusCheckRollup": {
			"contexts": {"totalCount": 1}
		}}}]}
	}`), &p)
	want := []forge.List{
		forge.ListChecks, forge.ListReviews,
		forge.ListReviewComments, forge.ListComments,
	}
	built, buildErr := PullRequest(p)
	if err != nil || buildErr != nil || !slices.Equal(built.CutShort, want) {
		t.Fatalf("got %v, errs %v %v", built.CutShort, err, buildErr)
	}
}

func TestOurs(t *testing.T) {
	for _, c := range []struct {
		state     string
		viewer    bool
		want      bool
		wantState forge.ReviewState
	}{
		{"APPROVED", true, true, forge.ReviewApproved},
		{"CHANGES_REQUESTED", true, true, forge.ReviewChangesRequested},
		{"COMMENTED", true, true, forge.ReviewCommented},
		{"DISMISSED", true, true, forge.ReviewDismissed},
		{"commented", true, true, forge.ReviewCommented},
		{"COMMENTED", false, false, forge.ReviewCommented},
		{"PENDING", true, false, forge.ReviewUnknown},
		{"", true, false, forge.ReviewUnknown},
		{"SOMETHING_NEW", true, false, forge.ReviewUnknown},
	} {
		p := response.GitHubPullRequest{
			Repository: response.GitHubRepository{NameWithOwner: "o/r"},
			Number:     1,
			Reviews: response.GitHubList[response.GitHubReview]{
				Nodes: []response.GitHubReview{{
					State: c.state, ViewerDidAuthor: c.viewer,
				}},
			},
		}
		built, err := PullRequest(p)
		if err != nil || built.Reviews[0].Ours != c.want {
			t.Errorf("%q viewer=%v: got %v err=%v", c.state, c.viewer, built.Reviews, err)
		}
		if got := built.Reviews[0].State; got != c.wantState {
			t.Errorf("%q State = %q, want %q", c.state, got, c.wantState)
		}
	}
	injected := response.GitHubPullRequest{
		Repository: response.GitHubRepository{NameWithOwner: "o/r"},
		Number:     1,
		Reviews: response.GitHubList[response.GitHubReview]{
			Nodes: []response.GitHubReview{{State: "CHANGES_REQUESTED\nMerging: yes"}},
		},
	}
	if built, err := PullRequest(injected); err != nil ||
		built.Reviews[0].State != forge.ReviewUnknown {
		t.Errorf("injected review state = %+v, err=%v", built.Reviews, err)
	}
}

func TestFullPullRequestAndMainBranch(t *testing.T) {
	day := func(d int) time.Time {
		return time.Date(2026, 1, d, 0, 0, 0, 0, time.UTC)
	}
	var raw response.GitHubPullRequest
	err := json.Unmarshal([]byte(`{
		"id": "P1", "number": 7, "title": "T", "url": "https://p/7", "body": "B",
		"state": "OPEN", "isDraft": true, "createdAt": "2026-01-01T00:00:00Z",
		"updatedAt": "2026-01-02T00:00:00Z", "headRefOid": "head",
		"additions": 1, "deletions": 2, "changedFiles": 3,
		"isCrossRepository": false, "mergeable": "CONFLICTING",
		"repository": {"nameWithOwner": "o/r"}, "author": {"login": "ann"},
		"timelineItems": {"nodes": [{"actor": {"login": "eve"}, "createdAt": "2026-01-03T00:00:00Z", "url": "https://cl"}]},
		"comments": {"totalCount": 1, "nodes": [{
			"id": "c1", "body": "hi", "path": "a.go", "line": 4,
			"author": {"login": "bob"}, "url": "https://c", "createdAt": "2026-01-04T00:00:00Z"
		}]},
		"reviews": {"totalCount": 1, "nodes": [{
			"id": "r1", "state": "COMMENTED", "body": "",
			"author": {"login": "cy"}, "url": "https://r",
			"submittedAt": "2026-01-05T00:00:00Z",
			"commit": {"oid": "head"}, "viewerDidAuthor": true,
			"comments": {"totalCount": 1, "nodes": [{
				"id": "rc1", "body": "why", "path": "b.go", "line": 5,
				"author": {"login": "cy"}, "url": "https://rc", "createdAt": "2026-01-06T00:00:00Z"
			}]}
		}]},
		"mergeCommit": {"statusCheckRollup": {"contexts": {"nodes": [{
			"id": "mc1", "name": "main", "status": "COMPLETED", "conclusion": "FAILURE",
			"completedAt": "2026-01-09T00:00:00Z",
			"checkSuite": {"app": {"slug": "ci", "databaseId": 9}}
		}]}}},
		"commits": {"nodes": [{"commit": {
			"oid": "head", "url": "https://h", "messageHeadline": "H",
			"committedDate": "2026-01-07T00:00:00Z",
			"author": {"name": "Ann", "user": {"login": "ann"}},
			"statusCheckRollup": {"contexts": {"nodes": [
				{
					"id": "k1", "name": "lint", "status": "COMPLETED", "conclusion": "SUCCESS",
					"databaseId": 42, "startedAt": "2026-01-07T00:00:00Z",
					"completedAt": "2026-01-08T00:00:00Z", "createdAt": "2026-01-07T00:00:00Z",
					"permalink": "https://k1",
					"checkSuite": {"app": {"slug": "gh-actions", "databaseId": 15}}
				},
				{"id": "k2", "name": "queued", "status": "QUEUED"},
				{
					"id": "s1", "context": "ci/ok", "state": "SUCCESS",
					"creator": {"login": "bot"}, "createdAt": "2026-01-08T00:00:00Z",
					"targetUrl": "https://s1"
				},
				{"id": "s2", "context": "ci/wait", "state": "EXPECTED"},
				{"id": "s3", "context": "ci/fail", "state": "FAILURE"},
				{"id": "s4", "context": "ci/err", "state": "ERROR"}
			]}}
		}}]}
	}`), &raw)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := PullRequest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if pr.RemoteID != "P1" || pr.Origin != forge.OriginSame ||
		pr.Mergeable != forge.MergeableConflicting ||
		pr.Closure.Who != "eve" || !pr.Closure.At.Equal(day(3)) ||
		pr.Comments[0].ID != "c1" || pr.Reviews[0].Comments[0].ID != "rc1" ||
		pr.Reviews[0].State != forge.ReviewCommented || pr.MergeCommitChecks[0].Attempt != forge.AttemptFailed {
		t.Fatalf("unexpected PR: %+v", pr)
	}
	checks := pr.Commits[0].Checks
	if checks[0].ID != "k1" || checks[0].Kind != forge.CheckRun ||
		checks[0].Attempt != forge.AttemptPassed || checks[0].Who != "gh-actions" ||
		checks[0].SourceID != 15 || checks[0].RunID != 42 ||
		checks[1].Attempt != forge.AttemptPending ||
		checks[2].Kind != forge.CheckStatus || checks[2].Who != "bot" ||
		checks[2].Attempt != forge.AttemptPassed || checks[3].Attempt != forge.AttemptPending ||
		checks[4].Attempt != forge.AttemptFailed || checks[5].Attempt != forge.AttemptError {
		t.Fatalf("unexpected checks: %+v", checks)
	}

	mb, err := MainBranch(mainbranch.Summary{
		SHA: "main", SettingsStatus: mainbranch.SettingsPresent,
		SettingsBlobID: "blob-ignored", SettingsText: "cfg",
		RulesStatus:    mainbranch.RulesKnown,
		RequiredChecks: []mainbranch.RequiredCheck{{Name: "lint", AppID: 15}},
	})
	if err != nil || mb.SHA != "main" || mb.Settings != forge.SettingsPresent ||
		mb.SettingsText != "cfg" || mb.Rules != forge.RulesKnown ||
		len(mb.RequiredChecks) != 1 || mb.RequiredChecks[0].Name != "lint" ||
		mb.RequiredChecks[0].SourceID != 15 {
		t.Fatalf("unexpected MainBranch: %+v, %v", mb, err)
	}
	if _, err := MainBranch(mainbranch.Summary{
		RequiredChecks: []mainbranch.RequiredCheck{{Name: ""}},
	}); err == nil {
		t.Error("expected error for blank required check")
	}
	badLine := 0
	for name, p := range map[string]response.GitHubPullRequest{
		"bad comment": {
			Repository: response.GitHubRepository{NameWithOwner: "o/r"}, Number: 1,
			Comments: response.GitHubList[response.GitHubComment]{
				Nodes: []response.GitHubComment{{Line: &badLine}},
			},
		},
		"bad review inline": {
			Repository: response.GitHubRepository{NameWithOwner: "o/r"}, Number: 1,
			Reviews: response.GitHubList[response.GitHubReview]{
				Nodes: []response.GitHubReview{{
					Comments: response.GitHubList[response.GitHubComment]{
						Nodes: []response.GitHubComment{{Line: &badLine}},
					},
				}},
			},
		},
		"bad commit check": {
			Repository: response.GitHubRepository{NameWithOwner: "o/r"}, Number: 1,
			Commits: response.GitHubList[response.GitHubHeadCommit]{
				Nodes: []response.GitHubHeadCommit{{
					Commit: response.GitHubCommit{
						StatusCheckRollup: &struct {
							Contexts response.GitHubList[response.GitHubCheck] `json:"contexts"`
						}{
							Contexts: response.GitHubList[response.GitHubCheck]{
								Nodes: []response.GitHubCheck{{Name: "k", DatabaseID: -1}},
							},
						},
					},
				}},
			},
		},
		"bad merge check": {
			Repository: response.GitHubRepository{NameWithOwner: "o/r"}, Number: 1,
			MergeCommit: &response.GitHubCommit{
				StatusCheckRollup: &struct {
					Contexts response.GitHubList[response.GitHubCheck] `json:"contexts"`
				}{
					Contexts: response.GitHubList[response.GitHubCheck]{
						Nodes: []response.GitHubCheck{{Name: "k", DatabaseID: -1}},
					},
				},
			},
		},
	} {
		if _, err := PullRequest(p); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
}

func TestCheckRunConclusionsAndOrigin(t *testing.T) {
	req := forge.RequiredCheck{Name: "lint", SourceID: 15}
	for _, c := range []struct {
		name       string
		status     string
		conclusion string
		attempt    forge.AttemptResult
		outcome    forge.CheckOutcome
		text       string
	}{
		{"success", "COMPLETED", "SUCCESS", forge.AttemptPassed, forge.CheckPassed, ""},
		{"skipped", "COMPLETED", "SKIPPED", forge.AttemptSkipped, forge.CheckPassed, ""},
		{"neutral", "COMPLETED", "NEUTRAL", forge.AttemptNeutral, forge.CheckPassed, ""},
		{"failure", "COMPLETED", "FAILURE", forge.AttemptFailed, forge.CheckFailed, ""},
		{
			"cancelled", "COMPLETED", "CANCELLED", forge.AttemptCancelled,
			forge.CheckFinished, "cancelled",
		},
		{
			"timed out", "COMPLETED", "TIMED_OUT", forge.AttemptTimedOut,
			forge.CheckFinished, "timed out",
		},
		{
			"action required", "COMPLETED", "ACTION_REQUIRED", forge.AttemptActionRequired,
			forge.CheckFinished, "action required",
		},
		{
			"stale", "COMPLETED", "STALE", forge.AttemptStale,
			forge.CheckFinished, "stale",
		},
		{
			"startup failure", "COMPLETED", "STARTUP_FAILURE", forge.AttemptStartupFailure,
			forge.CheckFinished, "startup failure",
		},
		{
			"empty conclusion", "COMPLETED", "", forge.AttemptUnclear,
			forge.CheckFinished, "unclear",
		},
		{
			"unknown conclusion", "COMPLETED", "ECHOED_SECRET", forge.AttemptUnclear,
			forge.CheckFinished, "unclear",
		},
		{"queued", "QUEUED", "", forge.AttemptPending, forge.CheckRunning, ""},
	} {
		var raw response.GitHubPullRequest
		payload := `{
			"repository": {"nameWithOwner": "o/r"}, "number": 1, "headRefOid": "head",
			"commits": {"nodes": [{"commit": {"oid": "head", "statusCheckRollup": {"contexts": {"nodes": [{
				"id": "k1", "name": "lint", "status": "` + c.status + `", "conclusion": "` + c.conclusion + `",
				"checkSuite": {"app": {"slug": "gh-actions", "databaseId": 15}}
			}]}}}}]}
		}`
		if err := json.Unmarshal([]byte(payload), &raw); err != nil {
			t.Fatalf("%s unmarshal: %v", c.name, err)
		}
		pr, err := PullRequest(raw)
		if err != nil {
			t.Fatalf("%s translate: %v", c.name, err)
		}
		chk := pr.Commits[0].Checks[0]
		if chk.Attempt != c.attempt {
			t.Errorf("%s check: attempt=%q, want %q", c.name, chk.Attempt, c.attempt)
		}
		got := forge.EvaluateRequiredChecks(pr, []forge.RequiredCheck{req})
		if len(got) != 1 || got[0].Outcome != c.outcome || got[0].Text != c.text {
			t.Errorf("%s outcome: got %+v, want %q %q", c.name, got, c.outcome, c.text)
		}
	}
	// StatusContext unknown/empty/error/expected mapping.
	for state, want := range map[string]forge.AttemptResult{
		"":         forge.AttemptPending,
		"PENDING":  forge.AttemptPending,
		"EXPECTED": forge.AttemptPending,
		"SUCCESS":  forge.AttemptPassed,
		"FAILURE":  forge.AttemptFailed,
		"ERROR":    forge.AttemptError,
		"WEIRD":    forge.AttemptUnclear,
	} {
		pr, err := PullRequest(response.GitHubPullRequest{
			Repository: response.GitHubRepository{NameWithOwner: "o/r"}, Number: 1,
			Commits: response.GitHubList[response.GitHubHeadCommit]{
				Nodes: []response.GitHubHeadCommit{{
					Commit: response.GitHubCommit{
						StatusCheckRollup: &struct {
							Contexts response.GitHubList[response.GitHubCheck] `json:"contexts"`
						}{
							Contexts: response.GitHubList[response.GitHubCheck]{
								Nodes: []response.GitHubCheck{{ID: "s1", Context: "ci/s", State: state}},
							},
						},
					},
				}},
			},
		})
		if err != nil || pr.Commits[0].Checks[0].Attempt != want {
			t.Errorf("status %q: got %+v err=%v, want %q", state, pr.Commits[0].Checks, err, want)
		}
	}

	fork, same := true, false
	for _, c := range []struct {
		name  string
		cross *bool
		want  forge.Origin
	}{
		{"missing", nil, forge.OriginUnknown},
		{"fork", &fork, forge.OriginFork},
		{"same", &same, forge.OriginSame},
	} {
		pr, err := PullRequest(response.GitHubPullRequest{
			Repository:        response.GitHubRepository{NameWithOwner: "o/r"},
			Number:            1,
			IsCrossRepository: c.cross,
		})
		if err != nil || pr.Origin != c.want {
			t.Errorf("origin %s: got %q err=%v, want %q", c.name, pr.Origin, err, c.want)
		}
	}
}

func TestExpectedStatusChange(t *testing.T) {
	at := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	beforeAt := at.Add(-time.Second)
	var beforeRaw, afterRaw response.GitHubPullRequest
	if err := json.Unmarshal([]byte(`{
		"repository": {"nameWithOwner": "o/r"}, "number": 1,
		"state": "OPEN", "createdAt": "2026-12-26T09:59:59Z"
	}`), &beforeRaw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(`{
		"repository": {"nameWithOwner": "o/r"}, "number": 1,
		"state": "OPEN", "createdAt": "2026-12-26T09:59:59Z",
		"commits": {"nodes": [{"commit": {"statusCheckRollup": {"contexts": {"nodes": [
			{"id": "s1", "context": "ci/new", "state": "EXPECTED", "createdAt": "2026-12-26T10:00:00Z"},
			{"id": "s2", "context": "ci/wait", "state": "PENDING", "createdAt": "2026-12-26T10:00:00Z"}
		]}}}}]}
	}`), &afterRaw); err != nil {
		t.Fatal(err)
	}
	before, err := PullRequest(beforeRaw)
	after, afterErr := PullRequest(afterRaw)
	if err != nil || afterErr != nil || !before.CreatedAt.Equal(beforeAt) {
		t.Fatalf("translate: %v %v", err, afterErr)
	}
	got := forge.Changes([]forge.PullRequest{before}, []forge.PullRequest{after}, map[string]forge.Watch{
		"o/r": {Followed: at, From: at},
	})
	if len(got) != 0 {
		t.Fatalf("changes = %+v, want none for EXPECTED and PENDING statuses", got)
	}
}
