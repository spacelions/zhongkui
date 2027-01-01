package forge

import "time"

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

// Check is one attempt of a check on a commit.
type Check struct {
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

// Commit is a commit of a pull request, with its checks.
type Commit struct {
	SHA         string
	URL         string
	Headline    string
	CommittedAt time.Time
	AuthorLogin string
	AuthorName  string
	Checks      []Check
}
