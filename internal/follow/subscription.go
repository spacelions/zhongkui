// Package follow defines zk's storage-free domain values, Watchlist, and
// repository validation for what zk follows: each repository on the forge that
// zk dashboard add made zk follow, with its projects of the tracker.
//
// Consumers declare their own narrow interfaces for the operations they need,
// and cmd/zk/main.go wires internal/follow/sqlite into follow.New.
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
	// ErrSubscription reports an invalid subscription or list invariant violation.
	ErrSubscription = errors.New("invalid subscription")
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

// IsZero reports whether p is missing its ID or name.
func (p Project) IsZero() bool { return p.id == "" || p.name == "" }

// Compare orders p and other by name, then by ID.
func (p Project) Compare(other Project) int {
	return cmp.Or(cmp.Compare(p.name, other.name), cmp.Compare(p.id, other.id))
}

// Subscription is one followed repository together with its non-empty,
// deduplicated, canonically ordered tracker projects.
type Subscription struct {
	repository sharedkernel.Repository
	projects   []Project
}

// NewSubscription validates repository and projects, defensively clones
// projects, and sorts them by name then ID.
func NewSubscription(
	repository sharedkernel.Repository, projects []Project,
) (Subscription, error) {
	if repository.String() == "" {
		_, err := ParseRepository("")
		return Subscription{}, err
	}
	if len(projects) == 0 {
		return Subscription{},
			fmt.Errorf("%w: at least one project required", ErrSubscription)
	}
	seen := make(map[string]bool, len(projects))
	for _, p := range projects {
		if p.IsZero() {
			return Subscription{}, fmt.Errorf("%w: empty project", ErrProject)
		}
		if seen[p.id] {
			return Subscription{},
				fmt.Errorf("%w: duplicate project ID %q", ErrSubscription, p.id)
		}
		seen[p.id] = true
	}
	cloned := slices.Clone(projects)
	slices.SortFunc(cloned, func(a, b Project) int {
		return a.Compare(b)
	})
	return Subscription{repository: repository, projects: cloned}, nil
}

// Repository returns the followed repository.
func (s Subscription) Repository() sharedkernel.Repository { return s.repository }

// Projects returns a defensive copy of s's canonically ordered projects.
func (s Subscription) Projects() []Project { return slices.Clone(s.projects) }

// IsZero reports whether s has no repository or no projects.
func (s Subscription) IsZero() bool {
	return s.repository.String() == "" || len(s.projects) == 0
}

// List is all followed subscriptions, deduplicated case-insensitively by
// repository and sorted deterministically by Repository.Compare. Its zero
// value is an empty list.
type List struct {
	subscriptions []Subscription
}

// NewList validates subscriptions, rejects zero entries and case-insensitive
// duplicate repositories, clones the slice, and sorts it canonically.
func NewList(subscriptions []Subscription) (List, error) {
	if len(subscriptions) == 0 {
		return List{}, nil
	}
	seen := make(map[string]bool, len(subscriptions))
	for _, s := range subscriptions {
		if s.IsZero() {
			return List{}, fmt.Errorf("%w: empty subscription", ErrSubscription)
		}
		key := s.repository.Key()
		if seen[key] {
			return List{}, fmt.Errorf(
				"%w: duplicate repository %q", ErrSubscription, s.repository.String(),
			)
		}
		seen[key] = true
	}
	cloned := slices.Clone(subscriptions)
	slices.SortFunc(cloned, func(a, b Subscription) int {
		return a.repository.Compare(b.repository)
	})
	return List{subscriptions: cloned}, nil
}

// Empty reports whether l follows no repositories.
func (l List) Empty() bool { return len(l.subscriptions) == 0 }

// Subscriptions returns a defensive copy of l's canonically ordered
// subscriptions.
func (l List) Subscriptions() []Subscription {
	return slices.Clone(l.subscriptions)
}

// Projects returns the IDs of all followed projects, each once, sorted.
func (l List) Projects() []string {
	if l.Empty() {
		return nil
	}
	var ids []string
	for _, s := range l.subscriptions {
		for _, p := range s.projects {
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
	repos := make([]sharedkernel.Repository, 0, len(l.subscriptions))
	for _, s := range l.subscriptions {
		repos = append(repos, s.repository)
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
	return slices.ContainsFunc(l.subscriptions, func(s Subscription) bool {
		return s.repository.Equal(target)
	})
}
