// Package process runs programs for internal/runner in independent OS
// sessions: it starts each one behind a waiting wrapper, tells whether it is
// still running, stops it, and reads its exit record. It knows nothing about
// AI tools and imports nothing else of zk.
//
// This file checks whether a saved review process is still running and stops
// only that review's verified session, process group, and descendants. When
// the wrapper PID already exited, it still cleans up any live children left in
// the review's session, while never signalling a reused PID.
package process

import (
	"context"
	"errors"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

const (
	graceTimeout     = 10 * time.Second
	killTimeout      = 10 * time.Second
	stopPollInterval = 25 * time.Millisecond
)

// Identity identifies one live OS process uniquely across PID reuse.
type Identity struct {
	PID, SessionID int
	StartTime      string
}

type processInfo struct {
	PID, PPID, PGID, SID int
	StartTime            string
}

// StopResult reports what Stop observed and whether every owned process exited.
type StopResult struct {
	Matched, Stopped bool
	Survivors        []Identity
}

type ownedSet struct {
	pids     map[int]string
	sessions map[int]bool
}

// IsAlive reports whether a live process matches id's exact identity.
func IsAlive(id Identity) (bool, error) {
	if id.PID <= 1 || id.SessionID <= 1 || id.StartTime == "" {
		return false, nil
	}
	p, alive, err := readProcess(id.PID)
	return alive && p.PID == id.PID && p.StartTime == id.StartTime &&
		p.SID == id.SessionID, err
}

type stopHooks struct {
	isAlive   func(Identity) (bool, error)
	checkBoot func(string) (bool, error)
	list      func() ([]processInfo, error)
}

// Stop terminates only the verified review session, process group, and
// identifiable descendants matching id (10s SIGTERM, then 10s SIGKILL). When
// the exact wrapper identity is live, it stops directly even if the host boot
// clock shifted; when the wrapper has exited, runs predating the current boot
// are never signalled.
func Stop(ctx context.Context, id Identity) (StopResult, error) {
	return stopChecked(ctx, id, graceTimeout, killTimeout, stopHooks{
		isAlive: IsAlive, checkBoot: sameBoot, list: listProcesses,
	})
}

func stopChecked(
	ctx context.Context, id Identity, grace, killWait time.Duration,
	h stopHooks,
) (StopResult, error) {
	if id.PID <= 1 || id.SessionID <= 1 || id.StartTime == "" {
		return StopResult{Stopped: true}, nil
	}
	alive, err := h.isAlive(id)
	if err != nil {
		return StopResult{}, err
	}
	if !alive {
		same, err := h.checkBoot(id.StartTime)
		if err != nil {
			return StopResult{}, err
		}
		if !same {
			return StopResult{Stopped: true}, nil
		}
	}
	return stopWithBudgets(ctx, id, grace, killWait, h.list)
}

func stopWithBudgets(
	ctx context.Context, id Identity, grace, killWait time.Duration,
	list func() ([]processInfo, error),
) (StopResult, error) {
	if id.PID <= 1 || id.SessionID <= 1 || id.StartTime == "" {
		return StopResult{Stopped: true}, nil
	}
	procs, err := list()
	if err != nil {
		return StopResult{}, err
	}
	o, survivors, matched := seedOwned(procs, id)
	if !matched {
		return StopResult{Stopped: true}, nil
	}
	budgets := [2]time.Duration{grace, killWait}
	for i, sig := range [2]unix.Signal{unix.SIGTERM, unix.SIGKILL} {
		o.signal(survivors, procs, sig)
		survivors, procs, err = o.waitExit(ctx, sig, budgets[i], list)
		if err != nil || len(survivors) == 0 {
			break
		}
	}
	res := StopResult{Matched: true, Stopped: err == nil && len(survivors) == 0}
	for _, p := range survivors {
		res.Survivors = append(res.Survivors, Identity{
			PID: p.PID, SessionID: p.SID, StartTime: p.StartTime,
		})
	}
	return res, err
}

func seedOwned(
	procs []processInfo, id Identity,
) (*ownedSet, []processInfo, bool) {
	for _, p := range procs {
		if p.PID == id.PID {
			if p.StartTime != id.StartTime || p.SID != id.SessionID {
				return nil, nil, false
			}
			o := &ownedSet{
				pids:     map[int]string{id.PID: id.StartTime},
				sessions: map[int]bool{id.SessionID: true},
			}
			survivors, _ := o.expand(procs, id.SessionID)
			return o, survivors, true
		}
	}
	// The wrapper PID exited; the kernel keeps id.SessionID reserved while any
	// live process remains in that session or process group.
	o := &ownedSet{
		pids:     map[int]string{},
		sessions: map[int]bool{id.SessionID: true},
	}
	survivors, _ := o.expand(procs, id.SessionID)
	if len(survivors) == 0 {
		return nil, nil, false
	}
	return o, survivors, true
}

func (o *ownedSet) refresh(procs []processInfo) ([]processInfo, bool) {
	byPID := make(map[int]processInfo, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	for pid, start := range o.pids {
		if p, ok := byPID[pid]; !ok || p.StartTime != start {
			delete(o.pids, pid)
			if ok {
				delete(o.sessions, pid)
			}
		}
	}
	return o.expand(procs, -1)
}

func (o *ownedSet) add(p processInfo, self, rootPGID int) bool {
	if p.PID <= 1 || p.PID == self || o.pids[p.PID] != "" ||
		(o.pids[p.PPID] == "" && !o.sessions[p.SID] && p.PGID != rootPGID) {
		return false
	}
	o.pids[p.PID] = p.StartTime
	if p.SID == p.PID {
		o.sessions[p.SID] = true
	}
	return true
}

func (o *ownedSet) expand(
	procs []processInfo, rootPGID int,
) ([]processInfo, bool) {
	self, anyAdded := os.Getpid(), false
	for added := true; added; {
		added = false
		for _, p := range procs {
			if o.add(p, self, rootPGID) {
				added, anyAdded = true, true
			}
		}
	}
	var survivors []processInfo
	for _, p := range procs {
		if start, ok := o.pids[p.PID]; ok && start == p.StartTime {
			survivors = append(survivors, p)
		}
	}
	return survivors, anyAdded
}

func (o *ownedSet) signal(survivors, all []processInfo, sig unix.Signal) {
	pgids := map[int]bool{}
	var pids []int
	for _, p := range survivors {
		if p.PGID > 1 {
			pgids[p.PGID] = true
		}
		if c, ok, err := readProcess(p.PID); err == nil && ok &&
			c.StartTime == p.StartTime {
			pids = append(pids, p.PID)
		}
	}
	for _, p := range all {
		if o.pids[p.PID] == "" {
			delete(pgids, p.PGID)
		}
	}
	for pgid := range pgids {
		pids = append([]int{-pgid}, pids...)
	}
	for _, t := range pids {
		if err := unix.Kill(t, sig); err != nil && !errors.Is(err, unix.ESRCH) {
			continue
		}
	}
}

func (o *ownedSet) waitExit(
	ctx context.Context, sig unix.Signal, budget time.Duration,
	list func() ([]processInfo, error),
) ([]processInfo, []processInfo, error) {
	timer, ticker := time.NewTimer(budget), time.NewTicker(stopPollInterval)
	defer func() { timer.Stop(); ticker.Stop() }()
	for {
		select {
		case <-ctx.Done():
		case <-timer.C:
		case <-ticker.C:
			procs, err := list()
			if s, added := o.refresh(procs); err != nil || len(s) == 0 {
				return s, procs, err
			} else if added {
				o.signal(s, procs, sig)
			}
			continue
		}
		procs, err := list()
		s, _ := o.refresh(procs)
		return s, procs, errors.Join(ctx.Err(), err)
	}
}
