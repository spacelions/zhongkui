package dashboard

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"
)

// TestChecks checks which checks are printed, and in what order: of the reruns
// of one check the newest only, where a check run that has not started counts
// as the newest of all, wherever it stands in the answer. A null is no check.
func TestChecks(t *testing.T) {
	const queued = `{"name":"a","status":"QUEUED"}`
	const done = `{"name":"a","status":"COMPLETED","conclusion":"SUCCESS",` +
		`"startedAt":"2026-12-25T10:00:00Z",` +
		`"completedAt":"2026-12-25T10:05:00Z"}`
	const skipped = `{"name":"b","status":"COMPLETED",` +
		`"conclusion":"SKIPPED","completedAt":"2026-12-25T12:00:00Z"}`
	const status = `{"context":"a","state":"ERROR",` +
		`"createdAt":"2026-12-25T11:00:00Z"}`
	for _, nodes := range []string{
		queued + "," + done + ",null," + status + "," + skipped,
		skipped + "," + status + "," + done + "," + queued + ",null",
	} {
		var p PullRequest
		if err := json.Unmarshal([]byte(`{"commits":{"nodes":[{"commit":`+
			`{"statusCheckRollup":{"contexts":{"nodes":[`+nodes+
			`]}}}}]}}`), &p); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range Checks(p) {
			got = append(got, fmt.Sprintf("%s %s %v", c.Name, c.Result, c.At.Hour()))
		}
		want := []string{"a QUEUED 0", "b SKIPPED 12", "a ERROR 11"}
		if !slices.Equal(got, want) {
			t.Errorf("Checks: %q, want %q", got, want)
		}
	}
}
