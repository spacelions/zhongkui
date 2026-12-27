// required.go decides whether a pull request's latest commit has passed every
// check that main requires. It matches each check to its GitHub App when main
// names one, waits on queued or running reruns and unclear order, and lets the
// Protected files check finish with a failure.

package assemble

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/report"
)

// RequiredCheck is one status check required on main. AppID is the GitHub App
// database ID when required from a specific app, or 0 when any source counts.
type RequiredCheck struct {
	Name  string
	AppID int64
}

// AttemptKind distinguishes a GitHub CheckRun from a plain commit status.
type AttemptKind string

const (
	// CheckRun is a GitHub Checks API run that can carry an AppID.
	CheckRun AttemptKind = "check_run"
	// CheckStatus is a plain GitHub commit status context with no AppID.
	CheckStatus AttemptKind = "status_context"
)

// Attempt is one observed check run or commit status on a PR head.
type Attempt struct {
	Kind        AttemptKind
	Name        string
	AppID       int64
	Status      string
	Conclusion  string
	State       string
	StartedAt   time.Time
	CompletedAt time.Time
	CreatedAt   time.Time
	DatabaseID  int64
}

// RequiredCheckResult is the evaluation of main's required checks on a head.
type RequiredCheckResult struct {
	Passed  bool
	Waiting bool
	Reason  string
}

// EvaluateRequiredChecks matches main's known required checks against observed
// head attempts. A known empty required set is satisfied. Unrelated attempts
// are ignored. A plain commit status never satisfies an app-specific check.
// Any queued or running matching attempt blocks an older success. The exact
// Protected files check must finish and may fail.
func EvaluateRequiredChecks(
	required []RequiredCheck, attempts []Attempt,
) RequiredCheckResult {
	for _, req := range required {
		if res := evaluateOneCheck(req, attempts); !res.Passed {
			return res
		}
	}
	return RequiredCheckResult{Passed: true}
}

func evaluateOneCheck(
	req RequiredCheck, attempts []Attempt,
) RequiredCheckResult {
	var matched []Attempt
	for _, a := range attempts {
		if matchesRequiredCheck(req, a) {
			matched = append(matched, a)
		}
	}
	if len(matched) == 0 {
		return RequiredCheckResult{
			Waiting: true,
			Reason:  fmt.Sprintf("waiting for required check %q", req.Name),
		}
	}
	for _, a := range matched {
		if !isFinishedAttempt(a) {
			return RequiredCheckResult{
				Waiting: true,
				Reason: fmt.Sprintf(
					"waiting for required check %q to finish", req.Name,
				),
			}
		}
	}
	latest, ok := latestAttempt(matched)
	if !ok {
		if allPassingAttempts(req.Name, matched) {
			return RequiredCheckResult{Passed: true}
		}
		return RequiredCheckResult{
			Waiting: true,
			Reason: fmt.Sprintf(
				"required check %q has ambiguous attempt order", req.Name,
			),
		}
	}
	if isPassingAttempt(req.Name, latest) {
		return RequiredCheckResult{Passed: true}
	}
	return RequiredCheckResult{
		Waiting: true,
		Reason: fmt.Sprintf(
			"required check %q finished with %s",
			req.Name, attemptOutcomeText(latest),
		),
	}
}

func matchesRequiredCheck(req RequiredCheck, a Attempt) bool {
	if a.Name != req.Name {
		return false
	}
	if req.AppID > 0 {
		return a.Kind == CheckRun && a.AppID == req.AppID
	}
	return a.Kind == CheckRun || a.Kind == CheckStatus
}

func isFinishedAttempt(a Attempt) bool {
	if a.Kind == CheckStatus {
		state := strings.ToUpper(a.State)
		return state != "" && state != "PENDING" && state != "EXPECTED"
	}
	return strings.EqualFold(a.Status, "COMPLETED")
}

func latestAttempt(attempts []Attempt) (Attempt, bool) {
	best := 0
	for i := 1; i < len(attempts); i++ {
		if order, ok := compareFinished(attempts[i], attempts[best]); ok &&
			order > 0 {
			best = i
		}
	}
	for i := range attempts {
		if i == best {
			continue
		}
		order, ok := compareFinished(attempts[best], attempts[i])
		if !ok || order <= 0 {
			return Attempt{}, false
		}
	}
	return attempts[best], true
}

func compareFinished(a, b Attempt) (int, bool) {
	ta, tb := attemptTime(a), attemptTime(b)
	bothIDs := a.Kind == CheckRun && b.Kind == CheckRun &&
		a.DatabaseID > 0 && b.DatabaseID > 0 && a.DatabaseID != b.DatabaseID
	if !ta.IsZero() && !tb.IsZero() && !ta.Equal(tb) {
		tc := ta.Compare(tb)
		if bothIDs && cmp.Compare(a.DatabaseID, b.DatabaseID) != tc {
			return 0, false
		}
		return tc, true
	}
	if bothIDs {
		return cmp.Compare(a.DatabaseID, b.DatabaseID), true
	}
	return 0, false
}

func attemptTime(a Attempt) time.Time {
	if a.Kind == CheckStatus {
		return a.CreatedAt
	}
	if !a.CompletedAt.IsZero() {
		return a.CompletedAt
	}
	if !a.StartedAt.IsZero() {
		return a.StartedAt
	}
	return a.CreatedAt
}

func allPassingAttempts(name string, attempts []Attempt) bool {
	return !slices.ContainsFunc(attempts, func(a Attempt) bool {
		return !isPassingAttempt(name, a)
	})
}

func isPassingAttempt(name string, a Attempt) bool {
	protected := name == report.ProtectedCheckName
	if a.Kind == CheckStatus {
		state := strings.ToUpper(a.State)
		return state == "SUCCESS" || (protected && state == "FAILURE")
	}
	switch strings.ToUpper(a.Conclusion) {
	case "SUCCESS", "SKIPPED", "NEUTRAL":
		return true
	case "FAILURE":
		return protected
	default:
		return false
	}
}

func attemptOutcomeText(a Attempt) string {
	if a.Kind == CheckStatus {
		return strings.ToLower(a.State)
	}
	if a.Conclusion == "" {
		return "no conclusion"
	}
	return strings.ToLower(a.Conclusion)
}
