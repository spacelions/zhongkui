// This file decides how long to wait after a poll that got no response.

package schedule

import (
	"time"

	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
)

// longestWait is as far as the wait between refused polls grows.
const longestWait = 30 * time.Minute

// Failure is why an outside service gave no response, as its front door
// tells it: all that a loop decides from.
type Failure struct {
	// Reason is the failure's text.
	Reason string
	// Until is when the service said to ask again, or zero.
	Until time.Time
	// BackOff is whether to wait longer each time.
	BackOff bool
	// Redirected is whether the service sent zk elsewhere, which zk does not
	// follow.
	Redirected bool
}

// after returns when failed says to ask again, or the zero time. A wait the
// service asked for wins; otherwise, when failed says to back off, the wait
// grows.
func (l *Loop) after(failed *Failure) time.Time {
	if !failed.Until.IsZero() {
		return failed.Until
	}
	if failed.BackOff {
		l.wait = min(2*max(l.wait, l.interval), longestWait)
	}
	return time.Time{}
}

// laterWait returns when poll, made after last, says to ask again: last's
// wait when it ends later and poll did not ask after it, so that a wait the
// service asked for outlasts a record that did not ask, and otherwise poll's
// own. A poll that did not ask has a zero Asked, which every wait ends after.
func laterWait(last, poll storage.Poll) time.Time {
	if last.Until.After(poll.Until) && last.Until.After(poll.Asked) {
		return last.Until
	}
	return poll.Until
}
