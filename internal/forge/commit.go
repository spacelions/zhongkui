package forge

import (
	"fmt"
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
	AttemptUnknown        AttemptResult = ""
	AttemptPending        AttemptResult = "pending"
	AttemptPassed         AttemptResult = "passed"
	AttemptSkipped        AttemptResult = "skipped"
	AttemptNeutral        AttemptResult = "neutral"
	AttemptFailed         AttemptResult = "failed"
	AttemptCancelled      AttemptResult = "cancelled"
	AttemptTimedOut       AttemptResult = "timed out"
	AttemptActionRequired AttemptResult = "action required"
	AttemptStale          AttemptResult = "stale"
	AttemptStartupFailure AttemptResult = "startup failure"
	AttemptError          AttemptResult = "error"
	AttemptUnclear        AttemptResult = "unclear"
)

// Check is one attempt of a check on a commit.
type Check struct {
	ID          string
	Name        string
	Kind        CheckKind
	Attempt     AttemptResult
	Who         string
	SourceID    int64
	RunID       int64
	StartedAt   time.Time
	CompletedAt time.Time
	CreatedAt   time.Time
	URL         string
}

// Validate checks c's invariants.
func (c Check) Validate() error {
	switch c.Kind {
	case CheckKindUnknown, CheckRun, CheckStatus:
	default:
		return fmt.Errorf("%w: unknown check kind %q", ErrPullRequest, c.Kind)
	}
	switch c.Attempt {
	case AttemptUnknown, AttemptPending, AttemptPassed, AttemptSkipped,
		AttemptNeutral, AttemptFailed, AttemptCancelled, AttemptTimedOut,
		AttemptActionRequired, AttemptStale, AttemptStartupFailure,
		AttemptError, AttemptUnclear:
	default:
		return fmt.Errorf(
			"%w: unknown check attempt %q", ErrPullRequest, c.Attempt,
		)
	}
	if c.SourceID < 0 {
		return fmt.Errorf(
			"%w: check source ID %d must not be negative",
			ErrPullRequest, c.SourceID,
		)
	}
	if c.RunID < 0 {
		return fmt.Errorf(
			"%w: check run ID %d must not be negative", ErrPullRequest, c.RunID,
		)
	}
	return nil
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

// Validate checks c's nested checks.
func (c Commit) Validate() error {
	for _, chk := range c.Checks {
		if err := chk.Validate(); err != nil {
			return err
		}
	}
	return nil
}
