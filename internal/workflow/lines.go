// This file turns a workflow decision and run history into pure status lines
// bound to the current input. It hides stale verdicts as soon as the input
// changes or clarification is requested, preserves wait start times while the
// reason stays the same, and leaves legacy or skipped items without lines.

package workflow

import (
	"cmp"
	"slices"
	"time"
)

type lineProjector struct {
	now      time.Time
	steps    []Step
	decision Decision
	runs     []StepRun
	previous []StepLine
}

type stepRuns struct {
	completed, running, posting, latestFailed *StepRun
	attempts, failures                        int
}

// ProjectLines projects display lines for every judge step in steps bound to
// decision.Input, hiding stale verdicts on input change and suppressing lines
// on legacy or skipped rows.
func ProjectLines(
	now time.Time, steps []Step, decision Decision,
	runs []StepRun, previous []StepLine,
) []StepLine {
	if decision.Legacy || decision.Skipped {
		return nil
	}
	p := lineProjector{now, steps, decision, runs, previous}
	if decision.Ended || hasAction(decision.Actions, ActionStop) {
		return p.stoppingLines()
	}
	if !decision.HasInput || !decision.StepsReady {
		return p.preStepLines()
	}
	byStep := make(map[string]Action, len(decision.Actions))
	for _, a := range decision.Actions {
		byStep[a.Step] = a
	}
	var lines []StepLine
	for _, s := range steps {
		if line, ok := p.judgeStepLine(s, byStep[s.Name]); ok {
			lines = append(lines, line)
		}
	}
	return lines
}

func (p lineProjector) judgeStepLine(s Step, a Action) (StepLine, bool) {
	if s.Kind != StepJudge {
		return StepLine{}, false
	}
	return p.stepLine(s, p.decision.Rounds.NextRound[s.Name], a)
}

func hasAction(actions []Action, kind ActionKind) bool {
	return slices.ContainsFunc(actions, func(a Action) bool {
		return a.Kind == kind
	})
}

func (p lineProjector) stoppingLines() []StepLine {
	var lines []StepLine
	for _, r := range p.runs {
		if r.State == RunRunning {
			lines = append(lines, StepLine{
				Input: r.Input, Step: r.Step, Round: r.Round,
				Vendor: cmp.Or(r.Vendor, p.decision.Vendor),
				Status: LineRunning, Reason: p.decision.WaitReason,
				Since: r.Started,
			})
		}
	}
	return lines
}

func (p lineProjector) preStepLines() []StepLine {
	names := judgeStepNames(p.steps)
	if len(names) == 0 {
		return nil
	}
	var lines []StepLine
	firstStep, hasFirst := names[0], false
	for _, step := range names {
		if line, ok := p.activeOrDoneLine(step, p.summarizePreStep(step)); ok {
			lines, hasFirst = append(lines, line), hasFirst || step == firstStep
		}
	}
	if !hasFirst && p.decision.WaitReason != "" {
		lines = append([]StepLine{p.preStepWaitLine(firstStep)}, lines...)
	}
	return lines
}

func (p lineProjector) preStepWaitLine(step string) StepLine {
	status := LineWaiting
	if hasAction(p.decision.Actions, ActionAsk) ||
		(!p.decision.HasInput && p.decision.WaitDue.IsZero()) {
		status = LineBlocked
	}
	in, why := p.decision.Input, p.decision.WaitReason
	return StepLine{
		Input: in, Step: step, Vendor: p.decision.Vendor,
		Status: status, Reason: why, RetryAt: p.decision.WaitDue,
		Since: p.preserveSince(in, step, status, why),
	}
}

