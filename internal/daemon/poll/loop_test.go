package poll

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// turned is a loop whose outside service is a function, for one turn at a time.
func turned(
	t *testing.T, started time.Time, answer func() got,
) (*Loop, *int, *bytes.Buffer) {
	t.Helper()
	home := t.TempDir()
	apply(t, home, following)
	var log bytes.Buffer
	asked := new(int)
	s := linearSide(linear.Client{})
	s.ask = func(
		context.Context, store.Store, store.Look, store.Look,
	) (got, error) {
		*asked++
		return answer(), nil
	}
	return newLoop(s, Options{
		Store:   opened(t, home),
		Log:     slog.New(slog.NewTextHandler(&log, nil)),
		Started: started,
	}), asked, &log
}

// TestWhenToLook checks which last looks make a loop look again.
func TestWhenToLook(t *testing.T) {
	started := time.Now().Round(0)
	one := []store.Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	other := func(change func(*store.Followed)) []store.Followed {
		f := one[0]
		change(&f)
		return []store.Followed{f}
	}
	now := time.Now()
	for name, c := range map[string]struct {
		last  store.Look
		looks int
	}{
		"just looked": {
			store.Look{Service: started, Following: one, Asked: now}, 0,
		},
		"an earlier service": {
			store.Look{
				Service: started.Add(-time.Hour), Following: one,
				Asked: now,
			}, 1,
		},
		"another repository": {store.Look{
			Service: started, Asked: now,
			Following: other(func(f *store.Followed) { f.Repository = "o/s" }),
		}, 1},
		"another project": {store.Look{
			Service: started, Asked: now,
			Following: other(func(f *store.Followed) { f.Project = "q" }),
		}, 1},
		"two minutes ago": {store.Look{
			Service: started, Following: one, Asked: now.Add(-2 * time.Minute),
		}, 1},
		"in the future": {store.Look{
			Service: started, Following: one, Asked: now.Add(time.Hour),
		}, 1},
	} {
		l, asked, _ := turned(t, started, func() got { return got{} })
		err := l.store.KeepLook(t.Context(), store.Linear, c.last)
		if err == nil {
			err = l.turn(t.Context())
		}
		if err != nil || *asked != c.looks {
			t.Error(name, *asked, err)
		}
	}
}

// TestNothingFollowed checks that with nothing to follow a loop asks nothing,
// and, once no wait lasts, writes a look without a failure that keeps when the
// last answer was.
func TestNothingFollowed(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	until := answered.Add(time.Hour)
	started := time.Now().Round(0)
	l, asked, log := turned(t, started, func() got { return got{} })
	ctx := t.Context()
	err := l.store.Unfollow(ctx, "o/r")
	if err == nil {
		err = l.store.KeepLook(ctx, store.Linear, store.Look{
			Failure: "no", Answered: answered, Until: until,
		})
	}
	if err == nil {
		err = l.turn(ctx)
	}
	state, readErr := store.ReadState(ctx, l.store)
	look := state.Linear
	if err != nil || readErr != nil || *asked != 0 || log.Len() != 0 ||
		!look.Service.Equal(started) || look.Failure != "" ||
		look.Asked.IsZero() || !look.Answered.Equal(answered) ||
		!look.Until.Equal(until) {
		t.Error(*asked, look, err, readErr, log.String())
	}
	// Just written, and nothing new: nothing is written.
	if err := l.turn(ctx); err != nil {
		t.Fatal(err)
	}
	again, err := store.ReadState(ctx, l.store)
	if err != nil || !again.Linear.Asked.Equal(look.Asked) {
		t.Error(again.Linear, err)
	}
}

// TestWaitOutlastsTheList checks that while a wait that a server told lasts,
// its failure stays, and that it is a redirect, also when all of what zk
// follows is removed and another added, and that the server is not asked.
func TestWaitOutlastsTheList(t *testing.T) {
	until := time.Now().Add(time.Hour).Round(0)
	started := time.Now().Round(0)
	l, asked, _ := turned(t, started, func() got { return got{} })
	ctx := t.Context()
	err := l.store.KeepLook(ctx, store.Linear,
		store.Look{Failure: "slow down", Redirected: true, Until: until})
	if err == nil {
		err = l.store.Unfollow(ctx, "o/r")
	}
	for _, another := range []bool{false, true} {
		if err == nil && another {
			err = l.store.Follow(ctx, "o/s", []store.Followed{
				{Repository: "o/s", Project: "q", Name: "two"},
			})
		}
		if err == nil {
			err = l.turn(ctx)
		}
		state, readErr := store.ReadState(ctx, l.store)
		look := state.Linear
		if err != nil || readErr != nil || *asked != 0 ||
			look.Failure != "slow down" || !look.Redirected ||
			!look.Until.Equal(until) {
			t.Error(another, *asked, look, err, readErr)
		}
	}
}

