package forge

import (
	"strings"
	"time"
)

type checkOutcome struct {
	id, name, result, who, link string
	at                          time.Time
}

func latestCommitChecks(p PullRequest) []Check {
	if len(p.data.Commits) == 0 {
		return nil
	}
	return p.data.Commits[0].data.Checks
}

func finishedCheckOutcomes(checks []Check) []checkOutcome {
	var all []checkOutcome
	for _, c := range checks {
		d := c.data
		if (d.Attempt == AttemptUnknown || d.Attempt == AttemptPending) &&
			d.Reported == "" {
			continue
		}
		at := d.CreatedAt
		if d.Kind == CheckRun {
			at = d.CompletedAt
		}
		all = append(all, checkOutcome{
			id: d.ID, name: d.Name, result: d.Reported,
			who: d.Who, link: d.URL, at: at,
		})
	}
	return all
}

func (d *changeDiff) checks(before PullRequest) {
	type known struct{ id, result string }
	stored := map[known]bool{}
	for _, list := range [][]Check{
		latestCommitChecks(before), before.data.MergeCommitChecks,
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
		{"check after merge", d.now.data.MergeCommitChecks},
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
	for _, r := range before.data.Reviews {
		stored[r.data.ID] = true
		for _, c := range r.data.Comments {
			stored[c.data.ID] = true
		}
	}
	for _, r := range d.now.data.Reviews {
		if !countsChange(r.data.SubmittedAt, d.watch.From) {
			continue
		}
		says := strings.TrimSpace(r.data.Body) != ""
		if !stored[r.data.ID] && (!r.data.CommentOnly || says) {
			d.add("review", r.data.StateText, Change{
				Text: r.data.Body, Who: r.data.Author,
				Happened: r.data.SubmittedAt, Link: r.data.URL,
			})
		}
		// Inline comments may have been drafted earlier: the review records
		// when they became visible.
		for _, c := range r.data.Comments {
			if !stored[c.data.ID] {
				d.add("code comment", "", Change{
					Text: c.data.Body, Who: c.data.Author,
					Happened: r.data.SubmittedAt, Link: c.data.URL,
				})
			}
		}
	}
}

func (d *changeDiff) comments(before PullRequest) {
	stored := map[string]bool{}
	for _, c := range before.data.Comments {
		stored[c.data.ID] = true
	}
	for _, c := range d.now.data.Comments {
		if !stored[c.data.ID] && countsChange(c.data.CreatedAt, d.watch.From) {
			d.add("comment", "", Change{
				Text: c.data.Body, Who: c.data.Author,
				Happened: c.data.CreatedAt, Link: c.data.URL,
			})
		}
	}
}
