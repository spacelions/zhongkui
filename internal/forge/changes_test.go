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

func mustPR(t *testing.T, in PullRequestInput) PullRequest {
	t.Helper()
	if in.Repository == "" {
		in.Repository = "O/R"
	}
	if in.Number == 0 {
		in.Number = 1
	}
	pr, err := NewPullRequest(in)
	if err != nil {
		t.Fatal(err)
	}
	return pr
}

func TestPullRequestChangesRules(t *testing.T) {
	at := testTime("2026-12-26T10:00:00Z")
	before := testTime("2026-12-26T09:59:59Z")
	after := testTime("2026-12-26T10:00:01Z")
	later := testTime("2026-12-26T11:00:00Z")
	const atStr, afterStr, laterStr = "2026-12-26T10:00:00Z", "2026-12-26T10:00:01Z", "2026-12-26T11:00:00Z"

	runCheck := func(attempt AttemptResult, reported string, completed time.Time) Commit {
		t.Helper()
		chk, err := NewCheck(CheckInput{
			ID: "k", Name: "test", Kind: CheckRun,
			Attempt: attempt, Reported: reported, CompletedAt: completed,
		})
		if err != nil {
			t.Fatal(err)
		}
		cm, err := NewCommit(CommitInput{Checks: []Check{chk}})
		if err != nil {
			t.Fatal(err)
		}
		return cm
	}
	statusCommit := func(attempt AttemptResult, reported string) Commit {
		t.Helper()
		chk, err := NewCheck(CheckInput{
			ID: "s", Name: "ci/new", Kind: CheckStatus,
			Attempt: attempt, Reported: reported, CreatedAt: at,
		})
		if err != nil {
			t.Fatal(err)
		}
		cm, err := NewCommit(CommitInput{Checks: []Check{chk}})
		if err != nil {
			t.Fatal(err)
		}
		return cm
	}
	fixCommit, err := NewCommit(CommitInput{Headline: "fix"})
	if err != nil {
		t.Fatal(err)
	}
	cAt, err := NewComment(CommentInput{ID: "c", Body: "hi", CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	cBefore, err := NewComment(CommentInput{ID: "c", CreatedAt: before})
	if err != nil {
		t.Fatal(err)
	}
	inline, err := NewComment(CommentInput{ID: "d", Body: "why"})
	if err != nil {
		t.Fatal(err)
	}
	inlineAfter, err := NewComment(CommentInput{ID: "c", CreatedAt: after})
	if err != nil {
		t.Fatal(err)
	}
	revCommentOnly, err := NewReview(ReviewInput{
		ID: "r", StateText: "COMMENTED", CommentOnly: true,
		SubmittedAt: at, Comments: []Comment{inline},
	})
	if err != nil {
		t.Fatal(err)
	}
	revText, err := NewReview(ReviewInput{
		ID: "r", StateText: "COMMENTED", CommentOnly: true,
		Body: "\n one\n\ntwo\nthree", SubmittedAt: at,
	})
	if err != nil {
		t.Fatal(err)
	}
	revBefore, err := NewReview(ReviewInput{ID: "r", StateText: "APPROVED", SubmittedAt: before})
	if err != nil {
		t.Fatal(err)
	}
	revInlineBefore, err := NewReview(ReviewInput{
		ID: "r", SubmittedAt: before, Comments: []Comment{inlineAfter},
	})
	if err != nil {
		t.Fatal(err)
	}
	closedAfter := NewClosure("", after, "")
	closedBefore := NewClosure("", before, "")

	cases := []struct {
		name string
		was  *PullRequestInput
		is   PullRequestInput
		want []string
	}{
		{"opened just before", nil, PullRequestInput{CreatedAt: before}, nil},
		{"opened", nil, PullRequestInput{CreatedAt: at}, []string{"opened||||" + atStr}},
		{
			"row without opening counts as none",
			&PullRequestInput{State: PullRequestOpen, Head: "a"},
			PullRequestInput{CreatedAt: before, State: PullRequestOpen, Head: "b"},
			nil,
		},
		{
			"new commit",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen, Head: "a"},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen, Head: "b",
				Commits: []Commit{fixCommit},
			},
			[]string{"commit||fix||"},
		},
		{
			"check after merge",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				MergeCommitChecks: runCheck(AttemptPassed, "SUCCESS", time.Time{}).Checks(),
			},
			[]string{"check after merge||test: SUCCESS||"},
		},
		{
			"comment and code comment",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Comments: []Comment{cAt}, Reviews: []Review{revCommentOnly},
			},
			[]string{"code comment||why||" + atStr, "comment||hi||" + atStr},
		},
		{
			"run without time",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, "SUCCESS", time.Time{})},
			},
			[]string{"check||test: SUCCESS||"},
		},
		{
			"run without time not stored",
			nil,
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, "SUCCESS", time.Time{})},
			},
			nil,
		},
		{
			"run from before first poll",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, "SUCCESS", before)},
			},
			nil,
		},
		{
			"run with same result again",
			&PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, "SUCCESS", after)},
			},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, "SUCCESS", later)},
			},
			nil,
		},
		{
			"run with another result",
			&PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptFailed, "FAILURE", after)},
			},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{runCheck(AttemptPassed, "SUCCESS", later)},
			},
			[]string{"check||test: SUCCESS||" + laterStr},
		},
		{
			"expected status",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{statusCommit(AttemptPending, "EXPECTED")},
			},
			[]string{"check||ci/new: EXPECTED||" + atStr},
		},
		{
			"pending status",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Commits: []Commit{statusCommit(AttemptPending, "")},
			},
			nil,
		},
		{
			"review just before",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Reviews: []Review{revBefore},
			},
			nil,
		},
		{
			"review with text",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Reviews: []Review{revText},
			},
			[]string{"review||COMMENTED: \n one\n\ntwo\nthree||" + atStr},
		},
		{
			"comment just before",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Comments: []Comment{cBefore},
			},
			nil,
		},
		{
			"code comment whose review came before",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{
				CreatedAt: before, State: PullRequestOpen,
				Reviews: []Review{revInlineBefore},
			},
			nil,
		},
		{
			"conflict known before",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableClean},
			PullRequestInput{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableConflicting},
			[]string{"conflict||||"},
		},
		{
			"conflict that was there",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableConflicting},
			PullRequestInput{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableConflicting},
			nil,
		},
		{
			"conflict of one never known",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableUnknown},
			PullRequestInput{CreatedAt: before, State: PullRequestOpen, Mergeable: MergeableConflicting},
			nil,
		},
		{
			"conflict of one opened since",
			nil,
			PullRequestInput{State: PullRequestOpen, CreatedAt: after, Mergeable: MergeableConflicting},
			[]string{"opened||||" + afterStr, "conflict||||"},
		},
		{
			"closed",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{CreatedAt: before, State: PullRequestClosed, Closure: &closedAfter},
			[]string{"closed||||" + afterStr},
		},
		{
			"merged with no event",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{CreatedAt: before, State: PullRequestMerged},
			[]string{"merged||||"},
		},
		{
			"closed just before not stored",
			nil,
			PullRequestInput{CreatedAt: before, State: PullRequestClosed, Closure: &closedBefore},
			nil,
		},
		{
			"closed and opened again not stored",
			nil,
			PullRequestInput{CreatedAt: before, State: PullRequestOpen, Closure: &closedAfter},
			nil,
		},
		{
			"gone",
			&PullRequestInput{CreatedAt: before, State: PullRequestOpen},
			PullRequestInput{CreatedAt: before, State: PullRequestGone},
			nil,
		},
	}
	for _, c := range cases {
		var kept []PullRequest
		if c.was != nil {
			kept = append(kept, mustPR(t, *c.was))
		}
		got := formatChanges(Changes(kept, []PullRequest{mustPR(t, c.is)}, map[string]Watch{
			"o/r": {Followed: at, From: at},
		}))
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// Unwatched repository yields no changes.
	if got := Changes(nil, []PullRequest{mustPR(t, PullRequestInput{CreatedAt: at})}, nil); len(got) != 0 {
		t.Errorf("unwatched: %+v", got)
	}
}

