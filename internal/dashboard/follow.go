package dashboard

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/follow"
	"github.com/spacelions/zhongkui/internal/forge"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/sharedkernel"
	"github.com/spacelions/zhongkui/internal/tracker"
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
	Service  string
	Reason   string
	Projects []string
}

// Error gives the reason, and then a line for each project.
func (e *ProjectError) Error() string {
	return e.Reason + "; " + e.Service + "'s projects are:\n  " +
		strings.Join(e.Projects, "\n  ")
}

// Add makes zk follow the repository of folder together with the projects
// that names names, whatever their case, or else the one that most of the
// issues are in that link its pull requests. They replace the repository's
// projects. It asks the tracker for the projects only; the service then polls
// what is followed.
func (f Flow) Add(
	ctx context.Context, folder string, names []string,
) (added Added, err error) {
	repo, err := repositoryOf(ctx, folder)
	if err != nil {
		return Added{}, err
	}
	s := f.store
	if err := s.Open(ctx); err != nil {
		return Added{}, err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	added, err = f.choose(ctx, repo, names)
	if err != nil {
		return Added{}, err
	}
	projects := make([]follow.Project, 0, len(added.Following))
	for _, item := range added.Following {
		projects = append(projects, follow.Project{
			ID: item.Project, Name: item.Name,
		})
	}
	return added, f.followed.Follow(ctx, repo, projects)
}

// Remove ends following the repository of folder, and returns the repository.
// What the database has on its issues stays.
func (f Flow) Remove(
	ctx context.Context, folder string,
) (repository string, err error) {
	repo, err := repositoryOf(ctx, folder)
	if err != nil {
		return "", err
	}
	s := f.store
	if err := s.Open(ctx); err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, s.Close()) }()
	return repo.String(), f.followed.Unfollow(ctx, repo)
}

// repositoryOf returns the validated repository on the forge, as owner/name,
// of the remote origin of the repository that folder is in.
func repositoryOf(
	ctx context.Context, folder string,
) (sharedkernel.Repository, error) {
	address, err := git.Repo{Dir: folder}.Origin(ctx)
	if err != nil {
		return sharedkernel.Repository{}, err
	}
	raw, err := forge.RepositoryOf(address)
	if err != nil {
		return sharedkernel.Repository{}, err
	}
	repo, err := sharedkernel.ParseRepository(raw)
	if err != nil {
		return sharedkernel.Repository{},
			fmt.Errorf("followed repository %q: %w", raw, err)
	}
	return repo, nil
}

// choose returns the projects that zk is to follow with repo.
func (f Flow) choose(
	ctx context.Context, repo sharedkernel.Repository, names []string,
) (Added, error) {
	if len(names) > 0 {
		return f.named(ctx, repo, names)
	}
	return f.found(ctx, repo)
}

// named returns the projects with these names, whatever their case, each once.
func (f Flow) named(
	ctx context.Context, repo sharedkernel.Repository, names []string,
) (Added, error) {
	all, err := f.projects.All(ctx)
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
					Repository: repo.String(), Project: p.ID, Name: p.Name,
				})
			}
		}
		if !known {
			return Added{}, f.unknown(
				fmt.Sprintf("%s has no project named %q", f.trackerService, name),
				all,
			)
		}
	}
	return added, nil
}

// found returns the project that most of the issues are in that link a pull
// request of repo; of two with as many, the first by name.
func (f Flow) found(
	ctx context.Context, repo sharedkernel.Repository,
) (Added, error) {
	repository := repo.String()
	linking, err := f.projects.Linking(ctx, repo)
	if err != nil {
		return Added{}, err
	}
	count := map[tracker.Project]int{}
	for _, p := range linking {
		if p.ID != "" {
			count[p]++
		}
	}
	if len(count) == 0 {
		all, err := f.projects.All(ctx)
		if err != nil {
			return Added{}, err
		}
		return Added{}, f.unknown("no issue in a project links a pull request "+
			"of "+repository+": name the project with --project", all)
	}
	most := slices.MaxFunc(slices.Collect(maps.Keys(count)),
		func(a, b tracker.Project) int {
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
func (f Flow) unknown(reason string, all []tracker.Project) error {
	names := make([]string, 0, len(all))
	for _, p := range all {
		names = append(names, p.Name)
	}
	slices.Sort(names)
	return &ProjectError{
		Service: f.trackerService, Reason: reason, Projects: names,
	}
}

func repositoryNames(repos []sharedkernel.Repository) []string {
	names := make([]string, 0, len(repos))
	for _, repo := range repos {
		names = append(names, repo.String())
	}
	return names
}
