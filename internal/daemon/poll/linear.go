// This file polls Linear for the followed projects through the Linear part's
// PollCommand, which gets the key, asks Linear, compares and returns what to
// keep; this file only tells it what is followed and since when.

package poll

import (
	"context"
	"slices"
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
		ask: func(
			ctx context.Context, s store.Store, poll, last store.Poll,
		) (got, error) {
			return askLinear(ctx, command, s, poll, last)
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
// one of reading or writing what is kept; that Linear gave no answer, or
// that there is no key, is a failure.
func askLinear(
	ctx context.Context, command linear.PollCommand,
	s store.Store, poll, last store.Poll,
) (got, error) {
	w := watching(poll, last)
	writes, failure, err := command.Run(ctx, s, linear.Poll{
		Projects: projects(poll.Following), From: w.froms(),
		ChangedSince: since(last), Asked: w.asked,
	})
	if err != nil {
		return got{}, err
	}
	if failure != nil {
		return failed(failure)
	}
	return got{writes: writes}, nil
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
