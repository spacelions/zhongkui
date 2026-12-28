package pullrequest

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
)

func TestBuildFactsAllStates(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	followed := []store.Followed{{Repository: "o/r", Project: "p1", Name: "one"}}
	// Main metadata as the GitHub part hands it over.
	good := mainBranches{"o/r": {
		SHA:            strings.Repeat("a", 40),
		Settings:       github.SettingsPresent,
		SettingsText:   "[roles.acceptance]\nvendor = \"gemini\"\nmodel = \"m\"\n",
		Rules:          github.RulesKnown,
		RequiredChecks: []github.RequiredCheck{{Name: "Lint", AppID: 15}},
	}}
	baseSnap := func() store.PullRequestSnapshot[
		linear.Issue, github.PullRequest,
	] {
		head := strings.Repeat("b", 40)
		pullRequest := github.PullRequest{
			Number: 1, State: "OPEN", Title: "feat[SPA-10]: ok",
			Head: head, CreatedAt: t0, Origin: github.OriginSame,
			Repository: "o/r",
			Reviews: []github.Review{
				{
					ID: "r1", State: "COMMENTED", Body: "ok",
					URL: "https://x/1", Commit: head,
				},
				{ID: "r2", State: "APPROVED", Body: "lgtm", Ours: true},
			},
			// Two commits: buildAttempts must inspect the last (head) commit.
			Commits: []github.Commit{
				{SHA: strings.Repeat("0", 40)},
				{SHA: head, Checks: []github.Check{
					{
						Kind: github.CheckRun, Name: "Lint",
						Status: "COMPLETED", Conclusion: "SUCCESS",
					},
					{Kind: github.CheckStatus, Name: "legacy", State: "SUCCESS"},
					{Kind: github.CheckStatus},
				}},
			},
		}
		return store.PullRequestSnapshot[linear.Issue, github.PullRequest]{
			State: store.State{
				Following: followed,
				Service:   store.Service{Started: t0},
				GitHub: store.Poll{
					Service: t0, Following: followed, Answered: t0,
				},
				Linear: store.Poll{Service: t0, Following: followed, Answered: t0},
			},
			PullRequest: pullRequest, Found: true,
			Issues: []linear.Issue{{
				Identifier:  "SPA-10",
				Description: "## Acceptance criteria\n- AC1: ok",
			}},
		}
	}

	// Happy path: attempts, reviews, linked issue, rules, settings and runs.
	validResult := `{"form":"zk review","version":1,"verdict":"changes needed",` +
		`"must_change":[{"title":"fix","body":"x"}],"earlier":[],` +
		`"security_review":{"needed":"yes","why":"touches auth"},` +
		`"text":"body"}`
	storedRuns := []store.Run{
		{
			ID: "r1", Repository: "o/r", Number: 1,
			Role: assemblepullrequest.StepReview, Vendor: "gemini", Round: 1,
			HeadSHA: strings.Repeat("b", 40), State: store.RunCompleted,
			Verdict: "changes needed", ResultJSON: validResult,
		},
		{
			ID: "r2", Repository: "o/r", Number: 1,
			Role: assemblepullrequest.StepReview, Vendor: "gemini", Round: 2,
			HeadSHA: strings.Repeat("b", 40), State: store.RunFailed,
			ResultJSON: "{bad",
		},
		{
			ID: "r3", Repository: "o/r", Number: 1,
			Role: assemblepullrequest.StepReview, Vendor: "gemini", Round: 3,
			HeadSHA: strings.Repeat("b", 40), State: store.RunRunning,
		},
	}
	facts := buildFacts(good,
		baseSnap(), "o/r", 1, storedRuns, assemblepullrequest.DiffFact{},
	)
	if !facts.Followed || !facts.GitHubPoll.Current ||
		!facts.LinearPoll.Current || facts.Fork.Presence != assemble.Known ||
		facts.Fork.Value || len(facts.CheckAttempts) != 2 ||
		len(facts.Reviews) != 2 || facts.Reviews[0].CommitOID == "" ||
		facts.Reviews[1].CommitOID != "" ||
		facts.Issue.Presence != assemble.Known ||
		facts.Rules != assemble.Known || len(facts.RequiredChecks) != 1 ||
		len(facts.Runs) != 3 || facts.Runs[0].FindingCount != 1 ||
		facts.Runs[0].SecuritySignal != assemblepullrequest.SignalYes ||
		facts.Runs[0].SecurityReason != "touches auth" {
		t.Fatalf("happy facts = %+v", facts)
	}

	// Poll from an earlier daemon run is NOT current after restart.
	restarted := baseSnap()
	restarted.State.Service.Started = t0.Add(time.Minute)
	facts = buildFacts(good,
		restarted, "o/r", 1, nil, assemblepullrequest.DiffFact{},
	)
	if facts.GitHubPoll.Current || facts.LinearPoll.Current {
		t.Fatalf("stale service polls treated as current: %+v", facts)
	}

	// Missing pull request, legacy fork nil, empty/corrupt main, stale commit.
	miss := baseSnap()
	miss.Found = false
	miss.PullRequest = github.PullRequest{}
	facts = buildFacts(good, miss, "o/r", 2, nil, assemblepullrequest.DiffFact{})
	if !facts.Removed || facts.Repository != "o/r" {
		t.Fatalf("missing pull request = %+v", facts)
	}

	legacy := baseSnap()
	legacy.PullRequest.Origin = github.OriginUnknown
	legacy.PullRequest.Commits = nil
	facts = buildFacts(
		mainBranches{}, legacy, "o/r", 1, nil, assemblepullrequest.DiffFact{},
	)
	if !assemblepullrequest.IsLegacy(facts) || facts.CheckAttempts != nil {
		t.Fatalf("legacy = %+v", facts)
	}

	facts = buildFacts(mainBranches{"o/r": {}},
		baseSnap(), "o/r", 1, nil, assemblepullrequest.DiffFact{},
	)
	if facts.MainSHA != "" {
		t.Fatalf("empty main = %+v", facts)
	}

	staleCommit := baseSnap()
	commits := staleCommit.PullRequest.Commits
	commits[len(commits)-1].SHA = strings.Repeat("c", 40)
	facts = buildFacts(good,
		staleCommit, "o/r", 1, nil, assemblepullrequest.DiffFact{},
	)
	if facts.CheckAttempts != nil {
		t.Fatalf("stale commit checks = %+v", facts.CheckAttempts)
	}
}

