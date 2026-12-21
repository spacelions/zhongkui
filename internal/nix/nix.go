// Package nix runs commands inside a project's Nix dev shell, so that a
// laptop and CI run them with the same tools: the versions that flake.lock
// pins. It only reports what happened, a command's exit code and output,
// or why nix could not run it; the flows decide what that means.
//
// A command runs as nix develop --no-update-lock-file -c sh -c -- '<command>'
// in the directory it is given, the one that holds the flake, with the
// process's environment. sh -c takes the command as written, so quotes and
// pipes work as in a CI run step, and -- keeps a command that starts with a
// dash from being read as options to sh. The directory must be the flake's
// own: from a subdirectory, nix develop finds the flake above it, but the
// command still runs in the subdirectory. --no-update-lock-file makes nix
// refuse a flake whose flake.lock is missing or out of date, writing
// nothing, instead of locking the inputs anew.
//
// When nix cannot enter the dev shell, for example because flake.nix is
// missing, broken or not tracked by git, or flake.lock is missing or out
// of date, it exits with code 1, as a failing command does. So callers
// call Enter before the first command: it runs true in the dev shell, and
// when that fails, its error carries nix's own message.
//
// Run gives a command's stdout and stderr one pipe, so its output keeps
// the order it was written in. RunApart keeps them apart, for a command
// whose stdout a program reads, and appends arguments to the command line:
// sh -c -- '<command> "$@"' sh <argument>..., so sh passes them on as they
// are, without quoting. Either way the output includes whatever nix itself
// printed.
//
// Canceling the context, as Ctrl-C does, kills nix, so what it did then
// says nothing about the command: Enter, Run and RunApart return an error
// that says nix was interrupted.
package nix

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
)

// cannotEnter starts every error that says why nix could not run a
// command.
const cannotEnter = "cannot enter the Nix dev shell"

// Shell runs commands inside the Nix dev shell of a flake.
type Shell struct{}

// Result is what a command did.
type Result struct {
	// ExitCode is the command's exit code, or -1 when a signal ended it.
	ExitCode int
	// Output is what the command and nix wrote to stdout and stderr, in the
	// order they wrote it.
	Output []byte
}

// Streams is what a command did, with its stdout and stderr kept apart.
type Streams struct {
	// ExitCode is the command's exit code, or -1 when a signal ended it.
	ExitCode int
	// Stdout is what the command wrote to stdout.
	Stdout []byte
	// Stderr is what the command and nix wrote to stderr.
	Stderr []byte
}

// Enter checks that nix can enter the dev shell of the flake in dir. When
// nix cannot start, the error gives the reason on its one line; when nix
// fails, nix's own message follows on the next lines, or, when it printed
// nothing, its exit status follows on the first. When nix is interrupted,
// the error says so.
func (Shell) Enter(ctx context.Context, dir string) error {
	var out bytes.Buffer
	err := develop(ctx, dir, &out, &out, "true")
	if err == nil {
		return nil
	}
	if _, ok := errors.AsType[*exec.ExitError](err); !ok {
		// develop says why nix could not run.
		return err
	}
	msg := strings.TrimSuffix(out.String(), "\n")
	if strings.TrimSpace(msg) == "" {
		return fmt.Errorf("%s: nix printed nothing: %w", cannotEnter, err)
	}
	return fmt.Errorf("%s:\n%s", cannotEnter, msg)
}

// Run runs command, a shell command line, inside the dev shell of the
// flake in dir, from dir, and returns its exit code and output. The error
// says why nix could not start, or that it was interrupted.
func (Shell) Run(ctx context.Context, dir, command string) (Result, error) {
	var out bytes.Buffer
	err := develop(ctx, dir, &out, &out, "sh", "-c", "--", command)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return Result{ExitCode: exit.ExitCode(), Output: out.Bytes()}, nil
	}
	if err != nil {
		return Result{}, err
	}
	return Result{Output: out.Bytes()}, nil
}

// RunApart runs command like Run, with args after it as further arguments,
// and returns its exit code with its stdout and stderr kept apart.
func (Shell) RunApart(
	ctx context.Context, dir, command string, args ...string,
) (Streams, error) {
	var stdout, stderr bytes.Buffer
	// The sh after the script is its $0; args become "$@".
	script := []string{"sh", "-c", "--", command + ` "$@"`, "sh"}
	err := develop(ctx, dir, &stdout, &stderr, slices.Concat(script, args)...)
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return Streams{
			ExitCode: exit.ExitCode(),
			Stdout:   stdout.Bytes(),
			Stderr:   stderr.Bytes(),
		}, nil
	}
	if err != nil {
		return Streams{}, err
	}
	return Streams{Stdout: stdout.Bytes(), Stderr: stderr.Bytes()}, nil
}

// develop runs the program and arguments in args inside the dev shell of
// the flake in dir, from dir, and writes what they print to stdout and
// stderr: given one writer for both, the program gets one pipe for both.
// When the program exits with a code other than 0, the error is os/exec's
// *exec.ExitError, and the callers decide what that means; when nix
// cannot start or is interrupted, the error says so.
func develop(
	ctx context.Context, dir string, stdout, stderr io.Writer, args ...string,
) error {
	args = slices.Concat([]string{"develop", "--no-update-lock-file", "-c"}, args)
	cmd := exec.CommandContext(ctx, "nix", args...)
	cmd.Dir = dir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		// Canceled: nix was killed, or never started.
		return fmt.Errorf("nix develop was interrupted: %w", ctx.Err())
	}
	if _, ok := errors.AsType[*exec.ExitError](err); ok {
		return err
	}
	if err != nil {
		return fmt.Errorf("%s: %w", cannotEnter, err)
	}
	return nil
}
