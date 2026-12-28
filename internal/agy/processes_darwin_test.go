//go:build darwin

package agy

import (
	"os"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestDarwinProcessReaders(t *testing.T) {
	if _, ok, err := readProcess(0); err != nil || ok {
		t.Errorf("readProcess(0): ok=%v err=%v", ok, err)
	}
	if _, ok, err := readProcess(99999999); err != nil || ok {
		t.Errorf("readProcess(missing): ok=%v err=%v", ok, err)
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

	// Zombie and invalid PID are ignored by kinfoToProcess.
	var z unix.KinfoProc
	z.Proc.P_pid = 123
	z.Proc.P_stat = darwinZombie
	if _, ok := kinfoToProcess(z); ok {
		t.Error("zombie returned ok=true")
	}
	var vanished unix.KinfoProc
	vanished.Proc.P_pid = 99999999
	if _, ok := kinfoToProcess(vanished); ok {
		t.Error("vanished PID returned ok=true")
	}

	// sameBoot accepts self and rejects pre-boot or malformed timestamps.
	if same, err := sameBoot(self.StartTime); err != nil || !same {
		t.Fatalf("sameBoot(self): same=%v err=%v", same, err)
	}
	if same, err := sameBoot("1.000000"); err != nil || same {
		t.Fatalf("sameBoot(epoch): same=%v err=%v", same, err)
	}
	boot := unix.Timeval{Sec: 1000, Usec: 500}
	for _, tc := range []struct {
		raw  string
		want bool
	}{
		{"", false},
		{"1000", false},
		{"bad.500", false},
		{"1000.-1", false},
		{"999.999999", false},
		{"1000.499", false},
		{"1000.500", true},
		{"1000.501", true},
		{"1001.000000", true},
	} {
		if got := sameBootDarwin(tc.raw, boot); got != tc.want {
			t.Errorf("sameBootDarwin(%q) = %v, want %v", tc.raw, got, tc.want)
		}
	}
}