func TestBuildFactsSettingsRulesAndIssues(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	followed := []store.Followed{{Repository: "o/r", Project: "p1", Name: "one"}}
	sha := strings.Repeat("a", 40)

	for _, tc := range []struct {
		name     string
		settings github.Settings
		rules    github.Rules
		wantSet  assemble.Presence
		wantRule assemble.Presence
		wantCut  bool
	}{
		{
			"missing_truncated", github.SettingsMissing, github.RulesTruncated,
			assemble.Absent, assemble.Unavailable, true,
		},
		{
			"unreadable_unknown", github.SettingsUnreadable, github.RulesUnknown,
			assemble.Unavailable, assemble.Unavailable, false,
		},
		{
			"unknown_known", github.SettingsUnknown, github.RulesKnown,
			assemble.Unavailable, assemble.Known, false,
		},
	} {
		snap := store.PullRequestSnapshot[linear.Issue, github.PullRequest]{
			State: store.State{
				Following: followed,
				Service:   store.Service{Started: t0},
				GitHub: store.Poll{
					Service: t0, Following: followed, Answered: t0,
				},
			},
			Found: true,
			PullRequest: github.PullRequest{
				Number: 1, State: "OPEN", Origin: github.OriginSame,
				Repository: "o/r",
			},
		}
		branches := mainBranches{"o/r": {
			SHA: sha, Settings: tc.settings, Rules: tc.rules,
		}}
		facts := buildFacts(
			branches, snap, "o/r", 1, nil, assemblepullrequest.DiffFact{},
		)
		if facts.Settings.Presence != tc.wantSet ||
			facts.Rules != tc.wantRule || facts.RulesTruncated != tc.wantCut {
			t.Errorf("%s: got %+v", tc.name, facts)
		}
	}

	// Linked issue outcomes: skip [SPA-0], absent, ambiguous, truncated lists.
	if got := buildLinkedIssue("feat[SPA-0]: skip", nil); got.Presence != "" {
		t.Errorf("[SPA-0] = %+v", got)
	}
	if got := buildLinkedIssue("feat[SPA-9]: miss", nil); got.Presence !=
		assemble.Absent {
		t.Errorf("missing = %+v", got)
	}
	if got := buildLinkedIssue(
		"feat[SPA-9]: dup", []linear.Issue{{ID: "1"}, {ID: "2"}},
	); !got.Ambiguous {
		t.Errorf("ambiguous = %+v", got)
	}
	var trunc linear.Issue
	trunc.StateHistory.PageInfo.HasPreviousPage = true
	trunc.Relations.PageInfo.HasNextPage = true
	trunc.InverseRelations.PageInfo.HasNextPage = true
	trunc.Attachments.PageInfo.HasNextPage = true
	trunc.Comments.PageInfo.HasNextPage = true
	got := buildLinkedIssue("feat[SPA-9]: cut", []linear.Issue{trunc})
	wantCut := []string{
		"state history", "relations", "inverse relations",
		"attachments", "comments",
	}
	if !slices.Equal(got.TruncatedLists, wantCut) {
		t.Errorf("truncated = %v, want %v", got.TruncatedLists, wantCut)
	}
	// matchSnapIssues matches case-insensitively and ignores [SPA-0].
	allIssues := []linear.Issue{
		{ID: "1", Identifier: "SPA-9"},
		{ID: "2", Identifier: "SPA-10"},
	}
	if m := matchSnapIssues("feat[spa-9]: ok", allIssues); len(m) != 1 ||
		m[0].ID != "1" {
		t.Errorf("matchSnapIssues(spa-9) = %+v", m)
	}
	if m := matchSnapIssues("feat[SPA-0]: none", allIssues); m != nil {
		t.Errorf("matchSnapIssues([SPA-0]) = %+v", m)
	}
}

