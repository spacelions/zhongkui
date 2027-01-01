package daemon

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// ErrRecord reports a service record that cannot be made or kept: one without
// a process, one without a start time, or the zero Record.
var ErrRecord = errors.New("invalid service record")

// Record is the record of the background service that runs, or that ran
// last: which process it is, its version of zk, and when it started. Make one
// with NewRecord. The zero value means that no service has run.
type Record struct {
	pid     int
	version string
	started time.Time
}

// NewRecord returns the record of the service that runs as process pid, of
// version, since started. It refuses a process ID below 1 and a zero start
// time. It keeps version and started as they are given, time zone included.
func NewRecord(pid int, version string, started time.Time) (Record, error) {
	if pid < 1 {
		return Record{}, fmt.Errorf("%w: process ID %d is below 1", ErrRecord, pid)
	}
	if started.IsZero() {
		return Record{}, fmt.Errorf("%w: no start time", ErrRecord)
	}
	return Record{pid: pid, version: version, started: started}, nil
}

// PID returns the ID of the service's process, or 0 in the zero Record.
func (r Record) PID() int { return r.pid }

// Version returns the service's version of zk.
func (r Record) Version() string { return r.version }

// Started returns when the service started, or zero in the zero Record.
func (r Record) Started() time.Time { return r.started }

// IsZero reports whether r is the zero Record: no service has run.
func (r Record) IsZero() bool {
	return r.pid == 0 && r.version == "" && r.started.IsZero()
}

// RecordStore keeps the service's record.
type RecordStore interface {
	// Load returns the record, or the zero Record when none is kept.
	Load(ctx context.Context) (Record, error)
	// Save replaces the record with r.
	Save(ctx context.Context, r Record) error
}
