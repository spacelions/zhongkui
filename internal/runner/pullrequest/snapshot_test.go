package pullrequest

import (
	"context"
	"encoding/json"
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
	goodMain, err := json.Marshal(github.RepositoryMain{
		SHA:            strings.Repeat("a", 40),
		SettingsStatus: github.SettingsPresent,
		SettingsText:   "[roles.acceptance]\nvendor = \"gemini\"\nmodel = \"m\"\n",
		RulesStatus:    github.RulesKnown,
		RequiredChecks: []github.RequiredCheck{{Name: "Lint", AppID: 15}},
	})
	if err != nil {
		t.Fatal(err)
	}
	baseSnap := func() store.PullRequestSnapshot[
		linear.Issue, github.PullRequest,
	] {
		var pullRequest github.PullRequest
		pullRequest.Number, pullRequest.State = 1, "OPEN"
		pullRequest.Title = "feat[SPA-10]: ok"
		pullRequest.HeadRefOID = strings.Repeat("b", 40)
		pullRequest.CreatedAt = t0
		pullRequest.IsCrossRepository = new(false)
		pullRequest.Repository.NameWithOwner = "o/r"
		pullRequest.Reviews.Nodes = []github.Review{
			{
				ID: "r1", State: "COMMENTED", Body: "ok", URL: "https://x/1",
				Commit: &github.ReviewCommit{OID: pullRequest.HeadRefOID},
			},
			{ID: "r2", State: "APPROVED", Body: "lgtm", ViewerDidAuthor: true},
		}
		// Two commits: buildAttempts must inspect the last (head) commit.
		commitsJSON := `{"nodes":[` +
			`{"commit":{"oid":"` + strings.Repeat("0", 40) + `"}},` +
			`{"commit":{"oid":"` + pullRequest.HeadRefOID +
			`","statusCheckRollup":{"contexts":{"nodes":[` +
			`{"name":"Lint","status":"COMPLETED","conclusion":"SUCCESS"},` +
			`{"context":"legacy","state":"SUCCESS"},{}]}}}}]}`
		if err := json.Unmarshal(
			[]byte(commitsJSON), &pullRequest.Commits,
		); err != nil {
			t.Fatal(err)
		}
		return store.PullRequestSnapshot[linear.Issue, github.PullRequest]{
			State: store.State{
				Following: followed,
				Service:   store.Service{Started: t0},
				GitHub: store.Look{
					Service: t0, Following: followed, Answered: t0,
					Main: map[string]json.RawMessage{"o/r": goodMain},
				},
				Linear: store.Look{Service: t0, Following: followed, Answered: t0},
			},
			PullRequest: pullRequest, Found: true,
			Issues: []linear.Issue{{
				Identifier:  "SPA-10",
				Description: "## Acceptance criteria\n- AC1: ok",
			}},
		}
	}

	// Happy path: attempts, reviews, linked issue, rules, settings and runs
	// (completed, posting, failed with corrupt JSON ignored, running).
	validResult := `{"form":"zk review","version":1,"verdict":"changes needed",` +
		`"must_change":[{"title":"fix","body":"x"}],"earlier":[],` +
		`"security_review":{"needed":"yes","why":"touches auth"},` +
		`"text":"body"}`
	postingResult := `{"form":"zk review","version":1,` +
		`"verdict":"nothing must change","must_change":[],"earlier":[],` +
		`"security_review":{"needed":"no","why":"ok"},"text":"body"}`
	storedRuns := []store.Run{
		{
			ID: "r1", Repository: "o/r", Number: 1,
			Role: assemblepullrequest.StepReview, Vendor: "gemini", Round: 1,
			HeadSHA: strings.Repeat("b", 40), State: store.RunCompleted,
			Verdict: "changes needed", ResultJSON: validResult,
		},
		{
			ID: "r1p", Repository: "o/r", Number: 1,
			Role: assemblepullrequest.StepReview, Vendor: "gemini", Round: 2,
			HeadSHA: strings.Repeat("b", 40), State: store.RunPosting,
			Verdict: "nothing must change", ResultJSON: postingResult,
		},
		{
			ID: "r2", Repository: "o/r", Number: 1,
			Role: assemblepullrequest.StepReview, Vendor: "gemini", Round: 3,
			HeadSHA: strings.Repeat("b", 40), State: store.RunFailed,
			ResultJSON: "{bad",
		},
		{
			ID: "r3", Repository: "o/r", Number: 1,
			Role: assemblepullrequest.StepReview, Vendor: "gemini", Round: 4,
			HeadSHA: strings.Repeat("b", 40), State: store.RunRunning,
		},
	}
	facts, err := buildFacts(
		baseSnap(), "o/r", 1, storedRuns, assemblepullrequest.DiffFact{},
	)
	if err != nil || !facts.Followed || !facts.GitHubLook.Current ||
		!facts.LinearLook.Current || facts.Fork.Presence != assemble.Known ||
		facts.Fork.Value || len(facts.CheckAttempts) != 2 ||
		len(facts.Reviews) != 2 || facts.Reviews[0].CommitOID == "" ||
		facts.Reviews[1].CommitOID != "" ||
		facts.Issue.Presence != assemble.Known ||
		facts.Rules != assemble.Known || len(facts.RequiredChecks) != 1 ||
		len(facts.Runs) != 4 || facts.Runs[0].FindingCount != 1 ||
		facts.Runs[0].SecuritySignal != assemblepullrequest.SignalYes ||
		facts.Runs[0].SecurityReason != "touches auth" ||
		facts.Runs[1].SecuritySignal != assemblepullrequest.SignalNo {
		t.Fatalf("happy facts = %+v, err = %v", facts, err)
	}

	// Settled runs (completed/posting) with missing, corrupt, or verdict-
	// mismatched result_json must fail instead of silently dropping findings.
	for _, tc := range []struct {
		name string
		run  store.Run
		want string
	}{
		{
			"completed missing result_json",
			store.Run{ID: "bad1", State: store.RunCompleted, ResultJSON: "  "},
			"missing result_json",
		},
		{
			"posting corrupt result_json",
			store.Run{ID: "bad2", State: store.RunPosting, ResultJSON: "{bad"},
			"decoding stored result_json",
		},
		{
			"completed verdict mismatch",
			store.Run{
				ID: "bad3", State: store.RunCompleted,
				Verdict: "changes needed", ResultJSON: postingResult,
			},
			"disagrees with result_json",
		},
	} {
		if _, err := buildFacts(
			baseSnap(), "o/r", 1, []store.Run{tc.run},
			assemblepullrequest.DiffFact{},
		); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}

	// Look from an earlier daemon run is NOT current after restart.
	restarted := baseSnap()
	restarted.State.Service.Started = t0.Add(time.Minute)
	facts, err = buildFacts(
		restarted, "o/r", 1, nil, assemblepullrequest.DiffFact{},
	)
	if err != nil || facts.GitHubLook.Current || facts.LinearLook.Current {
		t.Fatalf("stale service looks treated as current: %+v, %v", facts, err)
	}

	// Missing pull request, legacy fork nil, empty/corrupt main, stale commit.
	miss := baseSnap()
	miss.Found = false
	miss.PullRequest = github.PullRequest{}
	facts, err = buildFacts(miss, "o/r", 2, nil, assemblepullrequest.DiffFact{})
	if err != nil || !facts.Removed || facts.Repository != "o/r" {
		t.Fatalf("missing pull request = %+v, %v", facts, err)
	}

	legacy := baseSnap()
	legacy.PullRequest.IsCrossRepository = nil
	legacy.PullRequest.Commits.Nodes = nil
	legacy.State.GitHub.Main = nil
	facts, err = buildFacts(legacy, "o/r", 1, nil, assemblepullrequest.DiffFact{})
	if err != nil || !assemblepullrequest.IsLegacy(facts) ||
		facts.CheckAttempts != nil {
		t.Fatalf("legacy = %+v, %v", facts, err)
	}

	emptyMain := baseSnap()
	emptyMain.State.GitHub.Main = map[string]json.RawMessage{
		"o/r": json.RawMessage(`{}`),
	}
	facts, err = buildFacts(
		emptyMain, "o/r", 1, nil, assemblepullrequest.DiffFact{},
	)
	if err != nil || facts.MainSHA != "" {
		t.Fatalf("empty main = %+v, %v", facts, err)
	}

	corruptMain := baseSnap()
	corruptMain.State.GitHub.Main = map[string]json.RawMessage{
		"o/r": json.RawMessage(`"bad"`),
	}
	if _, err := buildFacts(
		corruptMain, "o/r", 1, nil, assemblepullrequest.DiffFact{},
	); err == nil {
		t.Error("expected error on corrupt stored main JSON")
	}

	staleCommit := baseSnap()
	nodes := staleCommit.PullRequest.Commits.Nodes
	nodes[len(nodes)-1].Commit.OID = strings.Repeat("c", 40)
	facts, err = buildFacts(
		staleCommit, "o/r", 1, nil, assemblepullrequest.DiffFact{},
	)
	if err != nil || facts.CheckAttempts != nil {
		t.Fatalf("stale commit checks = %+v, %v", facts.CheckAttempts, err)
	}
}

