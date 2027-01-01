package daemon

import (
	"errors"
	"testing"
	"time"
)

// TestNewRecord checks that a record keeps what it is made of, the version
// and the start time exactly as given, time zone included, and that an empty
// version is taken.
func TestNewRecord(t *testing.T) {
	t.Parallel()
	started := time.Date(2026, 1, 2, 3, 4, 5, 6,
		time.FixedZone("", 8*60*60))
	for _, version := range []string{"v1", ""} {
		r, err := NewRecord(1, version, started)
		if err != nil || r.PID() != 1 || r.Version() != version ||
			r.Started() != started || r.IsZero() {
			t.Error(r, err)
		}
	}
}

// TestNewRecordRefuses checks that a record without a process, or without a
// start time, is refused with ErrRecord.
func TestNewRecordRefuses(t *testing.T) {
	t.Parallel()
	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for name, c := range map[string]struct {
		pid     int
		started time.Time
	}{
		"no process":      {0, started},
		"a process below": {-1, started},
		"no start time":   {7, time.Time{}},
	} {
		r, err := NewRecord(c.pid, "v1", c.started)
		if !errors.Is(err, ErrRecord) || !r.IsZero() {
			t.Error(name, r, err)
		}
	}
}

// TestZeroRecord checks that the zero Record is safe to use and says that no
// service has run.
func TestZeroRecord(t *testing.T) {
	t.Parallel()
	var r Record
	if !r.IsZero() || r.PID() != 0 || r.Version() != "" ||
		!r.Started().IsZero() {
		t.Error(r)
	}
}
