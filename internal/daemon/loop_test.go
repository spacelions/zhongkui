package daemon

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/store"
)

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
	l := &loop{
		side: Flow{}.linearSide(), store: opened(t, home),
		log:     slog.New(slog.NewTextHandler(&log, nil)),
		started: time.Now().Round(0), wake: wake,
	}
	if err := l.turn(t.Context()); err == nil {
		t.Fatal("expected KeepLook error on no-request branch")
	}
	if len(wake) != 0 {
		t.Fatal("worker was woken despite failed KeepLook")
	}
}
