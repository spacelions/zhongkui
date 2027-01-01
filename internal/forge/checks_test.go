package forge

import (
	"slices"
	"testing"
	"time"
)

func headWithChecks(checks ...Check) PullRequest {
	return PullRequest{
		Repository: "o/r", Number: 1, Head: "h",
		Commits: []Commit{{SHA: "h", Checks: checks}},
	}
}

func TestEvaluateRequiredChecksInOrder(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	required := []RequiredCheck{
		{Name: "Lint", SourceID: 15368},
		{Name: "Security", SourceID: 15368},
		{Name: "Tests", SourceID: 15368},
		{Name: "Protected files", SourceID: 6324361},
		{Name: "AnyStatus"},
		{Name: "Absent"},
	}
	p := headWithChecks(
		Check{Name: "Lint", Kind: CheckRun, SourceID: 15368, Attempt: AttemptPassed, CompletedAt: t1},
		Check{Name: "Security", Kind: CheckRun, SourceID: 15368, Attempt: AttemptPassed, CompletedAt: t1},
		Check{Name: "Tests", Kind: CheckRun, SourceID: 15368, Attempt: AttemptPassed, CompletedAt: t1},
		Check{Name: "Protected files", Kind: CheckRun, SourceID: 6324361, Attempt: AttemptFailed, CompletedAt: t1},
		Check{Name: "AnyStatus", Kind: CheckStatus, Attempt: AttemptPassed, CreatedAt: t1},
		Check{Name: "UnrelatedCheck", Kind: CheckRun, SourceID: 999, Attempt: AttemptFailed, CompletedAt: t1},
	)
	want := []RequiredCheckOutcome{
		{Name: "Lint", Outcome: CheckPassed},
		{Name: "Security", Outcome: CheckPassed},
		{Name: "Tests", Outcome: CheckPassed},
		{Name: "Protected files", Outcome: CheckFailed},
		{Name: "AnyStatus", Outcome: CheckPassed},
		{Name: "Absent", Outcome: CheckMissing},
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
	lint := RequiredCheck{Name: "Lint", SourceID: 15368}
	for name, chk := range map[string]Check{
		"status for source-scoped check": {Name: "Lint", Kind: CheckStatus, Attempt: AttemptPassed, CreatedAt: t1},
		"another source": {
			Name: "Lint", Kind: CheckRun, SourceID: 99999,
			Attempt: AttemptPassed, CompletedAt: t1,
		},
	} {
		got := EvaluateRequiredChecks(headWithChecks(chk), []RequiredCheck{lint})
		if got[0].Outcome != CheckMissing {
			t.Errorf("%s: %+v", name, got)
		}
	}
	protected := RequiredCheck{Name: "Protected files", SourceID: 6324361}
	running := headWithChecks(Check{
		Name: "Protected files", Kind: CheckRun, SourceID: 6324361, Attempt: AttemptPending, StartedAt: t1,
	})
	if got := EvaluateRequiredChecks(running, []RequiredCheck{protected}); got[0].Outcome != CheckRunning {
		t.Errorf("running: %+v", got)
	}
	cancelled := headWithChecks(Check{
		Name: "Protected files", Kind: CheckRun, SourceID: 6324361,
		Attempt: AttemptCancelled, CompletedAt: t1,
	})
	want := RequiredCheckOutcome{Name: "Protected files", Outcome: CheckFinished, Text: "cancelled"}
	if got := EvaluateRequiredChecks(cancelled, []RequiredCheck{protected}); got[0] != want {
		t.Errorf("cancelled: %+v", got)
	}
	statusFailed := headWithChecks(Check{
		Name: "Protected files", Kind: CheckStatus, Attempt: AttemptFailed, CreatedAt: t1,
	})
	if got := EvaluateRequiredChecks(
		statusFailed, []RequiredCheck{{Name: "Protected files"}},
	); got[0].Outcome != CheckFailed {
		t.Errorf("failed status: %+v", got)
	}
}

func TestEvaluateRequiredChecksReruns(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	lint := RequiredCheck{Name: "Lint", SourceID: 15368}
	build := RequiredCheck{Name: "ci/build"}
	run := func(attempt AttemptResult, finished time.Time, id int64) Check {
		return Check{
			Name: "Lint", Kind: CheckRun, SourceID: 15368, RunID: id,
			Attempt: attempt, CompletedAt: finished,
		}
	}
	status := func(attempt AttemptResult, at time.Time) Check {
		return Check{Name: "ci/build", Kind: CheckStatus, Attempt: attempt, CreatedAt: at}
	}
	for _, c := range []struct {
		name   string
		req    RequiredCheck
		checks []Check
		want   RequiredCheckOutcome
	}{
		{
			"queued rerun", lint,
			[]Check{run(AttemptPassed, t1, 0), {Name: "Lint", Kind: CheckRun, SourceID: 15368, Attempt: AttemptPending}},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckRunning},
		},
		{
			"pending status", build,
			[]Check{status(AttemptPassed, t1), status(AttemptPending, t2)},
			RequiredCheckOutcome{Name: "ci/build", Outcome: CheckRunning},
		},
		{
			"newer pass", lint,
			[]Check{run(AttemptFailed, t1, 0), run(AttemptPassed, t2, 0)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckPassed},
		},
		{
			"newer fail", lint,
			[]Check{run(AttemptPassed, t1, 0), run(AttemptFailed, t2, 0)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckFailed},
		},
		{
			"same time by ID", lint,
			[]Check{run(AttemptFailed, t1, 100), run(AttemptPassed, t1, 101)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckPassed},
		},
		{
			"same start no ID", lint,
			[]Check{
				{Name: "Lint", Kind: CheckRun, SourceID: 15368, Attempt: AttemptFailed, StartedAt: t1},
				{Name: "Lint", Kind: CheckRun, SourceID: 15368, Attempt: AttemptPassed, StartedAt: t1},
			},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckUnclear, AllPassedOrFailed: true},
		},
		{
			"time and ID disagree", lint,
			[]Check{
				{Name: "Lint", Kind: CheckRun, SourceID: 15368, RunID: 200, Attempt: AttemptFailed, CreatedAt: t1},
				{Name: "Lint", Kind: CheckRun, SourceID: 15368, RunID: 100, Attempt: AttemptPassed, CreatedAt: t2},
			},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckUnclear, AllPassedOrFailed: true},
		},
		{
			"crossed all passing", lint,
			[]Check{run(AttemptPassed, t1, 200), run(AttemptPassed, t2, 100)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckUnclear, AllPassed: true, AllPassedOrFailed: true},
		},
		{
			"skipped required check counts as passed", lint,
			[]Check{run(AttemptSkipped, t1, 0)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckPassed},
		},
		{
			"neutral required check counts as passed", lint,
			[]Check{run(AttemptNeutral, t1, 0)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckPassed},
		},
		{
			"crossed skipped and neutral all passing", lint,
			[]Check{run(AttemptSkipped, t1, 200), run(AttemptNeutral, t2, 100)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckUnclear, AllPassed: true, AllPassedOrFailed: true},
		},
		{
			"crossed skipped and failed all passed or failed", lint,
			[]Check{run(AttemptSkipped, t1, 200), run(AttemptFailed, t2, 100)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckUnclear, AllPassedOrFailed: true},
		},
		{
			"crossed one cancelled", lint,
			[]Check{run(AttemptCancelled, t1, 200), run(AttemptPassed, t2, 100)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckUnclear},
		},
		{
			"completed without conclusion stays finished unclear", lint,
			[]Check{run(AttemptUnclear, t1, 0)},
			RequiredCheckOutcome{Name: "Lint", Outcome: CheckFinished, Text: "unclear"},
		},
		{
			"error status", build,
			[]Check{status(AttemptError, t1)},
			RequiredCheckOutcome{Name: "ci/build", Outcome: CheckFinished, Text: "error"},
		},
		{
			"newer passing status", build,
			[]Check{status(AttemptFailed, t1), status(AttemptPassed, t2)},
			RequiredCheckOutcome{Name: "ci/build", Outcome: CheckPassed},
		},
		{
			"tied status", build,
			[]Check{status(AttemptFailed, t1), status(AttemptPassed, t1)},
			RequiredCheckOutcome{Name: "ci/build", Outcome: CheckUnclear, AllPassedOrFailed: true},
		},
	} {
		got := EvaluateRequiredChecks(headWithChecks(c.checks...), []RequiredCheck{c.req})
		if got[0] != c.want {
			t.Errorf("%s: got %+v, want %+v", c.name, got[0], c.want)
		}
	}
}

