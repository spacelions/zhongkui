package poll

import "time"

// longestWait is as far as the wait between refused polls grows.
const longestWait = 30 * time.Minute

// failure is why an outside service gave no response, translated from the
// service's own failure type: all that a loop decides from.
type failure struct {
	reason     string
	until      time.Time
	backOff    bool
	redirected bool
}

// after returns when failed says to ask again, or the zero time. A wait the
// service asked for wins; otherwise, when failed says to back off, the wait
// grows.
func (r *loopRun) after(failed *failure) time.Time {
	if !failed.until.IsZero() {
		return failed.until
	}
	if failed.backOff {
		r.wait = min(2*max(r.wait, r.side.interval), longestWait)
	}
	return time.Time{}
}

// laterWait returns when current, made after last, says to ask again: last's
// wait when it ends later and current did not ask after it, so that a wait
// the service asked for outlasts a record that did not ask, and otherwise
// current's own. A record that did not ask has a zero Asked, which every wait
// ends after.
func laterWait(last, current Record) time.Time {
	if last.Until.After(current.Until) && last.Until.After(current.Asked) {
		return last.Until
	}
	return current.Until
}
