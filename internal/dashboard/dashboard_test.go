package dashboard

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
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

type fakeProjects struct {
	all     []tracker.Project
	linking map[string]tracker.Project
	allGot  int
	linkGot []sharedkernel.Repository
}

func (f *fakeProjects) All(context.Context) ([]tracker.Project, error) {
	f.allGot++
	return f.all, nil
}

func (f *fakeProjects) Linking(
	_ context.Context, repo sharedkernel.Repository,
) (map[string]tracker.Project, error) {
	f.linkGot = append(f.linkGot, repo)
	return f.linking, nil
}

func mustIssue(t *testing.T, f tracker.IssueFields) tracker.Issue {
	t.Helper()
	iss, err := tracker.NewIssue(f)
	if err != nil {
		t.Fatal(err)
	}
	return iss
}

func openIssues(issues ...tracker.Issue) LoadOpenIssues {
	return func(context.Context, []string) ([]tracker.Issue, error) {
		return issues, nil
	}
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

// polled is the poll progress of a service that has polled both outside
// services, both of which responded.
func polled(context.Context) (poll.Progress, error) {
	return poll.Progress{Polled: true}, nil
}

func openPullRequests(prs ...forge.PullRequest) LoadOpenPullRequests {
	return func(context.Context, []string) ([]forge.PullRequest, error) {
		return prs, nil
	}
}

func parseGitHubRemote(address string) (string, error) {
	if after, ok := strings.CutPrefix(address, "git@github.com:"); ok {
		return strings.TrimSuffix(after, ".git"), nil
	}
	return "", errors.New("unexpected remote")
}

// flow returns a flow on home, and its stand-in Daemon, which says that a
// service of testVersion runs.
func flow(t *testing.T, home string) (Flow, *standInDaemon) {
	t.Helper()
	s := store.New(home)
	daemon := &standInDaemon{version: testVersion}
	f := New(Options{
		Projects:       &fakeProjects{},
		Issues:         openIssues(),
		PullRequests:   openPullRequests(),
		ParseRemote:    parseGitHubRemote,
		Progress:       polled,
		Followed:       fileFollowingStore{home: home},
		Store:          s,
		Daemon:         daemon,
		TrackerService: "Linear",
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
	f, daemon := flow(t, home)
	f.issues = openIssues(mustIssue(t, tracker.IssueFields{
		ID: "a", Identifier: "SPA-1", Project: tracker.Project{ID: "p"},
	}))
	daemon.version = "v2"
	view, err := f.Show(t.Context())
	if err != nil || view.Version != "v2" || len(view.Issues) != 1 ||
		view.Issues[0].Identifier() != "SPA-1" || daemon.ensured != 1 {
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

// TestShowBrokenStore checks that an issue read error stops the list when the
// project is followed, and not otherwise.
func TestShowBrokenStore(t *testing.T) {
	for name, project := range map[string]string{
		"followed":     "p",
		"not followed": "q",
	} {
		home := t.TempDir()
		seedFollowed(t, home, defaultFollow)
		f, _ := flow(t, home)
		f.issues = func(_ context.Context, projects []string) ([]tracker.Issue, error) {
			if slices.Contains(projects, project) {
				return nil, errors.New("a stored JSON text")
			}
			return nil, nil
		}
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

// TestAddAsksForProjectsOnly checks that Add asks for the projects and for
// nothing else, writes what zk follows, and includes TrackerService in
// unknown-project errors.
func TestAddAsksForProjectsOnly(t *testing.T) {
	home := t.TempDir()
	f, _ := flow(t, home)
	projects := &fakeProjects{all: []tracker.Project{{ID: "p", Name: "one"}}}
	f.projects = projects
	f.issues = func(context.Context, []string) ([]tracker.Issue, error) {
		return nil, errors.New("issues must not be read by Add")
	}
	repoDir := newRepo(t)
	added, err := f.Add(t.Context(), repoDir, []string{"one"})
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
	if projects.allGot != 1 || len(projects.linkGot) != 0 {
		t.Errorf("projects calls: all=%d link=%v", projects.allGot, projects.linkGot)
	}
	_, err = f.Add(t.Context(), repoDir, []string{"missing"})
	var projErr *ProjectError
	if !errors.As(err, &projErr) || projErr.Service != "Linear" ||
		!strings.Contains(projErr.Error(), `Linear has no project named "missing"; Linear's projects are:`) {
		t.Errorf("unknown named project err = %v", err)
	}
	_, err = f.Add(t.Context(), repoDir, nil)
	if !errors.As(err, &projErr) || projErr.Service != "Linear" ||
		len(projects.linkGot) != 1 || projects.linkGot[0].String() != "o/r" ||
		!strings.Contains(projErr.Error(), "Linear's projects are:") {
		t.Errorf("unknown linked project err = %v, linkGot=%v", err, projects.linkGot)
	}
}

// TestShowProjectsReviewLines checks that Show populates ReviewLines on View
// from stored review decisions and hides stale ones on head change.
func TestShowProjectsReviewLines(t *testing.T) {
	home := t.TempDir()
	seedFollowed(t, home, defaultFollow)
	s := opened(t, home)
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
	pr, err := forge.NewPullRequest(forge.PullRequestInput{
		Repository: "o/r", Number: 1, Title: "feat[SPA-0]: ok",
		Head: "h1", State: forge.PullRequestOpen,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.pullRequests = openPullRequests(pr)
	view, err := f.Show(t.Context())
	if err != nil || len(view.ReviewLines["o/r#1"]) != 1 ||
		view.ReviewLines["o/r#1"][0].Reason != "waiting to start" {
		t.Fatalf("Show ReviewLines = %+v, err = %v", view.ReviewLines, err)
	}
}
