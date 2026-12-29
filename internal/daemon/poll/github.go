// This file polls GitHub for the followed repositories through the GitHub
// part's PollCommand, which asks GitHub, compares and keeps what it saw;
// this file only tells it what is followed and since when.

package poll

import (
	"context"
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
		ask: func(ctx context.Context, poll, last store.Poll) (*failure, error) {
			return askGitHub(ctx, command, poll, last)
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
// is one of reading or writing what is kept; that GitHub gave no response is
// a failure.
func askGitHub(
	ctx context.Context, command github.PollCommand, poll, last store.Poll,
) (*failure, error) {
	w := watching(poll, last)
	failed, err := command.Run(ctx, github.Poll{
		Repositories: repositories(poll.Following), Watched: w.counted(),
		ChangedSince: since(last), Asked: w.asked,
	})
	if err != nil || failed == nil {
		return nil, err
	}
	return &failure{
		reason: failed.Reason, until: failed.Until,
		backOff: failed.BackOff, redirected: failed.Redirected,
	}, nil
}

// repositories returns the repositories in following, each once, whatever
// their case.
func repositories(following []store.Followed) []string {
	return store.State{Following: following}.Repositories()
}
