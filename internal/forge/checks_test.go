package forge

import (
	"slices"
	"testing"
	"time"
)

func headWithChecks(t *testing.T, checks ...Check) PullRequest {
	t.Helper()
	commit, err := NewCommit(CommitInput{SHA: "h", Checks: checks})
	if err != nil {
		t.Fatal(err)
	}
	pr, err := NewPullRequest(PullRequestInput{
		Repository: "o/r", Number: 1, Head: "h", Commits: []Commit{commit},
	})
	if err != nil {
		t.Fatal(err)
	}
	return pr
}

func mustCheck(t *testing.T, in CheckInput) Check {
	t.Helper()
	c, err := NewCheck(in)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func mustReqCheck(t *testing.T, name string, sourceID int64) RequiredCheck {
	t.Helper()
	rc, err := NewRequiredCheck(name, sourceID)
	if err != nil {
		t.Fatal(err)
	}
	return rc
}

func mustReqOutcome(
	t *testing.T, name string, outcome CheckOutcome, text string,
	allPassed, allPassedOrFailed bool,
) RequiredCheckOutcome {
	t.Helper()
	ro, err := NewRequiredCheckOutcome(name, outcome, text, allPassed, allPassedOrFailed)
	if err != nil {
		t.Fatal(err)
	}
	return ro
}

func TestEvaluateRequiredChecksInOrder(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	required := []RequiredCheck{
		mustReqCheck(t, "Lint", 15368),
		mustReqCheck(t, "Security", 15368),
		mustReqCheck(t, "Tests", 15368),
		mustReqCheck(t, "Protected files", 6324361),
		mustReqCheck(t, "AnyStatus", 0),
		mustReqCheck(t, "Absent", 0),
	}
	p := headWithChecks(t,
		mustCheck(t, CheckInput{
			Name: "Lint", Kind: CheckRun, SourceID: 15368,
			Attempt: AttemptPassed, CompletedAt: t1,
		}),
		mustCheck(t, CheckInput{
			Name: "Security", Kind: CheckRun, SourceID: 15368,
			Attempt: AttemptPassed, CompletedAt: t1,
		}),
		mustCheck(t, CheckInput{
			Name: "Tests", Kind: CheckRun, SourceID: 15368,
			Attempt: AttemptPassed, CompletedAt: t1,
		}),
		mustCheck(t, CheckInput{
			Name: "Protected files", Kind: CheckRun, SourceID: 6324361,
			Attempt: AttemptFailed, CompletedAt: t1,
		}),
		mustCheck(t, CheckInput{
			Name: "AnyStatus", Kind: CheckStatus,
			Attempt: AttemptPassed, CreatedAt: t1,
		}),
		mustCheck(t, CheckInput{
			Name: "UnrelatedCheck", Kind: CheckRun, SourceID: 999,
			Attempt: AttemptFailed, CompletedAt: t1,
		}),
	)
	want := []RequiredCheckOutcome{
		mustReqOutcome(t, "Lint", CheckPassed, "", false, false),
		mustReqOutcome(t, "Security", CheckPassed, "", false, false),
		mustReqOutcome(t, "Tests", CheckPassed, "", false, false),
		mustReqOutcome(t, "Protected files", CheckFailed, "", false, false),
		mustReqOutcome(t, "AnyStatus", CheckPassed, "", false, false),
		mustReqOutcome(t, "Absent", CheckMissing, "", false, false),
	}
	if got := EvaluateRequiredChecks(p, required); !slices.Equal(got, want) {
		t.Errorf("got %+v\nwant %+v", got, want)
	}
	if got := EvaluateRequiredChecks(p, nil); len(got) != 0 {
		t.Errorf("none required: %+v", got)
	}
}

func TestEvaluateRequiredChecksMatchesSource(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	lint := mustReqCheck(t, "Lint", 15368)
	for name, chk := range map[string]Check{
		"status for source-scoped check": mustCheck(t, CheckInput{
			Name: "Lint", Kind: CheckStatus, Attempt: AttemptPassed, CreatedAt: t1,
		}),
		"another source": mustCheck(t, CheckInput{
			Name: "Lint", Kind: CheckRun, SourceID: 99999,
			Attempt: AttemptPassed, CompletedAt: t1,
		}),
	} {
		got := EvaluateRequiredChecks(headWithChecks(t, chk), []RequiredCheck{lint})
		if got[0].Outcome() != CheckMissing {
			t.Errorf("%s: %+v", name, got)
		}
	}
	protected := mustReqCheck(t, "Protected files", 6324361)
	running := headWithChecks(t, mustCheck(t, CheckInput{
		Name: "Protected files", Kind: CheckRun, SourceID: 6324361,
		Attempt: AttemptPending, StartedAt: t1,
	}))
	if got := EvaluateRequiredChecks(running, []RequiredCheck{protected}); got[0].Outcome() != CheckRunning {
		t.Errorf("running: %+v", got)
	}
	cancelled := headWithChecks(t, mustCheck(t, CheckInput{
		Name: "Protected files", Kind: CheckRun, SourceID: 6324361,
		Attempt: AttemptOther, ResultText: "cancelled", CompletedAt: t1,
	}))
	want := mustReqOutcome(t, "Protected files", CheckFinished, "cancelled", false, false)
	if got := EvaluateRequiredChecks(cancelled, []RequiredCheck{protected}); got[0] != want {
		t.Errorf("cancelled: %+v", got)
	}
	statusFailed := headWithChecks(t, mustCheck(t, CheckInput{
		Name: "Protected files", Kind: CheckStatus, Attempt: AttemptFailed, CreatedAt: t1,
	}))
	anyProtected := []RequiredCheck{mustReqCheck(t, "Protected files", 0)}
	if got := EvaluateRequiredChecks(statusFailed, anyProtected); got[0].Outcome() != CheckFailed {
		t.Errorf("failed status: %+v", got)
	}
}

func TestEvaluateRequiredChecksReruns(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	lint := mustReqCheck(t, "Lint", 15368)
	build := mustReqCheck(t, "ci/build", 0)
	run := func(attempt AttemptResult, finished time.Time, id int64, text string) Check {
		return mustCheck(t, CheckInput{
			Name: "Lint", Kind: CheckRun, SourceID: 15368, RunID: id,
			Attempt: attempt, ResultText: text, CompletedAt: finished,
		})
	}
	status := func(attempt AttemptResult, at time.Time, text string) Check {
		return mustCheck(t, CheckInput{
			Name: "ci/build", Kind: CheckStatus,
			Attempt: attempt, ResultText: text, CreatedAt: at,
		})
	}
	for _, c := range []struct {
		name   string
		req    RequiredCheck
		checks []Check
		want   RequiredCheckOutcome
	}{
		{
			"queued rerun", lint,
			[]Check{
				run(AttemptPassed, t1, 0, ""),
				mustCheck(t, CheckInput{
					Name: "Lint", Kind: CheckRun, SourceID: 15368, Attempt: AttemptPending,
				}),
			},
			mustReqOutcome(t, "Lint", CheckRunning, "", false, false),
		},
		{
			"pending status", build,
			[]Check{status(AttemptPassed, t1, ""), status(AttemptPending, t2, "")},
			mustReqOutcome(t, "ci/build", CheckRunning, "", false, false),
		},
		{
			"newer pass", lint,
			[]Check{run(AttemptFailed, t1, 0, ""), run(AttemptPassed, t2, 0, "")},
			mustReqOutcome(t, "Lint", CheckPassed, "", false, false),
		},
		{
			"newer fail", lint,
			[]Check{run(AttemptPassed, t1, 0, ""), run(AttemptFailed, t2, 0, "")},
			mustReqOutcome(t, "Lint", CheckFailed, "", false, false),
		},
		{
			"same time by ID", lint,
			[]Check{run(AttemptFailed, t1, 100, ""), run(AttemptPassed, t1, 101, "")},
			mustReqOutcome(t, "Lint", CheckPassed, "", false, false),
		},
		{
			"same start no ID", lint,
			[]Check{
				mustCheck(t, CheckInput{
					Name: "Lint", Kind: CheckRun, SourceID: 15368,
					Attempt: AttemptFailed, StartedAt: t1,
				}),
				mustCheck(t, CheckInput{
					Name: "Lint", Kind: CheckRun, SourceID: 15368,
					Attempt: AttemptPassed, StartedAt: t1,
				}),
			},
			mustReqOutcome(t, "Lint", CheckUnclear, "", false, true),
		},
		{
			"time and ID disagree", lint,
			[]Check{
				mustCheck(t, CheckInput{
					Name: "Lint", Kind: CheckRun, SourceID: 15368, RunID: 200,
					Attempt: AttemptFailed, CreatedAt: t1,
				}),
				mustCheck(t, CheckInput{
					Name: "Lint", Kind: CheckRun, SourceID: 15368, RunID: 100,
					Attempt: AttemptPassed, CreatedAt: t2,
				}),
			},
			mustReqOutcome(t, "Lint", CheckUnclear, "", false, true),
		},
		{
			"crossed all passing", lint,
			[]Check{run(AttemptPassed, t1, 200, ""), run(AttemptPassed, t2, 100, "")},
			mustReqOutcome(t, "Lint", CheckUnclear, "", true, true),
		},
		{
			"crossed one cancelled", lint,
			[]Check{run(AttemptOther, t1, 200, "cancelled"), run(AttemptPassed, t2, 100, "")},
			mustReqOutcome(t, "Lint", CheckUnclear, "", false, false),
		},
		{
			"no conclusion", lint,
			[]Check{run(AttemptOther, t1, 0, "no conclusion")},
			mustReqOutcome(t, "Lint", CheckFinished, "no conclusion", false, false),
		},
		{
			"error status", build,
			[]Check{status(AttemptOther, t1, "error")},
			mustReqOutcome(t, "ci/build", CheckFinished, "error", false, false),
		},
		{
			"newer passing status", build,
			[]Check{status(AttemptFailed, t1, ""), status(AttemptPassed, t2, "")},
			mustReqOutcome(t, "ci/build", CheckPassed, "", false, false),
		},
		{
			"tied status", build,
			[]Check{status(AttemptFailed, t1, ""), status(AttemptPassed, t1, "")},
			mustReqOutcome(t, "ci/build", CheckUnclear, "", false, true),
		},
	} {
		got := EvaluateRequiredChecks(headWithChecks(t, c.checks...), []RequiredCheck{c.req})
		if got[0] != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got[0], c.want)
		}
	}
}

