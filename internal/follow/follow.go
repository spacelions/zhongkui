// Package follow defines zk's storage-free domain model for what zk follows:
// each repository on the forge that zk follows, together with its projects of
// the tracker.
//
// Each Followed entry is identified by its repository, compared without
// regard to letter case while preserving its display spelling. Within it, each
// project is identified by its tracker project ID, compared exactly, letter
// case included. Package internal/follow/sqlite enforces these guarantees
// against the real table schema, proved by its tests:
//
//   - zk follows each repository at most once, ignoring letter case;
//   - saving a Followed entry atomically replaces the whole set of projects
//     for that repository, matching case-insensitively and updating its
//     display spelling;
//   - deleting removes the repository ignoring letter case;
//   - loading returns the canonical List (repositories ordered by
//     sharedkernel.Repository.Compare and each repository's projects ordered
//     by name, then by ID) and fails closed with an error if any stored row
//     is malformed or violates these invariants.
//
// A caller takes a function value, such as one of type
// func(context.Context) (List, error), when it needs a single operation, and
// declares its own narrow interface when it needs two or more; cmd/zk/main.go
// wires internal/follow/sqlite directly into callers.
package follow

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

var (
	// ErrProject reports an empty or blank tracker project ID or name.
	ErrProject = errors.New("invalid project")
	// ErrFollowed reports an invalid followed repository or list invariant violation.
	ErrFollowed = errors.New("invalid followed repository")
	// ErrNoRepository reports the zero repository where a followed one is
	// required. It wraps sharedkernel.ErrRepository.
	ErrNoRepository = fmt.Errorf(`followed repository "": %w`,
		sharedkernel.ErrRepository)
)

// ParseRepository validates raw as a repository name using sharedkernel,
// escaping unsafe characters and preserving sharedkernel.ErrRepository.
func ParseRepository(raw string) (sharedkernel.Repository, error) {
	repo, err := sharedkernel.ParseRepository(raw)
	if err != nil {
		return sharedkernel.Repository{},
			fmt.Errorf("followed repository %q: %w", raw, err)
	}
	return repo, nil
}

// Project is a validated tracker project associated with a followed repository.
type Project struct {
	id   string
	name string
}

// NewProject validates id and name as non-blank strings and returns a Project
// preserving their exact characters.
func NewProject(id, name string) (Project, error) {
	if strings.TrimSpace(id) == "" {
		return Project{}, fmt.Errorf("%w: empty project ID", ErrProject)
	}
	if strings.TrimSpace(name) == "" {
		return Project{}, fmt.Errorf("%w: empty project name", ErrProject)
	}
	return Project{id: id, name: name}, nil
}

// ID returns the tracker's ID for the project.
func (p Project) ID() string { return p.id }

// Name returns the project's name.
func (p Project) Name() string { return p.name }

// isZero reports whether p is missing its ID or name.
func (p Project) isZero() bool { return p.id == "" || p.name == "" }

// compare orders p and other by name, then by ID.
func (p Project) compare(other Project) int {
	return cmp.Or(cmp.Compare(p.name, other.name), cmp.Compare(p.id, other.id))
}

// Followed is one followed repository together with its non-empty,
// deduplicated, canonically ordered tracker projects. Its identity is its
// repository, compared without regard to letter case.
type Followed struct {
	repository sharedkernel.Repository
	projects   []Project
}

// NewFollowed validates repository and projects, defensively clones projects,
// and sorts them by name then ID.
func NewFollowed(
	repository sharedkernel.Repository, projects []Project,
) (Followed, error) {
	if repository.IsZero() {
		return Followed{}, ErrNoRepository
	}
	if len(projects) == 0 {
		return Followed{},
			fmt.Errorf("%w: at least one project required", ErrFollowed)
	}
	seen := make(map[string]bool, len(projects))
	for _, p := range projects {
		if p.isZero() {
			return Followed{}, fmt.Errorf("%w: empty project", ErrProject)
		}
		if seen[p.id] {
			return Followed{},
				fmt.Errorf("%w: duplicate project ID %q", ErrFollowed, p.id)
		}
		seen[p.id] = true
	}
	cloned := slices.Clone(projects)
	slices.SortFunc(cloned, func(a, b Project) int {
		return a.compare(b)
	})
	return Followed{repository: repository, projects: cloned}, nil
}

// Repository returns the followed repository.
func (f Followed) Repository() sharedkernel.Repository { return f.repository }

// Projects returns a defensive copy of f's canonically ordered projects.
func (f Followed) Projects() []Project { return slices.Clone(f.projects) }

// IsZero reports whether f has no repository or no projects.
func (f Followed) IsZero() bool {
	return f.repository.IsZero() || len(f.projects) == 0
}

// List is all followed repositories, deduplicated case-insensitively and
// sorted deterministically by Repository.Compare. Its zero value is an empty
// list.
type List struct {
	items []Followed
}

// NewList validates items, rejects zero entries and case-insensitive duplicate
// repositories, clones the slice, and sorts it canonically.
func NewList(items []Followed) (List, error) {
	if len(items) == 0 {
		return List{}, nil
	}
	seen := make(map[string]bool, len(items))
	for _, item := range items {
		if item.IsZero() {
			return List{}, fmt.Errorf("%w: empty entry", ErrFollowed)
		}
		key := item.repository.Key()
		if seen[key] {
			return List{}, fmt.Errorf(
				"%w: duplicate repository %q", ErrFollowed, item.repository.String(),
			)
		}
		seen[key] = true
	}
	cloned := slices.Clone(items)
	slices.SortFunc(cloned, func(a, b Followed) int {
		return a.repository.Compare(b.repository)
	})
	return List{items: cloned}, nil
}

// Empty reports whether l follows no repositories.
func (l List) Empty() bool { return len(l.items) == 0 }

// All returns a defensive copy of l's canonically ordered followed entries.
func (l List) All() []Followed {
	return slices.Clone(l.items)
}

// ProjectIDs returns the IDs of all followed projects, each once, sorted.
func (l List) ProjectIDs() []string {
	if l.Empty() {
		return nil
	}
	var ids []string
	for _, item := range l.items {
		for _, p := range item.projects {
			ids = append(ids, p.id)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// Repositories returns the followed repositories in canonical order, or nil
// when l is empty.
func (l List) Repositories() []sharedkernel.Repository {
	if l.Empty() {
		return nil
	}
	repos := make([]sharedkernel.Repository, 0, len(l.items))
	for _, item := range l.items {
		repos = append(repos, item.repository)
	}
	return repos
}

// Follows reports whether zk follows repository, whatever its case. An
// invalid repository name is never followed.
func (l List) Follows(repository string) bool {
	target, err := sharedkernel.ParseRepository(repository)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(l.items, func(item Followed) bool {
		return item.repository.Equal(target)
	})
}
