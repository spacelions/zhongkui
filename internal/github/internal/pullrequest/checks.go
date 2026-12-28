// Package pullrequest reads, in GitHub's words, how each check that main
// requires stands on a pull request's latest commit: which runs and statuses
// match it, which of them is the latest, and how that one ended.
package pullrequest

import (
	"cmp"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/github/internal/client"
)

// Outcome is how a required check stands, as GitHub reports it.
type Outcome string

// The outcomes of a required check.
const (
	// Missing: no run or status of it; Running: one is queued or running.
	Missing Outcome = "missing"
	Running Outcome = "running"
	// Passed: the latest one passed; Failed: it ended in FAILURE; Finished:
	// it ended otherwise, as the result's Text says.
	Passed   Outcome = "passed"
	Failed   Outcome = "failed"
	Finished Outcome = "finished"
	// Unclear: no one of them is clearly the latest.
	Unclear Outcome = "unclear"
)

// Result is how one required check stands.
type Result struct {
	Name    string
	Outcome Outcome
	// Text is GitHub's outcome of the latest one, for Finished.
	Text string
	// AllPassed and AllPassedOrFailed say, for Unclear, whether every one
	// passed, or every one passed or ended in FAILURE.
	AllPassed, AllPassedOrFailed bool
}

// Required returns how each check of required stands on p's latest commit,
// in required's order. A check that names an app is met only by that app's
// runs; one that names none, by any run or status of its name.
func Required(p client.PullRequest, required []client.RequiredCheck) []Result {
	checks := headChecks(p)
	results := make([]Result, 0, len(required))
	for _, req := range required {
		var matched []client.Check
		for _, c := range checks {
			if matches(req, c) {
				matched = append(matched, c)
			}
		}
		results = append(results, result(req.Name, matched))
	}
	return results
}

// headChecks returns the runs and statuses of p's latest commit, none when
// that commit is not its head.
func headChecks(p client.PullRequest) []client.Check {
	nodes := p.Commits.Nodes
	if len(nodes) == 0 {
		return nil
	}
	commit := nodes[len(nodes)-1].Commit
	if commit.StatusCheckRollup == nil ||
		(commit.OID != "" && p.HeadRefOID != "" && commit.OID != p.HeadRefOID) {
		return nil
	}
	return commit.StatusCheckRollup.Contexts.Nodes
}

// isRun says whether c is a check run, which has a name, and not a commit
// status, which has a context.
func isRun(c client.Check) bool { return c.Name != "" }

// matches says whether c counts for req.
func matches(req client.RequiredCheck, c client.Check) bool {
	if isRun(c) {
		return c.Name == req.Name &&
			(req.AppID == 0 || c.CheckSuite.App.DatabaseID == req.AppID)
	}
	return c.Context != "" && c.Context == req.Name && req.AppID == 0
}

// result returns how the check name stands, from its matched runs and
// statuses.
func result(name string, matched []client.Check) Result {
	switch {
	case len(matched) == 0:
		return Result{Name: name, Outcome: Missing}
	case !allFinished(matched):
		return Result{Name: name, Outcome: Running}
	}
	latest, ok := latestOf(matched)
	if !ok {
		all, allOrFailed := true, true
		for _, c := range matched {
			all = all && passed(c)
			allOrFailed = allOrFailed && (passed(c) || failed(c))
		}
		return Result{
			Name: name, Outcome: Unclear,
			AllPassed: all, AllPassedOrFailed: allOrFailed,
		}
	}
	switch {
	case passed(latest):
		return Result{Name: name, Outcome: Passed}
	case failed(latest):
		return Result{Name: name, Outcome: Failed}
	default:
		return Result{Name: name, Outcome: Finished, Text: outcomeText(latest)}
	}
}

// allFinished says whether no run is queued or running and no status is
// pending.
func allFinished(checks []client.Check) bool {
	for _, c := range checks {
		if isRun(c) && !strings.EqualFold(c.Status, "COMPLETED") {
			return false
		}
		state := strings.ToUpper(c.State)
		if !isRun(c) && (state == "" || state == "PENDING" ||
			state == "EXPECTED") {
			return false
		}
	}
	return true
}

// latestOf returns the one of checks that finished after all the others,
// and whether one did.
func latestOf(checks []client.Check) (client.Check, bool) {
	best := 0
	for i := 1; i < len(checks); i++ {
		if order, ok := compareFinished(checks[i], checks[best]); ok &&
			order > 0 {
			best = i
		}
	}
	for i := range checks {
		if i == best {
			continue
		}
		if order, ok := compareFinished(checks[best], checks[i]); !ok ||
			order <= 0 {
			return client.Check{}, false
		}
	}
	return checks[best], true
}

// compareFinished orders a and b by when they finished, then by the run's
// ID, and says whether they can be ordered.
func compareFinished(a, b client.Check) (int, bool) {
	ta, tb := finishedAt(a), finishedAt(b)
	bothIDs := isRun(a) && isRun(b) &&
		a.DatabaseID > 0 && b.DatabaseID > 0 && a.DatabaseID != b.DatabaseID
	if !ta.IsZero() && !tb.IsZero() && !ta.Equal(tb) {
		order := ta.Compare(tb)
		if bothIDs && cmp.Compare(a.DatabaseID, b.DatabaseID) != order {
			return 0, false
		}
		return order, true
	}
	if bothIDs {
		return cmp.Compare(a.DatabaseID, b.DatabaseID), true
	}
	return 0, false
}

// finishedAt is when c finished, or as near as GitHub says.
func finishedAt(c client.Check) time.Time {
	switch {
	case !isRun(c):
		return c.CreatedAt
	case !c.CompletedAt.IsZero():
		return c.CompletedAt
	case !c.StartedAt.IsZero():
		return c.StartedAt
	default:
		return c.CreatedAt
	}
}

// passed says whether c passed.
func passed(c client.Check) bool {
	if !isRun(c) {
		return strings.EqualFold(c.State, "SUCCESS")
	}
	switch strings.ToUpper(c.Conclusion) {
	case "SUCCESS", "SKIPPED", "NEUTRAL":
		return true
	default:
		return false
	}
}

// failed says whether c ended in FAILURE.
func failed(c client.Check) bool {
	if !isRun(c) {
		return strings.EqualFold(c.State, "FAILURE")
	}
	return strings.EqualFold(c.Conclusion, "FAILURE")
}

// outcomeText is how c ended, in GitHub's word.
func outcomeText(c client.Check) string {
	if !isRun(c) {
		return strings.ToLower(c.State)
	}
	return cmp.Or(strings.ToLower(c.Conclusion), "no conclusion")
}
