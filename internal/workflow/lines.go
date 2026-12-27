// This file turns a pull request's review decision and run history into the
// data that zk dashboard shows, bound to the current commit and criteria. It
// hides stale verdicts as soon as the input changes, keeps a wait's start time
// while its reason stays the same, and leaves legacy rows without review lines.

package workflow

import (
	"cmp"
	"slices"
	"time"
)

// LineStatus is the pure display state of one projected review line.
type LineStatus string

// Display statuses produced by ProjectLines.
const (
	LineRunning   LineStatus = "running"
	LinePosting   LineStatus = "posting"
	LineWaiting   LineStatus = "waiting"
	LineCompleted LineStatus = "completed"
	LineFailed    LineStatus = "failed"
	LineBlocked   LineStatus = "blocked"
)

// ReviewLine is the pure display projection of one review role bound to Input.
// Formatting, column alignment and local-time conversion belong in CLI.
type ReviewLine struct {
	Input                               Input
	Role, Vendor, Verdict, Reason, Link string
	Round, Attempts, FindingCount       int
	Status                              LineStatus
	Since, RetryAt                      time.Time
}

type lineProjector struct {
	now      time.Time
	decision PRDecision
	runs     []ReviewRun
	previous []ReviewLine
}

// ProjectLines projects display lines bound to decision.Input, hiding stale
// verdicts on input change and suppressing lines on legacy or skipped rows.
func ProjectLines(
	now time.Time, decision PRDecision,
	runs []ReviewRun, previous []ReviewLine,
) []ReviewLine {
	if decision.Legacy || decision.Skipped {
		return nil
	}
	p := lineProjector{now, decision, runs, previous}
	if decision.Ended || hasAction(decision.Actions, ActionStop) {
		return p.stoppingLines()
	}
	if !decision.HasInput || decision.Path == "" {
		return p.preStepLines()
	}
	actionByStep := make(map[string]Action, len(decision.Actions))
	for _, a := range decision.Actions {
		actionByStep[a.Step] = a
	}
	var lines []ReviewLine
	for _, role := range reviewRoles {
		round := decision.Rounds.PrimaryRound
		if role == StepSecurityReview {
			round = decision.Rounds.SecurityRound
		}
		if line, ok := p.roleLine(role, round, actionByStep[role]); ok {
			lines = append(lines, line)
		}
	}
	return lines
}

func hasAction(actions []Action, kind ActionKind) bool {
	return slices.ContainsFunc(actions, func(a Action) bool {
		return a.Kind == kind
	})
}

func (p lineProjector) stoppingLines() []ReviewLine {
	var lines []ReviewLine
	for _, r := range p.runs {
		if r.State != RunRunning {
			continue
		}
		lines = append(lines, ReviewLine{
			Input: r.Input, Role: r.Role, Round: r.Round,
			Vendor: cmp.Or(r.Vendor, p.decision.Vendor),
			Status: LineRunning, Reason: p.decision.WaitReason, Since: r.Started,
		})
	}
	return lines
}

func (p lineProjector) preStepLines() []ReviewLine {
	var lines []ReviewLine
	hasPrimary := false
	for _, role := range reviewRoles {
		if line, ok := p.activeOrDoneLine(
			role, p.summarizePreStepRole(role),
		); ok {
			lines, hasPrimary = append(lines, line), hasPrimary || role == StepReview
		}
	}
	if !hasPrimary && p.decision.WaitReason != "" {
		lines = append([]ReviewLine{p.preStepWaitLine()}, lines...)
	}
	return lines
}

func (p lineProjector) preStepWaitLine() ReviewLine {
	status := LineWaiting
	if hasAction(p.decision.Actions, ActionAsk) ||
		(!p.decision.HasInput && p.decision.WaitDue.IsZero()) {
		status = LineBlocked
	}
	in, why := p.decision.Input, p.decision.WaitReason
	return ReviewLine{
		Input: in, Role: StepReview, Vendor: p.decision.Vendor,
		Status: status, Reason: why, RetryAt: p.decision.WaitDue,
		Since: p.preserveSince(in, StepReview, status, why),
	}
}

func (p lineProjector) summarizePreStepRole(role string) roleRuns {
	var s roleRuns
	for i := range p.runs {
		r := &p.runs[i]
		if r.Role != role {
			continue
		}
		switch {
		case r.State == RunRunning:
			s.running = r
		case isEffectiveCompleted(*r, p.decision.Rounds.ReconciledLinks):
			if p.completedStillCurrent(r.Input) &&
				(s.completed == nil || newerRun(*r, *s.completed)) {
				s.completed = r
			}
		case r.State == RunPosting:
			s.posting = r
		}
	}
	if s.running != nil || s.posting != nil {
		s.completed = nil
	}
	if chosen := cmp.Or(s.completed, s.running, s.posting); chosen != nil {
		s.attempts = p.countAttempts(role, chosen.Input)
	}
	return s
}

