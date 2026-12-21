// Package cli defines zk's commands and flags, and writes their output for
// people, or as JSON where a program reads it.
//
// Execute builds a cobra root command for one run and executes it with the
// arguments, output streams and version it is given; it never reads the
// process's own arguments. The root command sets SilenceUsage and
// SilenceErrors, so cobra prints neither the usage nor the error: Execute
// returns the error, and cmd/zk reports it and turns it into the exit code.
// When zk verify's checks fail, it writes their report to standard output
// and returns ErrChecksFailed; zk verdict posts its check results on
// GitHub instead, the "protected files" check run and, with --results, the
// "hard checks" check run, and a failed check is part of those results,
// not an error. An empty --results is an error, not the flag left out.
// cobra's generated completion command is turned off.
//
// zk verify --only runs one part of the checks alone. The flag takes only
// a name that verify.Parts lists, and fails while the flags are parsed,
// before anything runs. --json, which needs --only, makes zk verify write
// the part's result as JSON to standard output, whether the part passed or
// not, and the report, when it failed, to standard error instead.
//
// Each command gets the flow it runs from cmd/zk through Options, so this
// package reaches git, nix, GitHub and the settings only through those
// flows.
//
// Logs go to the standard error stream through log/slog, as text: warnings
// and errors only, or debug detail as well with the global --verbose flag.
// Standard output carries only the command's result.
package cli

import (
	"context"
	"errors"
	"io"
	"log/slog"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/verdict"
	"github.com/spacelions/zhongkui/internal/verify"
)

// ErrChecksFailed means that the command finished and at least one check
// failed. The command has already written the report, to standard output,
// or to standard error with zk verify --json, so cmd/zk adds nothing and
// exits with code 1.
var ErrChecksFailed = errors.New("checks failed")

// Options is what Execute needs from the process that runs it.
type Options struct {
	// Version is the version zk was built as.
	Version string
	// Args are the command-line arguments, without the program name.
	Args []string
	// Stdout receives the command's result.
	Stdout io.Writer
	// Stderr receives logs, and zk verify's report with --json.
	Stderr io.Writer
	// Verify is the flow behind zk verify.
	Verify verify.Flow
	// Verdict is the flow behind zk verdict.
	Verdict verdict.Flow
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
	return root.ExecuteContext(ctx)
}

func newRoot(opts Options) *cobra.Command {
	var verbose bool
	root := &cobra.Command{
		Use:           "zk",
		Short:         "Verify code that coding agents write",
		Long:          "zk verifies code that coding agents write.",
		Version:       opts.Version,
		Args:          cobra.NoArgs,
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
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().BoolVar(&verbose, "verbose", false,
		"write debug logs to standard error")
	root.AddCommand(newVerify(opts.Verify))
	root.AddCommand(newVerdict(opts.Verdict))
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
