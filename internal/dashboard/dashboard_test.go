package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/polling"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// TestMain puts the fake security, gh and launchctl first on PATH before any
// test runs, so none can read the machine's own keys or start a real agent.
// When the fake launchctl runs this test binary as the service, it stands in
// for it.
func TestMain(m *testing.M) {
	if slices.Equal(os.Args[1:], []string{"dashboard", "run"}) {
		if err := standIn(); err != nil {
			_, _ = fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		os.Exit(0)
	}
	os.Exit(testutil.RunWithFakes(m))
}

// seedFollowed writes followed entries to followed.json in home for the
// fake Watchlist shared with the stand-in service.
func seedFollowed(t *testing.T, home string, entries ...Followed) {
	t.Helper()
	data, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(
		filepath.Join(home, followedFile), data, 0o600,
	); err != nil {
		t.Fatal(err)
	}
}

var defaultFollow = Followed{Repository: "o/r", Project: "p", Name: "one"}

// broken is a stored issue of project whose text is not JSON.
func broken(project string) string {
	return `insert into issues values ('b', 'SPA-2', '` + project +
		`', '', 'not JSON')`
}

// opened returns the store in home.
func opened(t *testing.T, home string) store.Store {
	t.Helper()
	s := store.New(home)
	err := s.Open(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	})
	return s
}

