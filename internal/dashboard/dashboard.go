// Package dashboard is the flow behind zk dashboard: it changes what zk
// follows, through internal/follow, sees that zk's background service
// runs, and returns what zk follows and what zk's database, internal/store,
// holds. The service, internal/daemon, is what asks the tracker and the
// forge and keeps their answers; this flow reads them.
//
// zk follows a repository on the forge together with projects of the tracker.
// The issues shown are those of the followed projects that are open as the
// tracker's IssuesQuery.Open reads them. A pull request is open when its
// state is open and its repository is followed.
//
// Show first sees that a service of this version of zk runs, and has
// internal/launchd start one when none does: the one that runs is the one that
// the service's lock and its row in the database both name. It then waits until
// that service has polled both the tracker and the forge for all that zk
// follows now, whether they responded or not. When one gave no response, Show
// hands back what is stored and why. A redirect is different: the clients
// follow none, and Show returns it as an error. With nothing to follow it
// starts nothing.
//
// Only Add asks an outside service, the tracker, for the projects to follow,
// through the ProjectsQuery it is handed, which gets the key itself; the key
// is never stored.
package dashboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/launchd"
	"github.com/spacelions/zhongkui/internal/polling"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
)

const (
	// firstPolls is how long Show waits for the service's first polls.
	firstPolls = 2 * time.Minute
	// readInterval is how often it reads the database meanwhile.
	readInterval = 50 * time.Millisecond
)

// ErrNothingAdded means that zk follows no project.
var ErrNothingAdded = errors.New(
	"no projects added: type zk dashboard add in a repository's folder",
)

// Watchlist reads and changes what zk follows.
type Watchlist interface {
	Now(ctx context.Context) (follow.List, error)
	Follow(
		ctx context.Context, repository sharedkernel.Repository,
		projects []follow.Project,
	) error
	Unfollow(ctx context.Context, repository sharedkernel.Repository) error
}

// PullRequestLister reads open pull requests from the forge.
type PullRequestLister interface {
	Open(
		ctx context.Context, repositories []string,
	) ([]forge.PullRequest, error)
}

// RemoteParser extracts a repository name from a git remote address.
type RemoteParser interface {
	RepositoryOf(address string) (string, error)
}

// Flow runs zk dashboard. Use New; the zero value can do nothing.
type Flow struct {
	projects     tracker.ProjectsQuery
	issues       tracker.IssuesQuery
	pullRequests PullRequestLister
	remotes      RemoteParser
	progress     polling.ProgressQuery
	followed     Watchlist
	store        store.Store
	// home is the value of HOME.
	home    string
	version string
	program string
}

// Options is what New makes a Flow of.
type Options struct {
	// Projects asks the tracker for the projects to follow.
	Projects tracker.ProjectsQuery
	// Home is the value of HOME, below which the database is.
	Home string
	// Version is that of this zk, which the service must have too, and
	// Program the path of the zk to run it, which must not be empty.
	Version string
	Program string
	// Issues reads the issues that the tracker keeps, PullRequests reads the
	// open pull requests that the forge keeps, and Remotes parses git remote
	// addresses for the forge.
	Issues       tracker.IssuesQuery
	PullRequests PullRequestLister
	Remotes      RemoteParser
	// Progress reads how far the background service's polls have come.
	Progress polling.ProgressQuery
	// Followed reads and changes what zk follows.
	Followed Watchlist
	// Store is zk's database, which Show, Add and Remove open and close.
	Store store.Store
}

// New returns a flow that works as o says.
func New(o Options) Flow {
	return Flow{
		projects: o.Projects, issues: o.Issues, pullRequests: o.PullRequests,
		remotes: o.Remotes, progress: o.Progress, followed: o.Followed,
		store: o.Store, home: o.Home, version: o.Version, program: o.Program,
	}
}

// Followed is a repository that zk follows, with one project of the tracker.
type Followed struct {
	Repository string
	// Project is the tracker's ID of the project, and Name its name.
	Project string
	Name    string
}

// PullRequest is a pull request as the forge answered it.
type PullRequest = forge.PullRequest

// Outage is an outside service whose last poll got no response.
type Outage = polling.Outage

// View is what zk dashboard shows. Its issues come with the latest status
// change first, and its pull requests with the latest update first.
type View struct {
	store.State
	// Following is all that zk follows, in the order of the repositories.
	Following []Followed
	// Issues are the open ones of the followed projects.
	Issues []tracker.Issue
	// PullRequests are the open ones of the followed repositories.
	PullRequests []PullRequest
	// ReviewLines are the current review display lines by pull request key.
	ReviewLines map[string][]ReviewLine
	// Outages are the services whose last poll got no response, the tracker
	// first.
	Outages []Outage
}

