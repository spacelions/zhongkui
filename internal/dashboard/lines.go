// This file turns stored pull request review decisions into display lines when
// zk dashboard reads the store. It hides stale lines as soon as a pull request
// gets a new head commit or its linked acceptance criteria change, and keeps
// storage free of display state.

package dashboard

import (
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/assemble/issue"
	assemblepullrequest "github.com/spacelions/zhongkui/internal/assemble/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/workflow"
)

// LineStatus is the display state of one review line shown under a pull
// request.
type LineStatus string

// Display statuses for pull request review lines.
const (
	LineWaiting LineStatus = "waiting"
	LineBlocked LineStatus = "blocked"
)

// ReviewLine is one read-time display line projected for a pull request.
type ReviewLine struct {
	HeadSHA  string
	Criteria string
	Role     string
	Round    int
	Vendor   string
	Status   LineStatus
	Reason   string
	Since    time.Time
	RetryAt  time.Time
}

// PullRequestRow is one open pull request row rendered by the dashboard.
type PullRequestRow struct {
	Repository string
	Number     int
	Title      string
	Author     string
	Draft      bool
	UpdatedAt  time.Time
}

func toPullRequestRows(prs []forge.PullRequest) []PullRequestRow {
	if len(prs) == 0 {
		return nil
	}
	rows := make([]PullRequestRow, len(prs))
	for i, p := range prs {
		rows[i] = PullRequestRow{
			Repository: p.Repository(), Number: p.Number(), Title: p.Title(),
			Author: p.Author(), Draft: p.Draft(), UpdatedAt: p.UpdatedAt(),
		}
	}
	return rows
}

// projectReviewLines projects current display lines for open pull requests
// from stored review decisions, hiding stale lines immediately when a pull
// request head or unambiguously resolved criteria have changed.
func projectReviewLines(
	now time.Time,
	reviews map[string]store.ReviewDecision,
	pullRequests []forge.PullRequest,
	issues []tracker.Issue,
) map[string][]ReviewLine {
	if len(reviews) == 0 || len(pullRequests) == 0 {
		return nil
	}
	issuesByID := indexIssues(issues)
	var out map[string][]ReviewLine
	for _, pullRequest := range pullRequests {
		key := pullRequest.Key()
		dec, ok := reviews[key]
		if !ok {
			continue
		}
		lines := projectPullRequestLines(now, dec, pullRequest, issuesByID)
		if len(lines) == 0 {
			continue
		}
		if out == nil {
			out = map[string][]ReviewLine{}
		}
		out[key] = lines
	}
	return out
}

func indexIssues(issues []tracker.Issue) map[string][]tracker.Issue {
	byID := make(map[string][]tracker.Issue, len(issues))
	for _, i := range issues {
		key, err := tracker.ParseIssueKey(i.Identifier())
		if err != nil {
			continue
		}
		byID[key.Key()] = append(byID[key.Key()], i)
	}
	return byID
}

func projectPullRequestLines(
	now time.Time,
	dec store.ReviewDecision,
	pullRequest forge.PullRequest,
	issuesByID map[string][]tracker.Issue,
) []ReviewLine {
	if dec.Skipped {
		return nil
	}
	if dec.HeadSHA != "" && pullRequest.Head() != "" &&
		dec.HeadSHA != pullRequest.Head() {
		return nil
	}
	if dec.HasInput {
		if criteria, ok := currentCriteria(pullRequest.Title(), issuesByID); ok &&
			dec.Criteria != criteria {
			return nil
		}
	}
	if !dec.HasInput || dec.Path == "" {
		return preStepLines(now, dec)
	}
	return roleLines(now, dec)
}

func currentCriteria(
	title string, issuesByID map[string][]tracker.Issue,
) (string, bool) {
	ref := assemblepullrequest.ExtractIssueID(title)
	switch ref.Kind {
	case assemblepullrequest.IssueNone, assemblepullrequest.IssueSkip:
		return "", true
	case assemblepullrequest.IssueFound:
	}
	key, err := tracker.ParseIssueKey(ref.Identifier)
	if err != nil {
		return "", false
	}
	matched := issuesByID[key.Key()]
	if len(matched) != 1 {
		return "", false
	}
	res, err := issue.ExtractCriteria(matched[0].Description())
	if err != nil {
		return "", false
	}
	return res.Text, true
}

func preStepLines(now time.Time, dec store.ReviewDecision) []ReviewLine {
	if dec.WaitReason == "" {
		return nil
	}
	status := LineWaiting
	if hasAskAction(dec.Actions) ||
		(!dec.HasInput && dec.WaitDue.IsZero() &&
			!strings.HasPrefix(dec.WaitReason, "waiting for ")) {
		status = LineBlocked
	}
	return []ReviewLine{{
		HeadSHA:  dec.HeadSHA,
		Criteria: dec.Criteria,
		Role:     assemblepullrequest.StepReview,
		Vendor:   dec.Vendor,
		Status:   status,
		Reason:   dec.WaitReason,
		Since:    waitSince(dec.WaitSince, "", now),
		RetryAt:  dec.WaitDue,
	}}
}

func roleLines(now time.Time, dec store.ReviewDecision) []ReviewLine {
	actionByStep := make(map[string]store.ReviewAction, len(dec.Actions))
	for _, a := range dec.Actions {
		actionByStep[a.Step] = a
	}
	var lines []ReviewLine
	for _, role := range []string{
		assemblepullrequest.StepReview,
		assemblepullrequest.StepSecurityReview,
	} {
		act := actionByStep[role]
		if act.Kind == "" || act.Kind == string(workflow.ActionDone) {
			continue
		}
		if role == assemblepullrequest.StepSecurityReview &&
			act.Kind == string(workflow.ActionWait) {
			continue
		}
		round := dec.PrimaryRound
		if role == assemblepullrequest.StepSecurityReview {
			round = dec.SecurityRound
		}
		status, reason := LineWaiting, act.Reason
		if act.Kind == string(workflow.ActionStart) {
			reason = "waiting to start"
		}
		if act.Kind == string(workflow.ActionAsk) {
			status = LineBlocked
		}
		lines = append(lines, ReviewLine{
			HeadSHA:  dec.HeadSHA,
			Criteria: dec.Criteria,
			Role:     role,
			Round:    round,
			Vendor:   dec.Vendor,
			Status:   status,
			Reason:   reason,
			Since:    waitSince(dec.WaitSince, role, now),
			RetryAt:  act.Due,
		})
	}
	return lines
}

func hasAskAction(actions []store.ReviewAction) bool {
	return slices.ContainsFunc(actions, func(a store.ReviewAction) bool {
		return a.Kind == string(workflow.ActionAsk)
	})
}

func waitSince(
	m map[string]time.Time, key string, fallback time.Time,
) time.Time {
	if t := m[key]; !t.IsZero() {
		return t
	}
	return fallback
}
