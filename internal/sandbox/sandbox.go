// Package sandbox prepares and runs review commands inside macOS's native
// Seatbelt sandbox (sandbox-exec). A prepared run gets a read-only checkout,
// a private writable scratch directory with its own home, temp folder and cold
// build caches, and a small try.sh entry point that passes the proposed
// command verbatim as data to the confined shell without host shell expansion.
//
// This package holds only the runner and its Seatbelt profile. It never reads
// the environment, receives no review instructions or credentials, and decides
// nothing about which commands are permitted.
package sandbox

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"text/template"
	"time"
)

// systemPath holds the system directories placed after nix on PATH inside the
// sandbox and used as the minimal environment when Run invokes try.sh.
const systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"

// stopWaitDelay bounds how long exec.Cmd waits for pipes to close after the
// process group is terminated on cancellation.
const stopWaitDelay = 5 * time.Second

// The filenames written inside a run's control directory.
const (
	profileName = "try.sb"
	scriptName  = "try.sh"
)

// scratchDirs are the private owner-only subdirectories created inside a run's
// scratch directory.
var scratchDirs = [...]string{"home", "tmp", "cache", "gomod", "gocache"}

// templates holds the embedded Seatbelt profile and wrapper script templates.
//
//go:embed try.sb.tmpl try.sh.tmpl
var templates embed.FS

var (
	tryProfile = template.Must(template.ParseFS(templates, "try.sb.tmpl"))
	tryScript  = template.Must(template.ParseFS(templates, "try.sh.tmpl"))
)

// Options configures the sandbox runner for one review run.
type Options struct {
	// RunID identifies the review run that owns this sandbox.
	RunID string
	// RunDir is the run's private control folder where try.sb and try.sh are
	// written. Sandboxed commands can neither read nor write control files.
	RunDir string
	// CheckoutDir is the pull request's checkout folder, mounted read-only as
	// the command's working directory.
	CheckoutDir string
	// GitDir is the optional bare repository directory referenced by a
	// detached worktree's .git file. When non-empty, it is mounted read-only.
	GitDir string
	// ScratchDir is the run's private writable folder, where home, tmp and
	// build caches are created.
	ScratchDir string
	// SandboxExec is the absolute path of sandbox-exec. When empty, Prepare
	// locates sandbox-exec on PATH.
	SandboxExec string
	// Nix is the absolute path of the nix executable whose folder is placed
	// before the system folders on PATH inside the sandbox. When empty,
	// Prepare locates nix on PATH.
	Nix string
}

// Runner describes one prepared sandbox for a review run.
type Runner struct {
	// RunID is the run identifier passed to Prepare.
	RunID string
	// TryPath is the canonical path of the generated try.sh entry point.
	TryPath string
	// ProfilePath is the canonical path of the generated try.sb profile.
	ProfilePath string
	// CheckoutDir is the canonical path of the read-only checkout folder.
	CheckoutDir string
	// GitDir is the canonical path of the optional read-only bare repository
	// directory, or empty when the checkout is standalone.
	GitDir string
	// ScratchDir is the canonical path of the writable scratch folder.
	ScratchDir string
}

// Result holds what a confined command produced and whether cleanup had to
// terminate its process group.
type Result struct {
	// ExitCode is the command's exit code, or -1 when interrupted or ended by
	// a signal.
	ExitCode int
	// Stdout is what the command wrote to standard output.
	Stdout []byte
	// Stderr is what the command wrote to standard error.
	Stderr []byte
	// Killed reports whether the command's process group was terminated during
	// cancellation, timeout, or post-exit descendant cleanup.
	Killed bool
}

// templateData feeds try.sb.tmpl and try.sh.tmpl after all paths are validated
// and canonicalized.
type templateData struct {
	RunID        string
	RunDir       string
	CheckoutDir  string
	GitDir       string
	ScratchDir   string
	SandboxExec  string
	ProfilePath  string
	NixDir       string
	Path         string
	HomeDir      string
	TmpDir       string
	CacheDir     string
	GoModDir     string
	GoCacheDir   string
	Ancestors    []string
	RunAncestors []string
}

