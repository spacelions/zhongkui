// required.go decides whether a pull request's latest commit has passed every
// check that main requires, from how the forge says each one stands:
// zk's own rule is that every one must pass, and that the Protected files
// check may end in failure.

package pullrequest

import (
	"fmt"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/report"
)

// RequiredCheckResult is the evaluation of main's required checks on a head.
type RequiredCheckResult struct {
	Passed bool
	Reason string
}

// EvaluateRequiredChecks passes when every check in checks passed, the
// Protected files check also when it failed, and otherwise says why not by
// the first one that did not. A known empty set is satisfied.
func EvaluateRequiredChecks(
	checks []forge.RequiredCheckOutcome,
) RequiredCheckResult {
	for _, c := range checks {
		protected := c.Name() == report.ProtectedCheckName
		reason := ""
		switch c.Outcome() {
		case forge.CheckPassed:
		case forge.CheckFailed:
			if !protected {
				reason = fmt.Sprintf(
					"required check %q finished with failure", c.Name(),
				)
			}
		case forge.CheckUnclear:
			if !c.AllPassed() && (!protected || !c.AllPassedOrFailed()) {
				reason = fmt.Sprintf(
					"required check %q has ambiguous attempt order", c.Name(),
				)
			}
		case forge.CheckMissing:
			reason = fmt.Sprintf("waiting for required check %q", c.Name())
		case forge.CheckRunning:
			reason = fmt.Sprintf(
				"waiting for required check %q to finish", c.Name(),
			)
		default:
			reason = fmt.Sprintf(
				"required check %q finished with %s", c.Name(), c.Text(),
			)
		}
		if reason != "" {
			return RequiredCheckResult{Reason: reason}
		}
	}
	return RequiredCheckResult{Passed: true}
}
