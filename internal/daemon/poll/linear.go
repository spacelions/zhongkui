// This file polls Linear for the followed projects through the Linear part's
// PollCommand, which gets the key, asks Linear, compares and keeps what it
// saw; this file only tells it what is followed and since when.

package poll

import (
	"context"
	"time"

	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// overlap is how far before the last answer a question about changes starts,
// so that clocks that differ a little lose nothing.
const overlap = time.Hour

// NewLinear returns a polling loop that polls Linear through command.
func NewLinear(command linear.PollCommand, o Options) *Loop {
	return newLoop(linearSide(command), o)
}

// linearSide is Linear, as a loop asks it.
func linearSide(command linear.PollCommand) side {
	return side{
		name: store.Linear, title: "Linear", interval: LinearInterval,
		last: func(s store.State) store.Poll { return s.Linear },
		keys: projects,
		ask: func(ctx context.Context, poll, last store.Poll) (*failure, error) {
			return askLinear(ctx, command, poll, last)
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

// askLinear polls Linear about the projects that poll follows. Its error is
// one of reading or writing what is kept; that Linear gave no response, or
// that there is no key, is a failure.
func askLinear(
	ctx context.Context, command linear.PollCommand, poll, last store.Poll,
) (*failure, error) {
	w := watching(poll, last)
	failed, err := command.Run(ctx, linear.Poll{
		Projects: projects(poll.Following), From: w.froms(),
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

// projects returns the IDs of the projects in following, each once.
func projects(following []store.Followed) []string {
	return store.State{Following: following}.Projects()
}
