package forge

import "time"

// Watch says since when a followed repository's changes count: Followed is
// when zk began to write them down, From when they count at this poll.
type Watch struct {
	Followed, From time.Time
}

// Poll is what one poll of the remote service asks with.
type Poll struct {
	Repositories []string
	Watched      map[string]Watch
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
