package store

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// holdIn is the variable that makes TestHoldLock hold the lock for migrating
// the database in the folder that it names.
const holdIn = "ZK_TEST_HOLD_LOCK_IN"

// TestHoldLock is not a test of its own: it is the other process that the
// tests of the locks start. It holds the lock until it is killed or its input
// ends.
func TestHoldLock(t *testing.T) {
	dir := os.Getenv(holdIn)
	if dir == "" {
		return
	}
	hold := func() error {
		_, err := os.Stdout.WriteString("locked\n")
		if err == nil {
			_, err = io.Copy(io.Discard, os.Stdin)
		}
		return err
	}
	s := Store{&connection{path: filepath.Join(dir, "zk.db")}}
	if err := s.locked(hold); err != nil {
		t.Fatal(err)
	}
}

// holder starts a process that holds the lock for migrating the database in
// dir, and returns once it does.
func holder(t *testing.T, dir string) *exec.Cmd {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), os.Args[0],
		"-test.run=^TestHoldLock$")
	cmd.Env = append(os.Environ(), holdIn+"="+dir)
	// The pipe stays open, so the process waits.
	if _, err := cmd.StdinPipe(); err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	for lines := bufio.NewScanner(out); lines.Scan(); {
		if lines.Text() == "locked" {
			return cmd
		}
	}
	t.Fatal("the other process did not take the lock")
	return nil
}

// opening opens the database below home meanwhile, and gives the error.
func opening(t *testing.T, home string) <-chan error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		s, err := openAt(t.Context(), home)
		if err == nil {
			err = s.Close()
		}
		done <- err
	}()
	return done
}

// ends checks that the Open behind done works, and soon.
func ends(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Open still waits")
	}
}

// TestNoLockWhenNothingWaits checks that a database that has run every
// migration opens while another process holds the lock.
func TestNoLockWhenNothingWaits(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	opened(t, home)
	holder(t, filepath.Dir(path))
	ends(t, opening(t, home))
}

// TestKilledHolder checks that a zk with a migration to run waits while
// another process holds the lock, and goes on once that process is killed.
func TestKilledHolder(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	other := holder(t, filepath.Dir(path))
	done := opening(t, home)
	select {
	case err := <-done:
		t.Fatal("Open did not wait for the lock:", err)
	case <-time.After(500 * time.Millisecond):
	}
	if err := other.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	ends(t, done)
}

// TestReadBesideWriter checks that neither opening the database nor reading it
// waits for a write that another has begun.
func TestReadBesideWriter(t *testing.T) {
	home := t.TempDir()
	path := databaseFile(t, home)
	opened(t, home)
	writer, err := raw(t, path).DB.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := writer.Close(); err != nil {
			t.Error(err)
		}
	}()
	_, err = writer.ExecContext(t.Context(), "begin immediate")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readView(t.Context(), opened(t, home)); err != nil {
		t.Error(err)
	}
	if _, err := writer.ExecContext(t.Context(), "rollback"); err != nil {
		t.Fatal(err)
	}
}
