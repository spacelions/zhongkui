package forge

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPullRequestValidateAndHelpers(t *testing.T) {
	zeroLine := 0
	oneLine := 1
	valid := PullRequest{
		RemoteID: "P1", Repository: "Owner/Repo", Number: 7,
		State: PullRequestOpen, Origin: OriginFork, Mergeable: MergeableClean,
		Additions: 1, Deletions: 2, ChangedFiles: 3,
		CutShort: []List{ListChecks, ListReviews, ListReviewComments, ListComments},
		Comments: []Comment{{ID: "c1", Line: &oneLine}},
		Reviews: []Review{{
			ID: "r1", State: ReviewApproved,
			Comments: []Comment{{ID: "rc1", Line: &oneLine}},
		}},
		Commits: []Commit{{
			SHA:    "head",
			Checks: []Check{{ID: "k1", Kind: CheckRun, Attempt: AttemptPassed, SourceID: 1, RunID: 2}},
		}},
		MergeCommitChecks: []Check{{ID: "m1", Kind: CheckStatus, Attempt: AttemptFailed}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid PR rejected: %v", err)
	}
	for _, attempt := range []AttemptResult{AttemptSkipped, AttemptNeutral} {
		pr := PullRequest{
			Repository: "o/r", Number: 1,
			Commits: []Commit{{Checks: []Check{{Attempt: attempt}}}},
		}
		if err := pr.Validate(); err != nil {
			t.Errorf("valid attempt %q rejected: %v", attempt, err)
		}
	}
	if valid.Key() != "owner/repo#7" || valid.ClosedReason() != "" {
		t.Fatalf("helpers: key=%q closed=%q", valid.Key(), valid.ClosedReason())
	}
	if emptyState := (PullRequest{Repository: "o/r", Number: 1}); emptyState.Validate() != nil ||
		emptyState.ClosedReason() != "" {
		t.Fatalf("empty state failed: err=%v closed=%q", emptyState.Validate(), emptyState.ClosedReason())
	}
	gone := valid.AsGone()
	if gone.State != PullRequestGone || gone.ClosedReason() != "gone" || valid.State != PullRequestOpen {
		t.Fatalf("AsGone mutated original or wrong reason: gone=%q orig=%q", gone.ClosedReason(), valid.State)
	}
	if !(Closure{}).IsZero() || (Closure{Who: "eve"}).IsZero() ||
		(Closure{At: time.Now()}).IsZero() || (Closure{URL: "https://x"}).IsZero() {
		t.Error("Closure.IsZero mismatch")
	}

	for _, c := range []struct {
		name string
		pr   PullRequest
		want error
	}{
		{"blank repo", PullRequest{Repository: " ", Number: 1}, ErrRepository},
		{"NUL repo", PullRequest{Repository: "o/r\x00", Number: 1}, ErrRepository},
		{"zero number", PullRequest{Repository: "o/r", Number: 0}, ErrPullRequest},
		{"bad state", PullRequest{Repository: "o/r", Number: 1, State: "BOGUS"}, ErrPullRequest},
		{"bad origin", PullRequest{Repository: "o/r", Number: 1, Origin: "mars"}, ErrPullRequest},
		{"bad mergeable", PullRequest{Repository: "o/r", Number: 1, Mergeable: "maybe"}, ErrPullRequest},
		{"negative additions", PullRequest{Repository: "o/r", Number: 1, Additions: -1}, ErrPullRequest},
		{"negative deletions", PullRequest{Repository: "o/r", Number: 1, Deletions: -1}, ErrPullRequest},
		{"negative files", PullRequest{Repository: "o/r", Number: 1, ChangedFiles: -1}, ErrPullRequest},
		{"bad cut short", PullRequest{Repository: "o/r", Number: 1, CutShort: []List{"x"}}, ErrPullRequest},
		{"bad comment line", PullRequest{
			Repository: "o/r", Number: 1, Comments: []Comment{{Line: &zeroLine}},
		}, ErrPullRequest},
		{"bad review comment", PullRequest{
			Repository: "o/r", Number: 1,
			Reviews: []Review{{Comments: []Comment{{Line: &zeroLine}}}},
		}, ErrPullRequest},
		{"bad review state", PullRequest{
			Repository: "o/r", Number: 1,
			Reviews: []Review{{State: "APPROVED"}},
		}, ErrPullRequest},
		{"bad review state word", PullRequest{
			Repository: "o/r", Number: 1,
			Reviews: []Review{{State: "bad"}},
		}, ErrPullRequest},
		{"bad commit check kind", PullRequest{
			Repository: "o/r", Number: 1,
			Commits: []Commit{{Checks: []Check{{Kind: "bad"}}}},
		}, ErrPullRequest},
		{"legacy other check attempt", PullRequest{
			Repository: "o/r", Number: 1,
			Commits: []Commit{{Checks: []Check{{Attempt: "other"}}}},
		}, ErrPullRequest},
		{"github check attempt", PullRequest{
			Repository: "o/r", Number: 1,
			Commits: []Commit{{Checks: []Check{{Attempt: "SUCCESS"}}}},
		}, ErrPullRequest},
		{"bad commit check attempt", PullRequest{
			Repository: "o/r", Number: 1,
			Commits: []Commit{{Checks: []Check{{Attempt: "bad"}}}},
		}, ErrPullRequest},
		{"negative check source", PullRequest{
			Repository: "o/r", Number: 1,
			Commits: []Commit{{Checks: []Check{{SourceID: -1}}}},
		}, ErrPullRequest},
		{"negative check run", PullRequest{
			Repository: "o/r", Number: 1,
			Commits: []Commit{{Checks: []Check{{RunID: -1}}}},
		}, ErrPullRequest},
		{"bad merge check", PullRequest{
			Repository: "o/r", Number: 1, MergeCommitChecks: []Check{{Kind: "bad"}},
		}, ErrPullRequest},
	} {
		err := c.pr.Validate()
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
	}
}

func TestMainBranchAndMainBranches(t *testing.T) {
	if !(MainBranch{}).IsZero() {
		t.Fatal("zero MainBranch reported non-zero")
	}
	mb := MainBranch{
		SHA: "main", Settings: SettingsPresent, SettingsText: "cfg",
		Rules: RulesKnown, RequiredChecks: []RequiredCheck{{Name: "Tests", SourceID: 15}},
	}
	if mb.IsZero() || mb.Validate() != nil {
		t.Fatalf("valid MainBranch failed: zero=%v err=%v", mb.IsZero(), mb.Validate())
	}
	if empty, err := NewMainBranches(nil); err != nil || empty != nil {
		t.Fatalf("empty NewMainBranches: %v %v", empty, err)
	}
	branches, err := NewMainBranches(map[string]MainBranch{"Owner/Repo": mb})
	if err != nil || branches.Of("owner/repo").SHA != "main" || !branches.Of("other/repo").IsZero() {
		t.Fatalf("NewMainBranches/Of: %+v %v", branches, err)
	}
	for name, entries := range map[string]map[string]MainBranch{
		"blank key":     {" ": {}},
		"NUL key":       {"o/r\x00": {}},
		"duplicate key": {"o/r": {}, "O/R": {}},
		"bad settings":  {"o/r": {Settings: "bad"}},
		"bad rules":     {"o/r": {Rules: "bad"}},
		"blank check":   {"o/r": {RequiredChecks: []RequiredCheck{{Name: " "}}}},
		"neg source ID": {"o/r": {RequiredChecks: []RequiredCheck{{Name: "k", SourceID: -1}}}},
	} {
		if _, err := NewMainBranches(entries); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	for _, key := range []string{" ", "o/r\x00"} {
		_, err := NewMainBranches(map[string]MainBranch{key: {}})
		if !errors.Is(err, ErrRepository) {
			t.Errorf("main branch %q: %v, want ErrRepository", key, err)
		}
	}
	if _, err := NewMainBranches(map[string]MainBranch{"o/r": {Settings: "bad"}}); !errors.Is(
		err, ErrPullRequest,
	) || !strings.Contains(err.Error(), `main branch "o/r"`) {
		t.Errorf("invalid MainBranch err = %v; want ErrPullRequest naming main branch \"o/r\"", err)
	}
}

// TestHeadCommitIsTheNewestWhenItIsHead checks that, with commits listed
// oldest first, the change log and the required checks both take the newest
// commit as the head, and neither takes a commit that is not the head.
func TestHeadCommitIsTheNewestWhenItIsHead(t *testing.T) {
	followed := testTime("2026-12-26T10:00:00Z")
	ci := func(attempt AttemptResult, at string) []Check {
		return []Check{{
			ID: "k-" + at, Name: "ci", Kind: CheckRun,
			Attempt: attempt, CompletedAt: testTime(at),
		}}
	}
	oldest := Commit{
		SHA: "old", Headline: "first try",
		Checks: ci(AttemptFailed, "2026-12-26T11:00:00Z"),
	}
	// seen was already on the kept head, so it is no change.
	seen := ci(AttemptSkipped, "2026-12-26T11:30:00Z")
	newest := Commit{
		SHA: "new", Headline: "second try",
		Checks: append(ci(AttemptPassed, "2026-12-26T12:00:00Z"), seen...),
	}
	kept := PullRequest{
		Repository: "o/r", Number: 1, State: PullRequestOpen,
		CreatedAt: followed, Head: "old",
		Commits: []Commit{{SHA: "base"}, {SHA: "old", Checks: seen}},
	}
	watched := Watched{"o/r": {Followed: followed, From: followed}}
	required := []RequiredCheck{{Name: "ci"}}
	for _, c := range []struct {
		name, head string
		outcome    CheckOutcome
		changes    []string
	}{
		{
			"newest is head", "new", CheckPassed,
			[]string{
				"commit||second try||",
				"check||ci: passed||2026-12-26T12:00:00Z",
			},
		},
		{"newest is not head", "other", CheckMissing, []string{"commit||||"}},
	} {
		came := kept
		came.Head = c.head
		came.Commits = []Commit{oldest, newest}
		got := EvaluateRequiredChecks(came, required)
		if len(got) != 1 || got[0].Outcome != c.outcome {
			t.Errorf("%s: required checks %+v, want %s", c.name, got, c.outcome)
		}
		changes := formatChanges(Changes(
			[]PullRequest{kept}, []PullRequest{came}, watched,
		))
		if !slices.Equal(changes, c.changes) {
			t.Errorf("%s: changes %q, want %q", c.name, changes, c.changes)
		}
	}
}
