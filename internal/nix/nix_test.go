package nix

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestInterrupted checks that canceling the context while nix runs, as
// Ctrl-C does, gives an error, not a result: nix is killed before the
// command can finish, so its exit code and output say nothing.
func TestInterrupted(t *testing.T) {
	calls := map[string]func(ctx context.Context, dir string) error{
		"Enter": func(ctx context.Context, dir string) error {
			return Shell{}.Enter(ctx, dir)
		},
		"Run": func(ctx context.Context, dir string) error {
			_, err := Shell{}.Run(ctx, dir, "true")
			return err
		},
		"RunApart": func(ctx context.Context, dir string) error {
			_, err := Shell{}.RunApart(ctx, dir, "true", "an argument")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			running := filepath.Join(dir, "running")
			never := filepath.Join(dir, "never")
			for _, fifo := range []string{running, never} {
				if err := syscall.Mkfifo(fifo, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// The fake nix says that it runs, then waits until it is
			// killed: nothing ever opens never for writing. It runs in
			// dir, so relative paths reach both FIFOs, whatever the
			// temporary directory's name holds.
			testutil.FakeProgram(t, "nix", "#!/bin/sh\n"+
				"echo running > running\n"+
				"read -r line < never\n")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- call(ctx, dir) }()
			started := make(chan error, 1)
			go func() {
				// Opening a FIFO waits for its other end, so this returns
				// once the fake nix runs.
				_, err := os.ReadFile(running)
				started <- err
			}()
			select {
			case err := <-started:
				if err != nil {
					// Let the call finish before the cleanup runs.
					cancel()
					t.Fatalf("waiting for nix to run: %v; %s returned %v",
						err, name, <-done)
				}
			case err := <-done:
				t.Fatalf("%s returned before nix ran: %v", name, err)
			}
			cancel()
			err := <-done
			want := "nix develop was interrupted: context canceled"
			if !errors.Is(err, context.Canceled) || err.Error() != want {
				t.Errorf("%s, canceled: %v; want %q", name, err, want)
			}
		})
	}
}
