// This file works out which round number a pull request's reviews share and
// which earlier must-change items are still open. It matches lost replies by
// receipt, counts viewer-written manual headings without letting a heading
// close an item, and keeps failures and stops from taking a round.

package workflow

import (
	"cmp"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

const (
	receiptTagPrefix = "<!-- zk:review-receipt:"
	receiptTagSuffix = "-->"
)

var (
	manualHeadingPattern = regexp.MustCompile(
		`^\*\*Round ([1-9][0-9]*) (security review|review) \(([^()]+)\)\*\*$`,
	)
	reviewRoles     = [2]string{StepReview, StepSecurityReview}
	submittedStates = []string{
		"APPROVED", "CHANGES_REQUESTED", "COMMENTED", "DISMISSED",
	}
)

// SubmittedReview is one submitted GitHub PR review for round reconciliation.
type SubmittedReview struct {
	ID, Author, State, Body, CommitOID, URL string
	ViewerDidAuthor                         bool
	SubmittedAt                             time.Time
}

// ManualReview is a viewer-authored manual review with no matching zk receipt.
type ManualReview struct {
	Role, Reviewer, ReviewID, URL string
	Round                         int
}

// OpenFinding is an unsettled must-change item carried forward per role.
type OpenFinding struct {
	Role, Title   string
	Round, Number int
}

// RoundPlan holds reconciled rounds, manual rounds, open findings and links.
type RoundPlan struct {
	PrimaryRound, SecurityRound, HighestCounted int
	WaitForPrimary                              bool
	ManualReviews                               []ManualReview
	ManualRoundsByRole                          map[string][]int
	OpenFindings                                map[string][]OpenFinding
	ReconciledLinks                             map[string]string
	CurrentPrimarySignal                        PrimarySecuritySignal
	CurrentPrimaryReason                        string
}

type findingKey struct{ round, number int }

// ExtractReceiptMarker returns the opaque marker from a trailing receipt tag.
func ExtractReceiptMarker(body string) (string, bool) {
	s := strings.TrimRight(body, " \t\r\n")
	idx := strings.LastIndex(s, receiptTagPrefix)
	if !strings.HasSuffix(s, receiptTagSuffix) || idx < 0 {
		return "", false
	}
	inner := strings.TrimSpace(
		s[idx+len(receiptTagPrefix) : len(s)-len(receiptTagSuffix)],
	)
	if inner == "" || strings.ContainsAny(inner, " \t\r\n<>") {
		return "", false
	}
	return inner, true
}

// ParseManualReview recognizes a viewer-authored submitted review opening with
// **Round N review (Name)** or **Round N security review (Name)**.
func ParseManualReview(rev SubmittedReview) (ManualReview, bool) {
	if !rev.ViewerDidAuthor ||
		!slices.Contains(submittedStates, strings.ToUpper(rev.State)) {
		return ManualReview{}, false
	}
	first, _, _ := strings.Cut(rev.Body, "\n")
	m := manualHeadingPattern.FindStringSubmatch(strings.TrimSuffix(first, "\r"))
	if m == nil {
		return ManualReview{}, false
	}
	round, err := strconv.Atoi(m[1])
	if err != nil || strings.TrimSpace(m[3]) == "" ||
		strings.ContainsFunc(m[3], unicode.IsControl) {
		return ManualReview{}, false
	}
	return ManualReview{m[2], m[3], rev.ID, rev.URL, round}, true
}

type roundLedger struct {
	runs       []ReviewRun
	reconciled map[string]string
	counted    map[int]bool
	committed  map[Input]int
	highest    int
}

// ReconcileRounds reconciles posting receipts, counts committed and manual
// rounds once, assigns the shared round for current, and tracks open findings.
func ReconcileRounds(
	current Input, primaryPlanned bool,
	runs []ReviewRun, reviews []SubmittedReview,
) RoundPlan {
	reconciled, matched := reconcilePostingReceipts(runs, reviews)
	manual, manualByRole := collectManualReviews(reviews, matched)
	l := roundLedger{runs, reconciled, map[int]bool{}, map[Input]int{}, 0}
	for _, m := range manual {
		l.counted[m.Round], l.highest = true, max(l.highest, m.Round)
	}
	for _, run := range runs {
		if !isEffectiveCompleted(run, reconciled) || run.Round < 1 {
			continue
		}
		l.counted[run.Round], l.highest = true, max(l.highest, run.Round)
		if _, exists := l.committed[run.Input]; !exists {
			l.committed[run.Input] = run.Round
		}
	}
	pRound, sRound, waitPrimary := l.assignCurrent(current, primaryPlanned)
	sig, why := l.currentPrimarySecurity(current)
	return RoundPlan{
		pRound, sRound, l.highest, waitPrimary, manual, manualByRole,
		l.openFindings(), reconciled, sig, why,
	}
}

func reconcilePostingReceipts(
	runs []ReviewRun, reviews []SubmittedReview,
) (map[string]string, map[int]bool) {
	reconciled, matched := map[string]string{}, map[int]bool{}
	markers, links := map[string]ReviewRun{}, map[string]bool{}
	for _, run := range runs {
		if run.Marker != "" {
			markers[run.Marker] = run
		}
		links[run.Link] = run.Link != ""
	}
	for i, rev := range reviews {
		if links[rev.URL] {
			matched[i] = true
		}
		if run, ok := matchReceiptRun(rev, markers); ok {
			matched[i] = true
			if run.State == RunPosting && rev.ViewerDidAuthor &&
				slices.Contains(submittedStates, strings.ToUpper(rev.State)) {
				reconciled[run.ID] = rev.URL
			}
		}
	}
	return reconciled, matched
}

func matchReceiptRun(
	rev SubmittedReview, markers map[string]ReviewRun,
) (ReviewRun, bool) {
	marker, ok := ExtractReceiptMarker(rev.Body)
	run, exists := markers[marker]
	if !ok || !exists ||
		(run.Input.HeadSHA != "" && rev.CommitOID != run.Input.HeadSHA) {
		return ReviewRun{}, false
	}
	return run, true
}

func collectManualReviews(
	reviews []SubmittedReview, matched map[int]bool,
) ([]ManualReview, map[string][]int) {
	var manual []ManualReview
	byRole := map[string][]int{}
	for i, rev := range reviews {
		if m, ok := ParseManualReview(rev); !matched[i] && ok {
			manual = append(manual, m)
			if !slices.Contains(byRole[m.Role], m.Round) {
				byRole[m.Role] = append(byRole[m.Role], m.Round)
			}
		}
	}
	for role := range byRole {
		slices.Sort(byRole[role])
	}
	return manual, byRole
}

func isEffectiveCompleted(run ReviewRun, reconciled map[string]string) bool {
	_, ok := reconciled[run.ID]
	return run.State == RunCompleted || (run.State == RunPosting && ok)
}

func (l roundLedger) assignCurrent(
	current Input, primaryPlanned bool,
) (int, int, bool) {
	if r := cmp.Or(
		l.committed[current], l.activeRound(current), l.retryRound(current),
	); r > 0 {
		return r, r, false
	}
	if !primaryPlanned {
		return 0, 1, false
	}
	hasPrimary := slices.ContainsFunc(l.runs, func(r ReviewRun) bool {
		return r.Role == StepReview && r.Input == current
	})
	return l.highest + 1, l.highest + 1, !hasPrimary
}

func (l roundLedger) activeRound(current Input) int {
	for _, role := range reviewRoles {
		if i := slices.IndexFunc(l.runs, func(r ReviewRun) bool {
			return r.Role == role && r.Input == current && r.Round > 0 &&
				!isEffectiveCompleted(r, l.reconciled) &&
				(r.State == RunRunning || r.State == RunPosting)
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
			if r.Role == role && r.Input == current && r.State == RunFailed {
				fails, latest = fails+1, cmp.Or(r.Round, latest)
			}
		}
		if fails > 0 && fails < MaxFailedRuns &&
			latest > l.highest && !l.counted[latest] {
			return latest
		}
	}
	return 0
}

func (l roundLedger) openFindings() map[string][]OpenFinding {
	out := map[string][]OpenFinding{}
	for _, role := range reviewRoles {
		if list := l.openFindingsForRole(role); len(list) > 0 {
			out[role] = list
		}
	}
	return out
}

func (l roundLedger) openFindingsForRole(role string) []OpenFinding {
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
	open := map[findingKey]OpenFinding{}
	for _, run := range done {
		for _, e := range run.Earlier {
			if k := (findingKey{e.Round, e.Number}); e.Settled {
				delete(open, k)
			} else if _, exists := open[k]; !exists {
				open[k] = OpenFinding{role, e.Why, e.Round, e.Number}
			}
		}
		for _, it := range run.MustChange {
			open[findingKey{run.Round, it.Number}] = OpenFinding{
				role, it.Title, run.Round, it.Number,
			}
		}
	}
	return slices.SortedFunc(maps.Values(open), func(a, b OpenFinding) int {
		return cmp.Or(cmp.Compare(a.Round, b.Round), cmp.Compare(a.Number, b.Number))
	})
}

func (l roundLedger) currentPrimarySecurity(
	cur Input,
) (PrimarySecuritySignal, string) {
	for _, r := range l.runs {
		if r.Role == StepReview && r.Input == cur &&
			isEffectiveCompleted(r, l.reconciled) {
			return r.SecuritySignal, r.SecurityReason
		}
	}
	return SignalNone, ""
}
