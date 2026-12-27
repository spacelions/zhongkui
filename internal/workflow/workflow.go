// Package workflow decides the next action for each step in an ordered
// workflow graph. Given a list of steps, the current clock value, an opaque
// input key, answers for checks and gating questions, and prior run attempts,
// it returns deterministic actions using only the Go standard library.
package workflow

import "time"

// StepKind classifies a workflow step as a prerequisite check or a task.
type StepKind string

// Supported workflow step kinds.
const (
	StepCheck StepKind = "check"
	StepTask  StepKind = "task"
)

// ActionKind is the pure decision vocabulary returned by Next.
type ActionKind string

// Pure workflow actions produced by Next.
const (
	ActionNeed  ActionKind = "need"
	ActionStart ActionKind = "start"
	ActionStop  ActionKind = "stop"
	ActionWait  ActionKind = "wait"
	ActionAsk   ActionKind = "ask"
	ActionDone  ActionKind = "done"
)

// AnswerKind is the evaluated status of a check step or a step's question.
type AnswerKind string

// Possible evaluated answers for a check step or gating question.
const (
	AnswerYes  AnswerKind = "yes"
	AnswerNo   AnswerKind = "no"
	AnswerWait AnswerKind = "wait"
	AnswerNeed AnswerKind = "need"
	AnswerAsk  AnswerKind = "ask"
)

// RunState is the lifecycle state of one task attempt.
type RunState string

// Lifecycle states evaluated by Next.
const (
	RunRunning   RunState = "running"
	RunFinishing RunState = "finishing"
	RunCompleted RunState = "completed"
	RunFailed    RunState = "failed"
	RunCancelled RunState = "cancelled"
)

// Retry timing and failure limits for a single (step, input) pair.
const (
	FirstRetryDelay  = 5 * time.Minute
	SecondRetryDelay = 30 * time.Minute
	MaxFailedRuns    = 3
)

// Step defines one node in a pure workflow graph.
type Step struct {
	Name, Question string
	Kind           StepKind
	After          []string
}

// Answer is the pure evaluation of a check step or a step's gating question.
type Answer struct {
	Kind   AnswerKind
	Reason string
	Due    time.Time
}

// Run is the minimal attempt record read by Next.
type Run struct {
	ID, Step, Input string
	State           RunState
	Started, Ended  time.Time
}

// Action is one pure workflow decision for a step.
type Action struct {
	Kind                ActionKind
	Step, Reason, RunID string
	Due                 time.Time
}
