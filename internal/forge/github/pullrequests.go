package github

import (
	"context"
	"strings"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/mainbranch"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/pullrequest"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/response"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/storage"
	"github.com/spacelions/zhongkui/internal/forge/github/internal/translate"
	"github.com/spacelions/zhongkui/internal/store"
)

// PullRequests reads the pull requests and main branches kept in GitHub's
// temporary raw storage, translating them into internal/forge values. Replaced
// by internal/forge/sqlite in PR 2d.
type PullRequests struct {
	store store.Store
}

// NewPullRequests returns a PullRequests reader backed by s.
func NewPullRequests(s store.Store) PullRequests {
	return PullRequests{store: s}
}

// Open returns the kept open pull requests of repositories, with how each
// check that their main branch requires stands.
func (q PullRequests) Open(
	ctx context.Context, repositories []string,
) ([]forge.PullRequest, error) {
	if len(repositories) == 0 {
		return nil, nil
	}
	kept, mains, err := storage.Open(ctx, q.store, repositories)
	if err != nil {
		return nil, err
	}
	lower := lowered(mains)
	pullRequests := make([]forge.PullRequest, 0, len(kept))
	for _, p := range kept {
		built, buildErr := withChecks(p, lower)
		if buildErr != nil {
			return nil, buildErr
		}
		pullRequests = append(pullRequests, built)
	}
	return pullRequests, nil
}

// One returns the kept pull request of repository and number, open or not,
// with how each check that its main branch requires stands.
func (q PullRequests) One(
	ctx context.Context, repository string, number int,
) (forge.PullRequest, bool, error) {
	kept, found, mains, err := storage.One(ctx, q.store, repository, number)
	if err != nil || !found {
		return forge.PullRequest{}, false, err
	}
	built, err := withChecks(kept, lowered(mains))
	if err != nil {
		return forge.PullRequest{}, false, err
	}
	return built, true, nil
}

// MainBranches returns what was kept of each repository's main branch.
func (q PullRequests) MainBranches(
	ctx context.Context,
) (forge.MainBranches, error) {
	kept, err := storage.MainBranches(ctx, q.store)
	if err != nil {
		return forge.MainBranches{}, err
	}
	entries := make(map[string]forge.MainBranch, len(kept))
	for repository, branch := range lowered(kept) {
		built, buildErr := translate.MainBranch(branch)
		if buildErr != nil {
			return forge.MainBranches{}, buildErr
		}
		entries[repository] = built
	}
	return forge.NewMainBranches(entries)
}

func lowered(
	kept map[string]mainbranch.Summary,
) map[string]mainbranch.Summary {
	lower := make(map[string]mainbranch.Summary, len(kept))
	for repository, branch := range kept {
		lower[strings.ToLower(repository)] = branch
	}
	return lower
}

func translateStored(p response.GitHubPullRequest) (forge.PullRequest, error) {
	out, err := translate.PullRequest(p)
	if err != nil {
		return forge.PullRequest{}, err
	}
	// Temporary PR 2c bridge: legacy raw storage encodes removed pull requests
	// as state "GONE", which translate.PullRequest deliberately ignores.
	if p.State == pullrequest.Gone {
		return out.AsGone(), nil
	}
	return out, nil
}

func withChecks(
	p response.GitHubPullRequest, mains map[string]mainbranch.Summary,
) (forge.PullRequest, error) {
	out, err := translateStored(p)
	if err != nil {
		return forge.PullRequest{}, err
	}
	branch, err := translate.MainBranch(mains[strings.ToLower(p.Repository.NameWithOwner)])
	if err != nil {
		return forge.PullRequest{}, err
	}
	return out.WithRequiredChecks(
		forge.EvaluateRequiredChecks(out, branch.RequiredChecks()),
	), nil
}
