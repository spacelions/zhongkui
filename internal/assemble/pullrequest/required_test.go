package pullrequest

import (
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/report"
)

func TestEvaluateRequiredChecks(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)

	if res := EvaluateRequiredChecks(nil, nil); !res.Passed || res.Reason != "" {
		t.Fatalf("empty required = %+v, want Passed", res)
	}

	required := []RequiredCheck{
		{Name: "Lint", AppID: 15368},
		{Name: "Security", AppID: 15368},
		{Name: "Tests", AppID: 15368},
		{Name: report.ProtectedCheckName, AppID: 6324361},
		{Name: "AnyStatus", AppID: 0},
	}
	attempts := []Attempt{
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
	if res := EvaluateRequiredChecks(required, attempts); !res.Passed {
		t.Fatalf("valid passing set = %+v, want Passed", res)
	}
}

func TestEvaluateRequiredChecksAppMatchingAndProtectedException(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

	req := []RequiredCheck{{Name: "Lint", AppID: 15368}}
	statusOnly := []Attempt{{
		Kind: CheckStatus, Name: "Lint", AppID: 15368,
		State: "SUCCESS", CreatedAt: t1,
	}}
	if res := EvaluateRequiredChecks(req, statusOnly); res.Passed ||
		res.Reason == "" {
		t.Fatalf("status context for app check = %+v, want Waiting", res)
	}

	wrongApp := []Attempt{{
		Kind: CheckRun, Name: "Lint", AppID: 99999,
		Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
	}}
	if res := EvaluateRequiredChecks(req, wrongApp); res.Passed ||
		res.Reason == "" {
		t.Fatalf("wrong app = %+v, want Waiting", res)
	}

	protReq := []RequiredCheck{{Name: report.ProtectedCheckName, AppID: 6324361}}
	protRunning := []Attempt{{
		Kind: CheckRun, Name: report.ProtectedCheckName, AppID: 6324361,
		Status: "IN_PROGRESS", StartedAt: t1,
	}}
	if res := EvaluateRequiredChecks(protReq, protRunning); res.Passed ||
		res.Reason == "" {
		t.Fatalf("running protected check = %+v, want Waiting", res)
	}

	protCancelled := []Attempt{{
		Kind: CheckRun, Name: report.ProtectedCheckName, AppID: 6324361,
		Status: "COMPLETED", Conclusion: "CANCELLED", CompletedAt: t1,
	}}
	if res := EvaluateRequiredChecks(protReq, protCancelled); res.Passed ||
		!strings.Contains(res.Reason, "cancelled") {
		t.Fatalf("cancelled protected check = %+v, want Waiting", res)
	}

	protAny := []RequiredCheck{{Name: report.ProtectedCheckName}}
	protStatusFail := []Attempt{{
		Kind: CheckStatus, Name: report.ProtectedCheckName,
		State: "FAILURE", CreatedAt: t1,
	}}
	if res := EvaluateRequiredChecks(protAny, protStatusFail); !res.Passed {
		t.Fatalf("status failure on Protected files = %+v, want Passed", res)
	}
}

