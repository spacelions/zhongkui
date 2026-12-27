package workflow

import (
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/report"
)

func TestEvaluateChecks(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	// Known empty required list is satisfied.
	if res := EvaluateChecks(nil, nil); !res.Passed || res.Waiting {
		t.Fatalf("empty required = %+v, want Passed", res)
	}

	// All passing conclusions (success, skipped, neutral), Protected files
	// failing yet allowed, plain status allowed when AppID=0, unrelated
	// failing checks ignored.
	required := []RequiredCheck{
		{Name: "Lint", AppID: 15368},
		{Name: "Security", AppID: 15368},
		{Name: "Tests", AppID: 15368},
		{Name: report.ProtectedCheckName, AppID: 6324361},
		{Name: "AnyStatus", AppID: 0},
	}
	attempts := []CheckAttempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Security", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SKIPPED", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Tests", AppID: 15368,
			Status: "COMPLETED", Conclusion: "NEUTRAL", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: report.ProtectedCheckName, AppID: 6324361,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: t1,
		},
		{
			Kind: CheckStatus, Name: "AnyStatus",
			State: "SUCCESS", CreatedAt: t1,
		},
		{
			Kind: CheckRun, Name: "UnrelatedCheck", AppID: 999,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: t2,
		},
	}
	if res := EvaluateChecks(required, attempts); !res.Passed {
		t.Fatalf("valid passing set = %+v, want Passed", res)
	}
}

func TestEvaluateChecksAppMatchingAndProtectedException(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	// Plain commit status CANNOT satisfy an app-specific required check.
	req := []RequiredCheck{{Name: "Lint", AppID: 15368}}
	statusOnly := []CheckAttempt{{
		Kind: CheckStatus, Name: "Lint", AppID: 15368,
		State: "SUCCESS", CreatedAt: t1,
	}}
	if res := EvaluateChecks(req, statusOnly); res.Passed || !res.Waiting {
		t.Fatalf("status context for app check = %+v, want Waiting", res)
	}

	// Wrong app ID CANNOT satisfy an app-specific required check.
	wrongApp := []CheckAttempt{{
		Kind: CheckRun, Name: "Lint", AppID: 99999,
		Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
	}}
	if res := EvaluateChecks(req, wrongApp); res.Passed || !res.Waiting {
		t.Fatalf("wrong app = %+v, want Waiting", res)
	}

	// Protected files MUST finish (queued/in_progress waits).
	protReq := []RequiredCheck{{Name: report.ProtectedCheckName, AppID: 6324361}}
	protRunning := []CheckAttempt{{
		Kind: CheckRun, Name: report.ProtectedCheckName, AppID: 6324361,
		Status: "IN_PROGRESS", StartedAt: t1,
	}}
	if res := EvaluateChecks(protReq, protRunning); res.Passed || !res.Waiting {
		t.Fatalf("running protected check = %+v, want Waiting", res)
	}

	// Protected files cancelled/no conclusion still waits.
	protCancelled := []CheckAttempt{{
		Kind: CheckRun, Name: report.ProtectedCheckName, AppID: 6324361,
		Status: "COMPLETED", Conclusion: "CANCELLED", CompletedAt: t1,
	}}
	if res := EvaluateChecks(protReq, protCancelled); res.Passed ||
		!strings.Contains(res.Reason, "cancelled") {
		t.Fatalf("cancelled protected check = %+v, want Waiting", res)
	}

	// Protected files status context failing passes when AppID == 0.
	protAny := []RequiredCheck{{Name: report.ProtectedCheckName}}
	protStatusFail := []CheckAttempt{{
		Kind: CheckStatus, Name: report.ProtectedCheckName,
		State: "FAILURE", CreatedAt: t1,
	}}
	if res := EvaluateChecks(protAny, protStatusFail); !res.Passed {
		t.Fatalf("status failure on Protected files = %+v, want Passed", res)
	}
}

