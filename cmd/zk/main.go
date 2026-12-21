// Command zk verifies code that coding agents write.
//
// main builds the flows each command runs, here zk verify's on the
// repository in the current directory, with the Nix dev shell for its
// declared commands, and runs internal/cli with them and the process's
// arguments and output streams, under a context that Ctrl-C cancels.
// When a check fails, the command has already written its report,
// and main exits with code 1. When the command fails in any other way, main
// prints its error to the standard error stream after "zk: " and exits with
// code 2: zk could not finish.
//
// The version comes from the version variable, dev unless a build sets it
// with -ldflags "-X main.version=<version>".
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"

	"github.com/spacelions/zhongkui/internal/cli"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/nix"
	"github.com/spacelions/zhongkui/internal/verify"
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
		Verify:  verify.New(git.Repo{Dir: "."}, nix.Shell{}),
	})
	stop()
	if errors.Is(err, cli.ErrChecksFailed) {
		os.Exit(1)
	}
	if err != nil {
		// zk is exiting anyway; a failed write to stderr cannot be reported.
		_, _ = fmt.Fprintf(os.Stderr, "zk: %v\n", err)
		os.Exit(2)
	}
}