// Prepare validates opts, creates the private scratch subdirectories, and
// writes try.sb and try.sh inside opts.RunDir without following symlinks.
func Prepare(opts Options) (Runner, error) {
	if err := validateRunID(opts.RunID); err != nil {
		return Runner{}, err
	}
	dirs, err := resolveDirs(opts)
	if err != nil {
		return Runner{}, err
	}
	sandboxExec, nixDir, err := resolveTools(opts)
	if err != nil {
		return Runner{}, err
	}
	if err := prepareScratch(dirs.scratchDir); err != nil {
		return Runner{}, fmt.Errorf("preparing scratch directory: %w", err)
	}
	profilePath := filepath.Join(dirs.runDir, profileName)
	targets := []string{dirs.checkoutDir, dirs.scratchDir, nixDir}
	if dirs.gitDir != "" {
		targets = append(targets, dirs.gitDir)
	}
	ancestors, runAncestors := splitAncestors(dirs.runDir, targets...)
	data := templateData{
		RunID:        opts.RunID,
		RunDir:       dirs.runDir,
		CheckoutDir:  dirs.checkoutDir,
		GitDir:       dirs.gitDir,
		ScratchDir:   dirs.scratchDir,
		SandboxExec:  sandboxExec,
		ProfilePath:  profilePath,
		NixDir:       nixDir,
		Path:         nixDir + ":" + systemPath,
		HomeDir:      filepath.Join(dirs.scratchDir, "home"),
		TmpDir:       filepath.Join(dirs.scratchDir, "tmp"),
		CacheDir:     filepath.Join(dirs.scratchDir, "cache"),
		GoModDir:     filepath.Join(dirs.scratchDir, "gomod"),
		GoCacheDir:   filepath.Join(dirs.scratchDir, "gocache"),
		Ancestors:    ancestors,
		RunAncestors: runAncestors,
	}
	if err := writeRunnerFiles(dirs.runDir, data); err != nil {
		return Runner{}, fmt.Errorf("writing sandbox files: %w", err)
	}
	return Runner{
		RunID:       opts.RunID,
		TryPath:     filepath.Join(dirs.runDir, scriptName),
		ProfilePath: profilePath,
		CheckoutDir: dirs.checkoutDir,
		GitDir:      dirs.gitDir,
		ScratchDir:  dirs.scratchDir,
	}, nil
}

// Run executes command through runner's try.sh entry point in its own process
// group, with a minimal non-inherited environment and separate stdout/stderr
// capture. Canceling ctx terminates the entire process group, and any
// lingering process still in that group after exit is swept as well.
func Run(
	ctx context.Context, runner Runner, command string,
) (Result, error) {
	if err := validatePath("runner try.sh", runner.TryPath); err != nil {
		return Result{}, err
	}
	if err := validatePath(
		"runner checkout directory", runner.CheckoutDir,
	); err != nil {
		return Result{}, err
	}
	if strings.TrimSpace(command) == "" {
		return Result{}, errors.New("sandbox command is empty")
	}
	var stdout, stderr bytes.Buffer
	var killed atomic.Bool
	cmd := exec.CommandContext(ctx, runner.TryPath, "--", command)
	cmd.Dir = runner.CheckoutDir
	cmd.Env = []string{"PATH=" + systemPath}
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		signaled, err := killGroup(cmd.Process.Pid)
		if signaled {
			killed.Store(true)
		}
		return err
	}
	cmd.WaitDelay = stopWaitDelay
	runErr := cmd.Run()
	var sweepErr error
	if cmd.Process != nil {
		var swept bool
		swept, sweepErr = killGroup(cmd.Process.Pid)
		if swept {
			killed.Store(true)
		}
	}
	return finishRun(ctx, runErr, sweepErr, &stdout, &stderr, killed.Load())
}

// finishRun turns the command's exit status, cancellation and cleanup state
// into a Result and error.
func finishRun(
	ctx context.Context, runErr, sweepErr error,
	stdout, stderr *bytes.Buffer, killed bool,
) (Result, error) {
	res := Result{
		Stdout: stdout.Bytes(),
		Stderr: stderr.Bytes(),
		Killed: killed,
	}
	if runErr != nil && ctx.Err() != nil {
		res.ExitCode = -1
		return res, errors.Join(
			fmt.Errorf("sandbox command was interrupted: %w", ctx.Err()),
			sweepErr,
		)
	}
	if exit, ok := errors.AsType[*exec.ExitError](runErr); ok {
		res.ExitCode = exit.ExitCode()
		return res, sweepErr
	}
	if err := errors.Join(runErr, sweepErr); err != nil {
		return res, fmt.Errorf("running sandbox command: %w", err)
	}
	return res, nil
}

// killGroup sends SIGKILL to every process in process group pgid. It returns
// true when at least one process was signaled, and false with nil error when
// no process remained in that group.
func killGroup(pgid int) (bool, error) {
	err := syscall.Kill(-pgid, syscall.SIGKILL)
	if errors.Is(err, syscall.ESRCH) {
		return false, nil
	}
	return err == nil, err
}
