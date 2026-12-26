package dashboard

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// PullRequest is a pull request as GitHub answered it.
type PullRequest = github.PullRequest

// Comment is a comment on a pull request or on its code.
type Comment = github.Comment

// Review is a review of a pull request.
type Review = github.Review

// StoredPullRequest is one stored pull request.
type StoredPullRequest = store.StoredPullRequest[PullRequest]

// goneState is the state that zk gives a pull request that GitHub no longer
// returns. It is not one of GitHub's.
const goneState = "GONE"

// closedAs is why a pull request with a state is not an open one any more. It
// has nothing for one that is open.
var closedAs = map[string]string{
	"MERGED": "merged", "CLOSED": "closed", goneState: "gone from GitHub",
}

// repositories returns the repositories in following, each once, whatever
// their case.
func repositories(following []Followed) []string {
	names := make([]string, 0, len(following))
	for _, f := range following {
		names = append(names, f.Repository)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	return slices.CompactFunc(names, strings.EqualFold)
}

// lookGitHub asks GitHub for the open pull requests of repositories, one
// repository after the other, and by ID for those of stored, the stored open
// ones, that are not among them: they were probably merged or closed. It
// returns the pull requests in both answers, as the database takes them.
func (f Flow) lookGitHub(
	ctx context.Context, repositories []string, stored []PullRequest,
) answer[store.PullRequest] {
	at := time.Now()
	var pulls []PullRequest
	for _, repository := range repositories {
		open, err := f.github.OpenPullRequests(ctx, repository)
		if err != nil {
			return answer[store.PullRequest]{failure: err}
		}
		pulls = append(pulls, open...)
	}
	id := func(p PullRequest) string { return p.ID }
	if left := without(stored, pulls, id); len(left) > 0 {
		ids := make([]string, 0, len(left))
		for _, p := range left {
			ids = append(ids, p.ID)
		}
		// A pull request that slipped between two pages comes back open.
		again, err := f.github.PullRequestsByID(ctx, ids)
		if err != nil {
			return answer[store.PullRequest]{failure: err}
		}
		pulls = append(pulls, again...)
		for _, p := range without(left, again, id) {
			p.State = goneState
			pulls = append(pulls, p)
		}
	}
	rows := make([]store.PullRequest, 0, len(pulls))
	for _, p := range pulls {
		rows = append(rows, store.PullRequest{
			Repository: p.Repository.NameWithOwner, Number: p.Number,
			Closed: closedAs[p.State], Answer: p,
		})
	}
	return answer[store.PullRequest]{rows: rows, at: at}
}

// readPullRequest reads from s the pull request that id names, such as
// infra#71 or spacelions/infra#71, whatever the case.
func readPullRequest(
	ctx context.Context, s store.Store, id string,
) (View, error) {
	name, digits, _ := strings.Cut(id, "#")
	number, err := strconv.Atoi(digits)
	if err != nil || number < 1 {
		return View{}, fmt.Errorf("zk's database has no pull request %s", id)
	}
	view, stored, err := store.ReadPullRequest[linear.Issue, PullRequest](
		ctx, s, name, number,
	)
	return View{View: view, PullRequest: &stored}, err
}

// Check is one check of a pull request's latest commit: a check run or a
// commit status.
type Check struct {
	Name, Result string
	// At is when it completed or, while it runs, when it started. It is zero
	// for one that has not started.
	At time.Time
}

// checkKey is what the reruns of one check have in common.
type checkKey struct {
	app, workflow, event, name, context string
}

// Checks returns the checks to print of p's latest commit, newest first: of
// the check runs of one app, workflow, event and name, and of the statuses of
// one context, only the newest. An entry that has neither a name nor a context,
// as a null in GitHub's list has, is no check.
func Checks(p PullRequest) []Check {
	var newest []github.Check
	place := map[checkKey]int{}
	for _, c := range p.Checks().Nodes {
		if c.Name == "" && c.Context == "" {
			continue
		}
		suite := c.CheckSuite
		key := checkKey{
			suite.App.Slug, suite.WorkflowRun.Workflow.Name,
			suite.WorkflowRun.Event, c.Name, c.Context,
		}
		if i, seen := place[key]; !seen {
			place[key] = len(newest)
			newest = append(newest, c)
		} else if byAge(c, newest[i]) <= 0 {
			newest[i] = c
		}
	}
	slices.SortStableFunc(newest, byAge)
	checks := make([]Check, 0, len(newest))
	for _, c := range newest {
		checks = append(checks, checkOf(c))
	}
	return checks
}

// byAge orders two checks, the newer one first. A check run that has not
// started and not completed is the newest of all.
func byAge(a, b github.Check) int {
	aPending, aTime := age(a)
	bPending, bTime := age(b)
	switch {
	case aPending && !bPending:
		return -1
	case bPending && !aPending:
		return 1
	}
	return bTime.Compare(aTime)
}

// age returns when c was made or started, and whether it is one that has not
// started yet. A check run that completed without a start goes by when it
// completed.
func age(c github.Check) (notStarted bool, at time.Time) {
	switch {
	case c.Context != "":
		return false, c.CreatedAt
	case !c.StartedAt.IsZero():
		return false, c.StartedAt
	case c.Status != "COMPLETED":
		return true, time.Time{}
	}
	return false, c.CompletedAt
}

// checkOf returns c as it is printed.
func checkOf(c github.Check) Check {
	if c.Context != "" {
		return Check{Name: c.Context, Result: c.State, At: c.CreatedAt}
	}
	name := c.Name
	if workflow := c.CheckSuite.WorkflowRun.Workflow.Name; workflow != "" {
		name = workflow + " / " + name
	}
	if c.Status == "COMPLETED" {
		return Check{Name: name, Result: c.Conclusion, At: c.CompletedAt}
	}
	return Check{Name: name, Result: c.Status, At: c.StartedAt}
}
