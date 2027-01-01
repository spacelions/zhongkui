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
func mustOutcome(
	t *testing.T, name string, outcome forge.CheckOutcome, text string,
	allPassed, allPassedOrFailed bool,
) forge.RequiredCheckOutcome {
	t.Helper()
	rc, err := forge.NewRequiredCheckOutcome(
		name, outcome, text, allPassed, allPassedOrFailed,
	)
	if err != nil {
		t.Fatal(err)
	}
	return rc
}

func TestEvaluateRequiredChecks(t *testing.T) {
	protected := report.ProtectedCheckName
	for _, c := range []struct {
		name   string
		checks []forge.RequiredCheckOutcome
		reason string
	}{
		{"none required", nil, ""},
		{"all passed", []forge.RequiredCheckOutcome{
			mustOutcome(t, "Lint", forge.CheckPassed, "", false, false),
			mustOutcome(t, protected, forge.CheckFailed, "", false, false),
			mustOutcome(t, "Tests", forge.CheckUnclear, "", true, false),
			mustOutcome(t, protected, forge.CheckUnclear, "", false, true),
		}, ""},
		{"failed", []forge.RequiredCheckOutcome{
			mustOutcome(t, "Lint", forge.CheckFailed, "", false, false),
		}, `required check "Lint" finished with failure`},
		{"unclear with a failure", []forge.RequiredCheckOutcome{
			mustOutcome(t, "Lint", forge.CheckUnclear, "", false, true),
		}, `required check "Lint" has ambiguous attempt order`},
		{"unclear with a cancelled one", []forge.RequiredCheckOutcome{
			mustOutcome(t, protected, forge.CheckUnclear, "", false, false),
		}, `required check "Protected files" has ambiguous attempt order`},
		{"missing", []forge.RequiredCheckOutcome{
			mustOutcome(t, "Lint", forge.CheckMissing, "", false, false),
		}, `waiting for required check "Lint"`},
		{"running", []forge.RequiredCheckOutcome{
			mustOutcome(t, "Lint", forge.CheckRunning, "", false, false),
		}, `waiting for required check "Lint" to finish`},
		{"finished otherwise", []forge.RequiredCheckOutcome{
			mustOutcome(t, protected, forge.CheckFinished, "cancelled", false, false),
		}, `required check "Protected files" finished with cancelled`},
		{"the first that does not pass", []forge.RequiredCheckOutcome{
			mustOutcome(t, "Lint", forge.CheckPassed, "", false, false),
			mustOutcome(t, "Tests", forge.CheckRunning, "", false, false),
			mustOutcome(t, "Build", forge.CheckMissing, "", false, false),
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