// run makes each statement on the database in home, past the store, which lets
// no flow do what these tests do to it.
func run(t *testing.T, home string, statements ...string) {
	t.Helper()
	opened(t, home) // makes the database and its tables
	db, err := sql.Open("sqlite", filepath.Join(home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range statements {
		if _, err := db.ExecContext(t.Context(), statement); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}

// keptIssues polls a Linear that answers with list, as the background
// service polls project p, through the Linear part's PollCommand, and keeps
// what it brought in s.
func keptIssues(t *testing.T, s store.Store, list string) {
	t.Helper()
	server := httptest.NewServer(testutil.NewFakeAPI(200, list))
	t.Cleanup(server.Close)
	failure, err := tracker.NewPollCommand(server.URL, unitKey, s).Run(
		t.Context(), tracker.Poll{Projects: []string{"p"}},
	)
	if err != nil || failure != nil {
		t.Fatal(err, failure)
	}
}

// write writes text to the file name in home.
func write(t *testing.T, home, name, text string) {
	t.Helper()
	err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

// unitKey is the Linear key of these tests.
func unitKey(context.Context) (string, error) {
	return "lin_api_fake_unit", nil
}

// fakePullRequests serves pre-seeded open pull requests without importing
// the GitHub adapter.
type fakePullRequests struct {
	open []forge.PullRequest
}

func (f fakePullRequests) Open(
	_ context.Context, _ []string,
) ([]forge.PullRequest, error) {
	return slices.Clone(f.open), nil
}

// fakeRemotes maps git@github.com:o/r.git to o/r without importing the GitHub
// adapter.
type fakeRemotes struct{}

func (fakeRemotes) RepositoryOf(address string) (string, error) {
	if address == "git@github.com:o/r.git" {
		return "o/r", nil
	}
	return "", errors.New("unexpected remote address")
}

// flow returns a flow on home, with a WORK of the test's own for the fakes, and
// stops the service when the test ends.
func flow(t *testing.T, home string) (Flow, string) {
	t.Helper()
	work := t.TempDir()
	t.Setenv("WORK", work)
	// The service is this test binary, which TestMain has stand in for it.
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	s := store.New(home)
	wl := fileWatchlist{home: home}
	f := New(Options{
		Projects: tracker.NewProjectsQuery("http://127.0.0.1:9", unitKey),
		Home:     home, Version: testVersion, Program: program,
		Issues:       tracker.NewIssuesQuery(s),
		PullRequests: fakePullRequests{},
		Remotes:      fakeRemotes{},
		Progress:     polling.NewProgressQuery("GitHub", wl, s),
		Followed:     wl,
		Store:        s,
	})
	t.Cleanup(func() {
		if err := f.Stop(context.Background()); err != nil {
			t.Error(err)
		}
	})
	return f, work
}

// starts counts how often the fake launchctl was told to start an agent.
func starts(t *testing.T, work string) int {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(work, "launchctl.log"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return strings.Count(string(data), "bootstrap ")
}

// TestShowNothingAdded checks that with nothing to follow, Show says so and
// starts no service.
func TestShowNothingAdded(t *testing.T) {
	f, work := flow(t, t.TempDir())
	_, err := f.Show(t.Context())
	want := "no projects added: type zk dashboard add in a repository's folder"
	if !errors.Is(err, ErrNothingAdded) || err.Error() != want {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(work, "launchctl.log")); err == nil {
		t.Error("launchctl was called")
	}
}

// TestShowStartsOnce checks that Show starts the service when none runs, leaves
// one of its version running, and replaces one of another version.
func TestShowStartsOnce(t *testing.T) {
	home := t.TempDir()
	seedFollowed(t, home, defaultFollow)
	// Linear has SPA-1 of p open, which a poll keeps.
	keptIssues(t, opened(t, home), `{"data":{"list":{"pageInfo":{},`+
		`"nodes":[{"id":"a","identifier":"SPA-1","project":{"id":"p"}}]}}}`)
	f, work := flow(t, home)
	for range 2 {
		view, err := f.Show(t.Context())
		if err != nil || len(view.Issues) != 1 ||
			view.Issues[0].Identifier != "SPA-1" ||
			view.Service.Version != testVersion {
			t.Fatal(view, err)
		}
	}
	if n := starts(t, work); n != 1 {
		t.Error("started", n, "times")
	}
	if err := f.Stop(t.Context()); err != nil {
		t.Fatal(err)
	}
	if pid, err := store.ServiceHolder(home); pid != 0 || err != nil {
		t.Error("after Stop it still runs:", pid, err)
	}
	// The row still names it, but it holds no lock: it is started again.
	if _, err := f.Show(t.Context()); err != nil {
		t.Fatal(err)
	}
	newer := f
	newer.version = "v2"
	write(t, home, versionFile, "v2")
	view, err := newer.Show(t.Context())
	if err != nil || view.Service.Version != "v2" || len(view.Issues) != 1 {
		t.Error(view, err)
	}
	if n := starts(t, work); n != 3 {
		t.Error("started", n, "times")
	}
}

// TestShowWaitsForBoth checks that Show gives up after 2 minutes when no
// service polls what zk follows.
func TestShowWaitsForBoth(t *testing.T) {
	home := t.TempDir()
	seedFollowed(t, home, defaultFollow)
	f, _ := flow(t, home)
	// A program that ends at once takes no lock, so none of its own starts.
	f.program = "/usr/bin/true"
	synctest.Test(t, func(t *testing.T) {
		before := time.Now()
		_, err := f.Show(t.Context())
		want := "zk's background service gave no first response within " +
			"2m0s; see " + store.LogFile(home)
		if took := time.Since(before); err == nil || err.Error() != want ||
			took != firstPolls {
			t.Error(err, "after", took)
		}
	})
}

// TestShowHalfPolled checks that a service that has polled one outside
// service alone, or at another list of what zk follows, is waited for until
// the person stops waiting.
func TestShowHalfPolled(t *testing.T) {
	for _, polls := range []string{"linear", "github"} {
		home := t.TempDir()
		seedFollowed(t, home, defaultFollow)
		write(t, home, looksFile, polls)
		f, work := flow(t, home)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		_, err := f.Show(ctx)
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Error(polls, err)
		}
		if n := starts(t, work); n != 1 {
			t.Error("started", n, "times")
		}
		if err := f.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// TestShowEarlierPolls checks that the polls of an earlier service are not
// counted: Show waits for those of the service that runs.
func TestShowEarlierPolls(t *testing.T) {
	home := t.TempDir()
	seedFollowed(t, home, defaultFollow)
	// The stand-in writes no poll of its own.
	write(t, home, looksFile, "")
	_ = opened(t, home)
	followed, err := fileWatchlist{home: home}.Now(t.Context())
	for _, name := range []string{"linear", "github"} {
		if err == nil {
			err = keepRecord(t.Context(), home, name, record{
				Service:   time.Now().Add(-time.Hour).Round(0),
				Following: recorded(followed),
			})
		}
	}
	if err != nil {
		t.Fatal(err)
	}
	f, _ := flow(t, home)
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if _, err := f.Show(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
}

// TestShowErrors checks the errors of a home that is not one, of a database
// and a lock that cannot be read, of no path of a zk to run, of a launchctl
// that refuses and of what zk follows that cannot be read.
func TestShowErrors(t *testing.T) {
	fails := func(f Flow, want string) {
		t.Helper()
		_, err := f.Show(t.Context())
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Show: %v; want %q", err, want)
		}
	}
	f, _ := flow(t, t.TempDir())
	nowhere := f
	nowhere.home, nowhere.store = "", store.New("")
	fails(nowhere, "HOME is not set")

	seedFollowed(t, f.home, defaultFollow)
	lost := f
	lost.program = ""
	fails(lost, "cannot start zk's background service: the path of the zk "+
		"to run is empty")

	testutil.FakeProgram(t, "launchctl",
		"#!/bin/sh\n[ $1 = bootout ] && exit 3\necho no >&2\nexit 5\n")
	fails(f, "starting zk's background service: launchctl: exit code 5: no")

	lockFolder := filepath.Join(f.home,
		"Library", "Application Support", "zk", "service.lock")
	if err := os.Mkdir(lockFolder, 0o700); err != nil {
		t.Fatal(err)
	}
	fails(f, "is a directory")
	run(t, f.home, `insert into state values ('service', 'not JSON')`)
	fails(f, "a stored JSON text")
	brokenFollow := f
	brokenFollow.followed = failingWatchlist{err: errors.New("followed read failed")}
	fails(brokenFollow, "followed read failed")
}

// TestShowStoreBreaks checks that a database that breaks while Show waits ends
// the wait.
func TestShowStoreBreaks(t *testing.T) {
	home := t.TempDir()
	seedFollowed(t, home, defaultFollow)
	// The stand-in writes no poll, so Show goes on waiting.
	write(t, home, looksFile, "")
	f, work := flow(t, home)
	shown := make(chan error, 1)
	go func() {
		_, err := f.Show(t.Context())
		shown <- err
	}()
	// The database breaks once Show has had the service started.
	for starts(t, work) == 0 {
		select {
		case err := <-shown:
			t.Fatal("Show did not wait:", err)
		case <-time.After(readInterval):
		}
	}
	run(t, home, `insert into state values ('linear', 'not JSON')`)
	err := <-shown
	if err == nil || !strings.Contains(err.Error(), "a stored JSON text") {
		t.Error(err)
	}
}

// TestShowBrokenStore checks that a stored issue that cannot be read stops the
// list when its project is followed, and not otherwise.
func TestShowBrokenStore(t *testing.T) {
	for name, project := range map[string]string{
		"followed":     "p",
		"not followed": "q",
	} {
		home := t.TempDir()
		seedFollowed(t, home, defaultFollow)
		run(t, home, broken(project))
		f, _ := flow(t, home)
		_, err := f.Show(t.Context())
		if (err == nil) == (project == "p") ||
			err != nil && !strings.Contains(err.Error(), "JSON") {
			t.Errorf("%s: Show: %v", name, err)
		}
		if err := f.Stop(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

// newRepo makes a repository whose origin is o/r on GitHub, with the machine's
// git settings kept out.
func newRepo(t *testing.T) string {
	t.Helper()
	testutil.ClearRepoEnv(t)
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "git@github.com:o/r.git"},
	} {
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// TestAddAsksForProjectsOnly checks that Add asks Linear for the projects and
// for nothing else, and writes what zk follows.
func TestAddAsksForProjectsOnly(t *testing.T) {
	api := testutil.NewFakeAPI(200, `{"data":{"list":{"pageInfo":{},`+
		`"nodes":[{"id":"p","name":"one"}]}}}`)
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	home := t.TempDir()
	// A broken issue of the project is the service's to find.
	run(t, home, broken("p"))
	f, _ := flow(t, home)
	f.projects = tracker.NewProjectsQuery(server.URL, unitKey)
	added, err := f.Add(t.Context(), newRepo(t), []string{"one"})
	want := []Followed{{Repository: "o/r", Project: "p", Name: "one"}}
	list, readErr := fileWatchlist{home: home}.Now(t.Context())
	var followed []Followed
	for _, e := range list {
		followed = append(followed, Followed{
			Repository: e.Repository.String(),
			Project:    e.Project,
			Name:       e.Name,
		})
	}
	if err != nil || readErr != nil ||
		!slices.Equal(added.Following, want) ||
		!slices.Equal(followed, want) {
		t.Error(added, followed, err, readErr)
	}
	if requests := api.Take(); len(requests) != 1 {
		t.Error("requests:", requests)
	}
}

// TestShowProjectsReviewLines checks that Show populates ReviewLines on View
// from stored review decisions and hides stale ones on head change.
func TestShowProjectsReviewLines(t *testing.T) {
	home := t.TempDir()
	seedFollowed(t, home, defaultFollow)
	s := opened(t, home)
	now := time.Now().UTC().Round(0)
	if err := keepRecord(t.Context(), home, "github",
		record{Asked: now, Responded: now}); err != nil {
		t.Fatal(err)
	}
	err := s.KeepReviews(t.Context(), map[string]store.ReviewDecision{
		"o/r#1": {
			HeadSHA: "h1", HasInput: true, Path: "full", Vendor: "gemini",
			PrimaryRound: 1,
			Actions: []store.ReviewAction{
				{Kind: "start", Step: "review"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f, _ := flow(t, home)
	f.pullRequests = fakePullRequests{open: []forge.PullRequest{{
		Repository: "o/r", Number: 1, Title: "feat[SPA-0]: ok",
		Head: "h1", State: forge.PullRequestOpen,
	}}}
	view, err := f.Show(t.Context())
	if err != nil || len(view.ReviewLines["o/r#1"]) != 1 ||
		view.ReviewLines["o/r#1"][0].Reason != "waiting to start" {
		t.Fatalf("Show ReviewLines = %+v, err = %v", view.ReviewLines, err)
	}
}
