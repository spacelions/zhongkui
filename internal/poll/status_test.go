package poll

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// TestPolled checks that polled requires both outside services to have been
// polled for the current service start and following list.
func TestPolled(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	rec := Record{Started: t0, Following: oneEntry}
	for name, c := range map[string]struct {
		k    snapshot
		want bool
	}{
		"both": {snapshot{
			started: t0, following: oneEntry, tracker: rec, forge: rec,
		}, true},
		"failed": {snapshot{
			started: t0, following: oneEntry, tracker: rec,
			forge: Record{Started: t0, Following: oneEntry, Failure: "no"},
		}, true},
		"an earlier service": {snapshot{
			started: t0, following: oneEntry, tracker: rec,
			forge: Record{Started: t0.Add(-time.Hour), Following: oneEntry},
		}, false},
		"other things followed": {snapshot{
			started: t0, following: oneEntry,
			tracker: Record{Started: t0}, forge: rec,
		}, false},
		"no service": {snapshot{}, false},
	} {
		if got := polled(c.k); got != c.want {
			t.Error(name, got)
		}
	}
}

// TestCurrent checks that current holds only for a responding poll matching
// the latest service start and following list.
func TestCurrent(t *testing.T) {
	t0 := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	k := snapshot{started: t0, following: oneEntry}
	good := Record{Started: t0, Following: oneEntry, Responded: t0}
	change := func(f func(*Record)) Record {
		r := good
		f(&r)
		return r
	}
	if !current(k, good) {
		t.Error("a poll that responded is not current")
	}
	for name, r := range map[string]Record{
		"an earlier service": change(func(r *Record) {
			r.Started = t0.Add(-time.Minute)
		}),
		"a failure": change(func(r *Record) { r.Failure = "no" }),
		"no response yet": change(func(r *Record) {
			r.Responded = time.Time{}
		}),
		"other things": change(func(r *Record) { r.Following = nil }),
	} {
		if current(k, r) {
			t.Error(name, "is current")
		}
	}
	if current(
		snapshot{following: oneEntry},
		Record{Following: oneEntry, Responded: t0},
	) {
		t.Error("current while no service has started")
	}
}

// TestStatusProgressAndStandings checks Progress outages, Standings labels,
// that both take the start time they are handed, and error propagation from
// followed, start time and history reads.
func TestStatusProgressAndStandings(t *testing.T) {
	ctx := t.Context()
	followed := &fakeFollowingStore{list: defaultList(t)}
	st := &memStore{}
	began := &fakeStarted{}
	status := NewStatus(followed.Load, began.Load, st.Load, "Issues", "Code")

	if got, err := status.Progress(ctx); err != nil || got.Polled ||
		got.Outages != nil {
		t.Errorf("before any service: %+v, %v", got, err)
	}

	started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	until := started.Add(time.Hour)
	began.at = started
	st.records = Records{
		Forge: Record{
			Started: started, Following: oneEntry,
			Failure: "moved", Redirected: true, Until: until,
		},
		Tracker: Record{
			Started: started, Following: oneEntry,
			Failure: "slow down", Responded: started,
		},
	}
	gotProg, err := status.Progress(ctx)
	wantProg := Progress{Polled: true, Outages: []Outage{
		{Service: "Issues", Failure: "slow down", Responded: started},
		{Service: "Code", Forge: true, Failure: "moved", Redirected: true},
	}}
	if err != nil || !reflect.DeepEqual(gotProg, wantProg) {
		t.Errorf("Progress = %+v, %v; want %+v", gotProg, err, wantProg)
	}

	st.records = Records{
		Tracker: Record{
			Started: started, Following: oneEntry, Responded: started,
		},
		Forge: Record{
			Started: started, Following: oneEntry, Responded: started,
			Failure: "slow down", Until: until,
		},
	}
	gotStand, err := status.Standings(ctx)
	wantStand := Standings{
		Tracker: Standing{Service: "Issues", Current: true},
		Forge:   Standing{Service: "Code", Failure: "slow down", Until: until},
	}
	if err != nil || !reflect.DeepEqual(gotStand, wantStand) {
		t.Errorf("Standings = %+v, %v; want %+v", gotStand, err, wantStand)
	}

	// Read errors propagate from both Progress and Standings.
	readErr := errors.New("history read failed")
	st.loadErr = readErr
	if _, err := status.Progress(ctx); !errors.Is(err, readErr) {
		t.Errorf("Progress loadErr = %v; want %v", err, readErr)
	}
	if _, err := status.Standings(ctx); !errors.Is(err, readErr) {
		t.Errorf("Standings loadErr = %v; want %v", err, readErr)
	}
	st.loadErr = nil
	startErr := errors.New("start time read failed")
	began.err = startErr
	if _, err := status.Progress(ctx); !errors.Is(err, startErr) {
		t.Errorf("Progress start time err = %v; want %v", err, startErr)
	}
	if _, err := status.Standings(ctx); !errors.Is(err, startErr) {
		t.Errorf("Standings start time err = %v; want %v", err, startErr)
	}
	began.err = nil
	// A service that started later than the polls makes none of them count.
	began.at = started.Add(time.Minute)
	gotProg, err = status.Progress(ctx)
	gotStand, standErr := status.Standings(ctx)
	if err != nil || standErr != nil || gotProg.Polled ||
		gotStand.Tracker.Current {
		t.Errorf("a later start: %+v, %+v, %v, %v",
			gotProg, gotStand, err, standErr)
	}
	followErr := errors.New("followed read failed")
	badFollow := NewStatus(
		(&fakeFollowingStore{err: followErr}).Load, began.Load, st.Load,
		"Issues", "Code",
	)
	if _, err := badFollow.Progress(ctx); !errors.Is(err, followErr) {
		t.Errorf("Progress followErr = %v; want %v", err, followErr)
	}
}

// TestStatusUnconfiguredFailsClosed checks that zero or incomplete Status
// values return errors from Progress and Standings.
func TestStatusUnconfiguredFailsClosed(t *testing.T) {
	ctx := t.Context()
	followed := &fakeFollowingStore{list: defaultList(t)}
	st := &memStore{}
	began := (&fakeStarted{}).Load
	var zero Status
	cases := map[string]Status{
		"zero": zero,
		"nil followed": NewStatus(
			nil, began, st.Load, "Issues", "Code",
		),
		"nil start time": NewStatus(
			followed.Load, nil, st.Load, "Issues", "Code",
		),
		"nil history": NewStatus(
			followed.Load, began, nil, "Issues", "Code",
		),
		"empty tracker label": NewStatus(
			followed.Load, began, st.Load, "", "Code",
		),
		"empty forge label": NewStatus(
			followed.Load, began, st.Load, "Issues", "",
		),
	}
	for name, s := range cases {
		if _, err := s.Progress(ctx); err == nil {
			t.Errorf("%s Progress: expected error", name)
		}
		if _, err := s.Standings(ctx); err == nil {
			t.Errorf("%s Standings: expected error", name)
		}
	}
}
