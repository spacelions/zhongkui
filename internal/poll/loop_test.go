package poll

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

var oneEntry = []Entry{{Repository: "o/r", Project: "p", Name: "one"}}

// fakeStarted stands in for when the background service started.
type fakeStarted struct {
	at  time.Time
	err error
}

func (f *fakeStarted) Load(context.Context) (time.Time, error) {
	return f.at, f.err
}

type memStore struct {
	mu      sync.Mutex
	records Records
	loadErr error
	saveErr error
	onSave  func()
}

func (m *memStore) Load(context.Context) (Records, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadErr != nil {
		return Records{}, m.loadErr
	}
	return m.records, nil
}

func (m *memStore) SaveTracker(_ context.Context, r Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.onSave != nil {
		m.onSave()
	}
	if m.saveErr != nil {
		return m.saveErr
	}
	m.records.Tracker = r
	return nil
}

func (m *memStore) SaveForge(_ context.Context, r Record) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.onSave != nil {
		m.onSave()
	}
	if m.saveErr != nil {
		return m.saveErr
	}
	m.records.Forge = r
	return nil
}

func turned(
	t *testing.T, started time.Time, outcome func() *failure,
) (*loopRun, *fakeFollowingStore, *memStore, *int, *bytes.Buffer) {
	t.Helper()
	followed := &fakeFollowingStore{list: defaultList(t)}
	st := &memStore{}
	var log bytes.Buffer
	asked := new(int)
	s := trackerSide(func(context.Context, asking) (*failure, error) {
		*asked++
		return outcome(), nil
	}, "Issues")
	r := &loopRun{
		side:     s,
		followed: followed.Load,
		history:  st.Load,
		save:     st.SaveTracker,
		started:  started,
		log:      slog.New(slog.NewTextHandler(&log, nil)),
	}
	return r, followed, st, asked, &log
}

func responds() *failure { return nil }

// TestWhenToPoll checks that a poll runs on a new service start, a changed
// following list, an elapsed interval, or a clock set backwards.
func TestWhenToPoll(t *testing.T) {
	started := time.Now().Round(0)
	other := func(change func(*Entry)) []Entry {
		e := oneEntry[0]
		change(&e)
		return []Entry{e}
	}
	now := time.Now()
	for name, c := range map[string]struct {
		last  Record
		polls int
	}{
		"just polled": {
			Record{Started: started, Following: oneEntry, Asked: now}, 0,
		},
		"an earlier service": {
			Record{
				Started:   started.Add(-time.Hour),
				Following: oneEntry,
				Asked:     now,
			}, 1,
		},
		"another repository": {Record{
			Started:   started,
			Asked:     now,
			Following: other(func(e *Entry) { e.Repository = "o/s" }),
		}, 1},
		"another project": {Record{
			Started:   started,
			Asked:     now,
			Following: other(func(e *Entry) { e.Project = "q" }),
		}, 1},
		"two minutes ago": {Record{
			Started:   started,
			Following: oneEntry,
			Asked:     now.Add(-2 * time.Minute),
		}, 1},
		"in the future": {Record{
			Started:   started,
			Following: oneEntry,
			Asked:     now.Add(time.Hour),
		}, 1},
	} {
		r, _, st, asked, _ := turned(t, started, responds)
		st.records.Tracker = c.last
		if err := r.turn(t.Context()); err != nil || *asked != c.polls {
			t.Error(name, *asked, err)
		}
	}
}

// TestNothingFollowed checks that an empty following list records Asked without
// calling the outside service and skips redundant writes.
func TestNothingFollowed(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	until := answered.Add(time.Hour)
	started := time.Now().Round(0)
	r, followed, st, asked, log := turned(t, started, responds)
	ctx := t.Context()
	followed.list = makeList(t)
	st.records.Tracker = Record{
		Failure: "no", Responded: answered, Until: until,
	}
	err := r.turn(ctx)
	rec := st.records.Tracker
	if err != nil || *asked != 0 || log.Len() != 0 ||
		!rec.Started.Equal(started) || rec.Failure != "" ||
		rec.Asked.IsZero() || !rec.Responded.Equal(answered) ||
		!rec.Until.Equal(until) {
		t.Error(*asked, rec, err, log.String())
	}
	// Just written, and nothing new: no second write is attempted.
	st.saveErr = errors.New("written again")
	if err := r.turn(ctx); err != nil {
		t.Fatal(err)
	}
	if !st.records.Tracker.Asked.Equal(rec.Asked) {
		t.Error(st.records.Tracker)
	}
}

