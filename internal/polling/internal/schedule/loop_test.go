package schedule

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/polling/internal/storage"
)

// one is what the loops of these tests follow at first.
var one = []storage.Followed{{Repository: "o/r", Project: "p", Name: "one"}}

// memory is what a loop of these tests reads and keeps, in place of the
// store: what is followed, and the record of Linear.
type memory struct {
	kept storage.Kept
	// read and keep, when not nil, are the errors of reading and keeping.
	read, keep error
}

// records returns the Records of a loop that reads and keeps m.
func (m *memory) records() Records {
	return Records{
		Read: func(context.Context) (storage.Kept, error) {
			return m.kept, m.read
		},
		Keep: func(_ context.Context, p storage.Poll) error {
			if m.keep == nil {
				m.kept.Tracker = p
			}
			return m.keep
		},
	}
}

// follow makes all that m follows these, with their projects and
// repositories each once, as the store lists them.
func (m *memory) follow(all ...storage.Followed) {
	m.kept.Following, m.kept.Projects, m.kept.Repositories = all, nil, nil
	for _, f := range all {
		if !slices.Contains(m.kept.Projects, f.Project) {
			m.kept.Projects = append(m.kept.Projects, f.Project)
		}
		if !slices.ContainsFunc(m.kept.Repositories, func(r string) bool {
			return strings.EqualFold(r, f.Repository)
		}) {
			m.kept.Repositories = append(m.kept.Repositories, f.Repository)
		}
	}
	slices.Sort(m.kept.Projects)
}

// turned is a loop of Linear, for one turn at a time, on memory that follows
// one, whose service responds as outcome says. It returns the memory, how
// many times the service was asked, and the log.
func turned(
	t *testing.T, started time.Time, outcome func() *Failure,
) (*Loop, *memory, *int, *bytes.Buffer) {
	t.Helper()
	m := &memory{}
	m.follow(one...)
	var log bytes.Buffer
	asked := new(int)
	side := TrackerSide(func(context.Context, Asking) (*Failure, error) {
		*asked++
		return outcome(), nil
	}, "Linear")
	l := New(side, m.records(), started,
		slog.New(slog.NewTextHandler(&log, nil)), nil)
	return l, m, asked, &log
}

// responds is a service that responds.
func responds() *Failure { return nil }

// TestWhenToPoll checks which last polls make a loop poll again.
func TestWhenToPoll(t *testing.T) {
	started := time.Now().Round(0)
	other := func(change func(*storage.Followed)) []storage.Followed {
		f := one[0]
		change(&f)
		return []storage.Followed{f}
	}
	now := time.Now()
	for name, c := range map[string]struct {
		last  storage.Poll
		polls int
	}{
		"just polled": {
			storage.Poll{Service: started, Following: one, Asked: now}, 0,
		},
		"an earlier service": {
			storage.Poll{
				Service: started.Add(-time.Hour), Following: one,
				Asked: now,
			}, 1,
		},
		"another repository": {storage.Poll{
			Service: started, Asked: now,
			Following: other(func(f *storage.Followed) { f.Repository = "o/s" }),
		}, 1},
		"another project": {storage.Poll{
			Service: started, Asked: now,
			Following: other(func(f *storage.Followed) { f.Project = "q" }),
		}, 1},
		"two minutes ago": {storage.Poll{
			Service: started, Following: one, Asked: now.Add(-2 * time.Minute),
		}, 1},
		"in the future": {storage.Poll{
			Service: started, Following: one, Asked: now.Add(time.Hour),
		}, 1},
	} {
		l, m, asked, _ := turned(t, started, responds)
		m.kept.Tracker = c.last
		if err := l.turn(t.Context()); err != nil || *asked != c.polls {
			t.Error(name, *asked, err)
		}
	}
}

// TestNothingFollowed checks that with nothing to follow a loop asks nothing,
// and, once no wait lasts, writes a poll without a failure that keeps when the
// last response was.
func TestNothingFollowed(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	until := answered.Add(time.Hour)
	started := time.Now().Round(0)
	l, m, asked, log := turned(t, started, responds)
	ctx := t.Context()
	m.follow()
	m.kept.Tracker = storage.Poll{Failure: "no", Responded: answered, Until: until}
	err := l.turn(ctx)
	poll := m.kept.Tracker
	if err != nil || *asked != 0 || log.Len() != 0 ||
		!poll.Service.Equal(started) || poll.Failure != "" ||
		poll.Asked.IsZero() || !poll.Responded.Equal(answered) ||
		!poll.Until.Equal(until) {
		t.Error(*asked, poll, err, log.String())
	}
	// Just written, and nothing new: nothing is written, so a write that
	// would fail is never tried.
	m.keep = errors.New("written again")
	if err := l.turn(ctx); err != nil {
		t.Fatal(err)
	}
	if !m.kept.Tracker.Asked.Equal(poll.Asked) {
		t.Error(m.kept.Tracker)
	}
}

