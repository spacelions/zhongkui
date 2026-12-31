package tracker

import "time"

// Poll is what one poll of the outside service asks with.
type Poll struct {
	// Projects are the IDs of the projects followed, each once.
	Projects []string
	// From has, by its ID, the time from which a change in each project
	// counts; a project that it does not have gives no change.
	From map[string]time.Time
	// ChangedSince is from when to ask for changed issues, or zero; Asked is
	// when the poll began.
	ChangedSince time.Time
	Asked        time.Time
}

// Failure is why a poll of the outside service got no response, in zk's words.
type Failure struct {
	// Reason is the failure's text.
	Reason string
	// Until is when the outside service said to ask again, or zero.
	Until time.Time
	// BackOff is whether to wait longer each time: after a limit on requests
	// or a server error.
	BackOff bool
	// Redirected is whether the outside service sent zk elsewhere, which zk
	// does not follow.
	Redirected bool
}
