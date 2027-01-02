package forge

import (
	"strings"
	"time"
)

// Watch says since when a followed repository's changes count: Followed is
// when zk began to write them down, From when they count at this poll.
type Watch struct {
	Followed, From time.Time
}

// Watched maps each followed repository whose changes count to its Watch. The
// names may be in any letter case, each repository once: forge matches them
// without regard to case, so a caller need not lower-case them.
type Watched map[string]Watch

// Of returns repository's Watch, whatever the letter case on either side, and
// false when w does not have it: the repository is polled for the first time.
func (w Watched) Of(repository string) (Watch, bool) {
	key := strings.ToLower(repository)
	for name, watch := range w {
		if strings.ToLower(name) == key {
			return watch, true
		}
	}
	return Watch{}, false
}

// Poll is what one poll of the remote service asks with.
type Poll struct {
	Repositories []string
	Watched      Watched
	ChangedSince time.Time
	Asked        time.Time
}

// PollSnapshot holds the vendor-neutral output of one poll.
type PollSnapshot struct {
	PullRequests []PullRequest
	Seen         map[string]string
	Main         map[string]MainBranch
}

// Failure is why a poll of the remote service got no response, in zk's words.
type Failure struct {
	Reason     string
	Until      time.Time
	BackOff    bool
	Redirected bool
}
