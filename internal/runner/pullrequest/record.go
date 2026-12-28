// record.go converts pure pull request decisions for
// internal/runner/pullrequest into the compact records saved in zk's database
// and keeps waiting start times steady across sweeps while a pull request's
// input, action and reason stay the same.

package pullrequest

import (
	"time"

	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/workflow"
)

func toStoredDecision(
	now time.Time, dec assemblepullrequest.Decision, prev store.ReviewDecision,
) store.ReviewDecision {
	actions := make([]store.ReviewAction, len(dec.Actions))
	for i, a := range dec.Actions {
		actions[i] = store.ReviewAction{
			Kind: string(a.Kind), Step: a.Step, Reason: a.Reason, Due: a.Due,
		}
	}
	stored := store.ReviewDecision{
		HeadSHA: dec.Input.Head, Criteria: dec.Input.Detail,
		HasInput: dec.HasInput, Path: string(dec.Path),
		Vendor: dec.Vendor, Skipped: dec.Skipped,
		WaitReason: dec.WaitReason, WaitDue: dec.WaitDue,
		PrimaryRound:  dec.Rounds.NextRound[assemblepullrequest.StepReview],
		SecurityRound: dec.Rounds.NextRound[assemblepullrequest.StepSecurityReview],
		Actions:       actions,
	}
	stored.WaitSince = preserveWaitSince(now, stored, prev)
	return stored
}

func preserveWaitSince(
	now time.Time, cur, prev store.ReviewDecision,
) map[string]time.Time {
	if cur.Skipped {
		return nil
	}
	sameInput := prev.HeadSHA == cur.HeadSHA &&
		prev.Criteria == cur.Criteria && prev.HasInput == cur.HasInput
	if !cur.HasInput || cur.Path == "" {
		return preStepWaitSince(now, sameInput, cur, prev)
	}
	return stepWaitSince(now, sameInput, cur, prev)
}

func preStepWaitSince(
	now time.Time, sameInput bool, cur, prev store.ReviewDecision,
) map[string]time.Time {
	if cur.WaitReason == "" {
		return nil
	}
	since := now
	if sameInput && (!prev.HasInput || prev.Path == "") &&
		preStepKind(prev.Actions) == preStepKind(cur.Actions) &&
		prev.WaitReason == cur.WaitReason {
		if t := prev.WaitSince[""]; !t.IsZero() {
			since = t
		}
	}
	return map[string]time.Time{"": since}
}

func stepWaitSince(
	now time.Time, sameInput bool, cur, prev store.ReviewDecision,
) map[string]time.Time {
	sameStep := sameInput && prev.HasInput && prev.Path != ""
	out := map[string]time.Time{}
	for _, role := range []string{
		assemblepullrequest.StepReview,
		assemblepullrequest.StepSecurityReview,
	} {
		act, ok := findAction(cur.Actions, role)
		if !ok || skipRoleWait(role, act.Kind) {
			continue
		}
		out[role] = roleWaitSince(now, sameStep, role, act, prev)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func skipRoleWait(role, kind string) bool {
	return kind == string(workflow.ActionDone) ||
		(role == assemblepullrequest.StepSecurityReview &&
			kind == string(workflow.ActionWait))
}

func roleWaitSince(
	now time.Time, sameStep bool, role string,
	act store.ReviewAction, prev store.ReviewDecision,
) time.Time {
	pAct, pOK := findAction(prev.Actions, role)
	if sameStep && pOK && pAct.Kind == act.Kind && pAct.Reason == act.Reason {
		if t := prev.WaitSince[role]; !t.IsZero() {
			return t
		}
	}
	return now
}

func preStepKind(actions []store.ReviewAction) string {
	for _, a := range actions {
		if a.Kind == string(workflow.ActionAsk) {
			return a.Kind
		}
	}
	if len(actions) > 0 {
		return actions[0].Kind
	}
	return ""
}

func findAction(
	actions []store.ReviewAction, step string,
) (store.ReviewAction, bool) {
	for _, a := range actions {
		if a.Step == step {
			return a, true
		}
	}
	return store.ReviewAction{}, false
}
