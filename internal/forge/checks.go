package forge

import (
	"cmp"
	"fmt"
	"strings"
	"time"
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

// EvaluateRequiredChecks returns how each check in required stands on p's
// latest commit, in required's order. A check that names a source ID is met
// only by runs from that source; one with source ID 0 matches any run or
// status of its name.
func EvaluateRequiredChecks(
	p PullRequest, required []RequiredCheck,
) []RequiredCheckOutcome {
	checks := headChecks(p)
	results := make([]RequiredCheckOutcome, 0, len(required))
	for _, req := range required {
		var matched []Check
		for _, c := range checks {
			if matchesRequired(req, c) {
				matched = append(matched, c)
			}
		}
		results = append(results, requiredOutcome(req.name, matched))
	}
	return results
}

func headChecks(p PullRequest) []Check {
	commits := p.data.Commits
	if len(commits) == 0 {
		return nil
	}
	commit := commits[len(commits)-1]
	if commit.data.SHA != p.data.Head {
		return nil
	}
	return commit.data.Checks
}

func matchesRequired(req RequiredCheck, c Check) bool {
	if c.data.Kind == CheckRun {
		return c.data.Name == req.name &&
			(req.sourceID == 0 || c.data.SourceID == req.sourceID)
	}
	return c.data.Kind == CheckStatus && c.data.Name != "" &&
		c.data.Name == req.name && req.sourceID == 0
}

func requiredOutcome(name string, matched []Check) RequiredCheckOutcome {
	switch {
	case len(matched) == 0:
		return RequiredCheckOutcome{name: name, outcome: CheckMissing}
	case !allChecksFinished(matched):
		return RequiredCheckOutcome{name: name, outcome: CheckRunning}
	}
	latest, ok := latestCheck(matched)
	if !ok {
		all, allOrFailed := true, true
		for _, c := range matched {
			all = all && c.data.Attempt == AttemptPassed
			allOrFailed = allOrFailed &&
				(c.data.Attempt == AttemptPassed || c.data.Attempt == AttemptFailed)
		}
		return RequiredCheckOutcome{
			name: name, outcome: CheckUnclear,
			allPassed: all, allPassedOrFailed: allOrFailed,
		}
	}
	switch latest.data.Attempt {
	case AttemptPassed:
		return RequiredCheckOutcome{name: name, outcome: CheckPassed}
	case AttemptFailed:
		return RequiredCheckOutcome{name: name, outcome: CheckFailed}
	default:
		return RequiredCheckOutcome{
			name: name, outcome: CheckFinished, text: latest.data.ResultText,
		}
	}
}

func allChecksFinished(checks []Check) bool {
	for _, c := range checks {
		if c.data.Attempt == AttemptUnknown || c.data.Attempt == AttemptPending {
			return false
		}
	}
	return true
}

func latestCheck(checks []Check) (Check, bool) {
	best := 0
	for i := 1; i < len(checks); i++ {
		if order, ok := compareChecks(checks[i], checks[best]); ok && order > 0 {
			best = i
		}
	}
	for i := range checks {
		if i == best {
			continue
		}
		if order, ok := compareChecks(checks[best], checks[i]); !ok || order <= 0 {
			return Check{}, false
		}
	}
	return checks[best], true
}

func compareChecks(a, b Check) (int, bool) {
	ta, tb := checkFinishedAt(a), checkFinishedAt(b)
	bothIDs := a.data.Kind == CheckRun && b.data.Kind == CheckRun &&
		a.data.RunID > 0 && b.data.RunID > 0 && a.data.RunID != b.data.RunID
	if !ta.IsZero() && !tb.IsZero() && !ta.Equal(tb) {
		order := ta.Compare(tb)
		if bothIDs && cmp.Compare(a.data.RunID, b.data.RunID) != order {
			return 0, false
		}
		return order, true
	}
	if bothIDs {
		return cmp.Compare(a.data.RunID, b.data.RunID), true
	}
	return 0, false
}

func checkFinishedAt(c Check) time.Time {
	switch {
	case c.data.Kind != CheckRun:
		return c.data.CreatedAt
	case !c.data.CompletedAt.IsZero():
		return c.data.CompletedAt
	case !c.data.StartedAt.IsZero():
		return c.data.StartedAt
	default:
		return c.data.CreatedAt
	}
}