// TestWaitOutlastsTheList checks that an active server wait survives changes
// to what zk follows without polling or rewriting unchanged state.
func TestWaitOutlastsTheList(t *testing.T) {
	until := time.Now().Add(time.Hour).Round(0)
	r, followed, st, asked, _ := turned(t, time.Now().Round(0), responds)
	st.records.Tracker = Record{
		Failure: "slow down", Redirected: true, Until: until,
	}
	followed.list = makeList(t)
	for _, another := range []bool{false, true} {
		if another {
			followed.list = makeList(t, [3]string{"o/s", "q", "two"})
		}
		err := r.turn(t.Context())
		rec := st.records.Tracker
		if err != nil || *asked != 0 || rec.Failure != "slow down" ||
			!rec.Redirected || !rec.Until.Equal(until) {
			t.Error(another, *asked, rec, err)
		}
	}
	// Unchanged following during an active wait skips writing altogether.
	st.saveErr = errors.New("written during unchanged wait")
	if err := r.turn(t.Context()); err != nil || *asked != 0 {
		t.Error("unchanged wait:", *asked, err)
	}
}

// TestFailureKeepsAndRecoveryLogs checks that a failure preserves the last
// response time and warns, and the next success logs recovery.
func TestFailureKeepsAndRecoveryLogs(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	out := &failure{reason: "no luck"}
	r, _, st, _, log := turned(t, time.Now(), func() *failure { return out })
	st.records.Tracker = Record{Responded: answered}
	err := r.turn(t.Context())
	rec := st.records.Tracker
	if err != nil || rec.Failure != "no luck" ||
		!rec.Responded.Equal(answered) || !rec.Until.IsZero() ||
		!strings.Contains(log.String(), `error="no luck"`) {
		t.Error(rec, err, log.String())
	}

	out = nil
	st.records.Tracker.Asked = time.Time{}
	if err := r.turn(t.Context()); err != nil ||
		st.records.Tracker.Failure != "" ||
		!strings.Contains(log.String(), "Issues responds again") {
		t.Error(st.records.Tracker, err, log.String())
	}
}

// TestLoopNotifiesWorker checks that saved poll records signal wake without
// blocking when a signal is already pending.
func TestLoopNotifiesWorker(t *testing.T) {
	started := time.Now().Round(0)
	r, followed, st, _, _ := turned(t, started, responds)
	wake := make(chan struct{}, 1)
	r.wake = wake
	ctx := t.Context()
	woken := func(what string) {
		t.Helper()
		select {
		case <-wake:
		default:
			t.Fatal("expected wake", what)
		}
	}

	if err := r.turn(ctx); err != nil {
		t.Fatal(err)
	}
	woken("after normal poll")

	wake <- struct{}{}
	r.notify()
	if len(wake) != 1 {
		t.Fatalf("wake len = %d, want 1", len(wake))
	}
	<-wake

	st.records.Tracker = Record{
		Started: started,
		Failure: "slow down",
		Until:   time.Now().Add(time.Hour).Round(0),
	}
	followed.list = makeList(t,
		[3]string{"o/r", "p", "one"},
		[3]string{"o/s", "q", "two"},
	)
	if err := r.turn(ctx); err != nil {
		t.Fatal(err)
	}
	woken("on server-wait follow change")

	followed.list = makeList(t)
	if err := r.turn(ctx); err != nil {
		t.Fatal(err)
	}
	woken("on empty-following commit")
}

// TestLoopErrorsAndCanceledTurn checks that read/save errors propagate without
// waking and canceled polls write or log nothing.
func TestLoopErrorsAndCanceledTurn(t *testing.T) {
	no := errors.New("no")
	for name, nothing := range map[string]bool{
		"nothing followed": true, "after a poll": false,
	} {
		r, followed, st, _, _ := turned(t, time.Now().Round(0), responds)
		wake := make(chan struct{}, 1)
		r.wake = wake
		if nothing {
			followed.list = makeList(t)
		}
		st.saveErr = no
		if err := r.turn(t.Context()); !errors.Is(err, no) || len(wake) != 0 {
			t.Error(name, err, len(wake))
		}
	}
	r, _, st, asked, _ := turned(t, time.Now().Round(0), responds)
	st.loadErr = no
	if err := r.turn(t.Context()); !errors.Is(err, no) || *asked != 0 {
		t.Error("read:", err, *asked)
	}

	// A poll interrupted by context cancellation writes and logs nothing.
	ctx, cancel := context.WithCancel(t.Context())
	r2, _, st2, _, log := turned(t, time.Now().Round(0), func() *failure {
		cancel()
		return &failure{reason: "cut off"}
	})
	if err := r2.turn(ctx); err != nil || log.Len() != 0 ||
		!st2.records.Tracker.Started.IsZero() {
		t.Errorf("canceled poll: err=%v log=%q rec=%+v",
			err, log.String(), st2.records.Tracker)
	}
}
