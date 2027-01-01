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
		results = append(results, requiredOutcome(req.Name, matched))
	}
	return results
}

func headChecks(p PullRequest) []Check {
	if len(p.Commits) == 0 {
		return nil
	}
	commit := p.Commits[len(p.Commits)-1]
	if commit.SHA != p.Head {
		return nil
	}
	return commit.Checks
}

func matchesRequired(req RequiredCheck, c Check) bool {
	if c.Kind == CheckRun {
		return c.Name == req.Name &&
			(req.SourceID == 0 || c.SourceID == req.SourceID)
	}
	return c.Kind == CheckStatus && c.Name != "" &&
		c.Name == req.Name && req.SourceID == 0
}

func requiredOutcome(name string, matched []Check) RequiredCheckOutcome {
	switch {
	case len(matched) == 0:
		return RequiredCheckOutcome{Name: name, Outcome: CheckMissing}
	case !allChecksFinished(matched):
		return RequiredCheckOutcome{Name: name, Outcome: CheckRunning}
	}
	latest, ok := latestCheck(matched)
	if !ok {
		all, allOrFailed := true, true
		for _, c := range matched {
			all = all && c.Attempt == AttemptPassed
			allOrFailed = allOrFailed &&
				(c.Attempt == AttemptPassed || c.Attempt == AttemptFailed)
		}
		return RequiredCheckOutcome{
			Name: name, Outcome: CheckUnclear,
			AllPassed: all, AllPassedOrFailed: allOrFailed,
		}
	}
	switch latest.Attempt {
	case AttemptPassed:
		return RequiredCheckOutcome{Name: name, Outcome: CheckPassed}
	case AttemptFailed:
		return RequiredCheckOutcome{Name: name, Outcome: CheckFailed}
	default:
		return RequiredCheckOutcome{
			Name: name, Outcome: CheckFinished, Text: latest.ResultText,
		}
	}
}

func allChecksFinished(checks []Check) bool {
	for _, c := range checks {
		if c.Attempt == AttemptUnknown || c.Attempt == AttemptPending {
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
	bothIDs := a.Kind == CheckRun && b.Kind == CheckRun &&
		a.RunID > 0 && b.RunID > 0 && a.RunID != b.RunID
	if !ta.IsZero() && !tb.IsZero() && !ta.Equal(tb) {
		order := ta.Compare(tb)
		if bothIDs && cmp.Compare(a.RunID, b.RunID) != order {
			return 0, false
		}
		return order, true
	}
	if bothIDs {
		return cmp.Compare(a.RunID, b.RunID), true
	}
	return 0, false
}

func checkFinishedAt(c Check) time.Time {
	switch {
	case c.Kind != CheckRun:
		return c.CreatedAt
	case !c.CompletedAt.IsZero():
		return c.CompletedAt
	case !c.StartedAt.IsZero():
		return c.StartedAt
	default:
		return c.CreatedAt
	}
}
