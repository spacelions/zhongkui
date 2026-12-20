// Package cli defines zk's commands and flags, and writes their output for
// people.
//
// Execute builds a cobra root command for one run and executes it with the
// arguments, output streams and version it is given; it never reads the
// process's own arguments. The root command sets SilenceUsage and
// SilenceErrors, so cobra prints neither the usage nor the error: Execute
// reports a failed command's error itself, as one line on the standard
// error stream, followed by a hint to run zk --help when the error is in how
// zk was called, such as an unknown command or flag. The exception is
// ErrChecksFailed, which means zk finished and a check failed: the command
// has already written its findings. Execute returns the error either way,
// and cmd/zk turns it into the exit code. cobra's generated completion
// command is turned off.
//
// Logs go to the standard error stream through log/slog, as text: warnings
// and errors only, or debug detail as well with the global --verbose flag.
// Standard output carries only the command's result.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/spf13/cobra"
)

// ErrChecksFailed means that zk finished and at least one check failed.
var ErrChecksFailed = errors.New("checks failed")

// Options is what Execute needs from the process that runs it.
type Options struct {
	// Version is the version zk was built as.
	Version string
	// Args are the command-line arguments, without the program name.
	Args []string
	// Stdout receives the command's result.
	Stdout io.Writer
	// Stderr receives logs and error reports.
	Stderr io.Writer
}

// Execute runs the command line in opts, reports the command's error on
// opts.Stderr, and returns it.
func Execute(ctx context.Context, opts Options) error {
	root := newRoot(opts)
	args := opts.Args
	if args == nil {
		// cobra reads os.Args when the arguments are nil.
		args = []string{}
	}
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	report(opts.Stderr, err)
	return err
}

// report writes err to w for people: one line, followed by a hint to run
// zk --help when err is in how zk was called. It writes nothing when there
// is no error, or for ErrChecksFailed, whose findings the command wrote.
func report(w io.Writer, err error) {
	if err == nil || errors.Is(err, ErrChecksFailed) {
		return
	}
	// A failed write to stderr has nowhere else to be reported.
	_, _ = fmt.Fprintf(w, "zk: %v\n", err)
	if _, ok := errors.AsType[usageError](err); ok {
		_, _ = fmt.Fprintln(w, "Run 'zk --help' for usage.")
	}
}

// usageError marks an error in how zk was called.
type usageError struct {
	err error
}

func (e usageError) Error() string { return e.err.Error() }

func (e usageError) Unwrap() error { return e.err }

func newRoot(opts Options) *cobra.Command {
	var verbose bool
	root := &cobra.Command{
		Use:           "zk",
		Short:         "Verify code that coding agents write",
		Long:          "zk verifies code that coding agents write.",
		Version:       opts.Version,
		Args:          noArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRun: func(cmd *cobra.Command, _ []string) {
			logger := newLogger(opts.Stderr, verbose)
			logger.Debug("zk started",
				"version", opts.Version, "command", cmd.CommandPath())
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	root.SetOut(opts.Stdout)
	root.SetErr(opts.Stderr)
	root.SetVersionTemplate("zk version {{.Version}}\n")
	root.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return usageError{err: err}
	})
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().BoolVar(&verbose, "verbose", false,
		"write debug logs to standard error")
	return root
}

// noArgs rejects arguments that name no command.
func noArgs(_ *cobra.Command, args []string) error {
	if len(args) > 0 {
		return usageError{err: fmt.Errorf("unknown command %q", args[0])}
	}
	return nil
}

// newLogger writes logs to w: warnings and errors, plus debug detail when
// verbose is set.
func newLogger(w io.Writer, verbose bool) *slog.Logger {
	level := slog.LevelWarn
	if verbose {
		level = slog.LevelDebug
	}
	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: level}))
}
