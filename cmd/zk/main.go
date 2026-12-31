// Command zk verifies code that coding agents write.
//
// main builds the flows each command runs, on the repository in the
// current directory, and runs internal/cli with them and the process's
// arguments, input and output streams, under a context that Ctrl-C cancels.
// zk verify's flow runs its declared commands in the Nix dev shell. zk
// verdict's flow posts through a GitHub client for the API at
// GITHUB_API_URL, GitHub's public one when that is not set, on the
// repository that GITHUB_REPOSITORY names; GitHub Actions sets both. main
// only passes them on, so no other command needs them. zk auth's flow keeps
// keys in the keychain and asks Linear about them, at LINEAR_API_URL, Linear's
// own address when that is not set, and uses the key in LINEAR_API_KEY before
// the kept one. zk dashboard's flow asks the same Linear with the same key,
// keeps its database below HOME, and has this zk run as the background
// service. That service, zk dashboard run, asks the same Linear and the same
// GitHub as zk verdict; launchd passes it neither address nor LINEAR_API_KEY,
// so it uses their own addresses and the kept key. When
// a command returns
// cli.ErrChecksFailed, as zk verify does when a check fails and zk auth status
// when a key is refused, it has already written its report, or logged why it
// could not, and main exits with code 1. When the command fails in any other
// way, main prints its error to the standard error stream after "zk: " and
// exits with code 2: zk could not finish.
//
// The version is the main module's, which Go writes into every build: in a
// build from a git checkout, it names the commit.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"runtime/debug"

	"github.com/spacelions/zhongkui/internal/ai"
	"github.com/spacelions/zhongkui/internal/ai/agy"
	"github.com/spacelions/zhongkui/internal/auth"
	"github.com/spacelions/zhongkui/internal/cli"
	"github.com/spacelions/zhongkui/internal/daemon"
	"github.com/spacelions/zhongkui/internal/dashboard"
	followsqlite "github.com/spacelions/zhongkui/internal/follow/sqlite"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/keychain"
	"github.com/spacelions/zhongkui/internal/nix"
	"github.com/spacelions/zhongkui/internal/poll"
	pollsqlite "github.com/spacelions/zhongkui/internal/poll/sqlite"
	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
	"github.com/spacelions/zhongkui/internal/verdict"
	"github.com/spacelions/zhongkui/internal/verify"
)

func main() {
	// zk dashboard has this zk run as the background service.
	program, err := os.Executable()
	if err != nil {
		fail(fmt.Errorf("finding zk's own path: %w", err))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	// Go puts build information into every binary it builds, so it is there.
	info, _ := debug.ReadBuildInfo()
	// zk auth, zk dashboard add and the service ask the same Linear; zk auth
	// and zk dashboard add choose the key the same way.
	linearURL := os.Getenv("LINEAR_API_URL")
	linearKey := os.Getenv("LINEAR_API_KEY")
	// zk verdict posts to the GitHub that zk's background service asks.
	githubURL := os.Getenv("GITHUB_API_URL")
	home := os.Getenv("HOME")
	// One store for the process, opened by the flows that need it; every
	// piece that reads or keeps what zk saw gets it when it is made.
	database := store.New(home)
	followed := followsqlite.New(database)
	pollStore := pollsqlite.New(database)
	pollStatus := poll.NewStatus(
		followed, pollStore, tracker.Service, forge.Service,
	)
	aiAdapters := ai.NewRegistry(agy.New())
	err = cli.Execute(ctx, cli.Options{
		Version: info.Main.Version,
		Args:    os.Args[1:],
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		Stdin:   os.Stdin,
		Verify:  verify.New(git.Repo{Dir: "."}, nix.Shell{}),
		Verdict: verdict.New(git.Repo{Dir: "."},
			forge.NewCheckResultCommand(githubURL),
			os.Getenv("GITHUB_REPOSITORY")),
		Auth: auth.New(keychain.Keychain{}, tracker.NewUserQuery(linearURL),
			linearKey),
		Dashboard: dashboard.New(dashboard.Options{
			Projects: tracker.NewProjectsQuery(linearURL,
				func(ctx context.Context) (string, error) {
					return keychain.Keychain{}.LinearKey(ctx, linearKey)
				}),
			Home:         home,
			Version:      info.Main.Version,
			Program:      program,
			Issues:       tracker.NewIssuesQuery(database),
			PullRequests: forge.NewPullRequestsQuery(database),
			Progress:     pollStatus.Progress,
			Followed:     followed,
			Store:        database,
		}),
		Daemon: daemon.New(daemon.Options{
			// The service has no LINEAR_API_KEY: launchd passes on nothing.
			Tracker: poll.NewTrackerLoop(
				tracker.NewPollCommand(linearURL,
					keychain.Keychain{}.KeptLinearKey, database),
				followed, pollStore, tracker.Service,
			).Run,
			Forge: poll.NewForgeLoop(
				forge.NewPollCommand(githubURL, database),
				followed, pollStore, forge.Service,
			).Run,
			Standings:    pollStatus.Standings,
			Followed:     followed,
			Issues:       tracker.NewIssuesQuery(database),
			PullRequests: forge.NewPullRequestsQuery(database),
			Store:        database,
			Version:      info.Main.Version,
			Home:         home,
		}),
		Gate: runner.NewGate(aiAdapters.Reply),
	})
	stop()
	if errors.Is(err, cli.ErrChecksFailed) {
		os.Exit(1)
	}
	if err != nil {
		fail(err)
	}
}

// fail prints err and exits with code 2: zk could not finish.
func fail(err error) {
	// zk is exiting anyway; a failed write to stderr cannot be reported.
	_, _ = fmt.Fprintf(os.Stderr, "zk: %v\n", err)
	os.Exit(2)
}
