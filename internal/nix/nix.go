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
// A command's stdout and stderr share one pipe, so its output keeps the
// order it was written in. The output includes whatever nix itself
// printed.
//
// Canceling the context, as Ctrl-C does, kills nix, so what it did then
// says nothing about the command: Enter and Run return an error that says
// nix was interrupted.
package nix

import (
	"context"
	"errors"
	"fmt"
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

// Enter checks that nix can enter the dev shell of the flake in dir. When
// nix cannot start, the error gives the reason on its one line; when nix
// fails, nix's own message follows on the next lines. When nix is
// interrupted, the error says so.
func (Shell) Enter(ctx context.Context, dir string) error {
	res, err := develop(ctx, dir, "true")
	if err != nil {
		return err
	}
	if res.ExitCode != 0 {
		msg := strings.TrimSuffix(string(res.Output), "\n")
		return fmt.Errorf("%s:\n%s", cannotEnter, msg)
	}
	return nil
}

// Run runs command, a shell command line, inside the dev shell of the
// flake in dir, from dir, and returns its exit code and output. The error
// says why nix could not start, or that it was interrupted.
func (Shell) Run(ctx context.Context, dir, command string) (Result, error) {
	return develop(ctx, dir, "sh", "-c", "--", command)
}

// develop runs the program and arguments in args inside the dev shell of
// the flake in dir, from dir.
func develop(
	ctx context.Context, dir string, args ...string,
) (Result, error) {
	args = slices.Concat([]string{"develop", "--no-update-lock-file", "-c"}, args)
	cmd := exec.CommandContext(ctx, "nix", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil && ctx.Err() != nil {
		// Canceled: nix was killed, or never started.
		return Result{}, fmt.Errorf("nix develop was interrupted: %w", ctx.Err())
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return Result{ExitCode: exit.ExitCode(), Output: out}, nil
	}
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", cannotEnter, err)
	}
	return Result{Output: out}, nil
}
