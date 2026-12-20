// Command zk verifies code that coding agents write.
//
// main builds the flows each command runs, here zk verify's on the
// repository in the current directory, and runs internal/cli with them and
// the process's arguments and output streams, under a context that Ctrl-C
// cancels. When the command fails, main prints its error to the standard
// error stream after "zk: " and exits with code 2: zk could not finish.
//
// The version comes from the version variable, dev unless a build sets it
// with -ldflags "-X main.version=<version>".
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/spacelions/zhongkui/internal/cli"
	"github.com/spacelions/zhongkui/internal/git"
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
		Verify:  verify.Flow{Repo: git.Repo{Dir: "."}}.Run,
	})
	stop()
	if err != nil {
		// zk is exiting anyway; a failed write to stderr cannot be reported.
		_, _ = fmt.Fprintf(os.Stderr, "zk: %v\n", err)
		os.Exit(2)
	}
}