func TestEvaluateRequiredChecksOnlyOnLatestHeadCommit(t *testing.T) {
	lint := mustReqCheck(t, "Lint", 0)
	chk := mustCheck(t, CheckInput{Name: "Lint", Kind: CheckRun, Attempt: AttemptPassed})
	oldCommit, err := NewCommit(CommitInput{SHA: "old", Checks: []Check{chk}})
	if err != nil {
		t.Fatal(err)
	}
	failCheck := mustCheck(t, CheckInput{Name: "Lint", Kind: CheckRun, Attempt: AttemptFailed})
	headPass, err := NewCommit(CommitInput{SHA: "h", Checks: []Check{chk}})
	if err != nil {
		t.Fatal(err)
	}
	headFail, err := NewCommit(CommitInput{SHA: "h", Checks: []Check{failCheck}})
	if err != nil {
		t.Fatal(err)
	}
	noSHA, err := NewCommit(CommitInput{Checks: []Check{chk}})
	if err != nil {
		t.Fatal(err)
	}

	makePR := func(head string, commits ...Commit) PullRequest {
		t.Helper()
		pr, err := NewPullRequest(PullRequestInput{
			Repository: "o/r", Number: 1, Head: head, Commits: commits,
		})
		if err != nil {
			t.Fatal(err)
		}
		return pr
	}

	for name, pr := range map[string]PullRequest{
		"another commit": makePR("newer", headPass),
		"no SHA":         makePR("h", noSHA),
		"no commits":     makePR("h"),
	} {
		got := EvaluateRequiredChecks(pr, []RequiredCheck{lint})
		if got[0].Outcome() != CheckMissing {
			t.Errorf("%s: %+v", name, got)
		}
	}
	gotPass := EvaluateRequiredChecks(makePR("h", oldCommit, headPass), []RequiredCheck{lint})
	if gotPass[0].Outcome() != CheckPassed {
		t.Errorf("latest pass: %+v", gotPass)
	}
	gotFail := EvaluateRequiredChecks(makePR("h", oldCommit, headFail), []RequiredCheck{lint})
	if gotFail[0].Outcome() != CheckFailed {
		t.Errorf("latest fail: %+v", gotFail)
	}
}
