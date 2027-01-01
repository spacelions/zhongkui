package forge

import (
	"fmt"
	"strings"
)

// CheckOutcome is how a check that main requires stands on a pull request's
// latest commit, as the remote service reports it.
type CheckOutcome string

// The outcomes of a required check.
const (
	// CheckMissing: no run or status of it; CheckRunning: one is queued or
	// running.
	CheckMissing CheckOutcome = "missing"
	CheckRunning CheckOutcome = "running"
	// CheckPassed: the latest one passed; CheckFailed: it failed;
	// CheckFinished: it ended otherwise, as Text says.
	CheckPassed   CheckOutcome = "passed"
	CheckFailed   CheckOutcome = "failed"
	CheckFinished CheckOutcome = "finished"
	// CheckUnclear: no one of them is clearly the latest.
	CheckUnclear CheckOutcome = "unclear"
)

// RequiredCheck names one check that a repository's main branch requires.
type RequiredCheck struct {
	Name     string
	SourceID int64
}

// Validate checks r's invariants.
func (r RequiredCheck) Validate() error {
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("%w: blank required check name", ErrPullRequest)
	}
	if r.SourceID < 0 {
		return fmt.Errorf(
			"%w: required check source ID %d must not be negative",
			ErrPullRequest, r.SourceID,
		)
	}
	return nil
}

// RequiredCheckOutcome is how one check that main requires stands.
type RequiredCheckOutcome struct {
	Name              string
	Outcome           CheckOutcome
	Text              string
	AllPassed         bool
	AllPassedOrFailed bool
}

// Validate checks r's invariants.
func (r RequiredCheckOutcome) Validate() error {
	if strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf(
			"%w: blank required check outcome name", ErrPullRequest,
		)
	}
	switch r.Outcome {
	case CheckMissing, CheckRunning, CheckPassed, CheckFailed, CheckFinished,
		CheckUnclear:
	default:
		return fmt.Errorf(
			"%w: unknown required check outcome %q", ErrPullRequest, r.Outcome,
		)
	}
	return nil
}

// CheckResult is how a check on a commit ended, as zk writes it back.
type CheckResult struct {
	Name    string
	HeadSHA string
	Passed  bool
	Title   string
	Summary string
}
