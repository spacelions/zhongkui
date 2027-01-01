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
	name     string
	sourceID int64
}

// NewRequiredCheck validates name and sourceID and returns a RequiredCheck.
func NewRequiredCheck(name string, sourceID int64) (RequiredCheck, error) {
	if strings.TrimSpace(name) == "" {
		return RequiredCheck{}, fmt.Errorf(
			"%w: required check name is empty", ErrPullRequest,
		)
	}
	if sourceID < 0 {
		return RequiredCheck{}, fmt.Errorf(
			"%w: required check source ID %d must not be negative",
			ErrPullRequest, sourceID,
		)
	}
	return RequiredCheck{name: name, sourceID: sourceID}, nil
}

// Name returns the required check's name.
func (r RequiredCheck) Name() string { return r.name }

// SourceID returns the required source ID, or 0 when unrestricted.
func (r RequiredCheck) SourceID() int64 { return r.sourceID }

// IsZero reports whether r is the zero value.
func (r RequiredCheck) IsZero() bool { return r.name == "" && r.sourceID == 0 }

// RequiredCheckOutcome is how one check that main requires stands.
type RequiredCheckOutcome struct {
	name              string
	outcome           CheckOutcome
	text              string
	allPassed         bool
	allPassedOrFailed bool
}

// NewRequiredCheckOutcome validates name and outcome and returns a
// RequiredCheckOutcome. allPassed && !allPassedOrFailed is permitted for
// caller test compatibility.
func NewRequiredCheckOutcome(
	name string, outcome CheckOutcome, text string,
	allPassed, allPassedOrFailed bool,
) (RequiredCheckOutcome, error) {
	if strings.TrimSpace(name) == "" {
		return RequiredCheckOutcome{}, fmt.Errorf(
			"%w: required check outcome name is empty", ErrPullRequest,
		)
	}
	if !validOutcome(outcome) {
		return RequiredCheckOutcome{}, fmt.Errorf(
			"%w: unknown required check outcome %q", ErrPullRequest, outcome,
		)
	}
	return RequiredCheckOutcome{
		name: name, outcome: outcome, text: text,
		allPassed: allPassed, allPassedOrFailed: allPassedOrFailed,
	}, nil
}

func validOutcome(o CheckOutcome) bool {
	switch o {
	case CheckMissing, CheckRunning, CheckPassed, CheckFailed,
		CheckFinished, CheckUnclear:
		return true
	default:
		return false
	}
}

// Name returns the required check's name.
func (r RequiredCheckOutcome) Name() string { return r.name }

// Outcome returns how the required check stands.
func (r RequiredCheckOutcome) Outcome() CheckOutcome { return r.outcome }

// Text returns the outcome detail word for finished checks.
func (r RequiredCheckOutcome) Text() string { return r.text }

// AllPassed reports whether every unclear attempt passed.
func (r RequiredCheckOutcome) AllPassed() bool { return r.allPassed }

// AllPassedOrFailed reports whether every unclear attempt passed or failed.
func (r RequiredCheckOutcome) AllPassedOrFailed() bool {
	return r.allPassedOrFailed
}

// IsZero reports whether r is the zero value.
func (r RequiredCheckOutcome) IsZero() bool {
	return r == (RequiredCheckOutcome{})
}

// CheckResult is how a check on a commit ended, as zk writes it back.
type CheckResult struct {
	name    string
	headSHA string
	passed  bool
	title   string
	summary string
}

// NewCheckResult returns a CheckResult holding the check's outcome and output.
func NewCheckResult(
	name, headSHA string, passed bool, title, summary string,
) CheckResult {
	return CheckResult{
		name: name, headSHA: headSHA, passed: passed,
		title: title, summary: summary,
	}
}

// Name returns the check run's name.
func (r CheckResult) Name() string { return r.name }

// HeadSHA returns the commit SHA that the check result targets.
func (r CheckResult) HeadSHA() string { return r.headSHA }

// Passed reports whether the check succeeded.
func (r CheckResult) Passed() bool { return r.passed }

// Title returns the check result's title.
func (r CheckResult) Title() string { return r.title }

// Summary returns the check result's summary text.
func (r CheckResult) Summary() string { return r.summary }

// IsZero reports whether r is the zero value.
func (r CheckResult) IsZero() bool { return r == (CheckResult{}) }
