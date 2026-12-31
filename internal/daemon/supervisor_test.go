package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/store"
)

// supervised returns a flow on home, reading through a store that the test
// opened, whose stand-in supervisor runs this test binary as the service, and
// whose polls are all done until the test says otherwise. The service is
// stopped when the test ends.
func supervised(
	t *testing.T, home string,
) (Flow, *standInSupervisor, *standInProgress) {
	t.Helper()
	// The service is this test binary, which TestMain has stand in for it.
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	supervisor := &standInSupervisor{}
	progress := &standInProgress{progress: poll.Progress{Polled: true}}
	f := New(Options{
		Store: opened(t, home), Version: testVersion, Home: home,
		Supervisor: supervisor, Progress: progress.Progress,
		Executable: program,
	})
	t.Cleanup(func() {
		if err := supervisor.Stop(context.Background(), home); err != nil {
			t.Error(err)
		}
	})
	return f, supervisor, progress
}

// TestEnsureRunningStartsOnce checks that EnsureRunning starts the service
// when none runs, leaves one of its version running, replaces one of another
// version, and starts it again after Stop, which leaves no service holding
// the lock.
func TestEnsureRunningStartsOnce(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	f, supervisor, _ := supervised(t, home)
	for range 2 {
		version, err := f.EnsureRunning(t.Context())
		if err != nil || version != testVersion {
			t.Fatal(version, err)
		}
	}
	if n := len(supervisor.handed()); n != 1 {
		t.Error("started", n, "times")
	}
	if err := f.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if pid, err := store.ServiceHolder(home); pid != 0 || err != nil {
		t.Error("after Stop it still runs:", pid, err)
	}
	// The record still names it, but it holds no lock: it is started again.
	if _, err := f.EnsureRunning(t.Context()); err != nil {
		t.Fatal(err)
	}
	newer := f
	newer.version = "v2"
	err := os.WriteFile(filepath.Join(home, versionFile), []byte("v2"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	version, err := newer.EnsureRunning(t.Context())
	if err != nil || version != "v2" {
		t.Error(version, err)
	}
	if n := len(supervisor.handed()); n != 3 {
		t.Error("started", n, "times")
	}
}

// TestEnsureRunningHandsProgram checks what EnsureRunning hands the
// supervisor: this zk, to run zk dashboard run, with HOME, the tools whose
// folders go on its PATH, and the log; and that Stop hands it HOME.
func TestEnsureRunningHandsProgram(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	f, supervisor, _ := supervised(t, home)
	if _, err := f.EnsureRunning(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	got := supervisor.handed()
	want := Program{
		Path: f.executable, Args: []string{"dashboard", "run"}, Home: home,
		Tools: []string{"gh", "agy", "nix", "git"},
		Log:   filepath.Join(home, "Library", "Logs", "zk", "service.log"),
	}
	if len(got) != 1 || got[0].Path != want.Path ||
		!slices.Equal(got[0].Args, want.Args) || got[0].Home != want.Home ||
		!slices.Equal(got[0].Tools, want.Tools) || got[0].Log != want.Log {
		t.Errorf("handed %+v, want %+v", got, want)
	}
	// Start stops what runs first, and then the test's Stop.
	if stops := supervisor.stopped(); !slices.Equal(stops, []string{home, home}) {
		t.Error("stopped", stops)
	}
}

// TestEnsureRunningGivesUp checks that EnsureRunning gives up after 2 minutes
// when no service polls what zk follows, and names the log.
func TestEnsureRunningGivesUp(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	// The store is opened inside the bubble, so that its clock is simulated.
	s := store.New(home)
	f := New(Options{
		Store: s, Version: testVersion, Home: home,
		Supervisor: &standInSupervisor{},
		Progress: (&standInProgress{
			progress: poll.Progress{Polled: true},
		}).Progress,
		// A program that ends at once takes no lock, so none of its own
		// starts.
		Executable: "/usr/bin/true",
	})
	synctest.Test(t, func(t *testing.T) {
		if err := s.Open(t.Context()); err != nil {
			t.Fatal(err)
		}
		before := time.Now()
		_, err := f.EnsureRunning(t.Context())
		want := "zk's background service gave no first response within " +
			"2m0s; see " + store.LogFile(home)
		if took := time.Since(before); err == nil || err.Error() != want ||
			took != firstPolls {
			t.Error(err, "after", took)
		}
		if err := errors.Join(f.Stop(t.Context()), s.Close()); err != nil {
			t.Error(err)
		}
	})
}

// TestEnsureRunningWaitsUntilPolled checks that EnsureRunning keeps waiting
// while the poll progress says that the running service has not polled both
// outside services.
func TestEnsureRunningWaitsUntilPolled(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	f, supervisor, progress := supervised(t, home)
	progress.progress.Polled = false
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	_, err := f.EnsureRunning(ctx)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	if n := len(supervisor.handed()); n != 1 {
		t.Error("started", n, "times")
	}
}

// TestEnsureRunningErrors checks the errors of no path of a zk to run, of a
// supervisor that refuses, and of a lock and a record that cannot be read.
func TestEnsureRunningErrors(t *testing.T) {
	t.Parallel()
	fails := func(f Flow, want string) {
		t.Helper()
		_, err := f.EnsureRunning(t.Context())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("EnsureRunning: %v; want %q", err, want)
		}
	}
	home := t.TempDir()
	f, supervisor, _ := supervised(t, home)
	lost := f
	lost.executable = ""
	fails(lost, "cannot start zk's background service: the path of the zk "+
		"to run is empty")
	if n := len(supervisor.handed()); n != 0 {
		t.Error("started", n, "times")
	}

	refused := errors.New("starting zk's background service: no")
	supervisor.refuse = refused
	if _, err := f.EnsureRunning(t.Context()); !errors.Is(err, refused) {
		t.Errorf("EnsureRunning: %v; want %v", err, refused)
	}
	supervisor.refuse = nil

	lockFolder := filepath.Join(home,
		"Library", "Application Support", "zk", "service.lock")
	if err := os.Mkdir(lockFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	fails(f, "is a directory")
	apply(t, home, `insert into state values ('service', 'not JSON')`)
	fails(f, "a stored JSON text")
}

// TestEnsureRunningStoreBreaks checks that a poll progress or a record that
// cannot be read once the service has been started ends the wait.
func TestEnsureRunningStoreBreaks(t *testing.T) {
	t.Parallel()
	for name, breaks := range map[string]func(*testing.T, string, *standInProgress){
		"progress": func(_ *testing.T, _ string, progress *standInProgress) {
			progress.fail(errors.New("a stored JSON text"))
		},
		"record": func(t *testing.T, home string, _ *standInProgress) {
			t.Helper()
			apply(t, home,
				`update state set value = 'not JSON' where name = 'service'`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			home := t.TempDir()
			f, _, progress := supervised(t, home)
			progress.progress.Polled = false
			ensured := make(chan error, 1)
			go func() {
				_, err := f.EnsureRunning(t.Context())
				ensured <- err
			}()
			// It breaks once the service holds the lock and its record names
			// it.
			for {
				pid, err := store.ServiceHolder(home)
				state, readErr := store.ReadState(t.Context(), f.store)
				if err := errors.Join(err, readErr); err != nil {
					t.Fatal(err)
				}
				if pid != 0 && pid == state.Service.PID {
					break
				}
				select {
				case err := <-ensured:
					t.Fatal("EnsureRunning did not wait:", err)
				case <-time.After(readInterval):
				}
			}
			breaks(t, home, progress)
			err := <-ensured
			if err == nil || !strings.Contains(err.Error(), "a stored JSON text") {
				t.Error(err)
			}
		})
	}
}
