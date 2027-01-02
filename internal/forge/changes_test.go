package forge

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func testTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func formatChanges(changes []Change) []string {
	var all []string
	for _, c := range changes {
		when := ""
		if !c.Happened.IsZero() {
			when = c.Happened.UTC().Format(time.RFC3339)
		}
		value := c.New
		if c.New != "" && c.Text != "" {
			value += ": "
		}
		all = append(all, strings.Join(
			[]string{c.Kind, "", value + c.Text, c.Who, when}, "|",
		))
	}
	return all
}

func fillPR(in PullRequest) PullRequest {
	if in.Repository == "" {
		in.Repository = "O/R"
	}
	if in.Number == 0 {
		in.Number = 1
	}
	if in.Head == "" {
		in.Head = "h"
	}
	return in
}

func TestPullRequestChangesRules(t *testing.T) {
	at := testTime("2026-12-26T10:00:00Z")
	before := testTime("2026-12-26T09:59:59Z")
	after := testTime("2026-12-26T10:00:01Z")
	later := testTime("2026-12-26T11:00:00Z")
	const atStr, afterStr, laterStr = "2026-12-26T10:00:00Z", "2026-12-26T10:00:01Z", "2026-12-26T11:00:00Z"

	runCheck := func(attempt AttemptResult, completed time.Time) Commit {
		return Commit{SHA: "h", Checks: []Check{{
			ID: "k", Name: "test", Kind: CheckRun,
			Attempt: attempt, CompletedAt: completed,
		}}}
	}
	statusCommit := func(attempt AttemptResult) Commit {
		return Commit{SHA: "h", Checks: []Check{{
			ID: "s", Name: "ci/new", Kind: CheckStatus,
			Attempt: attempt, CreatedAt: at,
		}}}
	}

	cases := []struct {
		name string
		was  *PullRequest
		is   PullRequest
		want []string
	}{
		{"opened just before", nil, PullRequest{CreatedAt: before}, nil},
		{"opened", nil, PullRequest{CreatedAt: at}, []string{"opened||||" + atStr}},
		{
			"row without opening counts as none",
			&PullRequest{State: PullRequestOpen, Head: "a"},
			PullRequest{CreatedAt: before, State: PullRequestOpen, Head: "b"},
			nil,
		},
		{
			"new commit",
			&PullRequest{CreatedAt: before, State: PullRequestOpen, Head: "a"},
			PullRequest{CreatedAt: before, State: PullRequestOpen, Head: "b", Commits: []Commit{{SHA: "b", Headline: "fix"}}},
			[]string{"commit||fix||"},
		},
		{
			"check after merge",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				MergeCommitChecks: runCheck(AttemptPassed, time.Time{}).Checks,
			},
			[]string{"check after merge||test: passed||"},
		},
		{
			"comment and code comment",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Comments: []Comment{{ID: "c", Body: "hi", CreatedAt: at}},
				Reviews: []Review{{
					ID: "r", State: ReviewCommented,
					SubmittedAt: at, Comments: []Comment{{ID: "d", Body: "why"}},
				}},
			},
			[]string{"code comment||why||" + atStr, "comment||hi||" + atStr},
		},
		{
			"run without time",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, time.Time{})},
			},
			[]string{"check||test: passed||"},
		},
		{
			"run without time not stored",
			nil,
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, time.Time{})},
			},
			nil,
		},
		{
			"run from before first poll",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, before)},
			},
			nil,
		},
		{
			"run with same result again",
			&PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, after)},
			},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, later)},
			},
			nil,
		},
		{
			"run with another result",
			&PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptFailed, after)},
			},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, later)},
			},
			[]string{"check||test: passed||" + laterStr},
		},
		{
			"cancelled run",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptCancelled, after)},
			},
			[]string{"check||test: cancelled||" + afterStr},
		},
		{
			"skipped run",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptSkipped, after)},
			},
			[]string{"check||test: skipped||" + afterStr},
		},
		{
			"neutral run",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptNeutral, after)},
			},
			[]string{"check||test: neutral||" + afterStr},
		},
		{
			"timed out status",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{statusCommit(AttemptTimedOut)},
			},
			[]string{"check||ci/new: timed out||" + atStr},
		},
		{
			"pending status",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{CreatedAt: before, State: PullRequestOpen, Commits: []Commit{statusCommit(AttemptPending)}},
			nil,
		},
		{
			"review just before",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Reviews: []Review{{ID: "r", State: ReviewApproved, SubmittedAt: before}},
			},
			nil,
		},
		{
			"review with text",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Reviews: []Review{{
					ID: "r", State: ReviewCommented,
					Body: "\n one\n\ntwo\nthree", SubmittedAt: at,
				}},
			},
			[]string{"review||commented: \n one\n\ntwo\nthree||" + atStr},
		},
		{
			"comment just before",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{CreatedAt: before, State: PullRequestOpen, Comments: []Comment{{ID: "c", CreatedAt: before}}},
			nil,
		},
		{
			"code comment whose review came before",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{
				CreatedAt: before, State: PullRequestOpen,
				Reviews: []Review{{ID: "r", SubmittedAt: before, Comments: []Comment{{ID: "c", CreatedAt: after}}}},
			},
			nil,
		},
		{
			"conflict known before",
			&PullRequest{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableClean},
			PullRequest{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableConflicting},
			[]string{"conflict||||"},
		},
		{
			"conflict that was there",
			&PullRequest{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableConflicting},
			PullRequest{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableConflicting},
			nil,
		},
		{
			"conflict of one never known",
			&PullRequest{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableUnknown},
			PullRequest{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableConflicting},
			nil,
		},
		{
			"conflict of one opened since",
			nil,
			PullRequest{State: PullRequestOpen, CreatedAt: after, Mergeable: MergeableConflicting},
			[]string{"opened||||" + afterStr, "conflict||||"},
		},
		{
			"closed",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{CreatedAt: before, State: PullRequestClosed, Closure: &Closure{At: after}},
			[]string{"closed||||" + afterStr},
		},
		{
			"merged with no event",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{CreatedAt: before, State: PullRequestMerged},
			[]string{"merged||||"},
		},
		{
			"closed just before not stored",
			nil,
			PullRequest{CreatedAt: before, State: PullRequestClosed, Closure: &Closure{At: before}},
			nil,
		},
		{
			"closed and opened again not stored",
			nil,
			PullRequest{CreatedAt: before, State: PullRequestOpen, Closure: &Closure{At: after}},
			nil,
		},
		{
			"gone",
			&PullRequest{CreatedAt: before, State: PullRequestOpen},
			PullRequest{CreatedAt: before, State: PullRequestGone},
			nil,
		},
	}
	for _, c := range cases {
		var kept []PullRequest
		if c.was != nil {
			kept = append(kept, fillPR(*c.was))
		}
		got := formatChanges(Changes(kept, []PullRequest{fillPR(c.is)}, map[string]Watch{
			"o/r": {Followed: at, From: at},
		}))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := Changes(nil, []PullRequest{fillPR(PullRequest{CreatedAt: at})}, nil); len(got) != 0 {
		t.Errorf("unwatched: %+v", got)
	}
}

