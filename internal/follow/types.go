// Package follow defines zk's storage-free domain values and repository
// validation for what zk follows: each repository on the forge that
// zk dashboard add made zk follow, with its projects of the tracker.
//
// Consumers declare their own narrow interfaces for the operations they need,
// and cmd/zk/main.go wires internal/follow/sqlite directly.
package follow

import (
	"fmt"
	"slices"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

// Entry is a validated repository that zk follows, with one project of the
// tracker.
type Entry struct {
	Repository sharedkernel.Repository
	// Project is the tracker's ID of the project, and Name its name.
	Project string
	Name    string
}

// Project identifies one tracker project associated with a followed
// repository.
type Project struct {
	ID   string
	Name string
}

// List is all that zk follows, in the order of the repositories, or nil when
// it follows nothing.
type List []Entry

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

// NewEntry validates repository and returns an Entry with project and name.
func NewEntry(repository, project, name string) (Entry, error) {
	repo, err := ParseRepository(repository)
	if err != nil {
		return Entry{}, err
	}
	return Entry{Repository: repo, Project: project, Name: name}, nil
}

// Projects returns the IDs of the followed projects, each once, sorted.
func (l List) Projects() []string {
	ids := make([]string, 0, len(l))
	for _, entry := range l {
		ids = append(ids, entry.Project)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// Repositories returns the followed repositories, each once whatever its
// case, sorted deterministically by case-insensitive key then original case.
func (l List) Repositories() []string {
	repos := make([]sharedkernel.Repository, 0, len(l))
	for _, entry := range l {
		repos = append(repos, entry.Repository)
	}
	slices.SortFunc(repos, func(a, b sharedkernel.Repository) int {
		return a.Compare(b)
	})
	repos = slices.CompactFunc(repos, func(a, b sharedkernel.Repository) bool {
		return a.Equal(b)
	})
	names := make([]string, 0, len(repos))
	for _, repo := range repos {
		names = append(names, repo.String())
	}
	return names
}

// Follows reports whether zk follows repository, whatever its case. An
// invalid repository name is never followed.
func (l List) Follows(repository string) bool {
	target, err := sharedkernel.ParseRepository(repository)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(l, func(entry Entry) bool {
		return entry.Repository.Equal(target)
	})
}
