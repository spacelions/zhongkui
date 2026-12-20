// Package verify is the flow behind zk verify. It reads zk's settings from
// the base branch's latest commit through internal/git, never from the
// working tree or the current branch, and hands them to internal/config, so
// a pull request cannot change the settings it is judged by.
//
// There are no checks yet: a run succeeds when the settings parse. When it
// fails, the error says what went wrong for people: the missing base branch
// or file, or the settings' error with the offending line quoted.
package verify

import (
	"context"
	"fmt"

	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
)

// Flow runs zk verify in one repository.
type Flow struct {
	repo git.Repo
}

// New returns the flow that verifies repo.
func New(repo git.Repo) Flow {
	return Flow{repo: repo}
}

// Run reads the settings on the commit that base names and parses them.
func (f Flow) Run(ctx context.Context, base string) error {
	ok, err := f.repo.HasCommit(ctx, base)
	if err == nil && !ok {
		err = fmt.Errorf("base branch %s not found", base)
	}
	if err != nil {
		return err
	}
	data, found, err := f.repo.FileAt(ctx, base, config.Path)
	if err == nil && !found {
		err = fmt.Errorf("no %s on %s", config.Path, base)
	}
	if err != nil {
		return err
	}
	if _, err := config.Parse(data); err != nil {
		return fmt.Errorf("%s on %s:\n%w", config.Path, base, err)
	}
	return nil
}
