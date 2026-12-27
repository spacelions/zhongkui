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

// ReviewLine is the pure display projection of one review role for a pull
// request, bound to Input. Formatting, column alignment and local-time
// conversion belong in CLI.
type ReviewLine struct {
	Input        Input
	Role         string
	Round        int
	Vendor       string
	Status       LineStatus
	Verdict      string
	Reason       string
	Since        time.Time
	RetryAt      time.Time
	Attempts     int
	FindingCount int
	Link         string
}

type lineProjector struct {
	now      time.Time
	decision PRDecision
	runs     []ReviewRun
	previous []ReviewLine
}

// ProjectLines projects pure display lines for one pull request bound to
// decision.Input. Legacy rows and skipped PRs produce no lines. Stale verdicts
// from earlier inputs are hidden immediately. Waiting timestamps are preserved
// while both input and reason stay unchanged.
func ProjectLines(
	now time.Time,
	decision PRDecision,
	runs []ReviewRun,
	previous []ReviewLine,
) []ReviewLine {
	if decision.Legacy || decision.Skipped {
		return nil
	}
	p := lineProjector{
		now: now, decision: decision, runs: runs, previous: previous,
	}
	if decision.Ended || hasStopAction(decision.Actions) {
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
	for _, role := range []string{StepReview, StepSecurityReview} {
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

func hasStopAction(actions []Action) bool {
	return slices.ContainsFunc(actions, func(a Action) bool {
		return a.Kind == ActionStop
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
			Status: LineRunning, Reason: p.decision.WaitReason,
			Since: r.Started,
		})
	}
	return lines
}

func (p lineProjector) preStepLines() []ReviewLine {
	if p.decision.WaitReason == "" {
		return nil
	}
	status := LineWaiting
	if slices.ContainsFunc(p.decision.Actions, func(a Action) bool {
		return a.Kind == ActionAsk
	}) || (!p.decision.HasInput && p.decision.WaitDue.IsZero()) {
		status = LineBlocked
	}
	since := p.preserveSince(
		p.decision.Input, StepReview, status, p.decision.WaitReason,
	)
	return []ReviewLine{{
		Input: p.decision.Input, Role: StepReview, Vendor: p.decision.Vendor,
		Status: status, Reason: p.decision.WaitReason,
		Since: since, RetryAt: p.decision.WaitDue,
	}}
}

type roleRuns struct {
	completed    *ReviewRun
	running      *ReviewRun
	posting      *ReviewRun
	latestFailed *ReviewRun
	attempts     int
	failures     int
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
			s.failures++
			s.latestFailed = r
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
		return ReviewLine{
			Input: p.decision.Input, Role: role,
			Round:    cmp.Or(s.latestFailed.Round, round),
			Vendor:   cmp.Or(s.latestFailed.Vendor, p.decision.Vendor),
			Status:   LineFailed,
			Reason:   cmp.Or(s.latestFailed.Reason, action.Reason),
			Since:    runTimestamp(*s.latestFailed),
			Attempts: s.failures,
		}, true
	}
	return p.pendingActionLine(role, round, action, s)
}

func (p lineProjector) activeOrDoneLine(
	role string, s roleRuns,
) (ReviewLine, bool) {
	if s.completed != nil {
		link := cmp.Or(
			s.completed.Link,
			p.decision.Rounds.ReconciledLinks[s.completed.ID],
		)
		return ReviewLine{
			Input: p.decision.Input, Role: role, Round: s.completed.Round,
			Vendor:       cmp.Or(s.completed.Vendor, p.decision.Vendor),
			Status:       LineCompleted,
			Verdict:      s.completed.Verdict,
			Since:        runTimestamp(*s.completed),
			Attempts:     s.attempts,
			FindingCount: s.completed.FindingCount,
			Link:         link,
		}, true
	}
	if s.running != nil {
		return ReviewLine{
			Input: p.decision.Input, Role: role, Round: s.running.Round,
			Vendor:   cmp.Or(s.running.Vendor, p.decision.Vendor),
			Status:   LineRunning,
			Since:    s.running.Started,
			Attempts: s.attempts,
		}, true
	}
	if s.posting != nil {
		return ReviewLine{
			Input: p.decision.Input, Role: role, Round: s.posting.Round,
			Vendor:   cmp.Or(s.posting.Vendor, p.decision.Vendor),
			Status:   LinePosting,
			Reason:   cmp.Or(s.posting.Reason, "posting review"),
			Since:    runTimestamp(*s.posting),
			RetryAt:  s.posting.PostRetryAt,
			Attempts: s.attempts,
		}, true
	}
	return ReviewLine{}, false
}

func (p lineProjector) pendingActionLine(
	role string, round int, action Action, s roleRuns,
) (ReviewLine, bool) {
	if action.Kind == "" || action.Kind == ActionDone {
		return ReviewLine{}, false
	}
	if role == StepSecurityReview &&
		action.Kind == ActionWait && s.failures == 0 {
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
		Since:    p.preserveSince(p.decision.Input, role, status, reason),
		RetryAt:  action.Due,
		Attempts: s.failures,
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
