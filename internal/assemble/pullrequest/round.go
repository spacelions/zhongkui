// round.go reconciles pull request review rounds, unsettled must-change items
// and primary review security signals across stored runs and submitted
// reviews. Failures and cancellations consume no round, and a manual heading
// alone neither settles findings nor triggers security review.

package pullrequest

import (
	"cmp"
	"maps"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/github"

	"github.com/spacelions/zhongkui/internal/check/form"
	"github.com/spacelions/zhongkui/internal/workflow"
)

var reviewRoles = [2]string{StepReview, StepSecurityReview}

// ReviewState is the stored lifecycle state of one review attempt.
type ReviewState string

// Stored lifecycle states for a pull request review run.
const (
	ReviewRunning   ReviewState = "running"
	ReviewPosting   ReviewState = "posting"
	ReviewCompleted ReviewState = "completed"
	ReviewFailed    ReviewState = "failed"
	ReviewCancelled ReviewState = "cancelled"
)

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
	MustChange          []form.MustChange
	Earlier             []form.EarlierStatus
	SecuritySignal      SecuritySignal
	SecurityReason      string
	Marker, Link        string
	PostRetryAt         time.Time
}

// RoundPlan holds reconciled round numbers, open items, manual rounds,
// recovered delivery links and primary security signals.
type RoundPlan struct {
	HighestCounted  int
	NextRound       map[string]int
	OpenFindings    map[string][]form.EarlierRef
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
	current Input, runs []ReviewRun, reviews []github.Review,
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
	return RoundPlan{
		HighestCounted:  l.highest,
		NextRound:       l.assignNextRounds(current),
		OpenFindings:    l.openFindings(),
		ManualRounds:    manualByRole,
		ReconciledLinks: reconciled,
		Signals:         l.currentSignals(current),
	}
}

func isEffectiveCompleted(run ReviewRun, reconciled map[string]string) bool {
	_, ok := reconciled[run.ID]
	return run.State == ReviewCompleted || (run.State == ReviewPosting && ok)
}

func reviewTimestamp(r ReviewRun) time.Time {
	if !r.Ended.IsZero() {
		return r.Ended
	}
	return r.Started
}

func (l roundLedger) assignNextRounds(current Input) map[string]int {
	r := cmp.Or(
		l.committed[current], l.activeRound(current), l.retryRound(current),
	)
	if r == 0 {
		r = l.highest + 1
	}
	return map[string]int{StepReview: r, StepSecurityReview: r}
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

func (l roundLedger) openFindings() map[string][]form.EarlierRef {
	out := map[string][]form.EarlierRef{}
	for _, role := range reviewRoles {
		if list := l.openFindingsForRole(role); len(list) > 0 {
			out[role] = list
		}
	}
	return out
}

func (l roundLedger) openFindingsForRole(role string) []form.EarlierRef {
	var done []ReviewRun
	for _, run := range l.runs {
		if run.Role == role && isEffectiveCompleted(run, l.reconciled) {
			done = append(done, run)
		}
	}
	slices.SortFunc(done, func(a, b ReviewRun) int {
		return cmp.Or(
			reviewTimestamp(a).Compare(reviewTimestamp(b)),
			a.Started.Compare(b.Started),
			cmp.Compare(a.Round, b.Round),
			cmp.Compare(a.ID, b.ID),
		)
	})
	open := map[form.EarlierRef]struct{}{}
	for _, run := range done {
		for _, e := range run.Earlier {
			ref := form.EarlierRef{Round: e.Round, Number: e.Number}
			if e.Settled {
				delete(open, ref)
			} else {
				open[ref] = struct{}{}
			}
		}
		for _, it := range run.MustChange {
			ref := form.EarlierRef{Round: run.Round, Number: it.Number}
			open[ref] = struct{}{}
		}
	}
	return slices.SortedFunc(maps.Keys(open), func(a, b form.EarlierRef) int {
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
