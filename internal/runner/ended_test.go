package runner

import (
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/store"
)

func validReviewFormJSON() []byte {
	return []byte(`{
		"form": "zk review",
		"version": 1,
		"verdict": "nothing must change",
		"must_change": [],
		"earlier": [],
		"criteria": [],
		"security_review": {"needed": "no", "why": "docs and pure rules only"},
		"text": "**Round 1 review (Gemini)**\n**Nothing must change**\nAll good."
	}`)
}

func validEndedInput(t0 time.Time) EndedInput {
	return EndedInput{
		Now:             t0.Add(10 * time.Minute),
		DeadlineAt:      t0.Add(RunTimeout),
		Alive:           false,
		EndedPresent:    true,
		EndedValid:      true,
		ExitCode:        0,
		EndedAt:         t0.Add(9 * time.Minute),
		OutputPresent:   true,
		OutputValid:     true,
		VendorSucceeded: true,
		FormSpec: form.Spec{
			Form:     form.Review,
			Version:  form.Version,
			Reviewer: "Gemini",
			Round:    1,
		},
		ResultPresent: true,
		ResultBytes:   validReviewFormJSON(),
	}
}

func TestClassifyEndPriorityAndOutcomes(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)

	// Clean timely exit enters posting with parsed form.
	clean := validEndedInput(t0)
	got := ClassifyEnd(clean)
	if got.Outcome != EndPosting || got.Form == nil ||
		got.Form.Verdict != form.VerdictNothingMustChange ||
		!got.EndedAt.Equal(clean.EndedAt) {
		t.Fatalf("clean exit = %+v", got)
	}

	// Timely exit observed after the 1-hour deadline still succeeds.
	lateObserved := validEndedInput(t0)
	lateObserved.Now = t0.Add(2 * time.Hour)
	lateObserved.EndedAt = t0.Add(RunTimeout)
	if got := ClassifyEnd(lateObserved); got.Outcome != EndPosting {
		t.Fatalf("timely exit observed late = %+v", got)
	}

	// Alive within budget -> EndWatch; alive at deadline -> EndStop TimedOut.
	watch := validEndedInput(t0)
	watch.Alive = true
	if got := ClassifyEnd(watch); got.Outcome != EndWatch || got.TimedOut {
		t.Fatalf("alive within budget = %+v", got)
	}
	overtime := watch
	overtime.Now = overtime.DeadlineAt
	if got := ClassifyEnd(overtime); got.Outcome != EndStop || !got.TimedOut {
		t.Fatalf("alive at deadline = %+v", got)
	}

	// Confirmed bypass outranks cancellation, liveness and valid form.
	bypassAlive := validEndedInput(t0)
	bypassAlive.Alive = true
	bypassAlive.Cancelled = true
	bypassAlive.BypassConfirmed = true
	if got := ClassifyEnd(bypassAlive); got.Outcome != EndStop ||
		got.Reason != "confirmed gate bypass" {
		t.Fatalf("bypass alive = %+v", got)
	}
	bypassDone := validEndedInput(t0)
	bypassDone.BypassConfirmed = true
	bypassDone.BypassReason = "gate denied shell escape"
	bypassDone.EndedValid = false
	if got := ClassifyEnd(bypassDone); got.Outcome != EndFailed ||
		got.Reason != "gate denied shell escape" ||
		!got.EndedAt.Equal(bypassDone.Now) {
		t.Fatalf("bypass exited = %+v", got)
	}

	// Confirmed cancellation stops alive process and cancels exited one.
	cancelAlive := validEndedInput(t0)
	cancelAlive.Alive = true
	cancelAlive.Cancelled = true
	if got := ClassifyEnd(cancelAlive); got.Outcome != EndStop ||
		got.Reason != "run cancelled" {
		t.Fatalf("cancel alive = %+v", got)
	}
	cancelDone := validEndedInput(t0)
	cancelDone.Cancelled = true
	cancelDone.CancelReason = "head commit changed"
	if got := ClassifyEnd(cancelDone); got.Outcome != EndCancelled ||
		got.Reason != "head commit changed" ||
		!got.EndedAt.Equal(cancelDone.EndedAt) {
		t.Fatalf("cancel exited = %+v", got)
	}

	// LiveRunCount counts only running rows globally.
	if got := LiveRunCount([]store.Run{
		{State: store.RunRunning},
		{State: store.RunPosting},
		{State: store.RunCompleted},
		{State: store.RunRunning},
	}); got != 2 {
		t.Fatalf("LiveRunCount = %d, want 2", got)
	}
}

func TestClassifyEndFailureModes(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name     string
		mutate   func(*EndedInput)
		want     string
		timedOut bool
	}{
		{
			"missing exit record before deadline",
			func(in *EndedInput) { in.EndedPresent = false; in.EndedValid = false },
			"without an exit record", false,
		},
		{
			"missing exit record at deadline",
			func(in *EndedInput) {
				in.EndedPresent = false
				in.EndedValid = false
				in.Now = in.DeadlineAt
			},
			"1-hour limit", true,
		},
		{
			"invalid exit record default error",
			func(in *EndedInput) { in.EndedValid = false },
			"invalid exit record", false,
		},
		{
			"exited past deadline",
			func(in *EndedInput) { in.EndedAt = in.DeadlineAt.Add(time.Second) },
			"1-hour limit", true,
		},
		{
			"nonzero exit code",
			func(in *EndedInput) { in.ExitCode = 71 },
			"exited with code 71", false,
		},
		{
			"missing vendor output with exit zero and valid form",
			func(in *EndedInput) {
				in.OutputPresent = false
				in.OutputValid = false
				in.VendorSucceeded = false
			},
			"AI program produced no output", false,
		},
		{
			"invalid vendor output",
			func(in *EndedInput) {
				in.OutputValid = false
				in.OutputError = "corrupt output json"
			},
			"corrupt output json", false,
		},
		{
			"vendor error message",
			func(in *EndedInput) { in.VendorError = "quota exhausted" },
			"AI program error: quota exhausted", false,
		},
		{
			"non-success vendor status",
			func(in *EndedInput) {
				in.VendorSucceeded = false
				in.VendorStatus = "FAILED"
			},
			`status "FAILED"`, false,
		},
		{
			"non-success empty vendor status",
			func(in *EndedInput) {
				in.VendorSucceeded = false
				in.VendorStatus = ""
			},
			"AI program did not report success", false,
		},
		{
			"missing result form",
			func(in *EndedInput) { in.ResultPresent = false },
			"no result form", false,
		},
		{
			"blank result form",
			func(in *EndedInput) { in.ResultBytes = []byte(" \n\t ") },
			"no result form", false,
		},
		{
			"form error without result",
			func(in *EndedInput) {
				in.ResultPresent = false
				in.FormError = "reading result.json: permission denied"
			},
			"reading result.json: permission denied", false,
		},
		{
			"unreadable gate policy",
			func(in *EndedInput) {
				in.FormError = "run gate policy unreadable: gate.json missing"
			},
			"run gate policy unreadable: gate.json missing", false,
		},
		{
			"invalid result form",
			func(in *EndedInput) { in.ResultBytes = []byte(`{"bad":true}`) },
			"invalid result form:", false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := validEndedInput(t0)
			tt.mutate(&in)
			got := ClassifyEnd(in)
			if got.Outcome != EndFailed || got.TimedOut != tt.timedOut ||
				!strings.Contains(got.Reason, tt.want) {
				t.Errorf("ClassifyEnd = %+v, want failed(%v) containing %q",
					got, tt.timedOut, tt.want)
			}
		})
	}
}
