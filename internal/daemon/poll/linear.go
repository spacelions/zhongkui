// This file polls Linear for open and recently updated issues across all
// followed projects using the kept keychain key, and turns Linear's answers
// and issue changes into rows for zk's database.

package poll

import (
	"context"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// overlap is how far before the last answer a question about changes starts,
// so that clocks that differ a little lose nothing.
const overlap = time.Hour

// NewLinear returns a polling loop that asks Linear through client.
func NewLinear(client linear.Client, o Options) *Loop {
	return newLoop(linearSide(client), o)
}

// linearSide is Linear, as a loop asks it.
func linearSide(client linear.Client) side {
	return side{
		name: store.Linear, title: "Linear", interval: LinearInterval,
		last: func(s store.State) store.Poll { return s.Linear },
		keys: projects,
		ask: func(
			ctx context.Context, s store.Store, poll, last store.Poll,
		) (got, error) {
			return askLinear(ctx, client, s, poll, last)
		},
	}
}

// since returns from when to ask for changes after the last poll, or the zero
// time before the first answer.
func since(last store.Poll) time.Time {
	if last.Answered.IsZero() {
		return time.Time{}
	}
	return last.Answered.Add(-overlap)
}

// askLinear asks Linear about the projects that poll follows, with the key that
// zk uses. Its error is one of the database.
func askLinear(
	ctx context.Context, client linear.Client,
	s store.Store, poll, last store.Poll,
) (got, error) {
	ids := projects(poll.Following)
	open, err := store.ReadOpenIssues[linear.Issue](ctx, s, ids)
	if err != nil {
		return got{}, err
	}
	// The service has no LINEAR_API_KEY: launchd passes on nothing.
	key, err := keychain.Keychain{}.KeptLinearKey(ctx)
	if err != nil {
		return failed(err)
	}
	w := watching(poll, last)
	var broken error
	answer, err := client.Query(ctx, key, linear.Look{
		Projects: ids, From: w.froms(), ChangedSince: since(last), Open: open,
		Stored: func(came []string) ([]linear.Issue, error) {
			var stored []linear.Issue
			stored, broken = store.ReadIssues[linear.Issue](ctx, s, came)
			return stored, broken
		},
	})
	if broken != nil {
		return got{}, broken
	}
	if err != nil {
		return failed(err)
	}
	return got{answers: []store.Answer{
		store.IssueAnswer(toKeep(answer.Issues)),
		store.ChangeAnswer(linearRows(answer.Changes, w.asked)),
	}}, nil
}

// failed is what a poll comes to when an outside service gives no answer: no
// failure of the database.
func failed(why error) (got, error) {
	return got{failure: why}, nil
}

// projects returns the IDs of the projects in following, each once.
func projects(following []store.Followed) []string {
	ids := make([]string, 0, len(following))
	for _, f := range following {
		ids = append(ids, f.Project)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// toKeep returns issues as the database takes them.
func toKeep(issues []linear.Issue) []store.Issue {
	keep := make([]store.Issue, 0, len(issues))
	for _, i := range issues {
		keep = append(keep, store.Issue{
			ID: i.ID, Identifier: i.Identifier, Project: i.Project.ID,
			Closed: i.Closed(), Answer: i,
		})
	}
	return keep
}

// linearRows returns the changes of issues as the database takes them, noticed
// by the poll that began at noticed.
func linearRows(changes []linear.Change, noticed time.Time) []store.Change {
	rows := make([]store.Change, 0, len(changes))
	for _, c := range changes {
		rows = append(rows, store.Change{
			Service: store.Linear, Item: c.Item,
			Kind: c.Kind, Old: c.Old, New: c.New, Text: c.Text,
			Who: c.Who, ThroughProgram: c.ThroughProgram,
			Happened: c.Happened, Noticed: noticed, Link: c.Link,
		})
	}
	return rows
}