// TestChangesFindFollowedWhateverItsCase checks that Changes finds the
// followed entry for a pull request whatever the letter case on either side,
// without its caller lower-casing the followed names.
func TestChangesFindFollowedWhateverItsCase(t *testing.T) {
	at := testTime("2026-12-26T10:00:00Z")
	opened := []string{"opened||||2026-12-26T10:00:00Z"}
	for _, c := range []struct {
		followed, spelled string
		want              []string
	}{
		{"SpaceLions/ZhongKui", "spacelions/zhongkui", opened},
		{"spacelions/zhongkui", "SpaceLions/ZhongKui", opened},
		{"SPACELIONS/zhongkui", "spaceLions/ZHONGKUI", opened},
		{"SpaceLions/ZhongKui", "spacelions/other", nil},
	} {
		came := PullRequest{Repository: c.spelled, Number: 1, CreatedAt: at}
		got := formatChanges(Changes(nil, []PullRequest{came}, Watched{
			c.followed: {Followed: at, From: at},
		}))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s for %s: %q, want %q", c.followed, c.spelled, got, c.want)
		}
	}
}

func TestKeepMergeable(t *testing.T) {
	kept := []PullRequest{
		{Repository: "o/r", Number: 1, State: PullRequestOpen, Mergeable: MergeableConflicting},
		{Repository: "o/r", Number: 2, State: PullRequestOpen, Mergeable: MergeableClean},
		{Repository: "o/r", Number: 3, State: PullRequestOpen, Mergeable: MergeableClean},
		{Repository: "o/r", Number: 4, State: PullRequestOpen, Mergeable: MergeableUnknown},
	}
	came := []PullRequest{
		{Repository: "O/R", Number: 1, State: PullRequestOpen, Mergeable: MergeableUnknown},
		{Repository: "o/r", Number: 2, State: PullRequestOpen, Mergeable: MergeableConflicting},
		{Repository: "o/r", Number: 3, State: PullRequestMerged, Mergeable: MergeableUnknown},
		{Repository: "o/r", Number: 4, State: PullRequestOpen, Mergeable: MergeableUnknown},
		{Repository: "o/r", Number: 5, State: PullRequestOpen, Mergeable: MergeableUnknown},
	}
	KeepMergeable(kept, came)
	var got []Mergeable
	for _, p := range came {
		got = append(got, p.Mergeable)
	}
	want := []Mergeable{
		MergeableConflicting, MergeableConflicting, MergeableUnknown, MergeableUnknown, MergeableUnknown,
	}
	if !slices.Equal(got, want) {
		t.Errorf("mergeable = %q, want %q", got, want)
	}
}
