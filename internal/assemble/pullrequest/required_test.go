package pullrequest

import (
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/report"
)

// TestEvaluateRequiredChecks checks zk's rule over how each required check
// stands: every one must pass, the Protected files check may fail, and the
// first one that does not pass says why.
func TestEvaluateRequiredChecks(t *testing.T) {
	protected := report.ProtectedCheckName
	for _, c := range []struct {
		name   string
		checks []forge.RequiredCheckOutcome
		reason string
	}{
		{"none required", nil, ""},
		{"all passed", []forge.RequiredCheckOutcome{
			{Name: "Lint", Outcome: forge.CheckPassed},
			{Name: protected, Outcome: forge.CheckFailed},
			{Name: "Tests", Outcome: forge.CheckUnclear, AllPassed: true},
			{
				Name: protected, Outcome: forge.CheckUnclear,
				AllPassedOrFailed: true,
			},
		}, ""},
		{"failed", []forge.RequiredCheckOutcome{
			{Name: "Lint", Outcome: forge.CheckFailed},
		}, `required check "Lint" finished with failure`},
		{"unclear with a failure", []forge.RequiredCheckOutcome{
			{Name: "Lint", Outcome: forge.CheckUnclear, AllPassedOrFailed: true},
		}, `required check "Lint" has ambiguous attempt order`},
		{"unclear with a cancelled one", []forge.RequiredCheckOutcome{
			{Name: protected, Outcome: forge.CheckUnclear},
		}, `required check "Protected files" has ambiguous attempt order`},
		{"missing", []forge.RequiredCheckOutcome{
			{Name: "Lint", Outcome: forge.CheckMissing},
		}, `waiting for required check "Lint"`},
		{"running", []forge.RequiredCheckOutcome{
			{Name: "Lint", Outcome: forge.CheckRunning},
		}, `waiting for required check "Lint" to finish`},
		{"finished otherwise", []forge.RequiredCheckOutcome{
			{Name: protected, Outcome: forge.CheckFinished, Text: "cancelled"},
		}, `required check "Protected files" finished with cancelled`},
		{"the first that does not pass", []forge.RequiredCheckOutcome{
			{Name: "Lint", Outcome: forge.CheckPassed},
			{Name: "Tests", Outcome: forge.CheckRunning},
			{Name: "Build", Outcome: forge.CheckMissing},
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
