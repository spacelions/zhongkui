package poll

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
)

// turned is a loop on the database in home whose outside service is a
// function, for one turn at a time.
func turned(
	t *testing.T, home string, started time.Time, outcome func() *failure,
) (*Loop, *int, *bytes.Buffer) {
	t.Helper()
	apply(t, home, following)
	var log bytes.Buffer
	asked := new(int)
	s := linearSide(linear.PollCommand{})
	s.ask = func(context.Context, store.Poll, store.Poll) (*failure, error) {
		*asked++
		return outcome(), nil
	}
	return newLoop(s, Options{
		Store:   opened(t, home),
		Log:     slog.New(slog.NewTextHandler(&log, nil)),
		Started: started,
	}), asked, &log
}

// TestWhenToPoll checks which last polls make a loop poll again.
func TestWhenToPoll(t *testing.T) {
	started := time.Now().Round(0)
	one := []store.Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	other := func(change func(*store.Followed)) []store.Followed {
		f := one[0]
		change(&f)
		return []store.Followed{f}
	}
	now := time.Now()
	for name, c := range map[string]struct {
		last  store.Poll
		polls int
	}{
		"just polled": {
			store.Poll{Service: started, Following: one, Asked: now}, 0,
		},
		"an earlier service": {
			store.Poll{
				Service: started.Add(-time.Hour), Following: one,
				Asked: now,
			}, 1,
		},
		"another repository": {store.Poll{
			Service: started, Asked: now,
			Following: other(func(f *store.Followed) { f.Repository = "o/s" }),
		}, 1},
		"another project": {store.Poll{
			Service: started, Asked: now,
			Following: other(func(f *store.Followed) { f.Project = "q" }),
		}, 1},
		"two minutes ago": {store.Poll{
			Service: started, Following: one, Asked: now.Add(-2 * time.Minute),
		}, 1},
		"in the future": {store.Poll{
			Service: started, Following: one, Asked: now.Add(time.Hour),
		}, 1},
	} {
		l, asked, _ := turned(t, t.TempDir(), started, func() *failure { return nil })
		err := l.store.KeepPoll(t.Context(), store.Linear, c.last)
		if err == nil {
			err = l.turn(t.Context())
		}
		if err != nil || *asked != c.polls {
			t.Error(name, *asked, err)
		}
	}
}

// TestNothingFollowed checks that with nothing to follow a loop asks nothing,
// and, once no wait lasts, writes a poll without a failure that keeps when the
// last answer was.
func TestNothingFollowed(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	until := answered.Add(time.Hour)
	started := time.Now().Round(0)
	l, asked, log := turned(t, t.TempDir(), started,
		func() *failure { return nil })
	ctx := t.Context()
	err := l.store.Unfollow(ctx, "o/r")
	if err == nil {
		err = l.store.KeepPoll(ctx, store.Linear, store.Poll{
			Failure: "no", Answered: answered, Until: until,
		})
	}
	if err == nil {
		err = l.turn(ctx)
	}
	state, readErr := store.ReadState(ctx, l.store)
	poll := state.Linear
	if err != nil || readErr != nil || *asked != 0 || log.Len() != 0 ||
		!poll.Service.Equal(started) || poll.Failure != "" ||
		poll.Asked.IsZero() || !poll.Answered.Equal(answered) ||
		!poll.Until.Equal(until) {
		t.Error(*asked, poll, err, readErr, log.String())
	}
	// Just written, and nothing new: nothing is written.
	if err := l.turn(ctx); err != nil {
		t.Fatal(err)
	}
	again, err := store.ReadState(ctx, l.store)
	if err != nil || !again.Linear.Asked.Equal(poll.Asked) {
		t.Error(again.Linear, err)
	}
}

// TestWaitOutlastsTheList checks that while a wait that a server told lasts,
// its failure stays, and that it is a redirect, also when all of what zk
// follows is removed and another added, and that the server is not asked.
func TestWaitOutlastsTheList(t *testing.T) {
	until := time.Now().Add(time.Hour).Round(0)
	started := time.Now().Round(0)
	l, asked, _ := turned(t, t.TempDir(), started, func() *failure { return nil })
	ctx := t.Context()
	err := l.store.KeepPoll(ctx, store.Linear,
		store.Poll{Failure: "slow down", Redirected: true, Until: until})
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
		poll := state.Linear
		if err != nil || readErr != nil || *asked != 0 ||
			poll.Failure != "slow down" || !poll.Redirected ||
			!poll.Until.Equal(until) {
			t.Error(another, *asked, poll, err, readErr)
		}
	}
}

