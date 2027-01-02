//go:build darwin

package process

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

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
	sigProcs, err := listSignalableProcesses()
	if err != nil || !slices.ContainsFunc(sigProcs, func(p processInfo) bool {
		return p.PID == self.PID && p.StartTime == self.StartTime
	}) {
		t.Fatalf("listSignalableProcesses missing self: len=%d err=%v", len(sigProcs), err)
	}

	// Live unreaped zombie child is skipped cleanly by both readProcess and
	// listSignalableProcesses.
	zombie := exec.CommandContext(t.Context(), "/usr/bin/true")
	if err := zombie.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = zombie.Wait() })
	zpid := zombie.Process.Pid
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
waitZombie:
	for {
		if _, serr := unix.Getsid(zpid); errors.Is(serr, unix.ESRCH) {
			break waitZombie
		}
		select {
		case <-timer.C:
			t.Fatalf("child %d did not reach zombie state", zpid)
		case <-ticker.C:
		}
	}
	if _, zok, zerr := readProcess(zpid); zerr != nil || zok {
		t.Errorf("readProcess(zombie %d): ok=%v err=%v", zpid, zok, zerr)
	}
	zProcs, err := listSignalableProcesses()
	if err != nil || slices.ContainsFunc(zProcs, func(p processInfo) bool {
		return p.PID == zpid
	}) {
		t.Errorf("listSignalableProcesses(zombie %d): err=%v", zpid, err)
	}

	// darwinReadPermError maps only missing, outside, and zombie cases to nil.
	for _, tc := range []struct {
		name    string
		killErr error
		sidErr  error
		wantErr bool
	}{
		{"kill ESRCH", unix.ESRCH, nil, false},
		{"kill EPERM", unix.EPERM, nil, false},
		{"zombie sid ESRCH", nil, unix.ESRCH, false},
		{"live readable kill nil sid nil", nil, nil, true},
		{"live unexpected sid EPERM", nil, unix.EPERM, true},
		{"unexpected kill EINVAL", unix.EINVAL, nil, true},
	} {
		got := darwinReadPermError(unix.EPERM, tc.killErr, tc.sidErr)
		if (got != nil) != tc.wantErr {
			t.Errorf("darwinReadPermError(%s) = %v, wantErr=%v", tc.name, got, tc.wantErr)
		}
		if tc.wantErr && !errors.Is(got, unix.EPERM) {
			t.Errorf("darwinReadPermError(%s) = %v, want EPERM", tc.name, got)
		}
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

	// sameBoot accepts self, rejects pre-boot, and errors on malformed input.
	if same, err := sameBoot(self.StartTime); err != nil || !same {
		t.Fatalf("sameBoot(self): same=%v err=%v", same, err)
	}
	if same, err := sameBoot("1.000000"); err != nil || same {
		t.Fatalf("sameBoot(epoch): same=%v err=%v", same, err)
	}
	if same, err := sameBoot("corrupt"); err == nil || same {
		t.Fatalf("sameBoot(corrupt): same=%v err=%v", same, err)
	}
	boot := unix.Timeval{Sec: 1000, Usec: 500}
	for _, tc := range []struct {
		raw     string
		want    bool
		wantErr bool
	}{
		{"", false, true},
		{"1000", false, true},
		{"bad.500", false, true},
		{"-5.0", false, true},
		{"1000.-1", false, true},
		{"999.999999", false, false},
		{"1000.499", false, false},
		{"1000.500", true, false},
		{"1000.501", true, false},
		{"1001.000000", true, false},
	} {
		got, err := sameBootDarwin(tc.raw, boot)
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("sameBootDarwin(%q) = (%v, %v), want (%v, err=%v)",
				tc.raw, got, err, tc.want, tc.wantErr)
		}
	}
}
