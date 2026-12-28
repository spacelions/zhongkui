// This file polls GitHub for the followed repositories through the GitHub
// part's PollCommand, which asks GitHub, compares and returns what to keep;
// this file only tells it what is followed and since when.

package poll

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/store"
)

// NewGitHub returns a polling loop that polls GitHub through command.
func NewGitHub(command github.PollCommand, o Options) *Loop {
	return newLoop(githubSide(command), o)
}

func githubSide(command github.PollCommand) side {
	return side{
		name: store.GitHub, title: "GitHub", interval: GitHubInterval,
		last: func(s store.State) store.Poll { return s.GitHub },
		keys: repositoryKeys,
		ask: func(
			ctx context.Context, s store.Store, poll, last store.Poll,
		) (got, error) {
			return askGitHub(ctx, command, s, poll, last)
		},
	}
}

// repositoryKeys returns the followed repositories, in lower case.
func repositoryKeys(following []store.Followed) []string {
	keys := repositories(following)
	for i := range keys {
		keys[i] = strings.ToLower(keys[i])
	}
	return keys
}

// askGitHub polls GitHub about the repositories that poll follows. Its error
// is one of reading or writing what is kept; that GitHub gave no answer is a
// failure.
func askGitHub(
	ctx context.Context, command github.PollCommand,
	s store.Store, poll, last store.Poll,
) (got, error) {
	w := watching(poll, last)
	answers, failure, err := command.Run(ctx, s, github.Poll{
		Repositories: repositories(poll.Following), Watched: w.counted(),
		ChangedSince: since(last), Asked: w.asked,
	})
	if err != nil {
		return got{}, err
	}
	if failure != nil {
		return failed(failure)
	}
	return got{answers: answers}, nil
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
