// This file starts a review inside its own separate session behind a waiting
// shell wrapper so zk can save its process identity before letting it run and
// service restarts leave it alive. Closing the release pipe without sending go
// exits the wrapper cleanly without launching the reviewer.

package process

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
)

var runIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// SessionSpec configures one independent waiting review session.
type SessionSpec struct {
	RunID, Program, Dir, OutputDir string
	Args, Env                      []string
}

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

// PendingSession is a started wrapper; persist Identity before Release.
type PendingSession struct {
	Identity Identity
	mu       sync.Mutex
	releaseW *os.File
	done     chan struct{}
	settled  bool
	waitErr  error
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

func verifiedSession(p processInfo, ok bool, pid int) (Identity, error) {
	if !ok || p.PID != pid || p.SID != pid || p.StartTime == "" {
		return Identity{}, errors.New("unverified session identity")
	}
	return Identity{p.PID, p.SID, p.StartTime}, nil
}

func validateSessionSpec(spec SessionSpec) error {
	if !runIDPattern.MatchString(spec.RunID) {
		return fmt.Errorf("invalid run ID %q", spec.RunID)
	}
	for _, p := range [3]string{spec.Program, spec.Dir, spec.OutputDir} {
		if !validAbsPath(p) {
			return fmt.Errorf("session path %q must be an absolute path", p)
		}
	}
	if spec.Env == nil {
		return errors.New("session environment must be explicitly set")
	}
	return nil
}

// validAbsPath reports whether path is a non-root absolute path without
// control characters that could split shell lines or arguments.
func validAbsPath(path string) bool {
	return len(path) >= 2 && path[0] == '/' && !strings.ContainsAny(path, "\x00\r\n")
}

func openRunFiles(outputDir string) (outF, errF, partF *os.File, err error) {
	if err = os.MkdirAll(outputDir, 0o700); err != nil {
		return nil, nil, nil, err
	}
	root, err := os.OpenRoot(outputDir)
	if err != nil {
		return nil, nil, nil, err
	}
	const flags = os.O_CREATE | os.O_EXCL | os.O_WRONLY
	outF, err = root.OpenFile(OutFile, flags, 0o600)
	if err == nil {
		errF, err = root.OpenFile(ErrFile, flags, 0o600)
	}
	if err == nil {
		partF, err = root.OpenFile(endedPartFile, flags, 0o600)
	}
	closeRoot := root.Close()
	if err != nil {
		return nil, nil, nil, errors.Join(
			err, closeIf(outF), closeIf(errF), closeIf(partF), closeRoot,
		)
	}
	return outF, errF, partF, closeRoot
}

func closeIf(f *os.File) error {
	if f == nil {
		return nil
	}
	return f.Close()
}
