// Package workflow holds zk's generic workflow rules: ordered steps, runs,
// rounds, receipt matching, retries and status lines. Given only a step graph,
// the clock, comparable inputs, answers and prior attempts, it returns the
// next actions and display projection using only the Go standard library, with
// no domain types, files, network or outside programs.
package workflow

import (
	"cmp"
	"strconv"
	"time"
)

// StepKind classifies a workflow step as a prerequisite check or a judgment.
type StepKind string

// Supported workflow step kinds.
const (
	StepCheck StepKind = "check"
	StepJudge StepKind = "judge"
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

// RunState is the lifecycle state of one step attempt.
type RunState string

// Stored lifecycle states for a workflow run.
const (
	RunRunning   RunState = "running"
	RunPosting   RunState = "posting"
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

// Presence distinguishes a known fact from confirmed absence or unavailable
// evidence.
type Presence string

const (
	// Known means the observation succeeded and Value is authoritative.
	Known Presence = "known"
	// Absent means the observation confirmed the fact does not exist.
	Absent Presence = "absent"
	// Unavailable means the fact was not read, failed or is incomplete.
	Unavailable Presence = "unavailable"
)

// Fact pairs a typed value with whether it is known, absent or unavailable.
type Fact[T any] struct {
	Presence Presence
	Value    T
	Reason   string
	Due      time.Time
}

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

// Action is one pure workflow decision for a step.
type Action struct {
	Kind                ActionKind
	Step, Reason, RunID string
	Due                 time.Time
}

// Input identifies the exact pair of head version and detail judged by a run.
type Input struct {
	Head, Detail string
}

// Key returns an unambiguous comparable string for Input, or "" when Head is
// empty.
func (i Input) Key() string {
	if i.Head == "" {
		return ""
	}
	return strconv.Itoa(len(i.Head)) + ":" + i.Head + ":" + i.Detail
}

// ItemRef identifies one earlier open item by round and number.
type ItemRef struct {
	Round, Number int
}

// FindingItem is one required item reported by a completed step run.
type FindingItem struct {
	Number int
	Title  string
}

// FindingSettlement records whether a later completed run settled an earlier
// open item.
type FindingSettlement struct {
	Round, Number int
	Settled       bool
	Why           string
}

// StepSignal is the yes/no/unsure signal emitted by a completed step run.
type StepSignal string

// Supported signal values emitted by a completed step run.
const (
	SignalNone   StepSignal = ""
	SignalYes    StepSignal = "yes"
	SignalNo     StepSignal = "no"
	SignalUnsure StepSignal = "unsure"
)

// StepRun is the unified record of one workflow step attempt.
type StepRun struct {
	ID, Step, Vendor string
	Input            Input
	Round            int
	State            RunState
	Started, Ended   time.Time
	Reason, Verdict  string
	FindingCount     int
	MustChange       []FindingItem
	Earlier          []FindingSettlement
	Signal           StepSignal
	SignalReason     string
	Marker, Link     string
	PostRetryAt      time.Time
}

// SubmittedReply is one externally recorded reply inspected during round and
// delivery reconciliation.
type SubmittedReply struct {
	AuthorOwned, Active bool
	Body, Link          string
	TargetHead          string
	CreatedAt           time.Time
}

// ManualHeading is the parsed opening line of a manually posted reply.
type ManualHeading struct {
	Step, Author string
	Round        int
}

// SignalAnswer holds the signal and explanation emitted by a completed judge
// step on the current input.
type SignalAnswer struct {
	Signal StepSignal
	Reason string
}

// RoundPlan holds reconciled round numbers, open items, manual rounds,
// recovered delivery links and step signals across judge steps.
type RoundPlan struct {
	HighestCounted  int
	WaitForFirst    bool
	NextRound       map[string]int
	OpenFindings    map[string][]ItemRef
	ManualRounds    map[string][]int
	ReconciledLinks map[string]string
	Signals         map[string]SignalAnswer
}

// LineStatus is the pure display state of one projected step line.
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

// StepLine is the pure display projection of one judge step bound to Input.
// Formatting, column alignment and local-time conversion belong in CLI.
type StepLine struct {
	Input                               Input
	Step, Vendor, Verdict, Reason, Link string
	Round, Attempts, FindingCount       int
	Status                              LineStatus
	Since, RetryAt                      time.Time
}

// Decision holds the pure workflow outcome needed to project display lines.
type Decision struct {
	Legacy, Ended, Skipped, HasInput, StepsReady bool
	Input                                        Input
	Vendor, Model, WaitReason                    string
	Rounds                                       RoundPlan
	Actions                                      []Action
	WaitDue                                      time.Time
}

// ApplyReconciled returns a copy of runs with any posting run whose ID appears
// in reconciled promoted to RunCompleted with its recovered link.
func ApplyReconciled(
	runs []StepRun, reconciled map[string]string,
) []StepRun {
	if len(runs) == 0 {
		return nil
	}
	out := make([]StepRun, len(runs))
	for i, r := range runs {
		if link, ok := reconciled[r.ID]; ok && r.State == RunPosting {
			r.State = RunCompleted
			r.Link = cmp.Or(r.Link, link)
		}
		out[i] = r
	}
	return out
}

func judgeStepNames(steps []Step) []string {
	var names []string
	for _, s := range steps {
		if s.Kind == StepJudge {
			names = append(names, s.Name)
		}
	}
	return names
}
