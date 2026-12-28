// Package review holds the pure rules for running automated pull request
// reviews: choosing which open pull request takes a free slot, building its
// result form specification, expanding its pinned workflow instruction,
// classifying how a finished run ended, and deciding how to post the review.
//
// allocate.go orders eligible pull requests oldest first, checks older
// contenders before younger ones, runs the primary review before the security
// review, and fills only free concurrent review slots.
package review

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble/issue"
	"github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/workflow"
)

var reviewRoles = [2]string{
	pullrequest.StepReview,
	pullrequest.StepSecurityReview,
}

// AllocationKind is the action Allocate asks the worker to take for a free
// slot.
type AllocationKind string

const (
	// AllocateNone means no pull request is currently actionable for a free
	// slot.
	AllocateNone AllocationKind = "none"
	// AllocateNeed means the oldest actionable contender needs missing
	// expensive evidence (git diff) before any younger pull request may take
	// the slot.
	AllocateNeed AllocationKind = "need"
	// AllocateStart means the chosen candidate and role may be prepared and
	// reserved in a free slot.
	AllocateStart AllocationKind = "start"
)

// Candidate pairs a pull request's ordering identity with its pure workflow
// decision for slot allocation.
type Candidate struct {
	Repository string
	Number     int
	Key        string
	CreatedAt  time.Time
	Decision   pullrequest.Decision
}

// Allocation is the single oldest actionable choice returned by Allocate.
type Allocation struct {
	Kind       AllocationKind
	Repository string
	Number     int
	Key        string
	Role       string
	Round      int
	Input      pullrequest.Input
	Vendor     string
	Model      string
	Path       pullrequest.Scope
	Criteria   issue.CriteriaResult
	Rounds     pullrequest.RoundPlan
	Reason     string
}

// LiveCount returns the number of runs currently occupying a live process
// slot. Only running attempts occupy slots; posting runs occupy none.
func LiveCount(runs []pullrequest.ReviewRun) int {
	n := 0
	for _, r := range runs {
		if r.State == pullrequest.ReviewRunning {
			n++
		}
	}
	return n
}

// FreeSlots returns how many of maxLiveRuns concurrent review slots are
// currently free.
func FreeSlots(maxLiveRuns int, runs []pullrequest.ReviewRun) int {
	if maxLiveRuns <= 0 {
		return 0
	}
	return max(maxLiveRuns-LiveCount(runs), 0)
}

// Allocate orders candidates oldest first (pull request creation time, then
// normalized key, primary review before security review) and selects the
// single oldest actionable work item when a live slot is free. An older
// contender missing expensive diff evidence returns AllocateNeed so it is
// examined before any younger pull request can claim a free slot.
func Allocate(
	maxLiveRuns, liveCount int, candidates []Candidate,
) Allocation {
	if maxLiveRuns <= 0 || liveCount >= maxLiveRuns || len(candidates) == 0 {
		return Allocation{Kind: AllocateNone}
	}
	ordered := slices.Clone(candidates)
	slices.SortFunc(ordered, func(a, b Candidate) int {
		return cmp.Or(
			a.CreatedAt.Compare(b.CreatedAt),
			cmp.Compare(candidateKey(a), candidateKey(b)),
		)
	})
	for _, c := range ordered {
		if alloc, ok := pickCandidate(c); ok {
			return alloc
		}
	}
	return Allocation{Kind: AllocateNone}
}

func pickCandidate(c Candidate) (Allocation, bool) {
	dec := c.Decision
	if dec.Legacy || dec.Ended || dec.Skipped || hasStopAction(dec.Actions) {
		return Allocation{}, false
	}
	key := candidateKey(c)
	for _, a := range dec.Actions {
		if a.Kind == workflow.ActionNeed {
			return Allocation{
				Kind:       AllocateNeed,
				Repository: c.Repository,
				Number:     c.Number,
				Key:        key,
				Input:      dec.Input,
				Reason:     a.Reason,
			}, true
		}
	}
	for _, role := range reviewRoles {
		if a, ok := startAction(dec.Actions, role); ok {
			return Allocation{
				Kind:       AllocateStart,
				Repository: c.Repository,
				Number:     c.Number,
				Key:        key,
				Role:       role,
				Round:      dec.Rounds.NextRound[role],
				Input:      dec.Input,
				Vendor:     dec.Vendor,
				Model:      dec.Model,
				Path:       dec.Path,
				Criteria:   dec.Criteria.Value,
				Rounds:     dec.Rounds,
				Reason:     a.Reason,
			}, true
		}
	}
	return Allocation{}, false
}

func hasStopAction(actions []workflow.Action) bool {
	return slices.ContainsFunc(actions, func(a workflow.Action) bool {
		return a.Kind == workflow.ActionStop
	})
}

func startAction(
	actions []workflow.Action, step string,
) (workflow.Action, bool) {
	for _, a := range actions {
		if a.Step == step && a.Kind == workflow.ActionStart {
			return a, true
		}
	}
	return workflow.Action{}, false
}

func candidateKey(c Candidate) string {
	if c.Key != "" {
		return strings.ToLower(c.Key)
	}
	return strings.ToLower(c.Repository) + "#" + strconv.Itoa(c.Number)
}