// setupBareRemote creates a local bare git remote for o/r and puts a fake git
// wrapper first on PATH that rewrites https://github.com/ URLs to it. If the
// returned hookPath file exists, the wrapper sources it before execing git.
func setupBareRemote(
	t *testing.T,
) (mainSHA, head1, head2, callsPath, hookPath string) {
	t.Helper()
	testutil.ClearRepoEnv(t)
	t.Setenv("GIT_AUTHOR_NAME", "zk test")
	t.Setenv("GIT_AUTHOR_EMAIL", "zk@example.invalid")
	t.Setenv("GIT_COMMITTER_NAME", "zk test")
	t.Setenv("GIT_COMMITTER_EMAIL", "zk@example.invalid")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	work := t.TempDir()
	src := filepath.Join(work, "src")
	remotes := filepath.Join(work, "remotes")
	bare := filepath.Join(remotes, "o", "r.git")
	if err := os.MkdirAll(filepath.Dir(bare), 0o700); err != nil {
		t.Fatal(err)
	}
	runGit := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	runGit(work, "init", "-q", "-b", "main", src)
	if err := os.WriteFile(
		filepath.Join(src, "a.go"), []byte("package a\n"), 0o600,
	); err != nil {
		t.Fatal(err)
	}
	runGit(src, "add", ".")
	runGit(src, "commit", "-q", "-m", "main")
	mainSHA = runGit(src, "rev-parse", "HEAD")

	commitBranch := func(branch, file, body string) string {
		t.Helper()
		runGit(src, "checkout", "-q", "main")
		runGit(src, "checkout", "-q", "-b", branch)
		if err := os.WriteFile(
			filepath.Join(src, file), []byte(body), 0o600,
		); err != nil {
			t.Fatal(err)
		}
		runGit(src, "add", ".")
		runGit(src, "commit", "-q", "-m", branch)
		return runGit(src, "rev-parse", "HEAD")
	}
	head1 = commitBranch("branch1", "a.go", "package a // one\n")
	head2 = commitBranch("branch2", "b.go", "package a // os/exec\n")
	runGit(src, "checkout", "-q", "main")
	runGit(work, "clone", "-q", "--bare", src, bare)

	realGit, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	callsPath = filepath.Join(work, "git.calls")
	hookPath = filepath.Join(work, "git.hook")
	script := "#!/bin/sh\n" +
		`root="` + remotes + `"` + "\n" +
		`real="` + realGit + `"` + "\n" +
		`calls="` + callsPath + `"` + "\n" +
		`hook="` + hookPath + `"` + "\n" +
		`[ -f "$hook" ] && . "$hook"` + "\n" +
		`first=1` + "\n" +
		`for arg in "$@"; do` + "\n" +
		`  if [ "$first" = 1 ]; then set --; first=0; fi` + "\n" +
		`  case "$arg" in` + "\n" +
		`  https://github.com/*) arg="$root/${arg#https://github.com/}" ;;` +
		"\n" +
		`  fetch) echo fetch >> "$calls" ;;` + "\n" +
		`  esac` + "\n" +
		`  set -- "$@" "$arg"` + "\n" +
		`done` + "\n" +
		`exec "$real" "$@"` + "\n"
	testutil.FakeProgram(t, "git", script)
	return mainSHA, head1, head2, callsPath, hookPath
}

