package schedule

import (
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
)

// TestPolled checks that both services count as polled once the background
// service that started last polled them for all that zk follows now,
// responded or not, and not before, nor while no service has started.
func TestPolled(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	polled := storage.Poll{Service: t0, Following: one}
	for name, c := range map[string]struct {
		k    storage.Kept
		want bool
	}{
		"both": {storage.Kept{Started: t0, Following: one, Linear: polled, GitHub: polled}, true},
		"failed": {storage.Kept{
			Started: t0, Following: one, Linear: polled,
			GitHub: storage.Poll{Service: t0, Following: one, Failure: "no"},
		}, true},
		"an earlier service": {storage.Kept{
			Started: t0, Following: one, Linear: polled,
			GitHub: storage.Poll{Service: t0.Add(-time.Hour), Following: one},
		}, false},
		"other things followed": {storage.Kept{
			Started: t0, Following: one, Linear: storage.Poll{Service: t0}, GitHub: polled,
		}, false},
		"no service": {storage.Kept{}, false},
	} {
		if got := Polled(c.k); got != c.want {
			t.Error(name, got)
		}
	}
}

// TestCurrent checks that what zk knows from a service counts only when the
// background service that started last polled it for all that zk follows
// now, and it responded: not after a restart, a failure or no response yet.
func TestCurrent(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	k := storage.Kept{Started: t0, Following: one}
	good := storage.Poll{Service: t0, Following: one, Responded: t0}
	change := func(f func(*storage.Poll)) storage.Poll {
		p := good
		f(&p)
		return p
	}
	if !Current(k, good) {
		t.Error("a poll that responded is not current")
	}
	for name, p := range map[string]storage.Poll{
		"an earlier service": change(func(p *storage.Poll) { p.Service = t0.Add(-time.Minute) }),
		"a failure":          change(func(p *storage.Poll) { p.Failure = "no" }),
		"no response yet":    change(func(p *storage.Poll) { p.Responded = time.Time{} }),
		"other things":       change(func(p *storage.Poll) { p.Following = nil }),
	} {
		if Current(k, p) {
			t.Error(name, "is current")
		}
	}
	if Current(storage.Kept{Following: one}, storage.Poll{Following: one, Responded: t0}) {
		t.Error("current while no service has started")
	}
}
