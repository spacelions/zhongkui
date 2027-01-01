package daemon

import (
	"bufio"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"testing"

	"github.com/spacelions/zhongkui/internal/store"
)

// holdIn is the variable that makes this test binary, started by holder,
// hold the service's lock below the home that it names.
const holdIn = "ZK_TEST_HOLD_SERVICE_LOCK_IN"

// holdLock is what this test binary does when holder starts it, from
// TestMain: it takes the service's lock below home, says so, and holds it
// until it is killed or its input ends.
func holdLock(home string) error {
	lock, err := lockService(home)
	if err != nil {
		return err
	}
	_, err = os.Stdout.WriteString("locked\n")
	if err == nil {
		_, err = io.Copy(io.Discard, os.Stdin)
	}
	return errors.Join(err, lock.Close())
}

// holder starts a process that holds the service's lock below home, and
// returns once it does.
func holder(t *testing.T, home string) *exec.Cmd {
	t.Helper()
	// TestMain holds the lock before it runs any test; without the variable
	// the process runs none.
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), holdIn+"="+home)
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

// TestLockService checks the service's lock: who holds it, that a second
// process cannot take it, and that it goes with the process.
func TestLockService(t *testing.T) {
	home := t.TempDir()
	if pid, err := serviceHolder(home); pid != 0 || err != nil {
		t.Fatal("before any zk ran:", pid, err)
	}
	opened(t, home)
	other := holder(t, home)
	pid, err := serviceHolder(home)
	if pid != other.Process.Pid || err != nil {
		t.Error("while another holds it:", pid, err)
	}
	_, err = lockService(home)
	if err == nil || err.Error() != "zk's background service runs already" {
		t.Error("a second service:", err)
	}
	if err := other.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	// Wait says that it was killed.
	if err := other.Wait(); err == nil {
		t.Fatal("the other process was not killed")
	}
	lock, err := lockService(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	if pid, err := serviceHolder(home); pid != 0 || err != nil {
		t.Error("once dropped:", pid, err)
	}
}

// TestLockUnusable checks that a lock file that cannot be opened is an error.
func TestLockUnusable(t *testing.T) {
	home := t.TempDir()
	if _, err := lockService(home); err == nil {
		t.Error("took a lock in no folder")
	}
	opened(t, home)
	if err := os.Mkdir(filepath.Join(store.Folder(home), serviceLock),
		0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := serviceHolder(home); err == nil {
		t.Error("asked about a folder")
	}
	if _, err := lockService(home); err == nil {
		t.Error("locked a folder")
	}
}

// TestOpenLockAtOnce checks that callers that no mutex keeps apart, as several
// zk are, can all open the lock file of a new folder at once.
func TestOpenLockAtOnce(t *testing.T) {
	for range 50 {
		dir := t.TempDir()
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				file, err := openLock(dir, serviceLock)
				if err == nil {
					err = file.Close()
				}
				if err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if t.Failed() {
			return
		}
	}
}

// TestLockPrivate checks that the lock file that the service makes is the
// user's alone under the umask that a user has by default, under which a file
// made without a mode of its own is one that others can read. The umask is
// the process's, so this test does not run beside others.
func TestLockPrivate(t *testing.T) {
	before := syscall.Umask(0o022)
	t.Cleanup(func() { syscall.Umask(before) })
	home := t.TempDir()
	opened(t, home)
	lock, err := lockService(home)
	if err != nil {
		t.Fatal(err)
	}
	if err := lock.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(store.Folder(home), serviceLock))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Error(info, err)
	}
}

// TestLockLinkOutside checks that a service.lock that links to a file outside
// zk's folder is neither locked nor asked about, and that the file it links to
// stays as it was.
func TestLockLinkOutside(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	opened(t, home)
	outside := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(outside, []byte("kept"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(store.Folder(home), serviceLock)
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	if lock, err := lockService(home); err == nil {
		t.Error("locked a file outside zk's folder")
		if err := lock.Close(); err != nil {
			t.Error(err)
		}
	}
	if _, err := serviceHolder(home); err == nil {
		t.Error("asked about a file outside zk's folder")
	}
	text, err := os.ReadFile(outside)
	info, statErr := os.Stat(outside)
	if err != nil || statErr != nil || string(text) != "kept" ||
		info.Mode().Perm() != 0o644 {
		t.Error(string(text), info, err, statErr)
	}
}