// TestWaitOutlastsTheList checks that while a wait that a server told lasts,
// its failure stays, and that it is a redirect, also when all of what zk
// follows is removed and another added, and that the server is not asked.
func TestWaitOutlastsTheList(t *testing.T) {
	until := time.Now().Add(time.Hour).Round(0)
	l, m, asked, _ := turned(t, time.Now().Round(0), responds)
	m.kept.Tracker = storage.Poll{
		Failure: "slow down", Redirected: true, Until: until,
	}
	m.follow()
	for _, another := range []bool{false, true} {
		if another {
			m.follow(storage.Followed{Repository: "o/s", Project: "q", Name: "two"})
		}
		err := l.turn(t.Context())
		poll := m.kept.Tracker
		if err != nil || *asked != 0 || poll.Failure != "slow down" ||
			!poll.Redirected || !poll.Until.Equal(until) {
			t.Error(another, *asked, poll, err)
		}
	}
}

// TestFailureKeeps checks that a poll without a response says why, keeps
// when the last response came, and logs it. That it changes nothing that the
// GitHub part keeps is tested with storage.
func TestFailureKeeps(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	l, m, _, log := turned(t, time.Now(), func() *Failure {
		return &Failure{Reason: "no luck"}
	})
	m.kept.Tracker = storage.Poll{Responded: answered}
	err := l.turn(t.Context())
	poll := m.kept.Tracker
	if err != nil || poll.Failure != "no luck" ||
		!poll.Responded.Equal(answered) || !poll.Until.IsZero() ||
		!strings.Contains(log.String(), `error="no luck"`) {
		t.Error(poll, err, log.String())
	}
}

// TestLoopNotifiesWorker checks that every kept poll, including empty
// following and server-wait no-request branches, sends a non-blocking wake
// signal. That a wait or a failure changes nothing that the GitHub part keeps
// is tested with storage.
func TestLoopNotifiesWorker(t *testing.T) {
	started := time.Now().Round(0)
	l, m, _, _ := turned(t, started, responds)
	wake := make(chan struct{}, 1)
	l.wake = wake
	ctx := t.Context()
	woken := func(what string) {
		t.Helper()
		select {
		case <-wake:
		default:
			t.Fatal("expected wake", what)
		}
	}

	// Normal request poll notifies worker.
	if err := l.turn(ctx); err != nil {
		t.Fatal(err)
	}
	woken("after normal poll")

	// Pre-fill wake to verify notify is non-blocking (coalescing).
	wake <- struct{}{}
	l.notify()
	if len(wake) != 1 {
		t.Fatalf("wake len = %d, want 1", len(wake))
	}
	<-wake

	// Server-wait branch on follow-list change notifies worker.
	m.kept.Tracker = storage.Poll{
		Service: started, Failure: "slow down",
		Until: time.Now().Add(time.Hour).Round(0),
	}
	m.follow(append(slices.Clone(one),
		storage.Followed{Repository: "o/s", Project: "q", Name: "two"})...)
	if err := l.turn(ctx); err != nil {
		t.Fatal(err)
	}
	woken("on server-wait follow change")

	// Empty-following branch notifies worker.
	m.follow()
	if err := l.turn(ctx); err != nil {
		t.Fatal(err)
	}
	woken("on empty-following commit")
}

// TestLoopNoRequestKeepPollError checks that an error of keeping a poll, on
// a no-request branch or after a poll, or of reading what is kept, is
// returned and does not wake the worker.
func TestLoopNoRequestKeepPollError(t *testing.T) {
	no := errors.New("no")
	for name, nothing := range map[string]bool{
		"nothing followed": true, "after a poll": false,
	} {
		l, m, _, _ := turned(t, time.Now().Round(0), responds)
		wake := make(chan struct{}, 1)
		l.wake = wake
		if nothing {
			m.follow()
		}
		m.keep = no
		if err := l.turn(t.Context()); !errors.Is(err, no) || len(wake) != 0 {
			t.Error(name, err, len(wake))
		}
	}
	l, m, asked, _ := turned(t, time.Now().Round(0), responds)
	m.read = no
	if err := l.turn(t.Context()); !errors.Is(err, no) || *asked != 0 {
		t.Error("read:", err, *asked)
	}
}