// TestFailureKeeps checks that a poll without an answer says why, and keeps
// when the last answer came and what had been seen.
func TestFailureKeeps(t *testing.T) {
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	home := t.TempDir()
	apply(t, home, `insert into github_polls values ('seen', '{"a":"b"}')`)
	l, _, log := turned(t, home, time.Now(), func() *failure {
		return &failure{reason: "no luck"}
	})
	ctx := t.Context()
	err := l.store.KeepPoll(ctx, store.Linear, store.Poll{Answered: answered})
	if err == nil {
		err = l.turn(ctx)
	}
	state, readErr := store.ReadState(ctx, l.store)
	poll := state.Linear
	if err != nil || readErr != nil || poll.Failure != "no luck" ||
		!poll.Answered.Equal(answered) ||
		pollValue(t, home, "seen") != `{"a":"b"}` ||
		!poll.Until.IsZero() ||
		!strings.Contains(log.String(), `error="no luck"`) {
		t.Error(poll, err, readErr, log.String())
	}
}

// pollValue returns the value of a row of github_polls in home.
func pollValue(t *testing.T, home, name string) string {
	t.Helper()
	values := column(t, home,
		`select value from github_polls where name = '`+name+`'`)
	if len(values) != 1 {
		t.Fatal(values)
	}
	return values[0]
}

// TestLoopNotifiesWorker checks that every committed poll, including empty
// following and server-wait no-request branches, sends a non-blocking wake
// signal and preserves main metadata on wait or failure.
func TestLoopNotifiesWorker(t *testing.T) {
	started := time.Now().Round(0)
	branches := `{"o/r":{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}`
	home := t.TempDir()
	apply(t, home,
		`insert into github_polls values ('main_branches', '`+branches+`')`)
	l, _, _ := turned(t, home, started, func() *failure { return nil })
	wake := make(chan struct{}, 1)
	l.wake = wake
	ctx := t.Context()

	// Normal request poll notifies worker.
	if err := l.turn(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case <-wake:
	default:
		t.Fatal("expected wake after normal poll")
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
	err := l.store.KeepPoll(ctx, store.Linear, store.Poll{
		Service: started, Failure: "slow down", Until: until,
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
	if got := pollValue(t, home, "main_branches"); got != branches {
		t.Fatalf("server wait dropped main: %s", got)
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

// TestLoopNoRequestKeepPollError checks that a database error on a no-request
// branch is returned and does not wake the worker.
func TestLoopNoRequestKeepPollError(t *testing.T) {
	home := t.TempDir()
	apply(t, home,
		`create trigger refuse_state before insert on state `+
			`begin select raise(abort, 'no'); end`)
	var log bytes.Buffer
	wake := make(chan struct{}, 1)
	l := NewLinear(linear.PollCommand{}, Options{
		Store:   opened(t, home),
		Log:     slog.New(slog.NewTextHandler(&log, nil)),
		Started: time.Now().Round(0),
		Wake:    wake,
	})
	if err := l.turn(t.Context()); err == nil {
		t.Fatal("expected KeepPoll error on no-request branch")
	}
	if len(wake) != 0 {
		t.Fatal("worker was woken despite failed KeepPoll")
	}
}

// TestPollKeptBeforeRecord checks that the Linear part keeps what a poll
// brought before the poll itself is kept, and that a poll that cannot be kept
// loses nothing: the next poll asks again from the older time, and notes no
// change twice.
func TestPollKeptBeforeRecord(t *testing.T) {
	home := t.TempDir()
	answered := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	last, err := json.Marshal(store.Poll{
		Following: followed.Following, Answered: answered,
		FollowedSince: map[string]time.Time{"p": answered},
	})
	if err != nil {
		t.Fatal(err)
	}
	apply(t, home, following,
		`insert into issues values ('a', 'SPA-1', 'p', '', `+
			`'{"id":"a","identifier":"SPA-1","project":{"id":"p"}}')`,
		`insert into state values ('linear', '`+string(last)+`')`,
		`create trigger refuse_state before insert on state `+
			`begin select raise(abort, 'no'); end`)
	s := opened(t, home)
	api := testutil.NewFakeAPI(200, issues([3]string{
		"a", "SPA-1",
		`,"comments":{"nodes":[{"id":"c","createdAt":"2099-01-01T00:00:00Z"}]}`,
	}))
	lin, _ := served(t, s, api, api)
	l := NewLinear(lin, Options{
		Store: s, Log: slog.New(slog.DiscardHandler), Started: time.Now(),
	})
	ctx := t.Context()
	for i, refused := range []bool{true, false} {
		if !refused {
			apply(t, home, `drop trigger refuse_state`)
		}
		err := l.turn(ctx)
		requests := api.Take()
		state, readErr := store.ReadState(ctx, s)
		changes := column(t, home, `select kind from changes`)
		if (err != nil) != refused || readErr != nil ||
			state.Linear.Answered.Equal(answered) == !refused ||
			len(requests) == 0 ||
			!strings.Contains(requests[0].String(), "2026-01-02T02:04:05Z") ||
			!slices.Equal(changes, []string{"comment"}) {
			t.Error(i, err, readErr, state.Linear, changes, requests)
		}
	}
}
