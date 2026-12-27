// prround.go reconciles pull request review rounds, unsettled must-change
// items and primary review security signals across stored runs and submitted
// reviews. Failures and cancellations consume no round, and a manual heading
// alone neither settles findings nor triggers security review.

package assemble

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/workflow"
)

var reviewRoles = [2]string{StepReview, StepSecurityReview}

// ReviewState is the stored lifecycle state of one PR review attempt.
type ReviewState string

// Stored lifecycle states for a pull request review run.
const (
	ReviewRunning   ReviewState = "running"
	ReviewPosting   ReviewState = "posting"
	ReviewCompleted ReviewState = "completed"
	ReviewFailed    ReviewState = "failed"
	ReviewCancelled ReviewState = "cancelled"
)

// FindingRef identifies one earlier open must-change item by round and number.
type FindingRef struct{ Round, Number int }

// FindingItem is one must-change finding reported by a completed review.
type FindingItem struct {
	Number int
	Title  string
}

// FindingSettlement records whether a later completed review settled an
// earlier finding.
type FindingSettlement struct {
	Round, Number int
	Settled       bool
	Why           string
}

// SecuritySignal is the current primary review's answer on security review.
type SecuritySignal string

// Possible answers returned by a primary review for security_review.needed.
const (
	SignalNone   SecuritySignal = ""
	SignalYes    SecuritySignal = "yes"
	SignalNo     SecuritySignal = "no"
	SignalUnsure SecuritySignal = "unsure"
)

// SecuritySignalAnswer pairs a completed review's signal with its reason.
type SecuritySignalAnswer struct {
	Signal SecuritySignal
	Reason string
}

// ReviewRun is the stored record of one pull request review attempt.
type ReviewRun struct {
	ID, Role, Vendor    string
	Input               Input
	Round, FindingCount int
	State               ReviewState
	Started, Ended      time.Time
	Reason, Verdict     string
	MustChange          []FindingItem
	Earlier             []FindingSettlement
	SecuritySignal      SecuritySignal
	SecurityReason      string
	Marker, Link        string
	PostRetryAt         time.Time
}

// RoundPlan holds reconciled round numbers, open items, manual rounds,
// recovered delivery links and primary security signals.
type RoundPlan struct {
	HighestCounted  int
	WaitForPrimary  bool
	NextRound       map[string]int
	OpenFindings    map[string][]FindingRef
	ManualRounds    map[string][]int
	ReconciledLinks map[string]string
	Signals         map[string]SecuritySignalAnswer
}

// ApplyReconciled returns a copy of runs with any posting run whose ID appears
// in reconciled promoted to ReviewCompleted with its recovered link.
func ApplyReconciled(
	runs []ReviewRun, reconciled map[string]string,
) []ReviewRun {
	if len(runs) == 0 {
		return nil
	}
	out := make([]ReviewRun, len(runs))
	for i, r := range runs {
		if link, ok := reconciled[r.ID]; ok && r.State == ReviewPosting {
			r.State = ReviewCompleted
			r.Link = cmp.Or(r.Link, link)
		}
		out[i] = r
	}
	return out
}

type roundLedger struct {
	runs       []ReviewRun
	reconciled map[string]string
	counted    map[int]bool
	committed  map[Input]int
	highest    int
}

// ReconcileRounds reconciles posting receipts, counts completed and manual
// rounds once, assigns the shared next round per role, tracks unsettled
// earlier items, and reports completed security signals on current.
func ReconcileRounds(
	current Input, primaryPlanned bool,
	runs []ReviewRun, reviews []SubmittedReview,
) RoundPlan {
	reconciled, matched := reconcileReceipts(runs, reviews)
	manualByRole, highestManual, counted := collectManualRounds(reviews, matched)
	l := roundLedger{runs, reconciled, counted, map[Input]int{}, highestManual}
	for _, run := range runs {
		if !isEffectiveCompleted(run, reconciled) || run.Round < 1 {
			continue
		}
		l.counted[run.Round], l.highest = true, max(l.highest, run.Round)
		if _, exists := l.committed[run.Input]; !exists {
			l.committed[run.Input] = run.Round
		}
	}
	nextRound, waitPrimary := l.assignNextRounds(current, primaryPlanned)
	return RoundPlan{
		l.highest, waitPrimary, nextRound, l.openFindings(),
		manualByRole, reconciled, l.currentSignals(current),
	}
}

