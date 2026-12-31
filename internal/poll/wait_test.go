package poll

import (
	"testing"
	"time"
)

// TestLaterWait checks that a previous wait survives a record that did not
// ask or asked earlier with a shorter wait.
func TestLaterWait(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	later := t0.Add(30 * time.Minute)
	last := Record{Until: later}
	for name, c := range map[string]struct {
		current Record
		want    time.Time
	}{
		"not asked": {Record{Failure: "wait"}, later},
		"asked earlier, a shorter wait": {
			Record{
				Asked: t0.Add(10 * time.Minute),
				Until: t0.Add(20 * time.Minute),
			},
			later,
		},
		"asked at its end": {
			Record{Asked: later, Responded: later}, time.Time{},
		},
		"a longer wait": {
			Record{Asked: t0, Until: later.Add(time.Hour)},
			later.Add(time.Hour),
		},
	} {
		if got := laterWait(last, c.current); !got.Equal(c.want) {
			t.Error(name, got)
		}
	}
}

// TestAfterBackOffAndRetryAfter checks that Retry-After wins without altering
// backoff state and that backoff doubles up to longestWait.
func TestAfterBackOffAndRetryAfter(t *testing.T) {
	r := &loopRun{side: forgeSide(nil, "Code")}
	until := time.Date(2026, 12, 27, 11, 0, 0, 0, time.UTC)
	if got := r.after(&failure{until: until, backOff: true}); !got.Equal(until) ||
		r.wait != 0 {
		t.Fatalf("Retry-After should win without changing wait: %v, %v",
			got, r.wait)
	}
	wantWaits := []time.Duration{
		2 * time.Minute,
		4 * time.Minute,
		8 * time.Minute,
		16 * time.Minute,
		30 * time.Minute,
		30 * time.Minute,
	}
	for _, want := range wantWaits {
		if got := r.after(&failure{backOff: true}); !got.IsZero() ||
			r.wait != want {
			t.Fatalf("after(backOff) = (%v, wait=%v); want (0, %v)",
				got, r.wait, want)
		}
	}
	if got := r.after(&failure{reason: "refused"}); !got.IsZero() ||
		r.wait != 30*time.Minute {
		t.Fatalf("non-backoff failure changed wait: %v, %v", got, r.wait)
	}
}