func TestEvaluateRequiredChecksRerunsOrderingAndFailures(t *testing.T) {
	t1 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Minute)
	req := []RequiredCheck{{Name: "Lint", AppID: 15368}}

	queuedRerun := []Attempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
		},
		{Kind: CheckRun, Name: "Lint", AppID: 15368, Status: "QUEUED"},
	}
	if res := EvaluateRequiredChecks(req, queuedRerun); res.Passed ||
		!strings.Contains(res.Reason, "to finish") {
		t.Fatalf("queued rerun = %+v, want Waiting", res)
	}

	anyReq := []RequiredCheck{{Name: "ci/build"}}
	pendingStatus := []Attempt{
		{Kind: CheckStatus, Name: "ci/build", State: "SUCCESS", CreatedAt: t1},
		{Kind: CheckStatus, Name: "ci/build", State: "PENDING", CreatedAt: t2},
	}
	if res := EvaluateRequiredChecks(anyReq, pendingStatus); res.Passed ||
		res.Reason == "" {
		t.Fatalf("pending status = %+v, want Waiting", res)
	}

	newerPass := []Attempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t2,
		},
	}
	if res := EvaluateRequiredChecks(req, newerPass); !res.Passed {
		t.Fatalf("newer pass = %+v, want Passed", res)
	}

	newerFail := []Attempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: t2,
		},
	}
	if res := EvaluateRequiredChecks(req, newerFail); res.Passed ||
		!strings.Contains(res.Reason, "failure") {
		t.Fatalf("newer fail = %+v, want Waiting(failure)", res)
	}

	sameTimeByID := []Attempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 100,
			Status: "COMPLETED", Conclusion: "FAILURE", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 101,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
		},
	}
	if res := EvaluateRequiredChecks(req, sameTimeByID); !res.Passed {
		t.Fatalf("DatabaseID tie-break = %+v, want Passed", res)
	}

	ambiguousSameTime := []Attempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "FAILURE", StartedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368,
			Status: "COMPLETED", Conclusion: "SUCCESS", StartedAt: t1,
		},
	}
	if res := EvaluateRequiredChecks(req, ambiguousSameTime); res.Passed ||
		!strings.Contains(res.Reason, "ambiguous") {
		t.Fatalf("ambiguous same time = %+v, want Waiting(ambiguous)", res)
	}

	disagreeOrder := []Attempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 200,
			Status: "COMPLETED", Conclusion: "FAILURE", CreatedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 100,
			Status: "COMPLETED", Conclusion: "SUCCESS", CreatedAt: t2,
		},
	}
	if res := EvaluateRequiredChecks(req, disagreeOrder); res.Passed ||
		!strings.Contains(res.Reason, "ambiguous") {
		t.Fatalf("disagreeing order = %+v, want Waiting(ambiguous)", res)
	}

	allPassingCrossed := []Attempt{
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 200,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t1,
		},
		{
			Kind: CheckRun, Name: "Lint", AppID: 15368, DatabaseID: 100,
			Status: "COMPLETED", Conclusion: "SUCCESS", CompletedAt: t2,
		},
	}
	if res := EvaluateRequiredChecks(req, allPassingCrossed); !res.Passed {
		t.Fatalf("all-passing crossed order = %+v, want Passed", res)
	}

	noConclusion := []Attempt{{
		Kind: CheckRun, Name: "Lint", AppID: 15368,
		Status: "COMPLETED", CompletedAt: t1,
	}}
	if res := EvaluateRequiredChecks(req, noConclusion); res.Passed ||
		!strings.Contains(res.Reason, "no conclusion") {
		t.Fatalf("no conclusion = %+v, want Waiting(no conclusion)", res)
	}

	failedStatus := []Attempt{{
		Kind: CheckStatus, Name: "ci/build", State: "ERROR", CreatedAt: t1,
	}}
	if res := EvaluateRequiredChecks(anyReq, failedStatus); res.Passed ||
		!strings.Contains(res.Reason, "error") {
		t.Fatalf("failed status = %+v, want Waiting(error)", res)
	}

	statusRerun := []Attempt{
		{Kind: CheckStatus, Name: "ci/build", State: "FAILURE", CreatedAt: t1},
		{Kind: CheckStatus, Name: "ci/build", State: "SUCCESS", CreatedAt: t2},
	}
	if res := EvaluateRequiredChecks(anyReq, statusRerun); !res.Passed {
		t.Fatalf("newer passing status = %+v, want Passed", res)
	}
	statusTie := []Attempt{
		{Kind: CheckStatus, Name: "ci/build", State: "FAILURE", CreatedAt: t1},
		{Kind: CheckStatus, Name: "ci/build", State: "SUCCESS", CreatedAt: t1},
	}
	if res := EvaluateRequiredChecks(anyReq, statusTie); res.Passed ||
		!strings.Contains(res.Reason, "ambiguous") {
		t.Fatalf("tied status = %+v, want Waiting(ambiguous)", res)
	}
}
