// This file polls GitHub for open and changed pull requests and main branch
// metadata across all followed repositories, and converts GitHub's answers
// and pull request changes into rows for zk's database.

package poll

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/store"
)

// NewGitHub returns a polling loop that asks GitHub through client.
func NewGitHub(client github.Client, o Options) *Loop {
	return newLoop(githubSide(client), o)
}

// githubSide is GitHub, as a loop asks it.
func githubSide(client github.Client) side {
	return side{
		name: store.GitHub, title: "GitHub", interval: GitHubInterval,
		last: func(s store.State) store.Look { return s.GitHub },
		keys: repositoryKeys,
		ask: func(
			ctx context.Context, s store.Store, look, last store.Look,
		) (got, error) {
			return askGitHub(ctx, client, s, look, last)
		},
	}
}

// repositoryKeys returns the key of each repository in following.
func repositoryKeys(following []store.Followed) []string {
	keys := repositories(following)
	for i := range keys {
		keys[i] = strings.ToLower(keys[i])
	}
	return keys
}

// askGitHub asks GitHub about the repositories that look follows. Its error is
// one of the database.
func askGitHub(
	ctx context.Context, client github.Client,
	s store.Store, look, last store.Look,
) (got, error) {
	names := repositories(look.Following)
	open, err := store.ReadOpenPullRequests[github.PullRequest](ctx, s, names)
	if err != nil {
		return got{}, err
	}
	w := watching(look, last)
	var broken error
	answer, err := client.Query(ctx, github.Look{
		Repositories: names, Watched: w.counted(), ChangedSince: since(last),
		Seen: last.Seen, Open: open,
		Stored: func(
			these []github.PullRequest,
		) ([]github.PullRequest, error) {
			var stored []github.PullRequest
			stored, broken = store.ReadPullRequests[github.PullRequest](
				ctx, s, toRows(these),
			)
			return stored, broken
		},
	})
	if broken != nil {
		return got{}, broken
	}
	if err != nil {
		return failed(err)
	}
	main, err := encodeMain(answer.Main)
	return got{answers: []store.Answer{
		store.PullRequestAnswer(toRows(answer.PullRequests)),
		store.ChangeAnswer(githubRows(answer.Changes, w.asked)),
	}, seen: answer.Seen, main: main}, err
}

// encodeMain encodes each repository's main metadata that has a known SHA.
func encodeMain(
	main map[string]github.RepositoryMain,
) (map[string]json.RawMessage, error) {
	encoded := map[string]json.RawMessage{}
	var failed error
	for repo, m := range main {
		if m.SHA == "" {
			continue
		}
		raw, err := json.Marshal(m)
		encoded[repo], failed = raw, errors.Join(failed, err)
	}
	if len(encoded) == 0 {
		return nil, failed
	}
	return encoded, failed
}

// toRows returns pull requests as the database takes them.
func toRows(pullRequests []github.PullRequest) []store.PullRequest {
	rows := make([]store.PullRequest, 0, len(pullRequests))
	for _, p := range pullRequests {
		rows = append(rows, store.PullRequest{
			Repository: p.Repository.NameWithOwner, Number: p.Number,
			Closed: p.Closed(), Answer: p,
		})
	}
	return rows
}

// githubRows returns the changes of pull requests as the database takes them,
// noticed by the look that began at noticed.
func githubRows(changes []github.Change, noticed time.Time) []store.Change {
	rows := make([]store.Change, 0, len(changes))
	for _, c := range changes {
		rows = append(rows, store.Change{
			Service: store.GitHub, Item: c.Item,
			Kind: c.Kind, New: value(c.New, c.Text),
			Who: c.Who, Happened: c.Happened, Noticed: noticed, Link: c.Link,
		})
	}
	return rows
}

// repositories returns the repositories in following, each once, whatever
// their case.
func repositories(following []store.Followed) []string {
	names := make([]string, 0, len(following))
	for _, f := range following {
		names = append(names, f.Repository)
	}
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Compare(strings.ToLower(a), strings.ToLower(b))
	})
	return slices.CompactFunc(names, strings.EqualFold)
}