// TestFailureKeeps checks that a look without an answer says why, and keeps
// when the last answer came and what had been seen.
func TestFailureKeeps(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	seen := map[string]string{"a": "b"}
	l, _, log := turned(t, time.Now(), func() got {
		return got{failure: errors.New("no luck")}
	})
	ctx := t.Context()
	err := l.store.KeepLook(ctx, store.Linear,
		store.Look{Answered: answered, Seen: seen})
	if err == nil {
		err = l.turn(ctx)
	}
	state, readErr := store.ReadState(ctx, l.store)
	look := state.Linear
	if err != nil || readErr != nil || look.Failure != "no luck" ||
		!look.Answered.Equal(answered) || look.Seen["a"] != "b" ||
		!look.Until.IsZero() ||
		!strings.Contains(log.String(), `error="no luck"`) {
		t.Error(look, err, readErr, log.String())
	}
}

// TestLoopNotifiesWorker checks that every committed look, including empty
// following and server-wait no-request branches, sends a non-blocking wake
// signal and preserves main metadata on wait or failure.
func TestLoopNotifiesWorker(t *testing.T) {
	started := time.Now().Round(0)
	mainMap := map[string]json.RawMessage{
		"o/r": json.RawMessage(
			`{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`,
		),
	}
	l, _, _ := turned(t, started, func() got {
		return got{main: mainMap}
	})
	wake := make(chan struct{}, 1)
	l.wake = wake
	ctx := t.Context()

	// Normal request look notifies worker and writes main.
	if err := l.turn(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	default:
		t.Fatal("expected wake after normal look")
	}

	// Pre-fill wake to verify notify is non-blocking (coalescing).
	wake <- struct{}{}
	l.notify()
	if len(wake) != 1 {
		t.Fatalf("wake len = %d, want 1", len(wake))
	}
	<-wake

	// Server-wait branch on follow-list change keeps main and notifies worker.
	until := time.Now().Add(time.Hour).Round(0)
	err := l.store.KeepLook(ctx, store.Linear, store.Look{
		Service: started, Failure: "slow down", Until: until, Main: mainMap,
	})
	if err == nil {
		err = l.store.Follow(ctx, "o/s", []store.Followed{
			{Repository: "o/s", Project: "q", Name: "two"},
		})
	}
	if err == nil {
		err = l.turn(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	default:
		t.Fatal("expected wake on server-wait follow change")
	}
	state, err := store.ReadState(ctx, l.store)
	if err != nil || len(state.Linear.Main["o/r"]) == 0 {
		t.Fatalf("server wait dropped main: %+v, %v", state.Linear, err)
	}

	// Empty-following branch notifies worker.
	err = errors.Join(
		l.store.Unfollow(ctx, "o/r"),
		l.store.Unfollow(ctx, "o/s"),
	)
	if err == nil {
		err = l.turn(ctx)
	}
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	default:
		t.Fatal("expected wake on empty-following commit")
	}
}

// TestLoopNoRequestKeepLookError checks that a database error on a no-request
// branch is returned and does not wake the worker.
func TestLoopNoRequestKeepLookError(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`create trigger refuse_state before insert on state `+
			`begin select raise(abort, 'no'); end`)
	var log bytes.Buffer
	wake := make(chan struct{}, 1)
	l := NewLinear(linear.Client{}, Options{
		Store:   opened(t, home),
		Log:     slog.New(slog.NewTextHandler(&log, nil)),
		Started: time.Now().Round(0),
		Wake:    wake,
	})
	if err := l.turn(t.Context()); err == nil {
		t.Fatal("expected KeepLook error on no-request branch")
	}
	if len(wake) != 0 {
		t.Fatal("worker was woken despite failed KeepLook")
	}
}
