// This file knows each outside service as a loop polls it, what one poll
// asks with, and since when zk writes down the changes of each thing that
// it follows.

package schedule

import (
	"context"
	"maps"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
)

// How often the background service polls each outside service.
const (
	TrackerInterval = 2 * time.Minute
	ForgeInterval   = time.Minute
)

// overlap is how far before the last response a question about changes
// starts, so that clocks that differ a little lose nothing.
const overlap = time.Hour

// Asking is what one poll of an outside service asks with.
type Asking struct {
	// Names are what zk follows of the service, each once: the tracker's
	// projects, or the forge's repositories.
	Names []string
	// From has, by key, the time from which a change of each followed thing
	// counts, and Followed since when zk writes its changes down. A thing
	// that From does not have is polled for the first time, and gives no
	// change.
	From     map[string]time.Time
	Followed map[string]time.Time
	// ChangedSince is from when to ask for changes, or zero before the first
	// response; Asked is when the poll began.
	ChangedSince time.Time
	Asked        time.Time
}

// Ask asks an outside service as asking says, through its front door, which
// keeps what it brought. It returns why the service gave no response, or
// nil; its error is one of reading or keeping what is kept.
type Ask func(ctx context.Context, asking Asking) (*Failure, error)

// Side is one outside service, as a loop polls it.
type Side struct {
	// row is that of its record, and title what people call the service.
	row, title string
	interval   time.Duration
	// last picks the last poll of it out of what is kept.
	last func(storage.Kept) storage.Poll
	// names returns what it is asked about, and keys the key of each.
	names, keys func(storage.Kept) []string
	ask         Ask
}

// TrackerSide is the tracker, which people call title, asked with ask about
// the followed projects.
func TrackerSide(ask Ask, title string) Side {
	projects := func(k storage.Kept) []string { return k.Projects }
	return Side{
		row: storage.Tracker, title: title, interval: TrackerInterval,
		last:  func(k storage.Kept) storage.Poll { return k.Tracker },
		names: projects, keys: projects, ask: ask,
	}
}

// ForgeSide is the forge, which people call title, asked with ask about the
// followed repositories, whose keys are in lower case.
func ForgeSide(ask Ask, title string) Side {
	return Side{
		row: storage.Forge, title: title, interval: ForgeInterval,
		last:  func(k storage.Kept) storage.Poll { return k.Forge },
		names: func(k storage.Kept) []string { return k.Repositories },
		keys: func(k storage.Kept) []string {
			keys := make([]string, 0, len(k.Repositories))
			for _, name := range k.Repositories {
				keys = append(keys, strings.ToLower(name))
			}
			return keys
		},
		ask: ask,
	}
}

// Row returns the row of the side's record.
func (s Side) Row() string { return s.row }

// since returns from when to ask for changes after the last poll, or the zero
// time before the first response.
func since(last storage.Poll) time.Time {
	if last.Responded.IsZero() {
		return time.Time{}
	}
	return last.Responded.Add(-overlap)
}

// watched is what the poll that is being made writes down the changes of.
type watched struct {
	// since is when zk began to write down those of each thing that it
	// follows, by the thing's key. One that is not there is polled for the
	// first time, and gives no change.
	since map[string]time.Time
	// asked is when the poll began, and last where the last one's question
	// about changes began.
	asked, last time.Time
}

// watching returns what poll, made after last, writes down.
func watching(poll, last storage.Poll) watched {
	return watched{
		since: poll.FollowedSince, asked: poll.Asked, last: since(last),
	}
}

// from returns the time from which a change of the thing with key counts, and
// false when zk does not write its changes down yet.
func (w watched) from(key string) (time.Time, bool) {
	followed, ok := w.since[key]
	if followed.Before(w.last) {
		return w.last, ok
	}
	return followed, ok
}

// froms returns from when a change counts of each thing whose changes zk writes
// down, by the thing's key.
func (w watched) froms() map[string]time.Time {
	all := map[string]time.Time{}
	for key := range w.since {
		all[key], _ = w.from(key)
	}
	return all
}

// asking returns what poll, made after last, asks about names with.
func asking(poll, last storage.Poll, names []string) Asking {
	w := watching(poll, last)
	return Asking{
		Names: names, From: w.froms(), Followed: w.since,
		ChangedSince: w.last, Asked: w.asked,
	}
}

// stillFollowed returns what of since is for one of keys.
func stillFollowed(
	since map[string]time.Time, keys []string,
) map[string]time.Time {
	kept := map[string]time.Time{}
	for _, key := range keys {
		if at, ok := since[key]; ok {
			kept[key] = at
		}
	}
	return kept
}

// followedFrom returns since with at for each of keys that it does not have.
func followedFrom(
	since map[string]time.Time, keys []string, at time.Time,
) map[string]time.Time {
	all := map[string]time.Time{}
	maps.Copy(all, since)
	for _, key := range keys {
		if _, ok := all[key]; !ok {
			all[key] = at
		}
	}
	return all
}
