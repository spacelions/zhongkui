package forge

import (
	"fmt"
	"slices"
	"time"
)

// CheckKind distinguishes a check run from a commit status.
type CheckKind string

// The kinds of checks reported on a commit.
const (
	CheckKindUnknown CheckKind = ""
	CheckRun         CheckKind = "run"
	CheckStatus      CheckKind = "status"
)

// AttemptResult is the vendor-neutral status of one check attempt.
type AttemptResult string

// The results of one check attempt.
const (
	AttemptUnknown AttemptResult = ""
	AttemptPending AttemptResult = "pending"
	AttemptPassed  AttemptResult = "passed"
	AttemptFailed  AttemptResult = "failed"
	AttemptOther   AttemptResult = "other"
)

// CheckInput holds the fields used to construct a validated Check.
type CheckInput struct {
	ID          string
	Name        string
	Kind        CheckKind
	Attempt     AttemptResult
	Reported    string
	ResultText  string
	Text        string
	Who         string
	SourceID    int64
	RunID       int64
	StartedAt   time.Time
	CompletedAt time.Time
	CreatedAt   time.Time
	URL         string
}

// Check is an immutable check attempt reported on a commit.
type Check struct {
	data CheckInput
}

// NewCheck validates in and returns a Check.
func NewCheck(in CheckInput) (Check, error) {
	switch {
	case in.Kind != CheckKindUnknown && in.Kind != CheckRun &&
		in.Kind != CheckStatus:
		return Check{}, fmt.Errorf(
			"%w: unknown check kind %q", ErrPullRequest, in.Kind,
		)
	case !validAttempt(in.Attempt):
		return Check{}, fmt.Errorf(
			"%w: unknown check attempt %q", ErrPullRequest, in.Attempt,
		)
	case in.SourceID < 0:
		return Check{}, fmt.Errorf(
			"%w: check source ID %d must not be negative",
			ErrPullRequest, in.SourceID,
		)
	case in.RunID < 0:
		return Check{}, fmt.Errorf(
			"%w: check run ID %d must not be negative",
			ErrPullRequest, in.RunID,
		)
	}
	return Check{data: in}, nil
}

func validAttempt(a AttemptResult) bool {
	switch a {
	case AttemptUnknown, AttemptPending, AttemptPassed, AttemptFailed,
		AttemptOther:
		return true
	default:
		return false
	}
}

func cloneCommits(in []Commit) []Commit {
	if in == nil {
		return nil
	}
	out := make([]Commit, len(in))
	for i, c := range in {
		d := c.data
		d.Checks = cloneChecks(d.Checks)
		out[i] = Commit{data: d}
	}
	return out
}

func cloneChecks(in []Check) []Check {
	return slices.Clone(in)
}

// ID returns the check attempt's ID.
func (c Check) ID() string { return c.data.ID }

// Name returns the check name.
func (c Check) Name() string { return c.data.Name }

// Kind returns whether the check is a run or a commit status.
func (c Check) Kind() CheckKind { return c.data.Kind }

// Attempt returns the vendor-neutral attempt status.
func (c Check) Attempt() AttemptResult { return c.data.Attempt }

// Reported returns the raw reported result text for completed checks.
func (c Check) Reported() string { return c.data.Reported }

// ResultText returns the lower-case outcome word.
func (c Check) ResultText() string { return c.data.ResultText }

// Text returns the human-readable check summary.
func (c Check) Text() string { return c.data.Text }

// Who returns the actor or app that reported the check.
func (c Check) Who() string { return c.data.Who }

// SourceID returns the source app ID, or 0 when absent.
func (c Check) SourceID() int64 { return c.data.SourceID }

// RunID returns the check run database ID, or 0 when absent.
func (c Check) RunID() int64 { return c.data.RunID }

// StartedAt returns when the check started.
func (c Check) StartedAt() time.Time { return c.data.StartedAt }

// CompletedAt returns when the check completed.
func (c Check) CompletedAt() time.Time { return c.data.CompletedAt }

// CreatedAt returns when the check was created.
func (c Check) CreatedAt() time.Time { return c.data.CreatedAt }

// URL returns the check link.
func (c Check) URL() string { return c.data.URL }

// IsZero reports whether c is the zero value.
func (c Check) IsZero() bool {
	return c.data == (CheckInput{})
}

// CommitInput holds the fields used to construct a validated Commit.
type CommitInput struct {
	SHA         string
	URL         string
	Headline    string
	CommittedAt time.Time
	AuthorLogin string
	AuthorName  string
	Checks      []Check
}

// Commit is an immutable commit of a pull request, with its checks.
type Commit struct {
	data CommitInput
}

// NewCommit returns a Commit with Checks cloned.
func NewCommit(in CommitInput) (Commit, error) {
	in.Checks = cloneChecks(in.Checks)
	return Commit{data: in}, nil
}

// SHA returns the commit hash.
func (c Commit) SHA() string { return c.data.SHA }

// URL returns the commit link.
func (c Commit) URL() string { return c.data.URL }

// Headline returns the first line of the commit message.
func (c Commit) Headline() string { return c.data.Headline }

// CommittedAt returns when the commit was committed.
func (c Commit) CommittedAt() time.Time { return c.data.CommittedAt }

// AuthorLogin returns the commit author's login, or "".
func (c Commit) AuthorLogin() string { return c.data.AuthorLogin }

// AuthorName returns the commit author's name.
func (c Commit) AuthorName() string { return c.data.AuthorName }

// Checks returns a copy of the commit's checks.
func (c Commit) Checks() []Check { return cloneChecks(c.data.Checks) }

// IsZero reports whether c is the zero value.
func (c Commit) IsZero() bool {
	return c.data.SHA == "" && c.data.URL == "" && c.data.Headline == "" &&
		c.data.CommittedAt.IsZero() && c.data.AuthorLogin == "" &&
		c.data.AuthorName == "" && len(c.data.Checks) == 0
}
