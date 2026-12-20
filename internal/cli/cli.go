// Package cli defines zk's commands and flags, and writes their output for
// people.
//
// Execute builds a cobra root command for one run and executes it through
// fang with the arguments, output streams and version it is given; it never
// reads the process's own arguments. fang lays out the help and the errors,
// in color on a terminal only, sets SilenceUsage and SilenceErrors so cobra
// prints neither, and prints a failed command's error itself, with a hint to
// use --help after an unknown command or flag. Execute returns the error, and
// cmd/zk turns it into the exit code. The completion and manpage commands
// that cobra and fang would add are turned off.
//
// fang's error handler joins an error's lines into one and capitalizes its
// first word, so errors of more than one line, such as a settings error that
// quotes a line and marks a spot under it, print line by line as they are.
// One-line errors start with an ordinary word, which only gets capitalized.
//
// Each command gets the flow it runs from cmd/zk through Options, so this
// package reaches git and the settings only through those flows.
//
// Logs go to the standard error stream through log/slog, as text: warnings
// and errors only, or debug detail as well with the global --verbose flag.
// Standard output carries only the command's result.
package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/charmbracelet/fang"
	"github.com/spf13/cobra"
)

// Options is what Execute needs from the process that runs it.
type Options struct {
	// Version is the version zk was built as.
	Version string
	// Args are the command-line arguments, without the program name.
	Args []string
	// Stdout receives the command's result.
	Stdout io.Writer
	// Stderr receives logs and errors.
	Stderr io.Writer
	// Verify runs zk verify against the base branch base.
	Verify func(ctx context.Context, base string) error
}

// Execute runs the command line in opts and returns the command's error.
func Execute(ctx context.Context, opts Options) error {
	root := newRoot(opts)
	args := opts.Args
	if args == nil {
		// cobra reads os.Args when the arguments are nil.
		args = []string{}
	}
	root.SetArgs(args)
	return fang.Execute(ctx, root, fang.WithVersion(opts.Version),
		fang.WithoutCompletions(), fang.WithoutManpage(),
		fang.WithErrorHandler(printError))
}

// printError prints err in fang's style, keeping the lines of an error that
// has more than one.
func printError(w io.Writer, styles fang.Styles, err error) {
	if !strings.Contains(err.Error(), "\n") {
		fang.DefaultErrorHandler(w, styles, err)
		return
	}
	text := styles.ErrorText.UnsetTransform().UnsetWidth()
	_, _ = fmt.Fprintln(w, styles.ErrorHeader.String())
	_, _ = fmt.Fprintln(w, text.Render(err.Error()))
	_, _ = fmt.Fprintln(w)
}

func newRoot(opts Options) *cobra.Command {
	var verbose bool
	root := &cobra.Command{
		Use:   "zk",
		Short: "Verify code that coding agents write",
		Long:  "zk verifies code that coding agents write.",
		Args:  cobra.NoArgs,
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
	root.PersistentFlags().BoolVar(&verbose, "verbose", false,
		"write debug logs to standard error")
	root.AddCommand(newVerify(opts.Verify))
	return root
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
