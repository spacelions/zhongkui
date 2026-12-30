// Package polling is zk's one place for polling outside services. It owns
// the record of each poll, when to poll again, how long to wait after a poll
// that got no response, and from when the changes of each followed thing
// count. It polls the tracker through its front door's PollCommand and the
// forge through a ForgePoller, and knows nothing of their issues or pull
// requests. It reads what zk follows through its narrow Followed interface,
// and keeps its
// own copy of it in each poll's record.
//
// Behind it, internal/polling/internal/ holds two rooms: schedule decides
// when to poll and how long to wait, and storage keeps the record of each
// poll. Only storage uses the store; schedule gets a function to read the
// record and one to keep it. In front of it, zk sees only the pieces, each
// in a command_ or query_ file, and the types of this file. Only the
// pieces' constructors take the store, which they hand to storage; cmd/zk
// hands each piece only to the part that needs it.
package polling

import (
	"context"
	"time"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
)

// Followed reads what zk follows now.
type Followed interface {
	Now(ctx context.Context) (follow.List, error)
}

// ForgePoller polls the forge once and keeps what it saw.
type ForgePoller interface {
	Poll(ctx context.Context, poll forge.Poll) (*forge.Failure, error)
}

// Progress is how far the background service's polls have come.
type Progress struct {
	// Polled is whether the background service that started last has polled
	// each outside service for all that zk follows now, whether it responded
	// or not.
	Polled bool
	// Outages are the services whose last poll got no response, the tracker
	// first.
	Outages []Outage
}

// Outage is an outside service whose last poll got no response.
type Outage struct {
	// Service is what people call it, as the room behind its door names it,
	// and Reason why it gave no response.
	Service string
	Reason  string
	// Forge is whether it is the forge, where code is discussed, rather than
	// the tracker, where work is tracked.
	Forge bool
	// Responded is when it last responded, or zero when it never did.
	Responded time.Time
	// Redirected is whether it sent zk elsewhere, which zk does not follow.
	Redirected bool
}

// Standing is how what zk knows from one outside service stands, for the
// review runner.
type Standing struct {
	// Service is what people call it, as the room behind its door names it.
	Service string
	// Current is whether the background service that started last polled it
	// for all that zk follows now, and it responded.
	Current bool
	// Failure is why it gave no response, or "", and Until when it said to
	// ask again, or zero.
	Failure string
	Until   time.Time
}

// Standings are the standing of each outside service.
type Standings struct {
	Tracker, Forge Standing
}
