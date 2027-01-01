package poll

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/tracker"
)

type fakeFollowingStore struct {
	list follow.List
	err  error
}

func (f *fakeFollowingStore) Load(context.Context) (follow.List, error) {
	if f.err != nil {
		return follow.List{}, f.err
	}
	return f.list, nil
}

func makeList(t *testing.T, specs ...[3]string) follow.List {
	t.Helper()
	if len(specs) == 0 {
		return follow.List{}
	}
	groups := map[string][]follow.Project{}
	var order []string
	for _, spec := range specs {
		p, err := follow.NewProject(spec[1], spec[2])
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := groups[spec[0]]; !ok {
			order = append(order, spec[0])
		}
		groups[spec[0]] = append(groups[spec[0]], p)
	}
	items := make([]follow.Followed, 0, len(order))
	for _, rawRepo := range order {
		repo, err := follow.ParseRepository(rawRepo)
		if err != nil {
			t.Fatal(err)
		}
		item, err := follow.NewFollowed(repo, groups[rawRepo])
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	list, err := follow.NewList(items)
	if err != nil {
		t.Fatal(err)
	}
	return list
}

func defaultList(t *testing.T) follow.List {
	t.Helper()
	return makeList(t, [3]string{"o/r", "p", "one"})
}

type fakeTracker struct {
	got     []tracker.Poll
	failure *tracker.Failure
	err     error
	onRun   func()
}

func (f *fakeTracker) Run(
	_ context.Context, p tracker.Poll,
) (*tracker.Failure, error) {
	f.got = append(f.got, p)
	if f.onRun != nil {
		f.onRun()
	}
	return f.failure, f.err
}

type fakeForge struct {
	got     []forge.Poll
	failure *forge.Failure
	err     error
	onRun   func()
}

func (f *fakeForge) Run(
	_ context.Context, p forge.Poll,
) (*forge.Failure, error) {
	f.got = append(f.got, p)
	if f.onRun != nil {
		f.onRun()
	}
	return f.failure, f.err
}

// TestAskTrackerAndForgeTranslateAllFields checks that tracker and forge
// requests, failures, nil results, and errors translate intact.
func TestAskTrackerAndForgeTranslateAllFields(t *testing.T) {
	until := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	followedAt := until.Add(-2 * time.Hour)
	fromAt := until.Add(-time.Hour)
	askedAt := until.Add(-time.Minute)

	tr := &fakeTracker{failure: &tracker.Failure{
		Reason: "limited", Until: until, BackOff: true, Redirected: true,
	}}
	a := asking{
		names:        []string{"p"},
		from:         map[string]time.Time{"p": fromAt},
		changedSince: followedAt,
		asked:        askedAt,
	}
	gotFail, err := askTracker(tr.Run)(t.Context(), a)
	if err != nil || gotFail == nil ||
		gotFail.reason != "limited" || !gotFail.until.Equal(until) ||
		!gotFail.backOff || !gotFail.redirected {
		t.Fatalf("askTracker failure = %+v, %v", gotFail, err)
	}
	if len(tr.got) != 1 || !slices.Equal(tr.got[0].Projects, []string{"p"}) ||
		!maps.Equal(tr.got[0].From, a.from) ||
		!tr.got[0].ChangedSince.Equal(followedAt) ||
		!tr.got[0].Asked.Equal(askedAt) {
		t.Fatalf("askTracker request = %+v", tr.got)
	}

	fg := &fakeForge{failure: &forge.Failure{
		Reason: "moved", Until: until, BackOff: false, Redirected: true,
	}}
	fa := asking{
		names:        []string{"O/R"},
		from:         map[string]time.Time{"o/r": fromAt},
		followed:     map[string]time.Time{"o/r": followedAt},
		changedSince: followedAt,
		asked:        askedAt,
	}
	gotForgeFail, err := askForge(fg.Run)(t.Context(), fa)
	if err != nil || gotForgeFail == nil ||
		gotForgeFail.reason != "moved" || !gotForgeFail.until.Equal(until) ||
		gotForgeFail.backOff || !gotForgeFail.redirected {
		t.Fatalf("askForge failure = %+v, %v", gotForgeFail, err)
	}
	wantWatched := map[string]forge.Watch{
		"o/r": {Followed: followedAt, From: fromAt},
	}
	if len(fg.got) != 1 || !slices.Equal(fg.got[0].Repositories, []string{"O/R"}) ||
		!maps.Equal(fg.got[0].Watched, wantWatched) ||
		!fg.got[0].ChangedSince.Equal(followedAt) ||
		!fg.got[0].Asked.Equal(askedAt) {
		t.Fatalf("askForge request = %+v", fg.got)
	}

	// Nil failure and transport/store error propagate unchanged.
	wantErr := errors.New("boom")
	tr.failure, tr.err = nil, nil
	if f, err := askTracker(tr.Run)(t.Context(), a); f != nil || err != nil {
		t.Errorf("askTracker nil = %+v, %v", f, err)
	}
	tr.err = wantErr
	if f, err := askTracker(tr.Run)(t.Context(), a); f != nil ||
		!errors.Is(err, wantErr) {
		t.Errorf("askTracker err = %+v, %v", f, err)
	}
	fg.failure, fg.err = nil, nil
	if f, err := askForge(fg.Run)(t.Context(), fa); f != nil || err != nil {
		t.Errorf("askForge nil = %+v, %v", f, err)
	}
	fg.err = wantErr
	if f, err := askForge(fg.Run)(t.Context(), fa); f != nil ||
		!errors.Is(err, wantErr) {
		t.Errorf("askForge err = %+v, %v", f, err)
	}

	if askTracker(nil) != nil || askForge(nil) != nil {
		t.Error("expected nil ask for nil client")
	}
}

// TestLoopUnconfiguredFailsClosed checks that zero or incomplete Loops fail
// Run with an error rather than panicking.
func TestLoopUnconfiguredFailsClosed(t *testing.T) {
	ctx := t.Context()
	followed := &fakeFollowingStore{list: defaultList(t)}
	st := &memStore{}
	tr := &fakeTracker{}
	fg := &fakeForge{}

	var zero Loop
	cases := map[string]Loop{
		"zero": zero,
		"nil tracker": NewTrackerLoop(
			nil, followed.Load, st.Load, st.SaveTracker, "Issues",
		),
		"nil forge": NewForgeLoop(
			nil, followed.Load, st.Load, st.SaveForge, "Code",
		),
		"nil followed": NewTrackerLoop(
			tr.Run, nil, st.Load, st.SaveTracker, "Issues",
		),
		"nil history": NewForgeLoop(
			fg.Run, followed.Load, nil, st.SaveForge, "Code",
		),
		"nil save": NewTrackerLoop(
			tr.Run, followed.Load, st.Load, nil, "Issues",
		),
		"empty service": NewTrackerLoop(
			tr.Run, followed.Load, st.Load, st.SaveTracker, "",
		),
		"empty forge name": NewForgeLoop(
			fg.Run, followed.Load, st.Load, st.SaveForge, "",
		),
	}
	for name, loop := range cases {
		if err := loop.Run(ctx, time.Now(), nil, nil); err == nil {
			t.Errorf("%s: expected error, got nil", name)
		}
	}
}

// TestLoopCallsClientBeforeSaveAndReplays checks that each loop polls before
// saving, preserves Responded on save failure, accepts a nil logger, wakes on
// success, exits cleanly on cancel, and replays from the overlap window.
func TestLoopCallsClientBeforeSaveAndReplays(t *testing.T) {
	responded := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	saveErr := errors.New("save refused")

	for _, kind := range []string{"tracker", "forge"} {
		t.Run(kind, func(t *testing.T) {
			var order []string
			st := &memStore{
				records: Records{
					Tracker: Record{
						Responded:     responded,
						FollowedSince: map[string]time.Time{"p": responded},
					},
					Forge: Record{
						Responded:     responded,
						FollowedSince: map[string]time.Time{"o/r": responded},
					},
				},
				saveErr: saveErr,
				onSave:  func() { order = append(order, "save") },
			}
			followed := &fakeFollowingStore{list: defaultList(t)}
			var loop Loop
			var trackerClient *fakeTracker
			var forgeClient *fakeForge
			if kind == "tracker" {
				trackerClient = &fakeTracker{
					onRun: func() { order = append(order, "client") },
				}
				loop = NewTrackerLoop(
					trackerClient.Run, followed.Load, st.Load, st.SaveTracker,
					"Issues",
				)
			} else {
				forgeClient = &fakeForge{
					onRun: func() { order = append(order, "client") },
				}
				loop = NewForgeLoop(
					forgeClient.Run, followed.Load, st.Load, st.SaveForge,
					"Code",
				)
			}

			// First run with nil logger: client runs before save, save error
			// is returned, and the older Responded timestamp remains intact.
			err := loop.Run(t.Context(), time.Now().Round(0), nil, nil)
			if !errors.Is(err, saveErr) {
				t.Fatalf("Run err = %v; want %v", err, saveErr)
			}
			if !slices.Equal(order, []string{"client", "save"}) {
				t.Fatalf("call order = %v; want [client save]", order)
			}
			got := st.records.Tracker
			if kind == "forge" {
				got = st.records.Forge
			}
			if !got.Responded.Equal(responded) {
				t.Errorf("Responded overwritten on failed save: %v", got)
			}

			// Second run succeeds, wakes caller, and exits cleanly on cancel.
			st.saveErr = nil
			wake := make(chan struct{}, 1)
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() {
				done <- loop.Run(
					ctx, time.Now().Round(0),
					slog.New(slog.DiscardHandler), wake,
				)
			}()
			<-wake
			cancel()
			if err := <-done; err != nil {
				t.Fatalf("Run after cancel err = %v", err)
			}
			wantSince := responded.Add(-overlap)
			if kind == "tracker" {
				if len(trackerClient.got) != 2 ||
					!trackerClient.got[1].ChangedSince.Equal(wantSince) {
					t.Errorf("replay ChangedSince = %+v; want %v",
						trackerClient.got, wantSince)
				}
			} else if len(forgeClient.got) != 2 ||
				!forgeClient.got[1].ChangedSince.Equal(wantSince) {
				t.Errorf("replay ChangedSince = %+v; want %v",
					forgeClient.got, wantSince)
			}
		})
	}
}

// TestRecordIsZero checks that Record.IsZero distinguishes empty records from
// records with any single field populated.
func TestRecordIsZero(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if !(Record{}).IsZero() || !(Record{Following: []Entry{}}).IsZero() ||
		!(Record{FollowedSince: map[string]time.Time{}}).IsZero() {
		t.Error("expected empty Record to report IsZero")
	}
	for name, r := range map[string]Record{
		"started":       {Started: now},
		"following":     {Following: oneEntry},
		"asked":         {Asked: now},
		"responded":     {Responded: now},
		"failure":       {Failure: "no"},
		"redirected":    {Redirected: true},
		"until":         {Until: now},
		"followedSince": {FollowedSince: map[string]time.Time{"p": now}},
	} {
		if r.IsZero() {
			t.Errorf("%s: expected IsZero() == false", name)
		}
	}
}

// TestReadPropagatesErrors checks that read returns failures from the
// followed store, the start time and the poll history store.
func TestReadPropagatesErrors(t *testing.T) {
	want := errors.New("load failed")
	none := (&fakeStarted{}).Load
	if _, err := read(
		t.Context(), (&fakeFollowingStore{err: want}).Load, none,
		(&memStore{}).Load,
	); !errors.Is(err, want) {
		t.Errorf("followed err = %v; want %v", err, want)
	}
	if _, err := read(
		t.Context(), (&fakeFollowingStore{list: defaultList(t)}).Load,
		(&fakeStarted{err: want}).Load, (&memStore{}).Load,
	); !errors.Is(err, want) {
		t.Errorf("start time err = %v; want %v", err, want)
	}
	if _, err := read(
		t.Context(), (&fakeFollowingStore{list: defaultList(t)}).Load, none,
		(&memStore{loadErr: want}).Load,
	); !errors.Is(err, want) {
		t.Errorf("history err = %v; want %v", err, want)
	}
}
