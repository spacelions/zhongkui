package schedule

import (
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
)

// TestLaterWait checks that a wait the service asked for outlasts a record
// that did not ask after it, and ends with one that did.
func TestLaterWait(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	later := t0.Add(30 * time.Minute)
	last := storage.Poll{Until: later}
	for name, c := range map[string]struct {
		poll storage.Poll
		want time.Time
	}{
		// For example, an update of what is followed.
		"not asked": {storage.Poll{Failure: "wait"}, later},
		"asked earlier, a shorter wait": {
			storage.Poll{Asked: t0.Add(10 * time.Minute), Until: t0.Add(20 * time.Minute)},
			later,
		},
		"asked at its end": {storage.Poll{Asked: later, Responded: later}, time.Time{}},
		"a longer wait": {
			storage.Poll{Asked: t0, Until: later.Add(time.Hour)}, later.Add(time.Hour),
		},
	} {
		if got := laterWait(last, c.poll); !got.Equal(c.want) {
			t.Error(name, got)
		}
	}
}
