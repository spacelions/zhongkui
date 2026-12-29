//go:build linux

package process

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func writeFakeProcFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeStat(p processInfo, comm, state string) string {
	// Fields 3..22: state ppid pgrp session (15 zeros) starttime
	pad := strings.TrimSpace(strings.Repeat("0 ", 15))
	return strings.Join([]string{
		strconvItoa(p.PID), "(" + comm + ")", state,
		strconvItoa(p.PPID), strconvItoa(p.PGID), strconvItoa(p.SID),
		pad, p.StartTime,
	}, " ") + "\n"
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

func TestLinuxRealProcReaders(t *testing.T) {
	if _, ok, err := readProcess(0); err != nil || ok {
		t.Errorf("readProcess(0): ok=%v err=%v", ok, err)
	}
	self, ok, err := readProcess(os.Getpid())
	if err != nil || !ok || self.PID != os.Getpid() || self.StartTime == "" {
		t.Fatalf("readProcess(self): %+v ok=%v err=%v", self, ok, err)
	}
	procs, err := listProcesses()
	if err != nil || !slices.ContainsFunc(procs, func(p processInfo) bool {
		return p.PID == self.PID && p.StartTime == self.StartTime
	}) {
		t.Fatalf("listProcesses missing self: len=%d err=%v", len(procs), err)
	}
	if same, err := sameBoot(self.StartTime); err != nil || !same {
		t.Fatalf("sameBoot(self): same=%v err=%v", same, err)
	}
	if same, err := sameBoot("old-boot:1"); err != nil || same {
		t.Fatalf("sameBoot(old): same=%v err=%v", same, err)
	}
	if same, err := sameBoot("corrupt"); err == nil || same {
		t.Fatalf("sameBoot(corrupt): same=%v err=%v", same, err)
	}
}

func TestLinuxSyntheticProc(t *testing.T) {
	fake := t.TempDir()
	writeFakeProcFile(t, fake, "sys/kernel/random/boot_id", "boot-uuid-1\n")
	// Comm with spaces and nested parentheses.
	writeFakeProcFile(t, fake, "42/stat", makeStat(
		processInfo{PID: 42, PPID: 1, PGID: 42, SID: 42, StartTime: "123456"},
		"my (odd) proc", "S",
	))
	// Zombie and dead entries must be skipped.
	writeFakeProcFile(t, fake, "43/stat", makeStat(
		processInfo{PID: 43, PPID: 1, PGID: 43, SID: 43, StartTime: "99"},
		"z", "Z",
	))
	writeFakeProcFile(t, fake, "44/stat", makeStat(
		processInfo{PID: 44, PPID: 1, PGID: 44, SID: 44, StartTime: "99"},
		"x", "X",
	))
	// Non-numeric dir and regular file named as number are skipped.
	if err := os.MkdirAll(filepath.Join(fake, "self"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFakeProcFile(t, fake, "99", "not a dir")

	got, ok, err := readProcessFrom(fake, 42)
	want := processInfo{
		PID: 42, PPID: 1, PGID: 42, SID: 42, StartTime: "boot-uuid-1:123456",
	}
	if err != nil || !ok || got != want {
		t.Fatalf("readProcessFrom(42): got=%+v ok=%v err=%v", got, ok, err)
	}
	if _, ok, err := readProcessFrom(fake, 999); err != nil || ok {
		t.Errorf("readProcessFrom(missing): ok=%v err=%v", ok, err)
	}
	procs, err := listProcessesFrom(fake)
	if err != nil || !slices.Equal(procs, []processInfo{want}) {
		t.Fatalf("listProcessesFrom: got=%+v err=%v", procs, err)
	}

	// Error cases: missing dir, missing/empty boot_id, corrupt stat, dir as stat.
	if _, _, err := readProcessFrom(filepath.Join(fake, "nope"), 1); err == nil {
		t.Error("missing procDir succeeded")
	}
	if _, err := listProcessesFrom(filepath.Join(fake, "nope")); err == nil {
		t.Error("listProcessesFrom missing procDir succeeded")
	}
	if _, err := sameBootFrom(filepath.Join(fake, "nope"), "a:1"); err == nil {
		t.Error("sameBootFrom missing procDir succeeded")
	}
	if same, err := sameBootFrom(fake, "boot-uuid-1:123"); err != nil || !same {
		t.Errorf("sameBootFrom(match): same=%v err=%v", same, err)
	}
	if same, err := sameBootFrom(fake, "other-boot:123"); err != nil || same {
		t.Errorf("sameBootFrom(mismatch): same=%v err=%v", same, err)
	}
	for _, bad := range []string{
		"", "no-colon", ":123", "boot-uuid-1:", "garbage:xyz", "boot-uuid-1:-1",
	} {
		if same, err := sameBootFrom(fake, bad); err == nil || same {
			t.Errorf("sameBootFrom(%q): same=%v err=%v", bad, same, err)
		}
	}
	emptyBoot := t.TempDir()
	if _, _, err := readProcessFrom(emptyBoot, 1); err == nil {
		t.Error("missing boot_id succeeded")
	}
	writeFakeProcFile(t, emptyBoot, "sys/kernel/random/boot_id", "  \n")
	if _, err := listProcessesFrom(emptyBoot); err == nil {
		t.Error("empty boot_id succeeded")
	}

	for name, stat := range map[string]string{
		"no paren":  "10 bad",
		"too short": "10 (x) S 1 2 3\n",
		"bad field": "10 (x) S bad 2 3 " + strings.Repeat("0 ", 15) + "1\n",
	} {
		dir := t.TempDir()
		writeFakeProcFile(t, dir, "sys/kernel/random/boot_id", "b\n")
		writeFakeProcFile(t, dir, "10/stat", stat)
		if _, err := listProcessesFrom(dir); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	dirStat := t.TempDir()
	writeFakeProcFile(t, dirStat, "sys/kernel/random/boot_id", "b\n")
	if err := os.MkdirAll(filepath.Join(dirStat, "10/stat"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, _, err := readProcessFrom(dirStat, 10); err == nil {
		t.Error("directory as stat succeeded")
	}

	// Linux /proc/<pid>/stat reads can return ESRCH when a task vanishes after
	// open; both ErrNotExist and ESRCH must be treated as a gone process.
	esrchPathErr := &fs.PathError{
		Op: "read", Path: "/proc/42/stat", Err: syscall.ESRCH,
	}
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"nil":        {nil, false},
		"not exist":  {fs.ErrNotExist, true},
		"esrch":      {syscall.ESRCH, true},
		"esrch path": {esrchPathErr, true},
		"permission": {fs.ErrPermission, false},
	} {
		if got := processVanished(tc.err); got != tc.want {
			t.Errorf("processVanished(%s) = %v, want %v", name, got, tc.want)
		}
	}
}
