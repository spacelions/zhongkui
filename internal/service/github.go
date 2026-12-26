package service

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/store"
)

// goneState is the state that zk gives a pull request that GitHub no longer
// returns. It is not one of GitHub's.
const goneState = "GONE"

// closedAs is why a pull request with a state is not an open one any more. It
// has nothing for one that is open.
var closedAs = map[string]string{
	"MERGED": "merged", "CLOSED": "closed", goneState: "gone from GitHub",
}

// githubSide is GitHub, as a loop asks it.
func (f Flow) githubSide() side {
	return side{
		name: store.GitHub, title: "GitHub", interval: GitHubInterval,
		last: func(s store.State) store.Look { return s.GitHub },
		keys: repositoryKeys, ask: f.askGitHub,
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

// askGitHub asks GitHub about the repositories that look follows, and compares
// the answer with what is stored. Its error is one of the database.
func (f Flow) askGitHub(
	ctx context.Context, s store.Store, look, last store.Look,
) (got, error) {
	names := repositories(look.Following)
	open, err := store.ReadOpenPullRequests[github.PullRequest](ctx, s, names)
	if err != nil {
		return got{}, err
	}
	seen, first, err := f.marks(ctx, names, look.FollowedSince, since(last))
	if err != nil {
		return failed(err)
	}
	// The marks of a repository that is looked at for the first time do not
	// count: every one of its pull requests is asked for in full.
	before := maps.Clone(last.Seen)
	for id := range first {
		delete(before, id)
	}
	pulls, err := f.pullRequests(ctx, seen, before, open)
	if err != nil {
		return failed(err)
	}
	stored, err := store.ReadPullRequests[github.PullRequest](
		ctx, s, toRows(pulls),
	)
	if err != nil {
		return got{}, err
	}
	changes := pullRequestChanges(watching(look, last), pulls, stored)
	keepMergeable(pulls, stored)
	return got{answers: []store.Answer{
		store.PullRequestAnswer(toRows(pulls)), store.ChangeAnswer(changes),
	}, seen: seen}, nil
}

// keepMergeable keeps what was stored of whether an open pull request can be
// merged while GitHub does not know: it says so as it works it out, and the
// same conflict would be noted again.
func keepMergeable(pulls, stored []github.PullRequest) {
	before := map[string]string{}
	for _, p := range stored {
		before[p.Key()] = p.Mergeable
	}
	for i, p := range pulls {
		known := before[p.Key()]
		if p.State == "OPEN" && p.Mergeable == "UNKNOWN" && known != "" {
			pulls[i].Mergeable = known
		}
	}
}

// marks asks GitHub, one repository after the other, for a mark of each pull
// request that is open or changed since from. A repository that followed does
// not have is looked at for the first time: for it, only the open ones and the
// newest few are asked for, and first holds their IDs.
func (f Flow) marks(
	ctx context.Context, repositories []string,
	followed map[string]time.Time, from time.Time,
) (all, first map[string]string, err error) {
	all, first = map[string]string{}, map[string]string{}
	for _, repository := range repositories {
		_, before := followed[strings.ToLower(repository)]
		since := from
		if !before {
			since = time.Time{}
		}
		marks, err := f.github.PullRequestMarks(ctx, repository, since)
		if err != nil {
			return nil, nil, err
		}
		maps.Copy(all, marks)
		if !before {
			maps.Copy(first, marks)
		}
	}
	return all, first, nil
}

// pullRequests asks GitHub in full for each pull request whose mark in seen is
// not the one in before, and for those of stored, the stored open ones, that
// have no mark: they were probably merged or closed a while ago. One that
// GitHub does not return loses its mark in seen, so it is asked for again.
func (f Flow) pullRequests(
	ctx context.Context, seen, before map[string]string,
	stored []github.PullRequest,
) ([]github.PullRequest, error) {
	var ids []string
	for _, id := range slices.Sorted(maps.Keys(seen)) {
		if seen[id] != before[id] {
			ids = append(ids, id)
		}
	}
	var missing []github.PullRequest
	for _, p := range stored {
		if _, there := seen[p.ID]; !there {
			missing = append(missing, p)
			ids = append(ids, p.ID)
		}
	}
	// With no ID, nothing is asked.
	all, err := f.github.PullRequestsByID(ctx, ids)
	if err != nil {
		return nil, err
	}
	returned := map[string]bool{}
	for _, p := range all {
		returned[p.ID] = true
	}
	for _, id := range ids {
		if !returned[id] {
			delete(seen, id)
		}
	}
	for _, p := range missing {
		if !returned[p.ID] {
			p.State = goneState
			all = append(all, p)
		}
	}
	return all, nil
}

// toRows returns pull requests as the database takes them.
func toRows(pullRequests []github.PullRequest) []store.PullRequest {
	rows := make([]store.PullRequest, 0, len(pullRequests))
	for _, p := range pullRequests {
		rows = append(rows, store.PullRequest{
			Repository: p.Repository.NameWithOwner, Number: p.Number,
			Closed: closedAs[p.State], Answer: p,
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