func TestKeepMergeable(t *testing.T) {
	kept := []PullRequest{
		mustPR(t, PullRequestInput{Repository: "o/r", Number: 1, State: PullRequestOpen, Mergeable: MergeableConflicting}),
		mustPR(t, PullRequestInput{Repository: "o/r", Number: 2, State: PullRequestOpen, Mergeable: MergeableClean}),
		mustPR(t, PullRequestInput{Repository: "o/r", Number: 3, State: PullRequestOpen, Mergeable: MergeableClean}),
		mustPR(t, PullRequestInput{Repository: "o/r", Number: 4, State: PullRequestOpen, Mergeable: MergeableUnknown}),
	}
	came := []PullRequest{
		mustPR(t, PullRequestInput{Repository: "O/R", Number: 1, State: PullRequestOpen, Mergeable: MergeableUnknown}),
		mustPR(t, PullRequestInput{Repository: "o/r", Number: 2, State: PullRequestOpen, Mergeable: MergeableConflicting}),
		mustPR(t, PullRequestInput{Repository: "o/r", Number: 3, State: PullRequestMerged, Mergeable: MergeableUnknown}),
		mustPR(t, PullRequestInput{Repository: "o/r", Number: 4, State: PullRequestOpen, Mergeable: MergeableUnknown}),
		mustPR(t, PullRequestInput{Repository: "o/r", Number: 5, State: PullRequestOpen, Mergeable: MergeableUnknown}),
	}
	KeepMergeable(kept, came)
	var got []Mergeable
	for _, p := range came {
		got = append(got, p.Mergeable())
	}
	want := []Mergeable{
		MergeableConflicting, MergeableConflicting, MergeableUnknown, MergeableUnknown, MergeableUnknown,
	}
	if !slices.Equal(got, want) {
		t.Errorf("mergeable = %q, want %q", got, want)
	}
}
