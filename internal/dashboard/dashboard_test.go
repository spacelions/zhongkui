package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/spacelions/zhongkui/internal/sharedkernel"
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

// fakeProjects satisfies Projects without importing the concrete adapter.
type fakeProjects struct {
	all      []tracker.Project
	linking  map[string]tracker.Project
	calls    int
	lastRepo sharedkernel.Repository
}

func (f *fakeProjects) All(context.Context) ([]tracker.Project, error) {
	f.calls++
	return f.all, nil
}

func (f *fakeProjects) Linking(
	_ context.Context, repo sharedkernel.Repository,
) (map[string]tracker.Project, error) {
	f.calls++
	f.lastRepo = repo
	return f.linking, nil
}

// sqlOpenIssues reads open issues from SQLite issues rows for dashboard tests
// without importing the concrete tracker adapter.
type sqlOpenIssues struct{ home string }

func (q sqlOpenIssues) Open(
	ctx context.Context, projects []string,
) ([]tracker.Issue, error) {
	if len(projects) == 0 {
		return nil, nil
	}
	db, err := sql.Open("sqlite", filepath.Join(q.home, "Library",
		"Application Support", "zk", "zk.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()
	placeholders := strings.Repeat("?,", len(projects)-1) + "?"
	args := make([]any, len(projects))
	for i, p := range projects {
		args[i] = p
	}
	rows, err := db.QueryContext(ctx,
		"select issue from issues where closed = '' and project in ("+
			placeholders+") order by id", args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []tracker.Issue
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var row struct {
			Identifier  string          `json:"identifier"`
			Description string          `json:"description"`
			Project     tracker.Project `json:"project"`
		}
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			return nil, fmt.Errorf("a stored JSON text: %w", err)
		}
		out = append(out, tracker.Issue{
			Identifier: row.Identifier, Description: row.Description,
			Project: row.Project,
		})
	}
	return out, rows.Err()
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
		Projects:       &fakeProjects{},
		TrackerService: "Linear",
		Home:           home, Version: testVersion, Program: program,
		Issues:       sqlOpenIssues{home: home},
		PullRequests: forge.NewPullRequestsQuery(s),
		Progress: polling.NewProgressQuery("Linear", wl, s),
		Followed: wl,
		Store:    s,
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

// write writes text to the file name in home.
func write(t *testing.T, home, name, text string) {
	t.Helper()
	err := os.WriteFile(filepath.Join(home, name), []byte(text), 0o600)
	if err != nil {
		t.Fatal(err)
	}
}

// TestShowStartsOnce checks that Show starts the service when none runs, leaves
// one of its version running, and replaces one of another version.
func TestShowStartsOnce(t *testing.T) {
	home := t.TempDir()
	seedFollowed(t, home, defaultFollow)
	run(t, home,
		`insert into issues values ('a', 'SPA-1', 'p', '', `+
			`'{"id":"a","identifier":"SPA-1","project":{"id":"p"}}')`)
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

// TestAddAsksForProjectsOnly checks that Add asks the tracker for projects and
// for nothing else, and writes what zk follows.
func TestAddAsksForProjectsOnly(t *testing.T) {
	home := t.TempDir()
	// A broken issue of the project is the service's to find.
	run(t, home, broken("p"))
	f, _ := flow(t, home)
	projects := &fakeProjects{
		all: []tracker.Project{{ID: "p", Name: "one"}},
	}
	f.projects = projects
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
	if projects.calls != 1 {
		t.Error("calls:", projects.calls)
	}
}

// TestProjectErrorService checks that Add passes a parsed Repository to
// Linking and uses TrackerService in ProjectError messages.
func TestProjectErrorService(t *testing.T) {
	home := t.TempDir()
	f, _ := flow(t, home)
	f.trackerService = "Custom"
	projects := &fakeProjects{
		all: []tracker.Project{{ID: "p", Name: "alpha"}},
	}
	f.projects = projects
	repoDir := newRepo(t)
	_, err := f.Add(t.Context(), repoDir, []string{"missing"})
	wantNamed := `Custom has no project named "missing"; Custom's projects ` +
		"are:\n  alpha"
	if err == nil || err.Error() != wantNamed {
		t.Errorf("named err = %q, want %q", err, wantNamed)
	}
	_, err = f.Add(t.Context(), repoDir, nil)
	wantFound := "no issue in a project links a pull request of o/r: name " +
		"the project with --project; Custom's projects are:\n  alpha"
	if err == nil || err.Error() != wantFound {
		t.Errorf("found err = %q, want %q", err, wantFound)
	}
	if projects.lastRepo.String() != "o/r" {
		t.Errorf("lastRepo = %q, want o/r", projects.lastRepo.String())
	}
}

// TestShowProjectsReviewLines checks that Show populates ReviewLines on View
// from stored review decisions and hides stale ones on head change.
func TestShowProjectsReviewLines(t *testing.T) {
	home := t.TempDir()
	seedFollowed(t, home, defaultFollow)
	s := opened(t, home)
	// GitHub has o/r's open #1 at head h1, which a poll keeps.
	hub, url := testutil.ServeFakeGitHub(t)
	hub.Put("o/r", testutil.GitHubPullRequest{
		Number: 1, Title: "feat[SPA-0]: ok", Head: "h1",
	})
	now := time.Now().UTC().Round(0)
	failure, err := forge.NewPollCommand(url, s).Run(t.Context(),
		forge.Poll{Repositories: []string{"o/r"}, Asked: now})
	if err == nil && failure != nil {
		err = errors.New(failure.Reason)
	}
	if err == nil {
		err = keepRecord(t.Context(), home, "github",
			record{Asked: now, Responded: now})
	}
	if err != nil {
		t.Fatal(err)
	}
	err = s.KeepReviews(t.Context(), map[string]store.ReviewDecision{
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
	view, err := f.Show(t.Context())
	if err != nil || len(view.ReviewLines["o/r#1"]) != 1 ||
		view.ReviewLines["o/r#1"][0].Reason != "waiting to start" {
		t.Fatalf("Show ReviewLines = %+v, err = %v", view.ReviewLines, err)
	}
}
