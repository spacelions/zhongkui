// Pure settlement rules for a running AI step: enforces confirmed gate bypass,
// cancellation and the one-hour limit, distinguishes a timely exit observed
// late from a timeout, checks vendor output and validates the result form.

package runner

import (
	"bytes"
	"cmp"
	"fmt"
	"time"

	"github.com/spacelions/zhongkui/internal/check/form"
)

// RunTimeout is the fixed 1-hour wall-clock limit enforced by the service.
const RunTimeout = time.Hour

// EndOutcome is the pure lifecycle classification for a running attempt.
type EndOutcome string

const (
	// EndWatch means the process is still alive within its 1-hour budget.
	EndWatch EndOutcome = "watch"
	// EndStop means the live process must be stopped before settling.
	EndStop EndOutcome = "stop"
	// EndPosting means the run exited cleanly within budget with a valid
	// result form, ready to enter posting.
	EndPosting EndOutcome = "posting"
	// EndFailed means the run failed with a visible reason.
	EndFailed EndOutcome = "failed"
	// EndCancelled means confirmed cancellation or superseded input ended the
	// run without consuming a retry attempt or advancing the work item.
	EndCancelled EndOutcome = "cancelled"
)

// EndedInput holds every pure observation needed to classify a running
// attempt.
type EndedInput struct {
	Now, DeadlineAt            time.Time
	Alive                      bool
	Cancelled                  bool
	CancelReason               string
	EndedPresent, EndedValid   bool
	EndedError                 string
	ExitCode                   int
	EndedAt                    time.Time
	OutputPresent, OutputValid bool
	OutputError                string
	VendorSucceeded            bool
	VendorStatus, VendorError  string
	BypassConfirmed            bool
	BypassReason               string
	FormSpec                   form.Spec
	ResultPresent              bool
	ResultBytes                []byte
}

// EndedDecision is the pure settlement classification returned by ClassifyEnd.
type EndedDecision struct {
	Outcome  EndOutcome
	Reason   string
	TimedOut bool
	EndedAt  time.Time
	Form     *form.Result
}

// ClassifyEnd evaluates a running attempt in strict priority order: confirmed
// gate bypass first, then confirmed cancellation, then liveness and 1-hour
// deadline, then exit record and vendor output, then result form validation,
// and finally clean entry into posting.
func ClassifyEnd(in EndedInput) EndedDecision {
	if in.BypassConfirmed {
		reason := cmp.Or(in.BypassReason, "confirmed gate bypass")
		if in.Alive {
			return EndedDecision{Outcome: EndStop, Reason: reason}
		}
		return EndedDecision{
			Outcome: EndFailed, Reason: reason, EndedAt: settleTime(in),
		}
	}
	if in.Cancelled {
		reason := cmp.Or(in.CancelReason, "review cancelled")
		if in.Alive {
			return EndedDecision{Outcome: EndStop, Reason: reason}
		}
		return EndedDecision{
			Outcome: EndCancelled, Reason: reason, EndedAt: settleTime(in),
		}
	}
	if in.Alive {
		if !in.DeadlineAt.IsZero() && !in.Now.Before(in.DeadlineAt) {
			return EndedDecision{
				Outcome: EndStop, TimedOut: true,
				Reason: "review exceeded 1-hour limit",
			}
		}
		return EndedDecision{Outcome: EndWatch}
	}
	return classifyExited(in)
}

func classifyExited(in EndedInput) EndedDecision {
	endedAt := settleTime(in)
	fail := func(reason string, timedOut bool) EndedDecision {
		return EndedDecision{
			Outcome: EndFailed, Reason: reason, TimedOut: timedOut,
			EndedAt: endedAt,
		}
	}
	if !in.EndedPresent {
		if !in.DeadlineAt.IsZero() && !in.Now.Before(in.DeadlineAt) {
			return fail("review exceeded 1-hour limit", true)
		}
		return fail("review process ended without an exit record", false)
	}
	if !in.EndedValid {
		return fail(cmp.Or(in.EndedError, "invalid exit record"), false)
	}
	if !in.DeadlineAt.IsZero() && in.EndedAt.After(in.DeadlineAt) {
		return fail("review exceeded 1-hour limit", true)
	}
	if in.ExitCode != 0 {
		return fail(fmt.Sprintf("reviewer exited with code %d", in.ExitCode),
			false)
	}
	if reason, failed := vendorFailure(in); failed {
		return fail(reason, false)
	}
	if !in.ResultPresent || len(bytes.TrimSpace(in.ResultBytes)) == 0 {
		return fail("reviewer produced no result form", false)
	}
	res, err := form.Validate(in.FormSpec, in.ResultBytes)
	if err != nil {
		return fail("invalid result form: "+err.Error(), false)
	}
	return EndedDecision{
		Outcome: EndPosting, Reason: "review finished; ready to post",
		EndedAt: in.EndedAt, Form: &res,
	}
}

func vendorFailure(in EndedInput) (string, bool) {
	if !in.OutputPresent {
		return "reviewer produced no output", true
	}
	if !in.OutputValid {
		return cmp.Or(in.OutputError, "invalid reviewer output"), true
	}
	if in.VendorError != "" {
		return "reviewer error: " + in.VendorError, true
	}
	if !in.VendorSucceeded {
		if in.VendorStatus != "" {
			return fmt.Sprintf(
				"reviewer finished with status %q", in.VendorStatus,
			), true
		}
		return "reviewer did not report success", true
	}
	return "", false
}

func settleTime(in EndedInput) time.Time {
	if in.EndedValid && !in.EndedAt.IsZero() {
		return in.EndedAt
	}
	return in.Now
}
