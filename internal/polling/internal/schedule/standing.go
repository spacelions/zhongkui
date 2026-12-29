// This file says whether what zk knows from each outside service counts.

package schedule

import (
	"slices"

	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
)

// Polled reports whether the background service that started last has
// polled both outside services for all that zk follows now, whether they
// responded or not. It is false while no service has started.
func Polled(k storage.Kept) bool {
	return polledNow(k, k.Tracker) && polledNow(k, k.Forge)
}

// Current reports whether what zk knows from the service of p counts: the
// background service that started last polled it for all that zk follows
// now, and it responded.
func Current(k storage.Kept, p storage.Poll) bool {
	return polledNow(k, p) && p.Failure == "" && !p.Responded.IsZero()
}

// polledNow reports whether p is of the background service that started
// last, and of all that zk follows now.
func polledNow(k storage.Kept, p storage.Poll) bool {
	return !k.Started.IsZero() && p.Service.Equal(k.Started) &&
		slices.Equal(p.Following, k.Following)
}