func (p lineProjector) summarizePreStep(step string) stepRuns {
	var s stepRuns
	for i := range p.runs {
		r := &p.runs[i]
		if r.Step != step {
			continue
		}
		switch {
		case r.State == RunRunning:
			s.running = r
		case isEffectiveCompleted(*r, p.decision.Rounds.ReconciledLinks):
			if p.completedStillCurrent(r.Input) &&
				(s.completed == nil || newerStepRun(*r, *s.completed)) {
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
		s.attempts = p.countAttempts(step, chosen.Input)
	}
	return s
}

func (p lineProjector) countAttempts(step string, in Input) int {
	n := 0
	for _, r := range p.runs {
		if r.Step == step && r.Input == in {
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
	return p.decision.Input.Head == "" || in.Head == p.decision.Input.Head
}

func newerStepRun(a, b StepRun) bool {
	return cmp.Or(
		cmp.Compare(a.Round, b.Round), runTimestamp(a).Compare(runTimestamp(b)),
	) >= 0
}

func (p lineProjector) summarizeStep(step string) stepRuns {
	var s stepRuns
	for i := range p.runs {
		r := &p.runs[i]
		if r.Step != step || r.Input != p.decision.Input {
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

func (p lineProjector) stepLine(
	step Step, round int, a Action,
) (StepLine, bool) {
	s := p.summarizeStep(step.Name)
	if line, ok := p.activeOrDoneLine(step.Name, s); ok {
		return line, true
	}
	if s.failures >= MaxFailedRuns && s.latestFailed != nil {
		f := s.latestFailed
		return StepLine{
			Input: p.decision.Input, Step: step.Name,
			Round:  cmp.Or(f.Round, round),
			Vendor: cmp.Or(f.Vendor, p.decision.Vendor), Status: LineFailed,
			Reason: cmp.Or(f.Reason, a.Reason), Since: runTimestamp(*f),
			Attempts: s.failures,
		}, true
	}
	return p.pendingActionLine(step, round, a, s)
}

func (p lineProjector) activeOrDoneLine(
	step string, s stepRuns,
) (StepLine, bool) {
	if r := s.completed; r != nil {
		return StepLine{
			Input: r.Input, Step: step, Round: r.Round,
			Vendor: cmp.Or(r.Vendor, p.decision.Vendor), Status: LineCompleted,
			Verdict: r.Verdict, Since: runTimestamp(*r), Attempts: s.attempts,
			FindingCount: r.FindingCount,
			Link:         cmp.Or(r.Link, p.decision.Rounds.ReconciledLinks[r.ID]),
		}, true
	}
	if r := s.running; r != nil {
		return StepLine{
			Input: r.Input, Step: step, Round: r.Round,
			Vendor: cmp.Or(r.Vendor, p.decision.Vendor), Status: LineRunning,
			Since: r.Started, Attempts: s.attempts,
		}, true
	}
	if r := s.posting; r != nil {
		return StepLine{
			Input: r.Input, Step: step, Round: r.Round,
			Vendor: cmp.Or(r.Vendor, p.decision.Vendor), Status: LinePosting,
			Reason: cmp.Or(r.Reason, "posting result"), Since: runTimestamp(*r),
			RetryAt: r.PostRetryAt, Attempts: s.attempts,
		}, true
	}
	return StepLine{}, false
}

func (p lineProjector) pendingActionLine(
	step Step, round int, action Action, s stepRuns,
) (StepLine, bool) {
	if action.Kind == "" || action.Kind == ActionDone ||
		(step.Question != "" && action.Kind == ActionWait && s.failures == 0) {
		return StepLine{}, false
	}
	status, reason := LineWaiting, action.Reason
	if action.Kind == ActionStart {
		reason = "waiting for a place"
	}
	if action.Kind == ActionAsk {
		status = LineBlocked
	}
	return StepLine{
		Input: p.decision.Input, Step: step.Name, Round: round,
		Vendor: p.decision.Vendor, Status: status, Reason: reason,
		Since:   p.preserveSince(p.decision.Input, step.Name, status, reason),
		RetryAt: action.Due, Attempts: s.failures,
	}, true
}

func runTimestamp(r StepRun) time.Time {
	if !r.Ended.IsZero() {
		return r.Ended
	}
	return r.Started
}

func (p lineProjector) preserveSince(
	in Input, step string, status LineStatus, why string,
) time.Time {
	for _, prev := range p.previous {
		if prev.Step == step && prev.Input == in && prev.Status == status &&
			prev.Reason == why && !prev.Since.IsZero() {
			return prev.Since
		}
	}
	return p.now
}
