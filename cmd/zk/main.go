// Command zk verifies code that coding agents write.
//
// main runs internal/cli with the process's arguments and output streams,
// under a context that Ctrl-C cancels, and exits with the code for the
// error it returns: 0 when zk finished and every check passed, 1 when it
// finished and a check failed, and 2 when it could not finish. For an exit
// code of 2 it prints the error to the standard error stream, followed by a
// hint to run zk --help when the error is in how zk was called.
//
// The version comes from the version variable, dev unless a build sets it
// with -ldflags "-X main.version=<version>".
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"

	"github.com/spacelions/zhongkui/internal/cli"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err := cli.Execute(ctx, cli.Options{
		Version: version,
		Args:    os.Args[1:],
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	})
	stop()
	os.Exit(exitCode(err, os.Stderr))
}

// exitCode reports err on stderr and turns it into zk's exit code: 0 when
// zk finished and every check passed, 1 when it finished and a check failed,
// and 2 when it could not finish.
func exitCode(err error, stderr io.Writer) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, cli.ErrChecksFailed):
		return 1
	}
	// zk is exiting anyway; a failed write to stderr cannot be reported.
	_, _ = fmt.Fprintf(stderr, "zk: %v\n", err)
	if cli.IsUsageError(err) {
		_, _ = fmt.Fprintln(stderr, "Run 'zk --help' for usage.")
	}
	return 2
}