func TestEvaluateChecksRerunsOrderingAndFailures(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	req := []RequiredCheck{{Name: "Lint", AppID: 15368}}

	// Queued rerun blocks an older success.
	queuedRerun := []CheckAttempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "QUEUED",
		},
	}
	if res := EvaluateChecks(req, queuedRerun); res.Passed ||
		!strings.Contains(res.Reason, "to finish") {
		t.Fatalf("queued rerun = %+v, want Waiting", res)
	}

	// Pending commit status blocks older success.
	anyReq := []RequiredCheck{{Name: "ci/build"}}
	pendingStatus := []CheckAttempt{
		{Kind: CheckStatus, Name: "ci/build", State: "SUCCESS", CreatedAt: t1},
		{Kind: CheckStatus, Name: "ci/build", State: "PENDING", CreatedAt: t2},
	}
	if res := EvaluateChecks(anyReq, pendingStatus); res.Passed || !res.Waiting {
		t.Fatalf("pending status = %+v, want Waiting", res)
	}

	// Latest matching attempt wins (older failure, newer success -> passes).
	newerPass := []CheckAttempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t2,
		},
	}
	if res := EvaluateChecks(req, newerPass); !res.Passed {
		t.Fatalf("newer pass = %+v, want Passed", res)
	}

	// Older success, newer failure -> waits and names failure.
	newerFail := []CheckAttempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: t2,
		},
	}
	if res := EvaluateChecks(req, newerFail); res.Passed ||
		!strings.Contains(res.Reason, "failure") {
		t.Fatalf("newer fail = %+v, want Waiting(failure)", res)
	}

	// Equal timestamps broken by DatabaseID.
	sameTimeByID := []CheckAttempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 100,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 101,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
		},
	}
	if res := EvaluateChecks(req, sameTimeByID); !res.Passed {
		t.Fatalf("DatabaseID tie-break = %+v, want Passed", res)
	}

	// Ambiguous order: equal timestamps without DatabaseID waits.
	ambiguousSameTime := []CheckAttempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "FAILURE", StartedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", StartedAt: t1,
		},
	}
	if res := EvaluateChecks(req, ambiguousSameTime); res.Passed ||
		!strings.Contains(res.Reason, "ambiguous") {
		t.Fatalf("ambiguous same time = %+v, want Waiting(ambiguous)", res)
	}

	// Ambiguous order: time and DatabaseID disagree with mixed outcomes waits.
	disagreeOrder := []CheckAttempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 200,
			Status: "COMPLETED", Conclusion: "FAILURE", CreatedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 100,
			Status: "COMPLETED", Conclusion: "SUCCESS", CreatedAt: t2,
		},
	}
	if res := EvaluateChecks(req, disagreeOrder); res.Passed ||
		!strings.Contains(res.Reason, "ambiguous") {
		t.Fatalf("disagreeing order = %+v, want Waiting(ambiguous)", res)
	}

	// Conflicting DatabaseID/timestamp when every finished attempt passed
	// (for example push + pull_request workflows) passes.
	allPassingCrossed := []CheckAttempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 200,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 100,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t2,
		},
	}
	if res := EvaluateChecks(req, allPassingCrossed); !res.Passed {
		t.Fatalf("all-passing crossed order = %+v, want Passed", res)
	}

	// Completed check run with empty conclusion waits with "no conclusion".
	noConclusion := []CheckAttempt{{
		Kind: CheckRun, Name: "Lint", AppID: 15368,
		Status: "COMPLETED", CompletedAt: t1,
	}}
	if res := EvaluateChecks(req, noConclusion); res.Passed ||
		!strings.Contains(res.Reason, "no conclusion") {
		t.Fatalf("no conclusion = %+v, want Waiting(no conclusion)", res)
	}

	// Failed commit status waits with state text.
	failedStatus := []CheckAttempt{{
		Kind: CheckStatus, Name: "ci/build", State: "ERROR", CreatedAt: t1,
	}}
	if res := EvaluateChecks(anyReq, failedStatus); res.Passed ||
		!strings.Contains(res.Reason, "error") {
		t.Fatalf("failed status = %+v, want Waiting(error)", res)
	}

	// Multiple finished commit statuses: latest CreatedAt wins; tie waits.
	statusRerun := []CheckAttempt{
		{Kind: CheckStatus, Name: "ci/build", State: "FAILURE", CreatedAt: t1},
		{Kind: CheckStatus, Name: "ci/build", State: "SUCCESS", CreatedAt: t2},
	}
	if res := EvaluateChecks(anyReq, statusRerun); !res.Passed {
		t.Fatalf("newer passing status = %+v, want Passed", res)
	}
	statusTie := []CheckAttempt{
		{Kind: CheckStatus, Name: "ci/build", State: "FAILURE", CreatedAt: t1},
		{Kind: CheckStatus, Name: "ci/build", State: "SUCCESS", CreatedAt: t1},
	}
	if res := EvaluateChecks(anyReq, statusTie); res.Passed ||
		!strings.Contains(res.Reason, "ambiguous") {
		t.Fatalf("tied status = %+v, want Waiting(ambiguous)", res)
	}
}
