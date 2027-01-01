// Package dashboard is the flow behind zk dashboard: it changes what zk
// follows, through internal/follow, sees that zk's background service
// runs, and returns what zk follows and what zk's database, internal/store,
// holds. The service, internal/daemon, is what asks the tracker and the
// forge and keeps their answers; this flow reads them.
//
// zk follows a repository on the forge together with projects of the tracker.
// The issues shown are those of the followed projects that are open as the
// LoadOpenIssues callback reads them. A pull request is open when its
// state is open and its repository is followed.
//
// Show first asks its Daemon to see that a service of this version of zk runs
// and has polled both the tracker and the forge for all that zk follows now,
// whether they responded or not. When one gave no response, Show hands back
// what is stored and why. A redirect is different: the clients follow none,
// and Show returns it as an error. With nothing to follow it starts nothing.
//
// Only Add asks an outside service, the tracker, for the projects to follow,
// through the Projects interface it is handed, which gets the key itself; the
// key is never stored.
package dashboard

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/poll"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/store"
	"github.com/spacelions/zhongkui/internal/tracker"
)

// ErrNothingAdded means that zk follows no project.
var ErrNothingAdded = errors.New(
	"no projects added: type zk dashboard add in a repository's folder",
)

// FollowingStore loads, saves and deletes what zk follows.
type FollowingStore interface {
	Load(ctx context.Context) (follow.List, error)
	Save(ctx context.Context, item follow.Followed) error
	Delete(ctx context.Context, repository sharedkernel.Repository) error
}

// ReadPollProgress reads how far the background service's polls have come.
type ReadPollProgress func(ctx context.Context) (poll.Progress, error)

// Daemon sees that zk's background service runs, and stops it.
type Daemon interface {
	// EnsureRunning sees that a service of this version of zk runs and has
	// polled what zk follows, and returns its version.
	EnsureRunning(ctx context.Context) (version string, err error)
	// Stop stops the service, so that it stays stopped.
	Stop(ctx context.Context) error
}

// Projects lists tracker projects and finds projects linked to a repository.
type Projects interface {
	All(ctx context.Context) ([]tracker.Project, error)
	Linking(
		ctx context.Context, repository sharedkernel.Repository,
	) (map[string]tracker.Project, error)
}

// LoadOpenIssues reads the open tracker issues of projects.
type LoadOpenIssues func(
	ctx context.Context, projects []string,
) ([]tracker.Issue, error)

// LoadOpenPullRequests reads the open pull requests kept for repositories.
type LoadOpenPullRequests func(
	ctx context.Context, repositories []string,
) ([]forge.PullRequest, error)

// ParseRemote extracts the repository name from a git remote address.
type ParseRemote func(address string) (string, error)

// Flow runs zk dashboard. Use New; the zero value can do nothing.
type Flow struct {
	projects       Projects
	issues         LoadOpenIssues
	pullRequests   LoadOpenPullRequests
	parseRemote    ParseRemote
	progress       ReadPollProgress
	followed       FollowingStore
	store          store.Store
	daemon         Daemon
	trackerService string
}

// Options is what New makes a Flow of.
type Options struct {
	// Projects asks the tracker for the projects to follow.
	Projects Projects
	// Issues reads the open issues kept for the tracker, and PullRequests the
	// pull requests that the forge keeps.
	Issues       LoadOpenIssues
	PullRequests LoadOpenPullRequests
	// ParseRemote parses a git remote address into a repository name.
	ParseRemote ParseRemote
	// Progress reads how far the background service's polls have come.
	Progress ReadPollProgress
	// Followed loads, saves and deletes what zk follows.
	Followed FollowingStore
	// Store is zk's database, which Show, Add and Remove open and close.
	Store store.Store
	// Daemon sees that the background service runs, and stops it.
	Daemon Daemon
	// TrackerService is the tracker's display name for messages.
	TrackerService string
}

// New returns a flow that works as o says.
func New(o Options) Flow {
	return Flow{
		projects: o.Projects, issues: o.Issues, pullRequests: o.PullRequests,
		parseRemote: o.ParseRemote, progress: o.Progress, followed: o.Followed,
		store: o.Store, daemon: o.Daemon, trackerService: o.TrackerService,
	}
}

// FollowedRow is one repository-and-project row rendered by the dashboard.
type FollowedRow struct {
	Repository string
	// Project is the tracker's ID of the project, and Name its name.
	Project string
	Name    string
}

// PullRequest is a pull request as the forge answered it.
type PullRequest = forge.PullRequest

// Outage is an outside service whose last poll got no response.
type Outage = poll.Outage

// View is what zk dashboard shows. Its issues come with the latest status
// change first, and its pull requests with the latest update first.
type View struct {
	// Version is that of the background service that runs.
	Version string
	// Following is all that zk follows, in the order of the repositories.
	Following []FollowedRow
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
	followed, err := f.followed.Load(ctx)
	if err != nil {
		return View{}, err
	}
	if followed.Empty() {
		return View{}, ErrNothingAdded
	}
	version, err := f.daemon.EnsureRunning(ctx)
	if err != nil {
		return View{}, err
	}
	view, err = f.shown(ctx, s)
	view.Version = version
	return view, cmp.Or(err, redirected(view.Outages))
}

// redirected returns the reason of the first outage that is a redirect,
// which stops zk, or nil.
func redirected(outages []Outage) error {
	for _, o := range outages {
		if o.Redirected {
			return errors.New(o.Failure)
		}
	}
	return nil
}

// Stop stops the service, so that it stays stopped.
func (f Flow) Stop(ctx context.Context) error {
	return f.daemon.Stop(ctx)
}

// shown reads what Show returns: what zk follows, then the state from s,
// then the issues and the pull requests from their owners.
func (f Flow) shown(ctx context.Context, s store.Store) (View, error) {
	followed, followedErr := f.followed.Load(ctx)
	state, err := store.ReadState(ctx, s)
	progress, progressErr := f.progress(ctx)
	issues, issuesErr := f.issues(ctx, followed.ProjectIDs())
	pullRequests, pullErr := f.pullRequests(
		ctx, repositoryNames(followed.Repositories()),
	)
	slices.SortFunc(issues, func(a, b tracker.Issue) int {
		return cmp.Or(
			b.Since().Compare(a.Since()),
			cmp.Compare(a.Identifier(), b.Identifier()),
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
	var viewFollowing []FollowedRow
	for _, item := range followed.All() {
		repo := item.Repository().String()
		for _, p := range item.Projects() {
			viewFollowing = append(viewFollowing, FollowedRow{
				Repository: repo, Project: p.ID(), Name: p.Name(),
			})
		}
	}
	return View{
		Following: viewFollowing, Issues: issues,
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
