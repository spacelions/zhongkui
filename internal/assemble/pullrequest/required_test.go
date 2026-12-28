package pullrequest

import (
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/report"
)

// TestEvaluateRequiredChecks checks zk's rule over how each required check
// stands: every one must pass, the Protected files check may fail, and the
// first one that does not pass says why.
func TestEvaluateRequiredChecks(t *testing.T) {
	protected := report.ProtectedCheckName
	for _, c := range []struct {
		name   string
		checks []github.RequiredCheckOutcome
		reason string
	}{
		{"none required", nil, ""},
		{"all passed", []github.RequiredCheckOutcome{
			{Name: "Lint", Outcome: github.CheckPassed},
			{Name: protected, Outcome: github.CheckFailed},
			{Name: "Tests", Outcome: github.CheckUnclear, AllPassed: true},
			{
				Name: protected, Outcome: github.CheckUnclear,
				AllPassedOrFailed: true,
			},
		}, ""},
		{"failed", []github.RequiredCheckOutcome{
			{Name: "Lint", Outcome: github.CheckFailed},
		}, `required check "Lint" finished with failure`},
		{"unclear with a failure", []github.RequiredCheckOutcome{
			{Name: "Lint", Outcome: github.CheckUnclear, AllPassedOrFailed: true},
		}, `required check "Lint" has ambiguous attempt order`},
		{"unclear with a cancelled one", []github.RequiredCheckOutcome{
			{Name: protected, Outcome: github.CheckUnclear},
		}, `required check "Protected files" has ambiguous attempt order`},
		{"missing", []github.RequiredCheckOutcome{
			{Name: "Lint", Outcome: github.CheckMissing},
		}, `waiting for required check "Lint"`},
		{"running", []github.RequiredCheckOutcome{
			{Name: "Lint", Outcome: github.CheckRunning},
		}, `waiting for required check "Lint" to finish`},
		{"finished otherwise", []github.RequiredCheckOutcome{
			{Name: protected, Outcome: github.CheckFinished, Text: "cancelled"},
		}, `required check "Protected files" finished with cancelled`},
		{"the first that does not pass", []github.RequiredCheckOutcome{
			{Name: "Lint", Outcome: github.CheckPassed},
			{Name: "Tests", Outcome: github.CheckRunning},
			{Name: "Build", Outcome: github.CheckMissing},
		}, `waiting for required check "Tests" to finish`},
	} {
		res := EvaluateRequiredChecks(c.checks)
		if res.Passed != (c.reason == "") || res.Reason != c.reason {
			t.Errorf("%s: %+v, want reason %q", c.name, res, c.reason)
		}
		if strings.Contains(res.Reason, "%!") {
			t.Errorf("%s: %q", c.name, res.Reason)
		}
	}
}