func TestBuildFactsSettingsRulesAndIssues(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	followed := []store.Followed{{Repository: "o/r", Project: "p1", Name: "one"}}
	sha := strings.Repeat("a", 40)

	for _, tc := range []struct {
		name     string
		settings github.SettingsStatus
		rules    github.RulesStatus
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
		raw, err := json.Marshal(github.RepositoryMain{
			SHA: sha, SettingsStatus: tc.settings, RulesStatus: tc.rules,
		})
		if err != nil {
			t.Fatal(err)
		}
		snap := store.PullRequestSnapshot[linear.Issue, github.PullRequest]{
			State: store.State{
				Following: followed,
				Service:   store.Service{Started: t0},
				GitHub: store.Look{
					Service: t0, Following: followed, Answered: t0,
					Main: map[string]json.RawMessage{"o/r": raw},
				},
			},
			Found: true,
			PullRequest: github.PullRequest{
				Number: 1, State: "OPEN", IsCrossRepository: new(false),
				Repository: github.Repository{NameWithOwner: "o/r"},
			},
		}
		facts, err := buildFacts(snap, "o/r", 1, nil, assemblepullrequest.DiffFact{})
		if err != nil || facts.Settings.Presence != tc.wantSet ||
			facts.Rules != tc.wantRule || facts.RulesTruncated != tc.wantCut {
			t.Errorf("%s: got %+v, %v", tc.name, facts, err)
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
