// record.go refreshes and persists pull request review decisions in zk's
// database from unified store snapshots, evaluates stored pull requests and
// prior runs into candidates, and keeps waiting start times steady across
// sweeps while a pull request's input, action and reason stay equal.

package pullrequest

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/workflow"
)

func (w *Worker) refreshDecisions(
	ctx context.Context,
) ([]Candidate, time.Time, error) {
	snap, err := store.ReadSnapshot[linear.Issue, github.PullRequest](
		ctx, w.store,
	)
	if err != nil {
		return nil, time.Time{}, err
	}
	now := time.Now().UTC().Round(0)
	cands, err := w.evaluateSnapshot(snap, now)
	if err != nil {
		return nil, time.Time{}, err
	}
	openKeys := map[string]bool{}
	merged := map[string]store.ReviewDecision{}
	var earliest time.Time
	for _, c := range cands {
		openKeys[c.Key] = true
		if c.Decision.Legacy || c.Decision.Ended {
			continue
		}
		if needsDiff(c.Decision) {
			if prev, ok := snap.Reviews[c.Key]; ok {
				merged[c.Key] = prev
			}
			continue
		}
		merged[c.Key] = toStoredDecision(
			now, c.Decision, snap.Reviews[c.Key],
		)
		earliest = earlierDue(earliest, workerDue(now, c.Decision))
	}
	for k := range w.diffs.failures {
		if !openKeys[k] {
			delete(w.diffs.failures, k)
		}
	}
	return cands, earliest, w.persist(ctx, snap.Reviews, merged)
}

func (w *Worker) evaluateSnapshot(
	snap store.Snapshot[linear.Issue, github.PullRequest], now time.Time,
) ([]Candidate, error) {
	pulls := slices.Clone(snap.PullRequests)
	slices.SortFunc(pulls, func(a, b github.PullRequest) int {
		return cmp.Or(
			a.CreatedAt.Compare(b.CreatedAt), cmp.Compare(a.Key(), b.Key()),
		)
	})
	runsByPull := map[string][]store.Run{}
	for _, r := range snap.Runs {
		k := pullRequestKey(r.Repository, r.Number)
		runsByPull[k] = append(runsByPull[k], r)
	}
	cands := make([]Candidate, 0, len(pulls))
	for _, p := range pulls {
		key := p.Key()
		pSnap := store.PullRequestSnapshot[linear.Issue, github.PullRequest]{
			State: snap.State, PullRequest: p, Found: true,
			Issues: matchSnapIssues(p.Title, snap.Issues),
		}
		absent := assemblepullrequest.DiffFact{Presence: assemble.Absent}
		facts, err := buildFacts(
			pSnap, p.Repository.NameWithOwner, p.Number, runsByPull[key], absent,
		)
		if err != nil {
			return nil, err
		}
		facts.Diff = w.diffs.lookup(now, diffTarget{
			key, facts.Repository, facts.MainSHA, facts.HeadSHA,
		})
		dec := applyPrepBackoff(
			now, facts, assemblepullrequest.Decide(now, facts), w.prepFails,
		)
		cands = append(cands, Candidate{
			Repository: facts.Repository, Number: p.Number, Key: key,
			CreatedAt: facts.CreatedAt, Decision: dec,
		})
	}
	return cands, nil
}

func (w *Worker) persist(
	ctx context.Context, existing, merged map[string]store.ReviewDecision,
) error {
	same, err := sameReviews(existing, merged)
	if err != nil || same {
		return err
	}
	return w.store.KeepReviews(ctx, merged)
}

func (w *Worker) runCancelled(
	ctx context.Context, run store.Run,
) (bool, string, error) {
	snap, err := store.ReadPullRequestSnapshot[
		linear.Issue, github.PullRequest,
	](ctx, w.store, run.Repository, run.Number, linkedIdentifier)
	if err != nil {
		return false, "", err
	}
	absent := assemblepullrequest.DiffFact{Presence: assemble.Absent}
	facts, err := buildFacts(snap, run.Repository, run.Number, nil, absent)
	if err != nil {
		return false, "", err
	}
	if ended, reason := assemblepullrequest.CheckEnded(facts); ended {
		return true, reason, nil
	}
	if facts.GitHubLook.Current && facts.HeadSHA != "" &&
		facts.HeadSHA != run.HeadSHA {
		return true, "head commit changed", nil
	}
	_, crit, _ := assemblepullrequest.ResolveCriteria(
		facts.Title, facts.LinearLook, facts.Issue,
	)
	if crit.Presence == assemble.Known && crit.Value.Text != run.Criteria {
		return true, "acceptance criteria changed", nil
	}
	return false, "", nil
}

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
	for _, role := range reviewRoles {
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

func needsDiff(dec assemblepullrequest.Decision) bool {
	return slices.ContainsFunc(dec.Actions, func(a workflow.Action) bool {
		return a.Kind == workflow.ActionNeed
	})
}

func workerDue(now time.Time, dec assemblepullrequest.Decision) time.Time {
	if !dec.HasInput {
		return time.Time{}
	}
	var earliest time.Time
	for _, a := range dec.Actions {
		if a.Due.After(now) {
			earliest = earlierDue(earliest, a.Due)
		}
	}
	return earliest
}

func earlierDue(a, b time.Time) time.Time {
	if a.IsZero() || (!b.IsZero() && b.Before(a)) {
		return b
	}
	return a
}

func sameReviews(a, b map[string]store.ReviewDecision) (bool, error) {
	if len(a) == 0 && len(b) == 0 {
		return true, nil
	}
	rawA, errA := json.Marshal(a)
	rawB, errB := json.Marshal(b)
	return bytes.Equal(rawA, rawB), errors.Join(errA, errB)
}
