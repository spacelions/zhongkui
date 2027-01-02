//go:build darwin

// This file reads macOS process details straight from the kernel so zk can
// tell one process apart from a later process that reused the same number.
// It skips finished zombie entries and returns each live process's parent,
// group, session, and microsecond start time.

package process

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	// darwinZombie is XNU's SZOMB process state from <sys/proc.h>.
	darwinZombie = 5
	// maxDarwinPID is XNU's PID_MAX from bsd/sys/proc_internal.h.
	maxDarwinPID = 99999
)

// readProcess returns the live non-zombie process entry for pid on macOS.
func readProcess(pid int) (processInfo, bool, error) {
	if pid <= 0 {
		return processInfo{}, false, nil
	}
	kp, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if errors.Is(err, unix.ESRCH) || errors.Is(err, unix.ENOENT) ||
		errors.Is(err, unix.EIO) {
		return processInfo{}, false, nil
	}
	if errors.Is(err, unix.EPERM) {
		kerr := unix.Kill(pid, 0)
		var serr error
		if kerr == nil {
			_, serr = unix.Getsid(pid)
		}
		return processInfo{}, false, darwinReadPermError(err, kerr, serr)
	}
	var info processInfo
	var ok bool
	if err == nil {
		info, ok = kinfoToProcess(*kp)
	}
	return info, ok, err
}

// darwinReadPermError treats kern.proc.pid EPERM as missing only when the PID
// does not exist, belongs outside this sandbox, or is an unreaped zombie.
func darwinReadPermError(err, killErr, sidErr error) error {
	if errors.Is(killErr, unix.ESRCH) || errors.Is(killErr, unix.EPERM) {
		return nil
	}
	if killErr == nil && errors.Is(sidErr, unix.ESRCH) {
		return nil
	}
	return err
}

// listProcesses returns all live non-zombie processes visible on macOS.
func listProcesses() ([]processInfo, error) {
	all, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if errors.Is(err, unix.EPERM) {
		return listSignalableProcesses()
	}
	if err != nil {
		return nil, err
	}
	procs := make([]processInfo, 0, len(all))
	for _, kp := range all {
		if info, ok := kinfoToProcess(kp); ok {
			procs = append(procs, info)
		}
	}
	return procs, nil
}

// listSignalableProcesses scans PIDs when kern.proc.all is denied inside the
// macOS sandbox while global process listing stays disabled.
func listSignalableProcesses() ([]processInfo, error) {
	if err := unix.Kill(os.Getpid(), 0); err != nil {
		return nil, err
	}
	var procs []processInfo
	for pid := 2; pid <= maxDarwinPID; pid++ {
		if unix.Kill(pid, 0) != nil {
			continue
		}
		info, ok, err := readProcess(pid)
		if err != nil {
			return nil, err
		}
		if ok {
			procs = append(procs, info)
		}
	}
	return procs, nil
}

// sameBoot reports whether startTime is at or after this macOS boot. A
// malformed startTime returns an error so corrupted state never looks like a
// pre-boot process.
func sameBoot(startTime string) (bool, error) {
	boot, err := unix.SysctlTimeval("kern.boottime")
	var ok bool
	if err == nil {
		ok, err = sameBootDarwin(startTime, *boot)
	}
	return ok, err
}

func sameBootDarwin(startTime string, boot unix.Timeval) (bool, error) {
	secStr, usecStr, ok := strings.Cut(startTime, ".")
	if !ok || secStr == "" || usecStr == "" {
		return false, fmt.Errorf("malformed process start time %q", startTime)
	}
	sec, err1 := strconv.ParseInt(secStr, 10, 64)
	usec, err2 := strconv.ParseInt(usecStr, 10, 64)
	if err1 != nil || err2 != nil || sec < 0 || usec < 0 {
		return false, fmt.Errorf("malformed process start time %q", startTime)
	}
	return sec > boot.Sec || (sec == boot.Sec && usec >= int64(boot.Usec)), nil
}

// kinfoToProcess converts a Darwin kinfo_proc into processInfo, skipping
// invalid or zombie entries and reading SID via getsid.
func kinfoToProcess(kp unix.KinfoProc) (processInfo, bool) {
	pid := int(kp.Proc.P_pid)
	if pid <= 0 || kp.Proc.P_stat == darwinZombie {
		return processInfo{}, false
	}
	sid, err := unix.Getsid(pid)
	if err != nil {
		return processInfo{}, false
	}
	return processInfo{
		PID:  pid,
		PPID: int(kp.Eproc.Ppid),
		PGID: int(kp.Eproc.Pgid),
		SID:  sid,
		StartTime: fmt.Sprintf(
			"%d.%06d", kp.Proc.P_starttime.Sec, kp.Proc.P_starttime.Usec,
		),
	}, true
}
