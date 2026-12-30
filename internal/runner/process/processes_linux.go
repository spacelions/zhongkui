//go:build linux

// This file reads Linux process details from /proc through os.OpenRoot for
// CI and Linux hosts. It pairs each process's kernel start ticks with the
// machine's boot ID so a restart can never confuse an old process with a new
// one, and skips finished zombie or dead entries.

package process

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// procRoot is the Linux procfs mount point.
const procRoot = "/proc"

// readProcess returns the live non-zombie process entry for pid from /proc.
func readProcess(pid int) (processInfo, bool, error) {
	return readProcessFrom(procRoot, pid)
}

// listProcesses returns all live non-zombie processes from /proc.
func listProcesses() ([]processInfo, error) {
	return listProcessesFrom(procRoot)
}

// sameBoot reports whether startTime carries this Linux boot's boot_id. A
// malformed startTime returns an error so corrupted state never looks like a
// pre-boot process.
func sameBoot(startTime string) (bool, error) {
	return sameBootFrom(procRoot, startTime)
}

func sameBootFrom(procDir, startTime string) (bool, error) {
	root, err := os.OpenRoot(procDir)
	if err != nil {
		return false, err
	}
	bootID, err := readBootID(root)
	var same bool
	if err == nil {
		same, err = sameBootLinux(startTime, bootID)
	}
	return same, errors.Join(err, root.Close())
}

func sameBootLinux(startTime, bootID string) (bool, error) {
	prefix, ticks, ok := strings.Cut(startTime, ":")
	if !ok || prefix == "" {
		return false, fmt.Errorf("malformed process start time %q", startTime)
	}
	if _, err := strconv.ParseUint(ticks, 10, 64); err != nil {
		return false, fmt.Errorf("malformed process start time %q", startTime)
	}
	return prefix == bootID, nil
}

// readProcessFrom reads one process entry from procDir via os.OpenRoot.
func readProcessFrom(procDir string, pid int) (processInfo, bool, error) {
	if pid <= 0 {
		return processInfo{}, false, nil
	}
	root, err := os.OpenRoot(procDir)
	if err != nil {
		return processInfo{}, false, err
	}
	bootID, err := readBootID(root)
	var info processInfo
	var ok bool
	if err == nil {
		info, ok, err = readProcessIn(root, bootID, pid)
	}
	return info, ok, errors.Join(err, root.Close())
}

// listProcessesFrom lists all live processes in procDir via os.OpenRoot.
func listProcessesFrom(procDir string) ([]processInfo, error) {
	root, err := os.OpenRoot(procDir)
	if err != nil {
		return nil, err
	}
	bootID, err := readBootID(root)
	var entries []fs.DirEntry
	if err == nil {
		var dir *os.File
		dir, err = root.Open(".")
		if err == nil {
			entries, err = dir.ReadDir(-1)
			err = errors.Join(err, dir.Close())
		}
	}
	var procs []processInfo
	if err == nil {
		procs, err = readProcEntries(root, bootID, entries)
	}
	return procs, errors.Join(err, root.Close())
}

func readProcEntries(
	root *os.Root, bootID string, entries []fs.DirEntry,
) ([]processInfo, error) {
	var procs []processInfo
	for _, entry := range entries {
		pid, parseErr := strconv.Atoi(entry.Name())
		if parseErr != nil || pid <= 0 || !entry.IsDir() {
			continue
		}
		info, ok, err := readProcessIn(root, bootID, pid)
		if err != nil {
			return nil, err
		}
		if ok {
			procs = append(procs, info)
		}
	}
	return procs, nil
}

// readBootID reads the kernel boot UUID so start times never match across boot.
func readBootID(root *os.Root) (string, error) {
	data, err := root.ReadFile("sys/kernel/random/boot_id")
	if err != nil {
		return "", err
	}
	id := strings.TrimSpace(string(data))
	if id == "" {
		return "", errors.New("empty kernel boot_id")
	}
	return id, nil
}

// readProcessIn reads <pid>/stat in root, treating vanished entries as dead.
func readProcessIn(
	root *os.Root, bootID string, pid int,
) (processInfo, bool, error) {
	name := strconv.Itoa(pid) + "/stat"
	data, err := root.ReadFile(name)
	if processVanished(err) {
		return processInfo{}, false, nil
	}
	if err != nil {
		return processInfo{}, false, err
	}
	return parseProcStat(pid, bootID, data)
}

func processVanished(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH)
}

// parseProcStat parses Linux /proc/<pid>/stat, skipping zombies and dead tasks.
func parseProcStat(
	pid int, bootID string, data []byte,
) (processInfo, bool, error) {
	_, after, ok := bytes.CutLast(data, []byte(")"))
	if !ok {
		return processInfo{}, false, fmt.Errorf("malformed stat for pid %d", pid)
	}
	fields := strings.Fields(string(after))
	// Field indices after "(comm)": 0=state, 1=ppid, 2=pgrp, 3=session,
	// 19=starttime (field 22 of proc(5)).
	if len(fields) <= 19 {
		return processInfo{}, false, fmt.Errorf("short stat for pid %d", pid)
	}
	if fields[0] == "Z" || fields[0] == "X" || fields[0] == "x" {
		return processInfo{}, false, nil
	}
	ppid, err1 := strconv.Atoi(fields[1])
	pgid, err2 := strconv.Atoi(fields[2])
	sid, err3 := strconv.Atoi(fields[3])
	startTicks, err4 := strconv.ParseUint(fields[19], 10, 64)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return processInfo{}, false, fmt.Errorf("parsing stat for pid %d: %w",
			pid, err)
	}
	return processInfo{
		PID:       pid,
		PPID:      ppid,
		PGID:      pgid,
		SID:       sid,
		StartTime: bootID + ":" + strconv.FormatUint(startTicks, 10),
	}, true, nil
}