func TestEvaluateRequiredChecksOnlyOnLatestHeadCommit(t *testing.T) {
	lint := RequiredCheck{Name: "Lint"}
	chk := Check{Name: "Lint", Kind: CheckRun, Attempt: AttemptPassed}
	oldCommit := Commit{SHA: "old", Checks: []Check{chk}}
	headPass := Commit{SHA: "h", Checks: []Check{chk}}
	headFail := Commit{SHA: "h", Checks: []Check{{Name: "Lint", Kind: CheckRun, Attempt: AttemptFailed}}}
	noSHA := Commit{Checks: []Check{chk}}

	for name, pr := range map[string]PullRequest{
		"another commit": {Repository: "o/r", Number: 1, Head: "newer", Commits: []Commit{headPass}},
		"no SHA":         {Repository: "o/r", Number: 1, Head: "h", Commits: []Commit{noSHA}},
		"no commits":     {Repository: "o/r", Number: 1, Head: "h"},
		"no head":        {Repository: "o/r", Number: 1, Commits: []Commit{noSHA}},
	} {
		if got := EvaluateRequiredChecks(pr, []RequiredCheck{lint}); got[0].Outcome != CheckMissing {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if got := EvaluateRequiredChecks(
		PullRequest{Repository: "o/r", Number: 1, Head: "h", Commits: []Commit{oldCommit, headPass}},
		[]RequiredCheck{lint},
	); got[0].Outcome != CheckPassed {
		t.Errorf("latest pass: %+v", got)
	}
	if got := EvaluateRequiredChecks(
		PullRequest{Repository: "o/r", Number: 1, Head: "h", Commits: []Commit{oldCommit, headFail}},
		[]RequiredCheck{lint},
	); got[0].Outcome != CheckFailed {
		t.Errorf("latest fail: %+v", got)
	}
}
