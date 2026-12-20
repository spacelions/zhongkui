// Command zk verifies code that coding agents write.
//
// main runs internal/cli with the process's arguments and output streams,
// under a context that Ctrl-C cancels, and exits with the code for the
// error it returns: 0 when zk finished and every check passed, 1 when it
// finished and a check failed, and 2 when it could not finish. internal/cli
// has already reported the error.
//
// The version comes from the version variable, dev unless a build sets it
// with -ldflags "-X main.version=<version>".
package main

import (
	"context"
	"errors"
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
	os.Exit(exitCode(err))
}

// exitCode turns the error from cli.Execute into zk's exit code: 0 when zk
// finished and every check passed, 1 when it finished and a check failed,
// and 2 when it could not finish.
func exitCode(err error) int {
	switch {
	case err == nil:
		return 0
	case errors.Is(err, cli.ErrChecksFailed):
		return 1
	default:
		return 2
	}
}
