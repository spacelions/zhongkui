package github

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"
)

// Look is what a look at GitHub is made with: what to ask about, and what was
// known before.
type Look struct {
	// Repositories are those followed, each once, whatever their case.
	Repositories []string
	// Watched has, by its name in lower case, since when the changes of each
	// repository count. One that it does not have is looked at for the first
	// time, and gives no change.
	Watched map[string]Watch
	// ChangedSince is from when to ask for the pull requests that changed, or
	// the zero time.
	ChangedSince time.Time
	// Seen is the mark of each pull request at the last look, by its ID.
	Seen map[string]string
	// Open are the stored open pull requests of Repositories.
	Open []PullRequest
	// Stored returns those of these that are stored, as they were.
	Stored func(these []PullRequest) ([]PullRequest, error)
}

// Answer is what a look at GitHub brings.
type Answer struct {
	// PullRequests are those to keep, and Changes what changed in them.
	PullRequests []PullRequest
	Changes      []Change
	// Seen is the mark of each pull request now, for the next look.
	Seen map[string]string
}

// goneState is the state that zk gives a pull request that GitHub no longer
// returns. It is not one of GitHub's.
const goneState = "GONE"

// closedAs is why a pull request with a state is not an open one any more. It
// has nothing for one that is open.
var closedAs = map[string]string{
	"MERGED": "merged", "CLOSED": "closed", goneState: "gone from GitHub",
}

// Closed says why the pull request is not an open one any more, or "".
func (p PullRequest) Closed() string {
	return closedAs[p.State]
}

// Query asks GitHub for the pull requests of the repositories that changed, and
// for the stored open ones that have no mark, and compares them with what is
// stored. An error of Stored is returned as it is.
func (c Client) Query(ctx context.Context, look Look) (Answer, error) {
	seen, first, err := c.marks(ctx, look)
	if err != nil {
		return Answer{}, err
	}
	// The marks of a repository that is looked at for the first time do not
	// count: every one of its pull requests is asked for in full.
	before := maps.Clone(look.Seen)
	for id := range first {
		delete(before, id)
	}
	pulls, err := c.changed(ctx, seen, before, look.Open)
	if err != nil {
		return Answer{}, err
	}
	stored, err := look.Stored(pulls)
	if err != nil {
		return Answer{}, err
	}
	changes := changesOf(stored, pulls, look.Watched)
	keepMergeable(pulls, stored)
	return Answer{PullRequests: pulls, Changes: changes, Seen: seen}, nil
}

// keepMergeable keeps what was stored of whether an open pull request can be
// merged while GitHub does not know: it says so as it works it out, and the
// same conflict would be noted again.
func keepMergeable(pulls, stored []PullRequest) {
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
// request that is open or changed. For a repository that is looked at for the
// first time, only the open ones and the newest few are asked for, and first
// holds their IDs.
func (c Client) marks(
	ctx context.Context, look Look,
) (all, first map[string]string, err error) {
	all, first = map[string]string{}, map[string]string{}
	for _, repository := range look.Repositories {
		_, before := look.Watched[strings.ToLower(repository)]
		since := look.ChangedSince
		if !before {
			since = time.Time{}
		}
		marks, err := c.PullRequestMarks(ctx, repository, since)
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

// changed asks GitHub in full for each pull request whose mark in seen is not
// the one in before, and for those of stored, the stored open ones, that have
// no mark: they were probably merged or closed a while ago. One that GitHub
// does not return loses its mark in seen, so it is asked for again.
func (c Client) changed(
	ctx context.Context, seen, before map[string]string, stored []PullRequest,
) ([]PullRequest, error) {
	var ids []string
	for _, id := range slices.Sorted(maps.Keys(seen)) {
		if seen[id] != before[id] {
			ids = append(ids, id)
		}
	}
	var missing []PullRequest
	for _, p := range stored {
		if _, there := seen[p.ID]; !there {
			missing = append(missing, p)
			ids = append(ids, p.ID)
		}
	}
	// With no ID, nothing is asked.
	all, err := c.PullRequestsByID(ctx, ids)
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
