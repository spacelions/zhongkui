// allocate.go chooses which eligible pull request takes a free concurrent
// review slot (oldest first, primary review before security review, checking
// older contenders before younger ones) and builds the exact result form
// specification for the allocated review.

package pullrequest

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/spacelions/zhongkui/internal/assemble/issue"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/workflow"
)

var reviewRoles = [2]string{
	assemblepullrequest.StepReview,
	assemblepullrequest.StepSecurityReview,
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
	Decision   assemblepullrequest.Decision
}

// Allocation is the single oldest actionable choice returned by Allocate.
type Allocation struct {
	Kind       AllocationKind
	Repository string
	Number     int
	Key        string
	Role       string
	Round      int
	Input      assemblepullrequest.Input
	Vendor     string
	Model      string
	Path       assemblepullrequest.Scope
	Criteria   issue.CriteriaResult
	Rounds     assemblepullrequest.RoundPlan
	Reason     string
}

// LiveCount returns the number of runs currently occupying a live process
// slot. Only running attempts occupy slots; posting runs occupy none.
func LiveCount(runs []assemblepullrequest.ReviewRun) int {
	n := 0
	for _, r := range runs {
		if r.State == assemblepullrequest.ReviewRunning {
			n++
		}
	}
	return n
}

// FreeSlots returns how many of maxLiveRuns concurrent review slots are
// currently free.
func FreeSlots(maxLiveRuns int, runs []assemblepullrequest.ReviewRun) int {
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

// ReviewerDisplayName formats a configured vendor name for headings and
// instructions (for example, "gemini" becomes "Gemini").
func ReviewerDisplayName(vendor string) string {
	trimmed := strings.TrimSpace(vendor)
	if trimmed == "" {
		return ""
	}
	r, size := utf8.DecodeRuneInString(trimmed)
	return string(unicode.ToUpper(r)) + trimmed[size:]
}

// BuildFormSpec builds the result form specification for alloc. It excludes
// alloc.Round from ManualRounds so form.ValidateSpec accepts a round that
// shares its number with a manual review, and populates acceptance criteria
// fields only for primary pull request reviews with a linked issue.
func BuildFormSpec(alloc Allocation) form.Spec {
	formName := form.Review
	if alloc.Role == assemblepullrequest.StepSecurityReview {
		formName = form.SecurityReview
	}
	spec := form.Spec{
		Form:        formName,
		Version:     form.Version,
		Reviewer:    ReviewerDisplayName(alloc.Vendor),
		Round:       alloc.Round,
		EarlierOpen: slices.Clone(alloc.Rounds.OpenFindings[alloc.Role]),
		ManualRounds: filterManualRounds(
			alloc.Rounds.ManualRounds[alloc.Role], alloc.Round,
		),
	}
	if formName == form.Review && alloc.Criteria.HasIssue {
		spec.HasIssue = true
		spec.Criteria = slices.Clone(alloc.Criteria.IDs)
		spec.UnnumberedCriteria = alloc.Criteria.Unnumbered
	}
	return spec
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
	return pullRequestKey(c.Repository, c.Number)
}

func filterManualRounds(rounds []int, currentRound int) []int {
	var out []int
	for _, r := range rounds {
		if r >= 1 && r != currentRound && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

func sameAllocation(a, b Allocation) bool {
	return a.Kind == AllocateStart && a.Key == b.Key && a.Role == b.Role &&
		a.Round == b.Round && a.Input == b.Input && a.Vendor == b.Vendor &&
		a.Model == b.Model && a.Path == b.Path
}

func fallbackFormSpec(run store.Run) form.Spec {
	formName := form.Review
	if run.Role == assemblepullrequest.StepSecurityReview {
		formName = form.SecurityReview
	}
	return form.Spec{
		Form: formName, Version: cmp.Or(run.FormVersion, form.Version),
		Reviewer: ReviewerDisplayName(run.Vendor), Round: run.Round,
	}
}

func linkedIdentifier(p github.PullRequest) string {
	ref := assemblepullrequest.ExtractIssueID(p.Title)
	if ref.Kind != assemblepullrequest.IssueFound {
		return ""
	}
	return ref.Identifier
}

func pullRequestKey(repo string, number int) string {
	return strings.ToLower(repo) + "#" + strconv.Itoa(number)
}

func buildInstructionInput(
	alloc Allocation, mainSHA, title string,
	hasSecurityRules bool, paths runner.Paths,
) InstructionInput {
	var unverified []string
	if !alloc.Criteria.HasIssue {
		unverified = append(unverified,
			"no linked Linear issue; behavior acceptance criteria not verified")
	}
	if !hasSecurityRules {
		unverified = append(unverified,
			"mechanical security scan rules are not configured on main yet")
	}
	return InstructionInput{
		Role: alloc.Role, Path: alloc.Path, Repository: alloc.Repository,
		Number: alloc.Number, Round: alloc.Round,
		Reviewer: ReviewerDisplayName(alloc.Vendor),
		HeadSHA:  alloc.Input.Head, MainSHA: mainSHA,
		IssueIdentifier: assemblepullrequest.ExtractIssueID(title).Identifier,
		Criteria:        alloc.Criteria,
		OpenFindings:    alloc.Rounds.OpenFindings[alloc.Role],
		ManualRounds:    alloc.Rounds.ManualRounds[alloc.Role],
		Unverified:      unverified,
		CheckoutDir:     paths.CheckoutDir, MaterialDir: paths.MaterialDir,
		ScratchDir: paths.ScratchDir, ResultFile: paths.ResultPath,
		FormVersion: form.Version,
	}
}