// Show sees that the service runs, waits for its first polls, and returns what
// the database then holds. When zk follows nothing, it returns
// ErrNothingAdded, and when the last poll of the tracker or the forge met a
// redirect, that is an error too.
func (f Flow) Show(ctx context.Context) (view View, err error) {
	s := f.store
	if err := s.Open(ctx); err != nil {
		return View{}, err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	followed, err := f.followed.Now(ctx)
	if err != nil {
		return View{}, err
	}
	if len(followed) == 0 {
		return View{}, ErrNothingAdded
	}
	if err := f.serve(ctx, s); err != nil {
		return View{}, err
	}
	view, err = f.shown(ctx, s)
	return view, cmp.Or(err, redirected(view.Outages))
}

// redirected returns the reason of the first outage that is a redirect,
// which stops zk, or nil.
func redirected(outages []Outage) error {
	for _, o := range outages {
		if o.Redirected {
			return errors.New(o.Reason)
		}
	}
	return nil
}

// Stop stops the service, so that it stays stopped.
func (f Flow) Stop(ctx context.Context) error {
	return launchd.Stop(ctx, f.home)
}

// serve starts the service when none of this version runs, and waits until the
// one that runs has polled what zk follows.
func (f Flow) serve(ctx context.Context, s store.Store) error {
	running, _, err := f.service(ctx, s)
	if err == nil && !running {
		err = f.start(ctx)
	}
	if err != nil {
		return err
	}
	deadline := time.Now().Add(firstPolls)
	for {
		running, polled, err := f.service(ctx, s)
		if err != nil || running && polled {
			return err
		}
		if !time.Now().Before(deadline) {
			return fmt.Errorf("zk's background service gave no first response "+
				"within %v; see %s", firstPolls, store.LogFile(f.home))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(readInterval):
		}
	}
}

// start has launchd run this zk as the service.
func (f Flow) start(ctx context.Context) error {
	if f.program == "" {
		return errors.New("cannot start zk's background service: the path " +
			"of the zk to run is empty")
	}
	return launchd.Start(ctx, launchd.Agent{
		Home: f.home, Program: f.program, Log: store.LogFile(f.home),
	})
}

// service reports whether a service of this version runs, and whether it has
// polled both outside services for all that zk follows. It reads the
// service and its lock before the polls, so a newer service is never paired
// with an older one's polls.
func (f Flow) service(
	ctx context.Context, s store.Store,
) (running, polled bool, err error) {
	state, stateErr := store.ReadState(ctx, s)
	holder, holderErr := store.ServiceHolder(f.home)
	running = holder != 0 && holder == state.Service.PID &&
		state.Service.Version == f.version
	progress, progressErr := f.progress.Now(ctx)
	return running, progress.Polled,
		errors.Join(stateErr, holderErr, progressErr)
}

// shown reads what Show returns: what zk follows, then the state from s,
// then the issues and the pull requests from their owners.
func (f Flow) shown(ctx context.Context, s store.Store) (View, error) {
	followed, followedErr := f.followed.Now(ctx)
	state, err := store.ReadState(ctx, s)
	progress, progressErr := f.progress.Now(ctx)
	issues, issuesErr := f.issues.Open(ctx, followed.Projects())
	pullRequests, pullErr := f.pullRequests.Open(
		ctx, repositoryNames(followed.Repositories()),
	)
	slices.SortFunc(issues, func(a, b tracker.Issue) int {
		return cmp.Or(
			b.Since().Compare(a.Since()),
			cmp.Compare(a.Identifier, b.Identifier),
		)
	})
	slices.SortFunc(pullRequests, func(a, b PullRequest) int {
		return cmp.Or(
			b.UpdatedAt.Compare(a.UpdatedAt),
			cmp.Compare(
				a.Repository, b.Repository,
			),
			cmp.Compare(a.Number, b.Number),
		)
	})
	var viewFollowing []Followed
	for _, entry := range followed {
		viewFollowing = append(viewFollowing, Followed{
			Repository: entry.Repository.String(),
			Project:    entry.Project,
			Name:       entry.Name,
		})
	}
	return View{
		State: state, Following: viewFollowing, Issues: issues,
		PullRequests: pullRequests,
		ReviewLines: projectReviewLines(
			time.Now().UTC().Round(0), state.Reviews, pullRequests, issues,
		),
		Outages: progress.Outages,
	}, errors.Join(followedErr, err, progressErr, issuesErr, pullErr)
}

func repositoryNames(repos []sharedkernel.Repository) []string {
	names := make([]string, 0, len(repos))
	for _, repo := range repos {
		names = append(names, repo.String())
	}
	return names
}
