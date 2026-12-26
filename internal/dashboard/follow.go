package dashboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/linear"
	"github.com/spacelions/zhongkui/internal/store"
)

// Added is what Add made zk follow.
type Added struct {
	// Following is the repository with each of its projects.
	Following []Followed
	// When zk found the project itself, Linking is how many issues link a
	// pull request of the repository, and InProject how many of them are in
	// the project. Both are 0 when the projects were named.
	Linking   int
	InProject int
}

// ProjectError says why Add could not tell which projects to follow, and
// lists those there are.
type ProjectError struct {
	Reason   string
	Projects []string
}

// Error gives the reason, and then a line for each project.
func (e *ProjectError) Error() string {
	return e.Reason + "; Linear's projects are:\n  " +
		strings.Join(e.Projects, "\n  ")
}

// Add makes zk follow the repository of folder together with the projects
// that names names, whatever their case, or else the one that most of the
// issues are in that link its pull requests. They replace the repository's
// projects. It then asks Linear for the open issues and GitHub for the open
// pull requests of all that zk follows, and writes all of it at once: when one
// of the two gives no answer, nothing changes.
func (f Flow) Add(
	ctx context.Context, folder string, names []string,
) (added Added, err error) {
	repository, err := repositoryOf(ctx, folder)
	if err != nil {
		return Added{}, err
	}
	s, err := store.Open(ctx, f.home)
	if err != nil {
		return Added{}, err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	before, err := store.ReadView[linear.Issue](ctx, s)
	if err != nil {
		return Added{}, err
	}
	key, err := f.key(ctx)
	if err != nil {
		return Added{}, err
	}
	added, err = f.choose(ctx, key, repository, names)
	if err != nil {
		return Added{}, err
	}
	all := slices.DeleteFunc(before.Following, func(o Followed) bool {
		return strings.EqualFold(o.Repository, repository)
	})
	all = append(all, added.Following...)
	issues, pullRequests, err := f.askBoth(ctx, s, key, all)
	if err != nil {
		return Added{}, err
	}
	return added, s.Follow(ctx, repository, added.Following,
		store.IssueAnswer(issues.rows, issues.at),
		store.PullRequestAnswer(pullRequests.rows, pullRequests.at),
	)
}

// askBoth asks Linear and GitHub, at the same time, about everything in
// following, of which s holds some already. When either gives no answer, that
// is an error, and a redirect from either is the one returned.
func (f Flow) askBoth(
	ctx context.Context, s store.Store, key string, following []Followed,
) (
	issues answer[store.Issue], pullRequests answer[store.PullRequest], err error,
) {
	asked, names := projects(following), repositories(following)
	stored, err := store.ReadOpenIssues[linear.Issue](ctx, s, asked)
	if err != nil {
		return issues, pullRequests, err
	}
	open, err := store.ReadOpenPullRequests[PullRequest](ctx, s, names)
	if err != nil {
		return issues, pullRequests, err
	}
	atOnce(func() {
		issues = toWrite(f.ask(ctx, key, asked, stored))
	}, func() {
		pullRequests = f.lookGitHub(ctx, names, open)
	})
	return issues, pullRequests, cmp.Or(
		redirected(issues.failure, pullRequests.failure),
		issues.failure, pullRequests.failure,
	)
}

// Remove ends following the repository of folder, and returns the repository.
// What the database has on its issues stays.
func (f Flow) Remove(
	ctx context.Context, folder string,
) (repository string, err error) {
	repository, err = repositoryOf(ctx, folder)
	if err != nil {
		return "", err
	}
	s, err := store.Open(ctx, f.home)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	return repository, s.Unfollow(ctx, repository)
}

// repositoryOf returns the repository on GitHub, as owner/name, of the remote
// origin of the repository that folder is in.
func repositoryOf(ctx context.Context, folder string) (string, error) {
	address, err := git.Repo{Dir: folder}.Origin(ctx)
	if err != nil {
		return "", err
	}
	return github.RepositoryOf(address)
}

// choose returns the projects that zk is to follow with repository.
func (f Flow) choose(
	ctx context.Context, key, repository string, names []string,
) (Added, error) {
	if len(names) > 0 {
		return f.named(ctx, key, repository, names)
	}
	return f.found(ctx, key, repository)
}

// named returns the projects with these names, whatever their case, each once.
func (f Flow) named(
	ctx context.Context, key, repository string, names []string,
) (Added, error) {
	all, err := f.linear.Projects(ctx, key)
	if err != nil {
		return Added{}, err
	}
	var added Added
	taken := map[string]bool{}
	for _, name := range names {
		known := false
		for _, p := range all {
			if !strings.EqualFold(p.Name, name) {
				continue
			}
			known = true
			if !taken[p.ID] {
				taken[p.ID] = true
				added.Following = append(added.Following, Followed{
					Repository: repository, Project: p.ID, Name: p.Name,
				})
			}
		}
		if !known {
			return Added{}, unknown(
				fmt.Sprintf("Linear has no project named %q", name), all,
			)
		}
	}
	return added, nil
}

// found returns the project that most of the issues are in that link a pull
// request of repository; of two with as many, the first by name.
func (f Flow) found(
	ctx context.Context, key, repository string,
) (Added, error) {
	linking, err := f.linear.LinkingIssues(ctx, key, repository)
	if err != nil {
		return Added{}, err
	}
	count := map[linear.Project]int{}
	for _, p := range linking {
		if p.ID != "" {
			count[p]++
		}
	}
	if len(count) == 0 {
		all, err := f.linear.Projects(ctx, key)
		if err != nil {
			return Added{}, err
		}
		return Added{}, unknown("no issue in a project links a pull request "+
			"of "+repository+": name the project with --project", all)
	}
	most := slices.MaxFunc(slices.Collect(maps.Keys(count)),
		func(a, b linear.Project) int {
			return cmp.Or(
				cmp.Compare(count[a], count[b]),
				cmp.Compare(b.Name, a.Name),
				cmp.Compare(b.ID, a.ID),
			)
		})
	return Added{
		Following: []Followed{{
			Repository: repository, Project: most.ID, Name: most.Name,
		}},
		Linking:   len(linking),
		InProject: count[most],
	}, nil
}

// unknown is the ProjectError with reason that lists all, by name.
func unknown(reason string, all []linear.Project) error {
	names := make([]string, 0, len(all))
	for _, p := range all {
		names = append(names, p.Name)
	}
	slices.Sort(names)
	return &ProjectError{Reason: reason, Projects: names}
}