func TestDiffCacheLookupAcquireAndBackoff(t *testing.T) {
	mainSHA, head1, _, callsPath, _ := setupBareRemote(t)
	cache := newDiffCache(filepath.Join(t.TempDir(), "repositories"))
	now := time.Now().UTC().Round(0)

	// Missing SHAs never hit cache.
	if got := cache.lookup(now, diffTarget{
		pullRequestKey: "o/r#1", repo: "o/r",
	}); got.Presence != assemble.Absent {
		t.Fatalf("empty SHA lookup = %+v", got)
	}

	// Acquire succeeds against o/r and lookup matches case-insensitively on O/R.
	t1 := diffTarget{
		pullRequestKey: "o/r#1", repo: "o/r", mainSHA: mainSHA, headSHA: head1,
	}
	if err := cache.acquire(t.Context(), t1); err != nil {
		t.Fatal(err)
	}
	t1Upper := t1
	t1Upper.repo = "O/R"
	got := cache.lookup(now, t1Upper)
	if got.Presence != assemble.Known || got.MainSHA != mainSHA ||
		got.HeadSHA != head1 || !slices.Equal(got.ChangedFiles, []string{"a.go"}) {
		t.Fatalf("cached lookup = %+v", got)
	}

	// Genuine fetch error records 5-minute backoff with MainSHA and HeadSHA.
	badHead := strings.Repeat("f", 40)
	tBad := diffTarget{
		pullRequestKey: "o/r#2", repo: "o/r", mainSHA: mainSHA, headSHA: badHead,
	}
	if err := cache.acquire(t.Context(), tBad); err == nil {
		t.Fatal("expected fetch error for nonexistent commit")
	}
	unavail := cache.lookup(time.Now().UTC(), tBad)
	if unavail.Presence != assemble.Unavailable ||
		unavail.MainSHA != mainSHA || unavail.HeadSHA != badHead ||
		unavail.Reason == "" || unavail.Due.IsZero() {
		t.Fatalf("unavailable lookup = %+v", unavail)
	}
	// After backoff expires, lookup returns Absent for retry.
	if after := cache.lookup(unavail.Due, tBad); after.Presence !=
		assemble.Absent {
		t.Fatalf("after due lookup = %+v", after)
	}

	// Canceled context records no backoff.
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	t3 := diffTarget{
		pullRequestKey: "o/r#3", repo: "o/r", mainSHA: mainSHA, headSHA: badHead,
	}
	if err := cache.acquire(canceled, t3); err == nil {
		t.Fatal("expected error on canceled context")
	}
	if got := cache.lookup(time.Now().UTC(), t3); got.Presence !=
		assemble.Absent {
		t.Fatalf("canceled fetch recorded backoff: %+v", got)
	}

	if data, err := os.ReadFile(callsPath); err != nil ||
		!strings.Contains(string(data), "fetch") {
		t.Errorf("calls = %q, %v", string(data), err)
	}
}

// keptMain is the answer that keeps raw as o/r's main metadata in the GitHub
// part's table, as it writes it.
func keptMain(raw string) store.Answer {
	return store.Does(store.Queries().NewRaw(`insert into github_polls
		values ('main', ?) on conflict (name) do update set value = excluded.value`,
		`{"o/r":`+raw+`}`))
}

// TestMainsReadErrors checks that main metadata that does not decode fails
// the reads of the snapshot and of one pull request.
func TestMainsReadErrors(t *testing.T) {
	ctx := t.Context()
	s := openTestStore(t, t.TempDir())
	followed := []store.Followed{{Repository: "o/r", Project: "p1", Name: "one"}}
	err := errors.Join(s.Follow(ctx, "o/r", followed),
		s.KeepPoll(ctx, store.GitHub, store.Poll{}, keptMain(`"bad"`)))
	if err != nil {
		t.Fatal(err)
	}
	q := github.NewPullRequestsQuery()
	_, openErr := store.ReadSnapshot[linear.Issue, github.PullRequest](
		ctx, s, openWithMainBranches(q, mainBranches{}),
	)
	_, oneErr := store.ReadPullRequestSnapshot[linear.Issue, github.PullRequest](
		ctx, s, "o/r", 1, oneWithMainBranch(q, mainBranches{}), linkedIdentifier,
	)
	if openErr == nil || oneErr == nil {
		t.Error("no error:", openErr, oneErr)
	}
}
