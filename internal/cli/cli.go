// Package cli defines zk's commands and flags, and writes their output for
// people.
//
// Execute builds a cobra root command for one run and executes it with the
// arguments, output streams and version it is given. The arguments must not be
// nil: cobra would then read the process's own. The root command sets
// SilenceUsage and SilenceErrors, so cobra prints neither the usage nor the
// error: Execute returns the error, and cmd/zk reports it and turns it into
// the exit code.
// When zk verify's checks fail, it writes their report to standard output
// and returns ErrChecksFailed, after logging an error when the report
// cannot be written. zk verify --only coverage writes its report when it
// passes too, and then a report that cannot be written is an error like any
// other. zk verdict posts its result on GitHub instead, and a failed check is
// part of that result, not an error. zk auth status returns ErrChecksFailed
// too, once it has said that a key is refused.
// cobra's generated completion command is turned off.
//
// zk verify --only runs one part of the checks alone. The flag takes only
// a name in verify.Parts, and fails while the flags are parsed, before
// anything runs.
//
// Each command gets the flow it runs from cmd/zk through Options, so this
// package reaches git, nix, GitHub, Linear, the keychain, zk's database and
// the settings only through those flows. zk auth login reads its key from the
// standard input that Options gives, never from the process's own.
//
// zk dashboard prints text that others wrote in Linear and on GitHub. Each
// such text is cleaned before it is printed, or repeated in an error: control
// and format characters are dropped, and tabs and line ends become spaces.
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

	"github.com/spacelions/zhongkui/internal/dashboard"
	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/verdict"
	"github.com/spacelions/zhongkui/internal/verify"
)

// ErrChecksFailed means that the command finished and at least one check
// failed: one of zk verify's, or zk auth status's check of a key. The command
// has already written the report to standard output, or logged why it could
// not, so cmd/zk adds nothing and exits with code 1.
var ErrChecksFailed = errors.New("checks failed")

// Options is what Execute needs from the process that runs it.
type Options struct {
	// Version is the version zk was built as.
	Version string
	// Args are the command-line arguments, without the program name, never
	// nil.
	Args []string
	// Stdout receives the command's result.
	Stdout io.Writer
	// Stderr receives logs.
	Stderr io.Writer
	// Stdin is what zk auth login and the hidden gate read from. Nil means
	// empty input.
	Stdin io.Reader
	// Verify is the flow behind zk verify.
	Verify verify.Flow
	// Verdict is the flow behind zk verdict.
	Verdict verdict.Flow
	// Auth is what zk auth runs of zk's keys.
	Auth Auth
	// Dashboard is the flow behind zk dashboard.
	Dashboard dashboard.Flow
	// Daemon runs the background service, behind zk dashboard run, until ctx
	// is done, and logs to stderr. It cannot start or stop the service: zk
	// dashboard and zk dashboard stop do that through Dashboard.
	Daemon func(ctx context.Context, stderr io.Writer) error
	// Gate evaluates AI reviewer tool requests for the hidden gate command.
	Gate runner.Gate
}

// Execute runs the command line in opts and returns the command's error.
func Execute(ctx context.Context, opts Options) error {
	root := newRoot(opts)
	root.SetArgs(opts.Args)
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
	root.AddCommand(newAuth(opts.Auth, opts.Stdin))
	root.AddCommand(newDashboard(
		opts.Dashboard, opts.Daemon, opts.Gate, opts.Stdin,
	))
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
