package service

import (
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/spacelions/zhongkui/internal/store"
)

// The most that a change keeps of a long text.
const (
	linesKept = 2
	runesKept = 200
)

// watched is what the look that is being made writes down the changes of.
type watched struct {
	// since is when zk began to write down those of each thing that it
	// follows, by the thing's key. One that is not there is looked at for the
	// first time, and gives no change.
	since map[string]time.Time
	// asked is when the look began, and last where the last one's question
	// about changes began.
	asked, last time.Time
}

// watching returns what the look look, after last, writes down.
func watching(look, last store.Look) watched {
	return watched{
		since: look.FollowedSince, asked: look.Asked, last: since(last),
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

// counts reports whether at is a time that is given and not before from.
func counts(at, from time.Time) bool {
	return !at.IsZero() && !at.Before(from)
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

// firstLines returns the first two lines of text that have something in them,
// 200 characters at most.
func firstLines(text string) string {
	var lines []string
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
		if len(lines) == linesKept {
			break
		}
	}
	runes := []rune(strings.Join(lines, "\n"))
	return string(runes[:min(len(runes), runesKept)])
}

// missing returns those of a that b does not have, each once, in order.
func missing(a, b []string) []string {
	rest := slices.DeleteFunc(slices.Clone(a), func(s string) bool {
		return slices.Contains(b, s)
	})
	slices.Sort(rest)
	return slices.Compact(rest)
}
