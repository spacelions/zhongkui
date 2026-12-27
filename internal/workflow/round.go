// This file works out which round number a workflow's judge steps share and
// which earlier required items are still open. It matches lost replies by
// receipt marker, counts author-owned manual headings without letting a
// heading close an item, and keeps failures and stops from taking a round.

package workflow

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const receiptTagSuffix = "-->"

// ExtractReceiptMarker returns the opaque marker inside a trailing receipt
// tag starting with prefix, or "" when no valid receipt tag is present.
func ExtractReceiptMarker(prefix, body string) string {
	s := strings.TrimRight(body, " \t\r\n")
	if prefix == "" || !strings.HasSuffix(s, receiptTagSuffix) {
		return ""
	}
	end := len(s) - len(receiptTagSuffix)
	idx := strings.LastIndex(s[:end], prefix)
	if idx < 0 {
		return ""
	}
	inner := strings.TrimSpace(s[idx+len(prefix) : end])
	if inner == "" || strings.ContainsAny(inner, " \t\r\n<>") {
		return ""
	}
	return inner
}

// ParseManualHeading recognizes an opening line of the form
// **Round <N> <stepName> (<author>)** for any step name in stepNames, matching
// longer step names before shorter prefixes.
func ParseManualHeading(stepNames []string, body string) (ManualHeading, bool) {
	first, _, _ := strings.Cut(body, "\n")
	rest, ok := strings.CutPrefix(strings.TrimSuffix(first, "\r"), "**Round ")
	if !ok {
		return ManualHeading{}, false
	}
	rest, ok = strings.CutSuffix(rest, ")**")
	if !ok {
		return ManualHeading{}, false
	}
	numStr, afterNum, ok := strings.Cut(rest, " ")
	if !ok || numStr == "" || numStr[0] < '1' || numStr[0] > '9' {
		return ManualHeading{}, false
	}
	round, err := strconv.Atoi(numStr)
	if err != nil {
		return ManualHeading{}, false
	}
	for _, name := range sortedStepNames(stepNames) {
		author, matched := strings.CutPrefix(afterNum, name+" (")
		if !matched {
			continue
		}
		if strings.TrimSpace(author) == "" ||
			strings.ContainsAny(author, "()") ||
			strings.ContainsFunc(author, unicode.IsControl) {
			return ManualHeading{}, false
		}
		return ManualHeading{Step: name, Round: round, Author: author}, true
	}
	return ManualHeading{}, false
}

func sortedStepNames(stepNames []string) []string {
	out := make([]string, 0, len(stepNames))
	for _, name := range stepNames {
		if name != "" {
			out = append(out, name)
		}
	}
	slices.SortFunc(out, func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b))
	})
	return out
}

type roundLedger struct {
	judgeSteps []string
	runs       []StepRun
	reconciled map[string]string
	counted    map[int]bool
	committed  map[Input]int
	highest    int
}