func (p lineProjector) countAttempts(role string, in Input) int {
	n := 0
	for _, r := range p.runs {
		if r.Role == role && r.Input == in {
			n++
		}
	}
	return n
}

func (p lineProjector) completedStillCurrent(in Input) bool {
	if hasAction(p.decision.Actions, ActionAsk) {
		return false
	}
	if p.decision.HasInput {
		return in == p.decision.Input
	}
	return p.decision.Input.HeadSHA == "" || in.HeadSHA == p.decision.Input.HeadSHA
}

func newerRun(a, b ReviewRun) bool {
	return cmp.Or(
		cmp.Compare(a.Round, b.Round), runTimestamp(a).Compare(runTimestamp(b)),
	) >= 0
}

type roleRuns struct {
	completed, running, posting, latestFailed *ReviewRun
	attempts, failures                        int
}

func (p lineProjector) summarizeRole(role string) roleRuns {
	var s roleRuns
	for i := range p.runs {
		r := &p.runs[i]
		if r.Role != role || r.Input != p.decision.Input {
			continue
		}
		s.attempts++
		switch {
		case isEffectiveCompleted(*r, p.decision.Rounds.ReconciledLinks):
			s.completed = r
		case r.State == RunRunning:
			s.running = r
		case r.State == RunPosting:
			s.posting = r
		case r.State == RunFailed:
			s.failures, s.latestFailed = s.failures+1, r
		}
	}
	return s
}

func (p lineProjector) roleLine(
	role string, round int, action Action,
) (ReviewLine, bool) {
	s := p.summarizeRole(role)
	if line, ok := p.activeOrDoneLine(role, s); ok {
		return line, true
	}
	if s.failures >= MaxFailedRuns && s.latestFailed != nil {
		f := s.latestFailed
		return ReviewLine{
			Input: p.decision.Input, Role: role, Round: cmp.Or(f.Round, round),
			Vendor: cmp.Or(f.Vendor, p.decision.Vendor), Status: LineFailed,
			Reason: cmp.Or(f.Reason, action.Reason), Since: runTimestamp(*f),
			Attempts: s.failures,
		}, true
	}
	return p.pendingActionLine(role, round, action, s)
}

func (p lineProjector) activeOrDoneLine(
	role string, s roleRuns,
) (ReviewLine, bool) {
	if r := s.completed; r != nil {
		return ReviewLine{
			Input: r.Input, Role: role, Round: r.Round,
			Vendor: cmp.Or(r.Vendor, p.decision.Vendor), Status: LineCompleted,
			Verdict: r.Verdict, Since: runTimestamp(*r), Attempts: s.attempts,
			FindingCount: r.FindingCount,
			Link:         cmp.Or(r.Link, p.decision.Rounds.ReconciledLinks[r.ID]),
		}, true
	}
	if r := s.running; r != nil {
		return ReviewLine{
			Input: r.Input, Role: role, Round: r.Round,
			Vendor: cmp.Or(r.Vendor, p.decision.Vendor), Status: LineRunning,
			Since: r.Started, Attempts: s.attempts,
		}, true
	}
	if r := s.posting; r != nil {
		return ReviewLine{
			Input: r.Input, Role: role, Round: r.Round,
			Vendor: cmp.Or(r.Vendor, p.decision.Vendor), Status: LinePosting,
			Reason: cmp.Or(r.Reason, "posting review"), Since: runTimestamp(*r),
			RetryAt: r.PostRetryAt, Attempts: s.attempts,
		}, true
	}
	return ReviewLine{}, false
}

func (p lineProjector) pendingActionLine(
	role string, round int, action Action, s roleRuns,
) (ReviewLine, bool) {
	if action.Kind == "" || action.Kind == ActionDone ||
		(role == StepSecurityReview &&
			action.Kind == ActionWait && s.failures == 0) {
		return ReviewLine{}, false
	}
	status, reason := LineWaiting, action.Reason
	if action.Kind == ActionStart {
		reason = "waiting for a place"
	}
	if action.Kind == ActionAsk {
		status = LineBlocked
	}
	return ReviewLine{
		Input: p.decision.Input, Role: role, Round: round,
		Vendor: p.decision.Vendor, Status: status, Reason: reason,
		Since:   p.preserveSince(p.decision.Input, role, status, reason),
		RetryAt: action.Due, Attempts: s.failures,
	}, true
}

func runTimestamp(r ReviewRun) time.Time {
	if !r.Ended.IsZero() {
		return r.Ended
	}
	return r.Started
}

func (p lineProjector) preserveSince(
	input Input, role string, status LineStatus, reason string,
) time.Time {
	for _, prev := range p.previous {
		if prev.Role == role && prev.Input == input &&
			prev.Status == status && prev.Reason == reason &&
			!prev.Since.IsZero() {
			return prev.Since
		}
	}
	return p.now
}
