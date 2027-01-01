package forge

import (
	"cmp"
	"strings"
	"time"
)

type checkOutcome struct {
	id, name, result, who, link string
	at                          time.Time
}

func latestCommitChecks(p PullRequest) []Check {
	if len(p.Commits) == 0 {
		return nil
	}
	return p.Commits[0].Checks
}

func finishedCheckOutcomes(checks []Check) []checkOutcome {
	var all []checkOutcome
	for _, c := range checks {
		if c.Attempt == AttemptUnknown || c.Attempt == AttemptPending {
			continue
		}
		at := c.CreatedAt
		if c.Kind == CheckRun {
			at = c.CompletedAt
		}
		all = append(all, checkOutcome{
			id: c.ID, name: c.Name, result: string(c.Attempt),
			who: c.Who, link: c.URL, at: at,
		})
	}
	return all
}

func (d *changeDiff) checks(before PullRequest) {
	type known struct{ id, result string }
	stored := map[known]bool{}
	for _, list := range [][]Check{
		latestCommitChecks(before), before.MergeCommitChecks,
	} {
		for _, r := range finishedCheckOutcomes(list) {
			stored[known{r.id, r.result}] = true
		}
	}
	for _, on := range []struct {
		kind   string
		checks []Check
	}{
		{"check", latestCommitChecks(d.now)},
		{"check after merge", d.now.MergeCommitChecks},
	} {
		for _, r := range finishedCheckOutcomes(on.checks) {
			counted := countsChange(r.at, d.watch.From)
			if d.before != nil {
				counted = !stored[known{r.id, r.result}] &&
					(r.at.IsZero() || !r.at.Before(d.watch.Followed))
			}
			if counted {
				d.add(on.kind, r.name+": "+r.result, Change{
					Who: r.who, Happened: r.at, Link: r.link,
				})
			}
		}
	}
}

func (d *changeDiff) reviews(before PullRequest) {
	stored := map[string]bool{}
	for _, r := range before.Reviews {
		stored[r.ID] = true
		for _, c := range r.Comments {
			stored[c.ID] = true
		}
	}
	for _, r := range d.now.Reviews {
		if !countsChange(r.SubmittedAt, d.watch.From) {
			continue
		}
		says := strings.TrimSpace(r.Body) != ""
		if !stored[r.ID] && (r.State != ReviewCommented || says) {
			d.add("review", string(cmp.Or(r.State, ReviewUnknown)), Change{
				Text: r.Body, Who: r.Author,
				Happened: r.SubmittedAt, Link: r.URL,
			})
		}
		// Inline comments may have been drafted earlier: the review records
		// when they became visible.
		for _, c := range r.Comments {
			if !stored[c.ID] {
				d.add("code comment", "", Change{
					Text: c.Body, Who: c.Author,
					Happened: r.SubmittedAt, Link: c.URL,
				})
			}
		}
	}
}

func (d *changeDiff) comments(before PullRequest) {
	stored := map[string]bool{}
	for _, c := range before.Comments {
		stored[c.ID] = true
	}
	for _, c := range d.now.Comments {
		if !stored[c.ID] && countsChange(c.CreatedAt, d.watch.From) {
			d.add("comment", "", Change{
				Text: c.Body, Who: c.Author,
				Happened: c.CreatedAt, Link: c.URL,
			})
		}
	}
}
