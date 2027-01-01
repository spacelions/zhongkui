// Command zk verifies code that coding agents write.
//
// main builds the flows each command runs, on the repository in the
// current directory, and runs internal/cli with them and the process's
// arguments, input and output streams, under a context that Ctrl-C cancels.
// zk verify's flow runs its declared commands in the Nix dev shell. zk
// verdict's flow posts through a GitHub client for the API at
// GITHUB_API_URL, GitHub's public one when that is not set, on the
// repository that GITHUB_REPOSITORY names; GitHub Actions sets both. main
// only passes them on, so no other command needs them. zk auth runs zk's
// keys, which main builds once: they are kept in the keychain through
// internal/auth/keychain and checked with Linear at LINEAR_API_URL, Linear's
// own address when that is not set, and the key in LINEAR_API_KEY comes
// before the kept one. zk dashboard's flow asks the same Linear with the key
// that zk's keys give it, keeps its database below HOME, and has the
// background service's flow, daemon, see that this zk runs as the service,
// which launchd keeps running. That service, zk dashboard run, asks the same
// Linear and the same GitHub as zk verdict; launchd passes it neither address
// nor LINEAR_API_KEY, so it uses their own addresses and the kept key. When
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
	"github.com/spacelions/zhongkui/internal/auth/keychain"
	"github.com/spacelions/zhongkui/internal/cli"
	"github.com/spacelions/zhongkui/internal/daemon"
	"github.com/spacelions/zhongkui/internal/daemon/launchd"
	daemonsqlite "github.com/spacelions/zhongkui/internal/daemon/sqlite"
	"github.com/spacelions/zhongkui/internal/dashboard"
	followsqlite "github.com/spacelions/zhongkui/internal/follow/sqlite"
	"github.com/spacelions/zhongkui/internal/forge/github"
	forgesqlite "github.com/spacelions/zhongkui/internal/forge/sqlite"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/nix"
	"github.com/spacelions/zhongkui/internal/poll"
	pollsqlite "github.com/spacelions/zhongkui/internal/poll/sqlite"
	"github.com/spacelions/zhongkui/internal/runner"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker/linear"
	trackersqlite "github.com/spacelions/zhongkui/internal/tracker/sqlite"
	"github.com/spacelions/zhongkui/internal/verdict"
	"github.com/spacelions/zhongkui/internal/verify"
)

func main() {
	// daemon has launchd run this zk as the background service.
	program, err := os.Executable()
	if err != nil {
		fail(fmt.Errorf("finding zk's own path: %w", err))
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	// Go puts build information into every binary it builds, so it is there.
	info, _ := debug.ReadBuildInfo()
	// zk auth, zk dashboard add and the service ask the same Linear, with the
	// key that keys gives each.
	linearURL := os.Getenv("LINEAR_API_URL")
	keys := auth.New(keychain.Store{}, linear.NewUsers(linearURL),
		os.Getenv("LINEAR_API_KEY"))
	// zk verdict posts to the GitHub that zk's background service asks.
	githubURL := os.Getenv("GITHUB_API_URL")
	home := os.Getenv("HOME")
	// One store for the process, opened by the flows that need it; every
	// piece that reads or keeps what zk saw gets it when it is made.
	database := store.New(home)
	records := daemonsqlite.New(database)
	followed := followsqlite.New(database)
	pollStore := pollsqlite.New(database)
	pollStatus := poll.NewStatus(followed.Load, records.Started, pollStore.Load, linear.Name, github.Service)
	issues := trackersqlite.New(database, linear.ChangeService)
	pullRequests := forgesqlite.New(database, github.Key)
	aiAdapters := ai.NewRegistry(agy.New())
	service := daemon.New(daemon.Options{
		// The service has no LINEAR_API_KEY: launchd passes on nothing.
		Tracker: poll.NewTrackerLoop(
			linear.NewPoll(linearURL, keys.KeptLinearKey, issues).Run,
			followed.Load, pollStore.Load, pollStore.SaveTracker, linear.Name,
		).Run,
		Forge: poll.NewForgeLoop(
			github.NewPoll(githubURL, pullRequests).Run,
			followed.Load, pollStore.Load, pollStore.SaveForge, github.Service,
		).Run,
		Standings:    pollStatus.Standings,
		Followed:     followed.Load,
		Issues:       issues.All,
		PullRequests: pullRequests,
		Store:        database,
		Version:      info.Main.Version,
		Home:         home,
		Supervisor:   launchd.Agent{},
		Progress:     pollStatus.Progress,
		Executable:   program,
		Records:      records,
	})
	err = cli.Execute(ctx, cli.Options{
		Version: info.Main.Version,
		Args:    os.Args[1:],
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		Stdin:   os.Stdin,
		Verify:  verify.New(git.Repo{Dir: "."}, nix.Shell{}),
		Verdict: verdict.New(git.Repo{Dir: "."},
			github.NewCheckResults(githubURL).Write,
			os.Getenv("GITHUB_REPOSITORY")),
		Auth: keys,
		Dashboard: dashboard.New(dashboard.Options{
			Projects:       linear.NewProjects(linearURL, keys.LinearKey),
			Issues:         issues.Open,
			TrackerService: linear.Name,
			PullRequests:   pullRequests.Open,
			ParseRemote:    github.Remotes{}.RepositoryOf,
			Progress:       pollStatus.Progress,
			Followed:       followed,
			Store:          database,
			Daemon:         service,
		}),
		Daemon: service.Run,
		Gate:   runner.NewGate(aiAdapters.Reply).Evaluate,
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
