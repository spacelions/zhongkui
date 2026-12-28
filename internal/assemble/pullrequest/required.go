// required.go decides whether a pull request's latest commit has passed every
// check that main requires, from how the GitHub part says each one stands:
// zk's own rule is that every one must pass, and that the Protected files
// check may end in failure.

package pullrequest

import (
	"fmt"

	"github.com/spacelions/zhongkui/internal/github"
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
	checks []github.RequiredCheckOutcome,
) RequiredCheckResult {
	for _, c := range checks {
		protected := c.Name == report.ProtectedCheckName
		reason := ""
		switch c.Outcome {
		case github.CheckPassed:
		case github.CheckFailed:
			if !protected {
				reason = fmt.Sprintf(
					"required check %q finished with failure", c.Name,
				)
			}
		case github.CheckUnclear:
			if !c.AllPassed && (!protected || !c.AllPassedOrFailed) {
				reason = fmt.Sprintf(
					"required check %q has ambiguous attempt order", c.Name,
				)
			}
		case github.CheckMissing:
			reason = fmt.Sprintf("waiting for required check %q", c.Name)
		case github.CheckRunning:
			reason = fmt.Sprintf(
				"waiting for required check %q to finish", c.Name,
			)
		default:
			reason = fmt.Sprintf(
				"required check %q finished with %s", c.Name, c.Text,
			)
		}
		if reason != "" {
			return RequiredCheckResult{Reason: reason}
		}
	}
	return RequiredCheckResult{Passed: true}
}