func isEffectiveCompleted(run ReviewRun, reconciled map[string]string) bool {
	_, ok := reconciled[run.ID]
	return run.State == ReviewCompleted || (run.State == ReviewPosting && ok)
}

func (l roundLedger) assignNextRounds(
	current Input, primaryPlanned bool,
) (map[string]int, bool) {
	r := cmp.Or(
		l.committed[current], l.activeRound(current), l.retryRound(current),
	)
	if r > 0 {
		return map[string]int{StepReview: r, StepSecurityReview: r}, false
	}
	if !primaryPlanned {
		return map[string]int{StepSecurityReview: 1}, false
	}
	next := l.highest + 1
	hasPrimary := slices.ContainsFunc(l.runs, func(run ReviewRun) bool {
		return run.Role == StepReview && run.Input == current
	})
	return map[string]int{StepReview: next, StepSecurityReview: next}, !hasPrimary
}

func (l roundLedger) activeRound(current Input) int {
	for _, role := range reviewRoles {
		if i := slices.IndexFunc(l.runs, func(r ReviewRun) bool {
			return r.Role == role && r.Input == current && r.Round > 0 &&
				!isEffectiveCompleted(r, l.reconciled) &&
				(r.State == ReviewRunning || r.State == ReviewPosting)
		}); i >= 0 {
			return l.runs[i].Round
		}
	}
	return 0
}

func (l roundLedger) retryRound(current Input) int {
	for _, role := range reviewRoles {
		fails, latest := 0, 0
		for _, r := range l.runs {
			if r.Role == role && r.Input == current && r.State == ReviewFailed {
				fails, latest = fails+1, cmp.Or(r.Round, latest)
			}
		}
		if fails > 0 && fails < workflow.MaxFailedRuns &&
			latest > l.highest && !l.counted[latest] {
			return latest
		}
	}
	return 0
}

func (l roundLedger) openFindings() map[string][]FindingRef {
	out := map[string][]FindingRef{}
	for _, role := range reviewRoles {
		if list := l.openFindingsForRole(role); len(list) > 0 {
			out[role] = list
		}
	}
	return out
}

func (l roundLedger) openFindingsForRole(role string) []FindingRef {
	var done []ReviewRun
	for _, run := range l.runs {
		if run.Role == role && isEffectiveCompleted(run, l.reconciled) {
			done = append(done, run)
		}
	}
	slices.SortFunc(done, func(a, b ReviewRun) int {
		return cmp.Or(cmp.Compare(a.Round, b.Round), a.Ended.Compare(b.Ended),
			a.Started.Compare(b.Started), cmp.Compare(a.ID, b.ID))
	})
	open := map[FindingRef]struct{}{}
	for _, run := range done {
		for _, e := range run.Earlier {
			if ref := (FindingRef{e.Round, e.Number}); e.Settled {
				delete(open, ref)
			} else {
				open[ref] = struct{}{}
			}
		}
		for _, it := range run.MustChange {
			open[FindingRef{run.Round, it.Number}] = struct{}{}
		}
	}
	return slices.SortedFunc(maps.Keys(open), func(a, b FindingRef) int {
		return cmp.Or(cmp.Compare(a.Round, b.Round), cmp.Compare(a.Number, b.Number))
	})
}

func (l roundLedger) currentSignals(cur Input) map[string]SecuritySignalAnswer {
	out := map[string]SecuritySignalAnswer{}
	for _, role := range reviewRoles {
		for _, r := range l.runs {
			if r.Role == role && r.Input == cur &&
				isEffectiveCompleted(r, l.reconciled) &&
				r.SecuritySignal != SignalNone {
				out[role] = SecuritySignalAnswer{r.SecuritySignal, r.SecurityReason}
				break
			}
		}
	}
	return out
}
