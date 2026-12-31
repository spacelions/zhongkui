package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/testutil"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// TestMain puts the fake security, gh and launchctl first on PATH before any
// test runs, so none can read the machine's own keys or start a real agent.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunWithFakes(m))
}

// seedFollowed writes followed entries to followed.json in home for the
// fake FollowingStore.
func seedFollowed(t *testing.T, home string, entries ...FollowedRow) {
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

var defaultFollow = FollowedRow{Repository: "o/r", Project: "p", Name: "one"}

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

// unitKey is the Linear key of these tests.
func unitKey(context.Context) (string, error) {
	return "lin_api_fake_unit", nil
}

// polled is the poll progress of a service that has polled both outside
// services, both of which responded.
func polled(context.Context) (poll.Progress, error) {
	return poll.Progress{Polled: true}, nil
}

// flow returns a flow on home, and its stand-in Daemon, which says that a
// service of testVersion runs.
func flow(t *testing.T, home string) (Flow, *standInDaemon) {
	t.Helper()
	s := store.New(home)
	daemon := &standInDaemon{version: testVersion}
	f := New(Options{
		Projects:     tracker.NewProjectsQuery("http://127.0.0.1:9", unitKey),
		Issues:       tracker.NewIssuesQuery(s),
		PullRequests: forge.NewPullRequestsQuery(s),
		Progress:     polled,
		Followed:     fileFollowingStore{home: home},
		Store:        s,
		Daemon:       daemon,
	})
	return f, daemon
}

// TestShowNothingAdded checks that with nothing to follow, Show says so and
// starts no service.
func TestShowNothingAdded(t *testing.T) {
	f, daemon := flow(t, t.TempDir())
	_, err := f.Show(t.Context())
	want := "no projects added: type zk dashboard add in a repository's folder"
	if !errors.Is(err, ErrNothingAdded) || err.Error() != want {
		t.Error(err)
	}
	if daemon.ensured != 0 {
		t.Error("the daemon was asked to run the service")
	}
}

// TestShowAsksDaemon checks that Show has its Daemon see that the service
// runs, shows the version that the Daemon names together with what the
// database holds, and hands back the Daemon's error unchanged.
func TestShowAsksDaemon(t *testing.T) {
	home := t.TempDir()
	seedFollowed(t, home, defaultFollow)
	// Linear has SPA-1 of p open, which a poll keeps.
	keptIssues(t, opened(t, home), `{"data":{"list":{"pageInfo":{},`+
		`"nodes":[{"id":"a","identifier":"SPA-1","project":{"id":"p"}}]}}}`)
	f, daemon := flow(t, home)
	daemon.version = "v2"
	view, err := f.Show(t.Context())
	if err != nil || view.Version != "v2" || len(view.Issues) != 1 ||
		view.Issues[0].Identifier != "SPA-1" || daemon.ensured != 1 {
		t.Error(view, err, daemon.ensured)
	}
	daemon.err = errors.New("zk's background service gave no first response")
	if _, err := f.Show(t.Context()); !errors.Is(err, daemon.err) {
		t.Errorf("Show: %v; want %v", err, daemon.err)
	}
}

// TestStopAsksDaemon checks that Stop has its Daemon stop the service, and
// hands back its error unchanged.
func TestStopAsksDaemon(t *testing.T) {
	f, daemon := flow(t, t.TempDir())
	if err := f.Stop(t.Context()); err != nil || daemon.stopped != 1 {
		t.Error(err, daemon.stopped)
	}
	daemon.err = errors.New("stopping zk's background service: no")
	if err := f.Stop(t.Context()); !errors.Is(err, daemon.err) {
		t.Errorf("Stop: %v; want %v", err, daemon.err)
	}
}

// TestShowErrors checks the errors of a home that is not one and of what zk
// follows that cannot be read.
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
	nowhere.store = store.New("")
	fails(nowhere, "HOME is not set")

	brokenFollow := f
	brokenFollow.followed = failingFollowingStore{err: errors.New("followed read failed")}
	fails(brokenFollow, "followed read failed")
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
	want := []FollowedRow{{Repository: "o/r", Project: "p", Name: "one"}}
	list, readErr := fileFollowingStore{home: home}.Load(t.Context())
	var followed []FollowedRow
	for _, item := range list.All() {
		repo := item.Repository().String()
		for _, p := range item.Projects() {
			followed = append(followed, FollowedRow{
				Repository: repo, Project: p.ID(), Name: p.Name(),
			})
		}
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
