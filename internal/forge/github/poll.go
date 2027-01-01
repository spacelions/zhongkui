package github

import (
	"context"
	"errors"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/changes"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/client"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/httpapi"
	"github.com/spacelions/zhongkui/internal/store"
)

// Poll polls GitHub and persists what it saw. Use NewPoll; the zero value
// returns an error without panicking.
type Poll struct {
	client client.Client
	store  store.Store
}

// NewPoll returns a Poll for the GitHub API at baseURL, on the background
// service's token, storing what it saw in s: it never reads a token from the
// environment.
func NewPoll(baseURL string, s store.Store) Poll {
	return Poll{client: client.NewForService(baseURL), store: s}
}

// Run asks GitHub about poll's repositories, compares what it returns with
// what was kept, and saves pull requests, changes, marks, and main-branch
// summaries.
func (p Poll) Run(
	ctx context.Context, poll forge.Poll,
) (failure *forge.Failure, err error) {
	open, seen, err := storage.Known(ctx, p.store, poll.Repositories)
	if err != nil {
		return nil, err
	}
	polled := make(map[string]bool, len(poll.Watched))
	for key := range poll.Watched {
		polled[key] = true
	}
	result, why := p.client.Query(ctx, client.Poll{
		Repositories: poll.Repositories, Watched: polled,
		ChangedSince: poll.ChangedSince, Seen: seen, Open: open,
	})
	if why != nil {
		return failed(why), nil
	}
	kept, err := storage.These(ctx, p.store, result.PullRequests)
	if err != nil {
		return nil, err
	}
	keptDomain, err := translateAll(kept)
	if err != nil {
		return nil, err
	}
	cameDomain, err := translateAll(result.PullRequests)
	if err != nil {
		return nil, err
	}
	changed := forge.Changes(keptDomain, cameDomain, poll.Watched)
	forge.KeepMergeable(keptDomain, cameDomain)
	syncMergeable(cameDomain, result.PullRequests)
	return nil, storage.Keep(ctx, p.store, result, rawChanges(changed), poll.Asked)
}

func translateAll(raw []response.GitHubPullRequest) ([]forge.PullRequest, error) {
	out := make([]forge.PullRequest, 0, len(raw))
	for _, r := range raw {
		built, err := translateStored(r)
		if err != nil {
			return nil, err
		}
		out = append(out, built)
	}
	return out, nil
}

func syncMergeable(domain []forge.PullRequest, raw []response.GitHubPullRequest) {
	for i, p := range domain {
		switch p.Mergeable() {
		case forge.MergeableClean:
			raw[i].Mergeable = "MERGEABLE"
		case forge.MergeableConflicting:
			raw[i].Mergeable = "CONFLICTING"
		default:
		}
	}
}

func rawChanges(in []forge.Change) []changes.Change {
	out := make([]changes.Change, 0, len(in))
	for _, c := range in {
		out = append(out, changes.Change{
			Item: c.Item, Kind: c.Kind, New: c.New, Text: c.Text,
			Who: c.Who, Happened: c.Happened, Link: c.Link,
		})
	}
	return out
}

func failed(why error) *forge.Failure {
	until, backOff := httpapi.Wait(why)
	return &forge.Failure{
		Reason: why.Error(), Until: until, BackOff: backOff,
		Redirected: errors.Is(why, httpapi.ErrRedirect),
	}
}
