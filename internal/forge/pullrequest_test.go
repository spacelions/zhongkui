package forge

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func TestNewPullRequestValidationAndImmutability(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	line := 4
	comment, err := NewComment(CommentInput{
		ID: "c1", Author: "ann", Body: "hi", Path: "a.go", Line: &line,
		URL: "https://c/1", CreatedAt: now,
	})
	if err != nil {
		t.Fatal(err)
	}
	line = 99
	if got := comment.Line(); got == nil || *got != 4 {
		t.Fatalf("input line mutation leaked: %v", got)
	} else {
		*got = 77
	}
	if got := comment.Line(); got == nil || *got != 4 {
		t.Fatalf("returned line mutation leaked: %v", got)
	}

	review, err := NewReview(ReviewInput{
		ID: "r1", Author: "bo", StateText: "COMMENTED", Body: "body",
		URL: "https://r/1", SubmittedAt: now, Commit: "sha", Ours: true,
		CommentOnly: true, Comments: []Comment{comment},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !review.CommentOnly() || !review.Ours() || review.IsZero() ||
		review.Author() != "bo" || review.StateText() != "COMMENTED" ||
		review.Body() != "body" || review.URL() != "https://r/1" ||
		!review.SubmittedAt().Equal(now) || review.Commit() != "sha" {
		t.Fatalf("unexpected review: %+v", review)
	}
	if comment.Author() != "ann" || comment.Body() != "hi" ||
		comment.Path() != "a.go" || comment.URL() != "https://c/1" ||
		!comment.CreatedAt().Equal(now) {
		t.Fatalf("unexpected comment: %+v", comment)
	}
	revsComments := review.Comments()
	revsComments[0] = Comment{}
	if review.Comments()[0].ID() != "c1" {
		t.Fatal("review Comments mutation leaked")
	}

	chk, err := NewCheck(CheckInput{
		ID: "k1", Name: "Lint", Kind: CheckRun, Attempt: AttemptPassed,
		Reported: "SUCCESS", ResultText: "success", Text: "ok", Who: "app",
		SourceID: 1, RunID: 2, StartedAt: now, CompletedAt: now,
		CreatedAt: now, URL: "https://k/1",
	})
	if err != nil || chk.IsZero() || chk.Name() != "Lint" ||
		chk.Kind() != CheckRun || chk.Attempt() != AttemptPassed ||
		chk.Reported() != "SUCCESS" || chk.ResultText() != "success" ||
		chk.Text() != "ok" || chk.Who() != "app" || chk.SourceID() != 1 ||
		chk.RunID() != 2 || !chk.StartedAt().Equal(now) ||
		!chk.CompletedAt().Equal(now) || !chk.CreatedAt().Equal(now) ||
		chk.URL() != "https://k/1" {
		t.Fatalf("NewCheck failed: %+v, %v", chk, err)
	}
	commit, err := NewCommit(CommitInput{
		SHA: "sha", URL: "https://h", Headline: "head",
		CommittedAt: now, AuthorLogin: "ann", AuthorName: "Ann",
		Checks: []Check{chk},
	})
	if err != nil || commit.IsZero() || commit.URL() != "https://h" ||
		commit.Headline() != "head" || !commit.CommittedAt().Equal(now) ||
		commit.AuthorLogin() != "ann" || commit.AuthorName() != "Ann" {
		t.Fatalf("NewCommit failed: %+v, %v", commit, err)
	}
	closure := NewClosure("ann", now, "https://cl")
	if closure.IsZero() || closure.Who() != "ann" ||
		!closure.At().Equal(now) || closure.URL() != "https://cl" {
		t.Fatalf("unexpected closure: %+v", closure)
	}

	outcome, err := NewRequiredCheckOutcome("Lint", CheckUnclear, "detail", true, false)
	if err != nil || outcome.IsZero() || !outcome.AllPassed() ||
		outcome.AllPassedOrFailed() || outcome.Text() != "detail" {
		t.Fatalf("expected allPassed && !allPassedOrFailed to succeed: %+v, %v",
			outcome, err)
	}

	in := PullRequestInput{
		RemoteID: "P1", Repository: "Owner/Repo", Number: 7, Title: "t",
		URL: "https://p/7", Body: "b", State: "", Draft: true,
		Author: "ann", Head: "h", Additions: 1, Deletions: 2, ChangedFiles: 3,
		CreatedAt: now, UpdatedAt: now, Origin: OriginFork,
		Mergeable: MergeableClean, Closure: &closure,
		CutShort: []List{ListComments}, Comments: []Comment{comment},
		Reviews: []Review{review}, Commits: []Commit{commit},
		MergeCommitChecks: []Check{chk},
		RequiredChecks:    []RequiredCheckOutcome{outcome},
	}
	pr, err := NewPullRequest(in)
	if err != nil {
		t.Fatalf("empty State should be accepted: %v", err)
	}
	if pr.IsZero() || pr.Key() != "owner/repo#7" || pr.ClosedReason() != "" ||
		pr.State() != "" || pr.RemoteID() != "P1" || pr.Repository() != "Owner/Repo" ||
		pr.Number() != 7 || pr.Title() != "t" || pr.URL() != "https://p/7" ||
		pr.Body() != "b" || !pr.Draft() || pr.Author() != "ann" ||
		pr.Head() != "h" || pr.Additions() != 1 || pr.Deletions() != 2 ||
		pr.ChangedFiles() != 3 || !pr.CreatedAt().Equal(now) ||
		!pr.UpdatedAt().Equal(now) || pr.Origin() != OriginFork ||
		pr.Mergeable() != MergeableClean {
		t.Fatalf("getter mismatch: %+v", pr)
	}

	// Mutating inputs after construction leaves pr untouched.
	closure = NewClosure("other", time.Time{}, "")
	in.CutShort[0] = ListChecks
	in.Comments[0] = Comment{}
	in.Reviews[0] = Review{}
	in.Commits[0] = Commit{}
	in.MergeCommitChecks[0] = Check{}
	in.RequiredChecks[0] = RequiredCheckOutcome{}
	if pr.Closure().Who() != "ann" || pr.CutShort()[0] != ListComments ||
		pr.Comments()[0].ID() != "c1" || pr.Reviews()[0].ID() != "r1" ||
		pr.Commits()[0].SHA() != "sha" || pr.MergeCommitChecks()[0].ID() != "k1" ||
		pr.RequiredChecks()[0].Name() != "Lint" {
		t.Fatal("input mutation leaked into PullRequest")
	}

	// Mutating returned copies leaves pr untouched.
	gotClosure := pr.Closure()
	*gotClosure = NewClosure("mut", time.Time{}, "")
	pr.CutShort()[0] = ListReviews
	pr.Comments()[0] = Comment{}
	pr.Reviews()[0] = Review{}
	pr.Commits()[0] = Commit{}
	pr.MergeCommitChecks()[0] = Check{}
	pr.RequiredChecks()[0] = RequiredCheckOutcome{}
	if pr.Closure().Who() != "ann" || pr.CutShort()[0] != ListComments ||
		pr.Comments()[0].ID() != "c1" || pr.Reviews()[0].ID() != "r1" ||
		pr.Commits()[0].SHA() != "sha" || pr.MergeCommitChecks()[0].ID() != "k1" ||
		pr.RequiredChecks()[0].Name() != "Lint" {
		t.Fatal("returned slice/pointer mutation leaked into PullRequest")
	}

	// WithRequiredChecks clones input and leaves original unchanged.
	nextChecks := []RequiredCheckOutcome{outcome}
	withChecks := pr.WithRequiredChecks(nextChecks)
	nextChecks[0] = RequiredCheckOutcome{}
	if withChecks.RequiredChecks()[0].Name() != "Lint" {
		t.Fatal("WithRequiredChecks aliased input slice")
	}

	gone := pr.AsGone()
	if gone.State() != PullRequestGone || gone.ClosedReason() != "gone" ||
		pr.State() != "" {
		t.Fatalf("AsGone mutated original or wrong reason: %q %q %q",
			gone.State(), gone.ClosedReason(), pr.State())
	}

	for state, want := range map[PullRequestState]string{
		PullRequestOpen:   "",
		PullRequestMerged: "merged",
		PullRequestClosed: "closed",
		PullRequestGone:   "gone",
	} {
		p, err := NewPullRequest(PullRequestInput{
			Repository: "o/r", Number: 1, State: state,
		})
		if err != nil || p.ClosedReason() != want {
			t.Errorf("state %q: reason=%q err=%v", state, p.ClosedReason(), err)
		}
	}
}

func TestConstructorsRejectInvalidValues(t *testing.T) {
	badLine := 0
	for name, err := range map[string]error{
		"empty repo": func() error {
			_, err := NewPullRequest(PullRequestInput{Number: 1})
			return err
		}(),
		"blank repo": func() error {
			_, err := NewPullRequest(PullRequestInput{Repository: "   ", Number: 1})
			return err
		}(),
		"nul repo": func() error {
			_, err := NewPullRequest(PullRequestInput{Repository: "o/r\x00x", Number: 1})
			return err
		}(),
		"zero number": func() error {
			_, err := NewPullRequest(PullRequestInput{Repository: "o/r"})
			return err
		}(),
		"bad state": func() error {
			_, err := NewPullRequest(PullRequestInput{
				Repository: "o/r", Number: 1, State: "bogus",
			})
			return err
		}(),
		"bad origin": func() error {
			_, err := NewPullRequest(PullRequestInput{
				Repository: "o/r", Number: 1, Origin: "bogus",
			})
			return err
		}(),
		"bad mergeable": func() error {
			_, err := NewPullRequest(PullRequestInput{
				Repository: "o/r", Number: 1, Mergeable: "bogus",
			})
			return err
		}(),
		"bad cutShort": func() error {
			_, err := NewPullRequest(PullRequestInput{
				Repository: "o/r", Number: 1, CutShort: []List{"bogus"},
			})
			return err
		}(),
		"bad comment line": func() error {
			_, err := NewComment(CommentInput{Line: &badLine})
			return err
		}(),
		"bad check kind": func() error {
			_, err := NewCheck(CheckInput{Kind: "bogus"})
			return err
		}(),
		"bad check attempt": func() error {
			_, err := NewCheck(CheckInput{Attempt: "bogus"})
			return err
		}(),
		"negative source id": func() error {
			_, err := NewCheck(CheckInput{SourceID: -1})
			return err
		}(),
		"negative run id": func() error {
			_, err := NewCheck(CheckInput{RunID: -1})
			return err
		}(),
		"empty required check": func() error {
			_, err := NewRequiredCheck("  ", 0)
			return err
		}(),
		"negative required check source": func() error {
			_, err := NewRequiredCheck("Lint", -1)
			return err
		}(),
		"empty required outcome": func() error {
			_, err := NewRequiredCheckOutcome("", CheckPassed, "", false, false)
			return err
		}(),
		"bad required outcome": func() error {
			_, err := NewRequiredCheckOutcome("Lint", "bogus", "", false, false)
			return err
		}(),
		"bad main settings": func() error {
			_, err := NewMainBranch(MainBranchInput{Settings: "bogus"})
			return err
		}(),
		"bad main rules": func() error {
			_, err := NewMainBranch(MainBranchInput{Rules: "bogus"})
			return err
		}(),
		"blank main branch repo": func() error {
			_, err := NewMainBranches(map[string]MainBranch{" ": {}})
			return err
		}(),
		"nul main branch repo": func() error {
			_, err := NewMainBranches(map[string]MainBranch{"o/r\x00": {}})
			return err
		}(),
		"dup case-insensitive main branch repo": func() error {
			_, err := NewMainBranches(map[string]MainBranch{
				"o/r": {}, "O/R": {},
			})
			return err
		}(),
	} {
		if !errors.Is(err, ErrPullRequest) {
			t.Errorf("%s: got %v, want ErrPullRequest", name, err)
		}
	}
}

func TestMainBranchesAndZeroValues(t *testing.T) {
	req, err := NewRequiredCheck("Lint", 15)
	if err != nil || req.IsZero() || req.Name() != "Lint" || req.SourceID() != 15 {
		t.Fatalf("NewRequiredCheck: %+v, %v", req, err)
	}
	inReqs := []RequiredCheck{req}
	mb, err := NewMainBranch(MainBranchInput{
		SHA: "abc", Settings: SettingsPresent, SettingsText: "cfg",
		Rules: RulesKnown, RequiredChecks: inReqs,
	})
	if err != nil || mb.IsZero() || mb.Settings() != SettingsPresent ||
		mb.SettingsText() != "cfg" || mb.Rules() != RulesKnown {
		t.Fatalf("NewMainBranch: %+v, %v", mb, err)
	}
	inReqs[0] = RequiredCheck{}
	if mb.RequiredChecks()[0].Name() != "Lint" {
		t.Fatal("MainBranch aliased RequiredChecks input")
	}
	mb.RequiredChecks()[0] = RequiredCheck{}
	if mb.RequiredChecks()[0].Name() != "Lint" {
		t.Fatal("MainBranch aliased RequiredChecks getter")
	}

	entries := map[string]MainBranch{"O/R": mb}
	mbs, err := NewMainBranches(entries)
	if err != nil || mbs.IsZero() {
		t.Fatalf("NewMainBranches: %+v, %v", mbs, err)
	}
	delete(entries, "O/R")
	if mbs.Of("o/r").SHA() != "abc" || mbs.Of("O/R").SHA() != "abc" {
		t.Fatal("MainBranches lookup failed")
	}
	all := mbs.All()
	delete(all, "o/r")
	if mbs.Of("o/r").SHA() != "abc" {
		t.Fatal("MainBranches.All leaked internal map")
	}

	// Empty NewMainBranches returns zero value.
	emptyMBs, err := NewMainBranches(nil)
	if err != nil || !emptyMBs.IsZero() || emptyMBs.All() != nil ||
		!emptyMBs.Of("o/r").IsZero() {
		t.Fatalf("empty MainBranches: %+v, %v", emptyMBs, err)
	}

	// Zero values are safe to read.
	var zeroPR PullRequest
	if !zeroPR.IsZero() || zeroPR.ClosedReason() != "" || zeroPR.Closure() != nil ||
		zeroPR.Key() != "#0" {
		t.Fatalf("zero PullRequest unexpected: %+v", zeroPR)
	}
	if !(Comment{}).IsZero() || !(Review{}).IsZero() || !(Commit{}).IsZero() ||
		!(Check{}).IsZero() || !(Closure{}).IsZero() ||
		!(RequiredCheck{}).IsZero() || !(RequiredCheckOutcome{}).IsZero() ||
		!(MainBranch{}).IsZero() || !(CheckResult{}).IsZero() {
		t.Fatal("zero value IsZero() returned false")
	}

	res := NewCheckResult("Protected files", "sha", true, "title", "summary")
	if res.IsZero() || res.Name() != "Protected files" || res.HeadSHA() != "sha" ||
		!res.Passed() || res.Title() != "title" || res.Summary() != "summary" {
		t.Fatalf("NewCheckResult mismatch: %+v", res)
	}
	if !slices.Equal(
		[]string{req.Name()}, []string{mb.RequiredChecks()[0].Name()},
	) {
		t.Fatal("required check name mismatch")
	}
}
