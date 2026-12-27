// This file decides the next action for any ordered list of steps from their
// prerequisites, question answers, prior attempts and current input alone. It
// stops live runs whose input changed, keeps finishing runs from starting a
// duplicate, and retries failures after 5 and 30 minutes up to three tries.

package workflow

import (
	"cmp"
	"fmt"
	"slices"
	"time"
)

type stepEval struct {
	byName  map[string]Step
	now     time.Time
	input   string
	answers map[string]Answer
	runs    []Run
}

// Next evaluates a generic step list against the current opaque input key,
// prerequisite and question answers, and prior runs. An empty input key means
// work has ended and stops any running attempts.
func Next(
	steps []Step,
	now time.Time,
	input string,
	answers map[string]Answer,
	runs []Run,
) []Action {
	if stops := staleLiveStops(steps, input, runs); len(stops) > 0 {
		return stops
	}
	if input == "" {
		return nil
	}
	byName := make(map[string]Step, len(steps))
	for _, s := range steps {
		byName[s.Name] = s
	}
	ev := stepEval{byName, now, input, answers, runs}
	actions := make([]Action, 0, len(steps))
	for _, step := range steps {
		actions = append(actions, ev.evaluateStep(step))
	}
	return actions
}

// SortStops orders stop actions by their step order in steps, then by step
// name and run ID.
func SortStops(steps []Step, stops []Action) {
	order := make(map[string]int, len(steps))
	for i, s := range steps {
		order[s.Name] = i
	}
	slices.SortFunc(stops, func(a, b Action) int {
		ia, oka := order[a.Step]
		if !oka {
			ia = len(steps)
		}
		ib, okb := order[b.Step]
		if !okb {
			ib = len(steps)
		}
		return cmp.Or(
			cmp.Compare(ia, ib), cmp.Compare(a.Step, b.Step),
			cmp.Compare(a.RunID, b.RunID),
		)
	})
}

func act(kind ActionKind, step, reason string) Action {
	return Action{Kind: kind, Step: step, Reason: reason}
}

func staleLiveStops(steps []Step, input string, runs []Run) []Action {
	reason := "input changed"
	if input == "" {
		reason = "work has ended"
	}
	var stops []Action
	for _, r := range runs {
		if r.State == RunRunning && (input == "" || r.Input != input) {
			stops = append(stops, Action{
				Kind: ActionStop, Step: r.Step, Reason: reason, RunID: r.ID,
			})
		}
	}
	SortStops(steps, stops)
	return stops
}

func (e stepEval) evaluateStep(step Step) Action {
	for _, dep := range step.After {
		if !e.prerequisiteMet(dep, []string{step.Name}) {
			return act(ActionWait, step.Name, "waiting for "+dep)
		}
	}
	if step.Kind == StepCheck {
		ans, ok := e.answers[step.Name]
		if !ok {
			return act(ActionNeed, step.Name, "missing answer for "+step.Name)
		}
		if ans.Kind == AnswerYes {
			return act(
				ActionDone, step.Name, cmp.Or(ans.Reason, step.Name+" passed"),
			)
		}
		return nonYesAnswerAction(step.Name, step.Name, ans)
	}
	if a, done := e.activeOrCompleted(step.Name); done {
		return a
	}
	if step.Question != "" {
		if a, stop := e.questionAction(step); stop {
			return a
		}
	}
	return e.retryOrStart(step.Name)
}

func (e stepEval) prerequisiteMet(dep string, visited []string) bool {
	if slices.Contains(visited, dep) {
		return false
	}
	target, ok := e.byName[dep]
	if !ok {
		return false
	}
	if target.Kind == StepCheck {
		ans, has := e.answers[dep]
		return has && ans.Kind == AnswerYes
	}
	if slices.ContainsFunc(e.runs, func(r Run) bool {
		return r.Step == dep && r.Input == e.input && r.State == RunCompleted
	}) {
		return true
	}
	if target.Question == "" || e.answers[target.Question].Kind != AnswerNo {
		return false
	}
	visited = append(slices.Clip(visited), dep)
	for _, parent := range target.After {
		if !e.prerequisiteMet(parent, visited) {
			return false
		}
	}
	return true
}

func (e stepEval) activeOrCompleted(step string) (Action, bool) {
	running, finishing := false, false
	for _, r := range e.runs {
		if r.Step != step || r.Input != e.input {
			continue
		}
		switch r.State {
		case RunCompleted:
			return act(ActionDone, step, "completed on current input"), true
		case RunRunning:
			running = true
		case RunFinishing:
			finishing = true
		default:
		}
	}
	if running {
		return act(ActionWait, step, "running on current input"), true
	}
	if finishing {
		return act(ActionWait, step, "finishing on current input"), true
	}
	return Action{}, false
}

func (e stepEval) questionAction(step Step) (Action, bool) {
	ans, ok := e.answers[step.Question]
	if !ok {
		return act(
			ActionNeed, step.Name, "missing answer for "+step.Question,
		), true
	}
	switch ans.Kind {
	case AnswerYes:
		return Action{}, false
	case AnswerNo:
		return act(
			ActionDone, step.Name, cmp.Or(ans.Reason, "not needed"),
		), true
	default:
		return nonYesAnswerAction(step.Name, step.Question, ans), true
	}
}

func nonYesAnswerAction(step, subject string, ans Answer) Action {
	switch ans.Kind {
	case AnswerNeed:
		return Action{
			Kind: ActionNeed, Step: step, Due: ans.Due,
			Reason: cmp.Or(ans.Reason, "missing evidence for "+subject),
		}
	case AnswerAsk:
		return Action{
			Kind: ActionAsk, Step: step, Due: ans.Due,
			Reason: cmp.Or(ans.Reason, subject+" needs clarification"),
		}
	default:
		return Action{
			Kind: ActionWait, Step: step, Due: ans.Due,
			Reason: cmp.Or(ans.Reason, "waiting for "+subject),
		}
	}
}

func (e stepEval) retryOrStart(step string) Action {
	failures := 0
	var latestEnd time.Time
	for _, r := range e.runs {
		if r.Step != step || r.Input != e.input || r.State != RunFailed {
			continue
		}
		failures++
		end := r.Ended
		if end.IsZero() {
			end = r.Started
		}
		if end.After(latestEnd) {
			latestEnd = end
		}
	}
	if failures >= MaxFailedRuns {
		return act(ActionDone, step, fmt.Sprintf(
			"retry budget exhausted after %d failed attempts", MaxFailedRuns,
		))
	}
	if failures == 0 {
		return act(ActionStart, step, "ready to start")
	}
	delay := FirstRetryDelay
	if failures == 2 {
		delay = SecondRetryDelay
	}
	due := latestEnd.Add(delay)
	if e.now.Before(due) {
		return Action{
			Kind: ActionWait, Step: step, Due: due,
			Reason: fmt.Sprintf(
				"waiting to retry after failed attempt %d", failures,
			),
		}
	}
	return act(
		ActionStart, step,
		fmt.Sprintf("retrying after failed attempt %d", failures),
	)
}
