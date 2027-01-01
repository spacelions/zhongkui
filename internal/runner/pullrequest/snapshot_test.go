package pullrequest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/tracker"
)

func mustList(
	t *testing.T, repository, project, name string,
) follow.List {
	t.Helper()
	repo, err := follow.ParseRepository(repository)
	if err != nil {
		t.Fatal(err)
	}
	p, err := follow.NewProject(project, name)
	if err != nil {
		t.Fatal(err)
	}
	item, err := follow.NewFollowed(repo, []follow.Project{p})
	if err != nil {
		t.Fatal(err)
	}
	list, err := follow.NewList([]follow.Followed{item})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func mustIssue(t *testing.T, f tracker.IssueFields) tracker.Issue {
	t.Helper()
	iss, err := tracker.NewIssue(f)
	if err != nil {
		t.Fatal(err)
	}
	return iss
}

func TestBuildFactsAllStates(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	followed := mustList(t, "o/r", "p1", "one")
	// Main metadata as the GitHub part hands it over.
	mustBranches := func(repo string, in forge.MainBranchInput) forge.MainBranches {
		t.Helper()
		mb, err := forge.NewMainBranch(in)
		if err != nil {
			t.Fatal(err)
		}
		mbs, err := forge.NewMainBranches(map[string]forge.MainBranch{repo: mb})
		if err != nil {
			t.Fatal(err)
		}
		return mbs
	}
	mustPR := func(in forge.PullRequestInput) forge.PullRequest {
		t.Helper()
		pr, err := forge.NewPullRequest(in)
		if err != nil {
			t.Fatal(err)
		}
		return pr
	}
	mustRev := func(in forge.ReviewInput) forge.Review {
		t.Helper()
		rev, err := forge.NewReview(in)
		if err != nil {
			t.Fatal(err)
		}
		return rev
	}
	mustOutcome := func(name string, out forge.CheckOutcome) forge.RequiredCheckOutcome {
		t.Helper()
		rc, err := forge.NewRequiredCheckOutcome(name, out, "", false, false)
		if err != nil {
			t.Fatal(err)
		}
		return rc
	}
	good := mustBranches("o/r", forge.MainBranchInput{
		SHA:          strings.Repeat("a", 40),
		Settings:     forge.SettingsPresent,
		SettingsText: "[roles.acceptance]\nvendor = \"gemini\"\nmodel = \"m\"\n",
		Rules:        forge.RulesKnown,
	})
	baseSnap := func() pullRequestSnapshot {
		head := strings.Repeat("b", 40)
		pullRequest := mustPR(forge.PullRequestInput{
			Number: 1, State: forge.PullRequestOpen, Title: "feat[SPA-10]: ok",
			Head: head, CreatedAt: t0, Origin: forge.OriginSame,
			Repository: "o/r",
			Reviews: []forge.Review{
				mustRev(forge.ReviewInput{
					ID: "r1", StateText: "COMMENTED", Body: "ok",
					URL: "https://x/1", Commit: head,
				}),
				mustRev(forge.ReviewInput{
					ID: "r2", StateText: "APPROVED", Body: "lgtm", Ours: true,
				}),
			},
			// The GitHub part says how the check that main requires stands.
			RequiredChecks: []forge.RequiredCheckOutcome{
				mustOutcome("Lint", forge.CheckPassed),
			},
		})
		return pullRequestSnapshot{
			Following: followed,
			Standings: poll.Standings{
				Tracker: poll.Standing{Current: true},
				Forge:   poll.Standing{Current: true},
			},
			PullRequest: pullRequest, Found: true,
			Issues: []tracker.Issue{mustIssue(t, tracker.IssueFields{
				ID: "i1", Identifier: "SPA-10",
				Description: "## Acceptance criteria\n- AC1: ok",
			})},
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
	facts := buildFacts(
		good, baseSnap(), "o/r", 1, storedRuns, assemblepullrequest.DiffFact{},
	)
	if !facts.Followed || !facts.ForgePoll.Current ||
		!facts.TrackerPoll.Current || facts.Fork.Presence != assemble.Known ||
		facts.Fork.Value ||
		len(facts.Reviews) != 2 || facts.Reviews[0].Commit() == "" ||
		facts.Reviews[1].Commit() != "" ||
		facts.Issue.Presence != assemble.Known ||
		facts.Rules != assemble.Known || len(facts.RequiredChecks) != 1 ||
		facts.RequiredChecks[0].Outcome() != forge.CheckPassed ||
		len(facts.Runs) != 3 || facts.Runs[0].FindingCount != 1 ||
		facts.Runs[0].SecuritySignal != assemblepullrequest.SignalYes ||
		facts.Runs[0].SecurityReason != "touches auth" {
		t.Fatalf("happy facts = %+v", facts)
	}
	// The state that the forge hands over is one that the rules know: they
	// go past it, to the settings.
	if ev := assemblepullrequest.BuildFacts(facts); facts.State !=
		forge.PullRequestOpen || ev.Reason == "pull request state is unknown" {
		t.Fatalf("happy facts judged = %+v", ev)
	}

	// What poll says of each service is what judging gets; whether a
	// poll from an earlier service run counts is tested with poll.
	waiting := baseSnap()
	until := t0.Add(time.Minute)
	waiting.Standings = poll.Standings{
		Tracker: poll.Standing{Service: "Linear", Failure: "no key"},
		Forge: poll.Standing{
			Service: "GitHub", Failure: "slow down", Until: until,
		},
	}
	facts = buildFacts(
		good, waiting, "o/r", 1, nil, assemblepullrequest.DiffFact{},
	)
	if facts.ForgePoll != (assemblepullrequest.PollHealth{
		Service: "GitHub", Failure: "slow down", Until: until,
	}) || facts.TrackerPoll != (assemblepullrequest.PollHealth{
		Service: "Linear", Failure: "no key",
	}) {
		t.Fatalf("standings not handed on: %+v", facts)
	}

	// Missing pull request, legacy fork nil, empty/corrupt main, stale commit.
	miss := baseSnap()
	miss.Found = false
	miss.PullRequest = forge.PullRequest{}
	facts = buildFacts(good, miss, "o/r", 2, nil, assemblepullrequest.DiffFact{})
	if !facts.Removed || facts.Repository != "o/r" {
		t.Fatalf("missing pull request = %+v", facts)
	}

	gone := baseSnap()
	gone.PullRequest = gone.PullRequest.AsGone()
	facts = buildFacts(good, gone, "o/r", 1, nil, assemblepullrequest.DiffFact{})
	if !facts.Removed {
		t.Fatalf("pull request gone from GitHub = %+v", facts)
	}

	legacy := baseSnap()
	legacy.PullRequest = mustPR(forge.PullRequestInput{
		Number: 1, State: forge.PullRequestOpen, Repository: "o/r",
	})
	facts = buildFacts(
		forge.MainBranches{}, legacy, "o/r", 1, nil, assemblepullrequest.DiffFact{},
	)
	if !assemblepullrequest.IsLegacy(facts) {
		t.Fatalf("legacy = %+v", facts)
	}

	facts = buildFacts(
		mustBranches("o/r", forge.MainBranchInput{}), baseSnap(), "o/r", 1, nil,
		assemblepullrequest.DiffFact{},
	)
	if facts.MainSHA != "" {
		t.Fatalf("empty main = %+v", facts)
	}
}

func TestBuildFactsSettingsRulesAndIssues(t *testing.T) {
	followed := mustList(t, "o/r", "p1", "one")
	sha := strings.Repeat("a", 40)

	for _, tc := range []struct {
		name     string
		settings forge.Settings
		rules    forge.Rules
		wantSet  assemble.Presence
		wantRule assemble.Presence
		wantCut  bool
	}{
		{
			"missing_truncated", forge.SettingsMissing, forge.RulesTruncated,
			assemble.Absent, assemble.Unavailable, true,
		},
		{
			"unreadable_unknown", forge.SettingsUnreadable, forge.RulesUnknown,
			assemble.Unavailable, assemble.Unavailable, false,
		},
		{
			"unknown_known", forge.SettingsUnknown, forge.RulesKnown,
			assemble.Unavailable, assemble.Known, false,
		},
	} {
		pr, err := forge.NewPullRequest(forge.PullRequestInput{
			Number: 1, State: forge.PullRequestOpen, Origin: forge.OriginSame,
			Repository: "o/r",
		})
		if err != nil {
			t.Fatal(err)
		}
		mb, err := forge.NewMainBranch(forge.MainBranchInput{
			SHA: sha, Settings: tc.settings, Rules: tc.rules,
		})
		if err != nil {
			t.Fatal(err)
		}
		branches, err := forge.NewMainBranches(map[string]forge.MainBranch{
			"o/r": mb,
		})
		if err != nil {
			t.Fatal(err)
		}
		snap := pullRequestSnapshot{
			Following: followed,
			Standings: poll.Standings{Forge: poll.Standing{Current: true}},
			Found:     true, PullRequest: pr,
		}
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
		"feat[SPA-9]: dup",
		[]tracker.Issue{
			mustIssue(t, tracker.IssueFields{ID: "i1", Identifier: "SPA-9"}),
			mustIssue(t, tracker.IssueFields{ID: "i2", Identifier: "spa-9"}),
		},
	); !got.Ambiguous {
		t.Errorf("ambiguous = %+v", got)
	}
	// The tracker names the lists that it cut short.
	wantCut := []string{
		"state history", "relations", "inverse relations",
		"attachments", "comments",
	}
	got := buildLinkedIssue("feat[SPA-9]: cut",
		[]tracker.Issue{mustIssue(t, tracker.IssueFields{
			ID: "i1",
			CutShort: []tracker.List{
				tracker.ListHistory, tracker.ListLinks, tracker.ListLinkedFrom,
				tracker.ListAttachments, tracker.ListComments,
			},
		})})
	if !slices.Equal(got.TruncatedLists, wantCut) {
		t.Errorf("truncated = %v, want %v", got.TruncatedLists, wantCut)
	}
	// matchSnapIssues matches case-insensitively and ignores [SPA-0].
	allIssues := []tracker.Issue{
		mustIssue(t, tracker.IssueFields{ID: "i1", Identifier: "SPA-9"}),
		mustIssue(t, tracker.IssueFields{ID: "i2", Identifier: "SPA-10"}),
	}
	if m := matchSnapIssues("feat[spa-9]: ok", allIssues); len(m) != 1 ||
		m[0].Identifier() != "SPA-9" {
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

// TestBuildFactsFollowed checks that a pull request's repository counts as
// followed whatever its case, and not when zk follows another repository.
func TestBuildFactsFollowed(t *testing.T) {
	followed := mustList(t, "o/r", "p1", "one")
	for repository, want := range map[string]bool{"O/R": true, "o/s": false} {
		pr, err := forge.NewPullRequest(forge.PullRequestInput{
			Number: 1, State: forge.PullRequestOpen, Repository: repository,
		})
		if err != nil {
			t.Fatal(err)
		}
		snap := pullRequestSnapshot{
			Following: followed, Found: true, PullRequest: pr,
		}
		facts := buildFacts(
			forge.MainBranches{}, snap, repository, 1, nil,
			assemblepullrequest.DiffFact{},
		)
		if facts.Followed != want {
			t.Errorf("%s: followed = %v", repository, facts.Followed)
		}
	}
}
