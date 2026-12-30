// Package following is zk's one place for what zk follows: each repository
// on the forge that zk dashboard add made zk follow, with its projects of the
// tracker.
//
// This package is storage-free and defines the validated domain values and the
// narrow Reader and Writer interfaces (in following.go). Its persistence
// adapter lives in internal/following/storage, which cmd/zk wires once and
// passes narrowly to each caller.
package following

import (
	"fmt"
	"slices"

	"github.com/spacelions/zhongkui/internal/sharedkernel"
)

// Followed is a repository that zk follows, with one project of the tracker.
type Followed struct {
	Repository sharedkernel.Repository
	// Project is the tracker's ID of the project, and Name its name.
	Project string
	Name    string
}

// Project is a tracker project to follow for a repository.
type Project struct {
	ID   string
	Name string
}

// Following is all that zk follows, in the order of the repositories, or nil
// when it follows nothing.
type Following []Followed

// ParseRepository validates raw as a followed repository name, escaping raw
// input on failure while preserving sharedkernel.ErrRepository.
func ParseRepository(raw string) (sharedkernel.Repository, error) {
	repo, err := sharedkernel.ParseRepository(raw)
	if err != nil {
		return sharedkernel.Repository{},
			fmt.Errorf("followed repository %q: %w", raw, err)
	}
	return repo, nil
}

// NewFollowed builds a Followed entry after validating repository.
func NewFollowed(repository, project, name string) (Followed, error) {
	repo, err := ParseRepository(repository)
	if err != nil {
		return Followed{}, err
	}
	return Followed{Repository: repo, Project: project, Name: name}, nil
}

// Projects returns the IDs of the followed projects, each once, sorted.
func (f Following) Projects() []string {
	ids := make([]string, 0, len(f))
	for _, followed := range f {
		ids = append(ids, followed.Project)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// Repositories returns the followed repositories, each once whatever its
// case, sorted.
func (f Following) Repositories() []string {
	repos := make([]sharedkernel.Repository, 0, len(f))
	for _, followed := range f {
		repos = append(repos, followed.Repository)
	}
	slices.SortFunc(repos, sharedkernel.Repository.Compare)
	repos = slices.CompactFunc(repos, sharedkernel.Repository.Equal)
	names := make([]string, 0, len(repos))
	for _, repo := range repos {
		names = append(names, repo.String())
	}
	return names
}

// Follows returns whether zk follows repository, whatever its case.
func (f Following) Follows(repository string) bool {
	target, err := sharedkernel.ParseRepository(repository)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(f, func(followed Followed) bool {
		return followed.Repository.Equal(target)
	})
}
