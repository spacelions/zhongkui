// Package nix runs commands inside a project's Nix dev shell, so that a
// laptop and CI run them with the same tools: the versions that flake.lock
// pins. It only reports what happened, a command's exit code and output,
// or why nix could not run it; the flows decide what that means.
//
// A command runs as nix develop --no-update-lock-file -c sh -c '<command>'
// in the directory it is given, the one that holds the flake, with the
// process's environment. sh -c takes the command as written, so quotes and
// pipes work as in a CI run step. The directory must be the flake's own:
// from a subdirectory, nix develop finds the flake above it, but the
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
// sh -c '<command> "$@"' sh <argument>..., so sh passes them on as they
// are, without quoting. Either way the output includes whatever nix itself
// printed.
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
// fails, nix's own message follows on the next lines.
func (Shell) Enter(ctx context.Context, dir string) error {
	var out bytes.Buffer
	code, err := develop(ctx, dir, &out, &out, "true")
	if err != nil {
		return err
	}
	if code != 0 {
		msg := strings.TrimSuffix(out.String(), "\n")
		return fmt.Errorf("%s:\n%s", cannotEnter, msg)
	}
	return nil
}

// Run runs command, a shell command line, inside the dev shell of the
// flake in dir, from dir, and returns its exit code and output. The error
// says why nix could not start.
func (Shell) Run(ctx context.Context, dir, command string) (Result, error) {
	var out bytes.Buffer
	code, err := develop(ctx, dir, &out, &out, "sh", "-c", command)
	if err != nil {
		return Result{}, err
	}
	return Result{ExitCode: code, Output: out.Bytes()}, nil
}

// RunApart runs command like Run, with args after it as further arguments,
// and returns its exit code with its stdout and stderr kept apart.
func (Shell) RunApart(
	ctx context.Context, dir, command string, args ...string,
) (Streams, error) {
	var stdout, stderr bytes.Buffer
	// The sh after the script is its $0; args become "$@".
	script := []string{"sh", "-c", command + ` "$@"`, "sh"}
	code, err := develop(ctx, dir, &stdout, &stderr,
		slices.Concat(script, args)...)
	if err != nil {
		return Streams{}, err
	}
	return Streams{
		ExitCode: code, Stdout: stdout.Bytes(), Stderr: stderr.Bytes(),
	}, nil
}

// develop runs the program and arguments in args inside the dev shell of
// the flake in dir, from dir, writing its stdout and stderr to the writers
// given, and returns its exit code. Given one writer for both, the program
// gets one pipe for both.
func develop(
	ctx context.Context, dir string, stdout, stderr io.Writer, args ...string,
) (int, error) {
	args = slices.Concat([]string{"develop", "--no-update-lock-file", "-c"}, args)
	cmd := exec.CommandContext(ctx, "nix", args...)
	cmd.Dir = dir
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	err := cmd.Run()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return exit.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("%s: %w", cannotEnter, err)
	}
	return 0, nil
}
