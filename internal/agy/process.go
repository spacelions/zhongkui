// This file runs a review inside its own separate session behind a waiting
// shell wrapper so zk can save its process identity before letting it start
// and restarts leave it running. Stop verifies that identity first.

package agy

import (
	"cmp"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const (
	graceTimeout     = 10 * time.Second
	killTimeout      = 10 * time.Second
	stopPollInterval = 25 * time.Millisecond
)

// wrapperScript waits for "go", runs the reviewer with stdin=/dev/null and fd
// 3 closed, closes stdout/stderr, writes ended.part on fd 3, and renames it.
const wrapperScript = `run_id=$1; part=$2; ended=$3; shift 3
IFS= read -r sig || exit 0; [ "$sig" = "go" ] || exit 0
stopped=0; trap 'stopped=1' TERM
"$@" </dev/null 3>&-; code=$?; [ "$stopped" -eq 1 ] && exit 143
exec 1>/dev/null 2>/dev/null; ts=$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)
case $ts in *N*|'') ts=$(date -u +%Y-%m-%dT%H:%M:%SZ) ;; esac
printf '{"run_id":"%s","exit_code":%d,"ended_at":"%s"}\n' \
	"$run_id" "$code" "$ts" >&3; exec 3>&-; mv -f -- "$part" "$ended"`

// ProcessIdentity identifies one live OS process uniquely across PID reuse.
type ProcessIdentity struct {
	PID, SessionID int
	StartTime      string
}

type processInfo struct {
	PID, PPID, PGID, SID int
	StartTime            string
}

// PendingSession is a started wrapper; persist Identity before Release.
type PendingSession struct {
	Identity ProcessIdentity
	mu       sync.Mutex
	releaseW *os.File
	done     chan struct{}
	settled  bool
	waitErr  error
}

// StopResult reports what Stop observed and whether every owned process exited.
type StopResult struct {
	Matched, Stopped bool
	Survivors        []ProcessIdentity
}

type ownedSet struct {
	pids     map[int]string
	sessions map[int]bool
}

// StartSession starts the waiting wrapper with Setsid and returns its identity.
func StartSession(
	ctx context.Context, spec SessionSpec,
) (*PendingSession, error) {
	if err := cmp.Or(ctx.Err(), validateSessionSpec(spec)); err != nil {
		return nil, err
	}
	outF, errF, partF, err := openRunFiles(spec.OutputDir)
	var releaseR, releaseW *os.File
	if err == nil {
		releaseR, releaseW, err = os.Pipe()
	}
	if err != nil {
		return nil, errors.Join(err, closeIf(outF), closeIf(errF), closeIf(partF))
	}
	cmd := exec.CommandContext(context.WithoutCancel(ctx), "/bin/sh",
		slices.Concat([]string{
			"-c", wrapperScript, "zk-wrapper", spec.RunID,
			filepath.Join(spec.OutputDir, endedPartFile),
			filepath.Join(spec.OutputDir, EndedFile), spec.Program,
		}, spec.Args)...)
	cmd.Dir, cmd.Env = spec.Dir, slices.Clone(spec.Env)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = releaseR, outF, errF
	cmd.ExtraFiles = []*os.File{partF}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	p := &PendingSession{releaseW: releaseW, done: make(chan struct{})}
	err = cmd.Start()
	closeErr := errors.Join(
		releaseR.Close(), outF.Close(), errF.Close(), partF.Close(),
	)
	if err == nil {
		go func() { p.waitErr = cmd.Wait(); close(p.done) }()
		info, alive, rErr := readProcess(cmd.Process.Pid)
		id, vErr := verifiedSession(info, alive, cmd.Process.Pid)
		p.Identity, err = id, cmp.Or(rErr, vErr)
	} else {
		close(p.done)
	}
	if err != nil {
		return nil, errors.Join(err, closeErr, p.Abort())
	}
	return p, closeErr
}

// Release sends go so the waiting wrapper starts the program.
func (p *PendingSession) Release() error { return p.settle(true) }

// Abort closes the release pipe without sending go and waits for exit.
func (p *PendingSession) Abort() error { return p.settle(false) }

// Done returns a channel closed once the wrapper exits and is reaped.
func (p *PendingSession) Done() <-chan struct{} { return p.done }

// Wait blocks until the wrapper exits and returns cmd.Wait's error.
func (p *PendingSession) Wait() error { <-p.done; return p.waitErr }

func (p *PendingSession) settle(goSignal bool) error {
	p.mu.Lock()
	if p.settled {
		p.mu.Unlock()
		return errors.New("session already released or aborted")
	}
	p.settled = true
	var err error
	if goSignal {
		_, err = io.WriteString(p.releaseW, "go\n")
	}
	err = errors.Join(err, p.releaseW.Close())
	p.mu.Unlock()
	if !goSignal {
		<-p.done
	}
	return err
}

// IsAlive reports whether a live process matches id's exact identity.
func IsAlive(id ProcessIdentity) (bool, error) {
	if id.PID <= 1 || id.SessionID <= 1 || id.StartTime == "" {
		return false, nil
	}
	p, alive, err := readProcess(id.PID)
	return alive && p.PID == id.PID && p.StartTime == id.StartTime &&
		p.SID == id.SessionID, err
}

// Stop terminates only the verified review session, process group and
// identifiable descendants matching id (10s SIGTERM, then 10s SIGKILL).
func Stop(ctx context.Context, id ProcessIdentity) (StopResult, error) {
	return stopWithBudgets(ctx, id, graceTimeout, killTimeout)
}

func stopWithBudgets(
	ctx context.Context, id ProcessIdentity, grace, killWait time.Duration,
) (StopResult, error) {
	if id.PID <= 1 || id.SessionID <= 1 || id.StartTime == "" {
		return StopResult{Stopped: true}, nil
	}
	procs, err := listProcesses()
	if err != nil || !slices.ContainsFunc(procs, func(p processInfo) bool {
		return p.PID == id.PID && p.StartTime == id.StartTime &&
			p.SID == id.SessionID
	}) {
		return StopResult{Stopped: err == nil}, err
	}
	o := &ownedSet{
		map[int]string{id.PID: id.StartTime}, map[int]bool{id.SessionID: true},
	}
	survivors, _ := o.expand(procs, id.SessionID)
	budgets := [2]time.Duration{grace, killWait}
	for i, sig := range [2]unix.Signal{unix.SIGTERM, unix.SIGKILL} {
		o.signal(survivors, procs, sig)
		survivors, procs, err = o.waitExit(ctx, sig, budgets[i])
		if err != nil || len(survivors) == 0 {
			break
		}
	}
	res := StopResult{Matched: true, Stopped: len(survivors) == 0}
	for _, p := range survivors {
		id := ProcessIdentity{p.PID, p.SID, p.StartTime}
		res.Survivors = append(res.Survivors, id)
	}
	return res, err
}

func verifiedSession(p processInfo, ok bool, pid int) (ProcessIdentity, error) {
	if !ok || p.PID != pid || p.SID != pid || p.StartTime == "" {
		return ProcessIdentity{}, errors.New("unverified session identity")
	}
	return ProcessIdentity{p.PID, p.SID, p.StartTime}, nil
}

func (o *ownedSet) refresh(procs []processInfo) ([]processInfo, bool) {
	byPID := make(map[int]processInfo, len(procs))
	for _, p := range procs {
		byPID[p.PID] = p
	}
	for pid, start := range o.pids {
		if p, ok := byPID[pid]; !ok || p.StartTime != start {
			delete(o.pids, pid)
			delete(o.sessions, pid)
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
) ([]processInfo, []processInfo, error) {
	timer, ticker := time.NewTimer(budget), time.NewTicker(stopPollInterval)
	defer func() { timer.Stop(); ticker.Stop() }()
	for {
		select {
		case <-ctx.Done():
		case <-timer.C:
		case <-ticker.C:
			procs, err := listProcesses()
			if s, added := o.refresh(procs); err != nil || len(s) == 0 {
				return s, procs, err
			} else if added {
				o.signal(s, procs, sig)
			}
			continue
		}
		procs, err := listProcesses()
		s, _ := o.refresh(procs)
		return s, procs, errors.Join(ctx.Err(), err)
	}
}