// ReconcileRounds reconciles pending delivery receipts, counts completed and
// manual rounds once, assigns the shared next round per judge step, collects
// unsettled earlier items, and reports completed step signals on currentInput.
func ReconcileRounds(
	steps []Step, currentInput Input, markerPrefix string,
	countExisting bool, runs []StepRun, replies []SubmittedReply,
) RoundPlan {
	judgeSteps := judgeStepNames(steps)
	reconciled, matched := reconcileReceipts(markerPrefix, runs, replies)
	manualByStep, highestManual, counted := collectManualRounds(
		judgeSteps, replies, matched,
	)
	l := roundLedger{
		judgeSteps, runs, reconciled, counted, map[Input]int{}, highestManual,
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
	nextRound, waitFirst := l.assignNextRounds(currentInput, countExisting)
	return RoundPlan{
		l.highest, waitFirst, nextRound, l.openFindings(),
		manualByStep, reconciled, l.currentSignals(currentInput),
	}
}

func reconcileReceipts(
	markerPrefix string, runs []StepRun, replies []SubmittedReply,
) (map[string]string, map[int]bool) {
	reconciled, matched := map[string]string{}, map[int]bool{}
	markers, links := map[string]StepRun{}, map[string]bool{}
	for _, run := range runs {
		if run.Marker != "" {
			markers[run.Marker] = run
		}
		links[run.Link] = run.Link != ""
	}
	for i, reply := range replies {
		if links[reply.Link] {
			matched[i] = true
		}
		if run, ok := matchReceiptRun(markerPrefix, reply, markers); ok {
			matched[i] = true
			if run.State == RunPosting && reply.AuthorOwned && reply.Active {
				reconciled[run.ID] = reply.Link
			}
		}
	}
	return reconciled, matched
}

func matchReceiptRun(
	markerPrefix string, reply SubmittedReply, markers map[string]StepRun,
) (StepRun, bool) {
	marker := ExtractReceiptMarker(markerPrefix, reply.Body)
	run, exists := markers[marker]
	if marker == "" || !exists ||
		(run.Input.Head != "" && reply.TargetHead != run.Input.Head) {
		return StepRun{}, false
	}
	return run, true
}

func collectManualRounds(
	judgeSteps []string, replies []SubmittedReply, matched map[int]bool,
) (map[string][]int, int, map[int]bool) {
	byStep, counted, highest := map[string][]int{}, map[int]bool{}, 0
	for i, reply := range replies {
		if matched[i] || !reply.AuthorOwned || !reply.Active {
			continue
		}
		h, ok := ParseManualHeading(judgeSteps, reply.Body)
		if !ok {
			continue
		}
		counted[h.Round], highest = true, max(highest, h.Round)
		if !slices.Contains(byStep[h.Step], h.Round) {
			byStep[h.Step] = append(byStep[h.Step], h.Round)
		}
	}
	for step := range byStep {
		slices.Sort(byStep[step])
	}
	return byStep, highest, counted
}

func isEffectiveCompleted(run StepRun, reconciled map[string]string) bool {
	_, ok := reconciled[run.ID]
	return run.State == RunCompleted || (run.State == RunPosting && ok)
}

func (l roundLedger) assignNextRounds(
	current Input, countExisting bool,
) (map[string]int, bool) {
	out := make(map[string]int, len(l.judgeSteps))
	if len(l.judgeSteps) == 0 {
		return out, false
	}
	r := cmp.Or(
		l.committed[current], l.activeRound(current), l.retryRound(current),
	)
	waitFirst := false
	if r == 0 && !countExisting {
		r = 1
	} else if r == 0 {
		r = l.highest + 1
		hasFirst := slices.ContainsFunc(l.runs, func(run StepRun) bool {
			return run.Step == l.judgeSteps[0] && run.Input == current
		})
		waitFirst = len(l.judgeSteps) > 1 && !hasFirst
	}
	for _, step := range l.judgeSteps {
		out[step] = r
	}
	return out, waitFirst
}

func (l roundLedger) activeRound(current Input) int {
	for _, step := range l.judgeSteps {
		if i := slices.IndexFunc(l.runs, func(r StepRun) bool {
			return r.Step == step && r.Input == current && r.Round > 0 &&
				!isEffectiveCompleted(r, l.reconciled) &&
				(r.State == RunRunning || r.State == RunPosting)
		}); i >= 0 {
			return l.runs[i].Round
		}
	}
	return 0
}

func (l roundLedger) retryRound(current Input) int {
	for _, step := range l.judgeSteps {
		fails, latest := 0, 0
		for _, r := range l.runs {
			if r.Step == step && r.Input == current && r.State == RunFailed {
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

func (l roundLedger) openFindings() map[string][]ItemRef {
	out := map[string][]ItemRef{}
	for _, step := range l.judgeSteps {
		if list := l.openFindingsForStep(step); len(list) > 0 {
			out[step] = list
		}
	}
	return out
}

func (l roundLedger) openFindingsForStep(step string) []ItemRef {
	var done []StepRun
	for _, run := range l.runs {
		if run.Step == step && isEffectiveCompleted(run, l.reconciled) {
			done = append(done, run)
		}
	}
	slices.SortFunc(done, func(a, b StepRun) int {
		return cmp.Or(cmp.Compare(a.Round, b.Round), a.Ended.Compare(b.Ended),
			a.Started.Compare(b.Started), cmp.Compare(a.ID, b.ID))
	})
	open := map[ItemRef]struct{}{}
	for _, run := range done {
		for _, e := range run.Earlier {
			if ref := (ItemRef{e.Round, e.Number}); e.Settled {
				delete(open, ref)
			} else {
				open[ref] = struct{}{}
			}
		}
		for _, it := range run.MustChange {
			open[ItemRef{run.Round, it.Number}] = struct{}{}
		}
	}
	return slices.SortedFunc(maps.Keys(open), func(a, b ItemRef) int {
		return cmp.Or(cmp.Compare(a.Round, b.Round), cmp.Compare(a.Number, b.Number))
	})
}

func (l roundLedger) currentSignals(cur Input) map[string]SignalAnswer {
	out := map[string]SignalAnswer{}
	for _, step := range l.judgeSteps {
		for _, r := range l.runs {
			if r.Step == step && r.Input == cur &&
				isEffectiveCompleted(r, l.reconciled) && r.Signal != SignalNone {
				out[step] = SignalAnswer{r.Signal, r.SignalReason}
				break
			}
		}
	}
	return out
}
