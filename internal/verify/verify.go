// Package verify is the flow behind zk verify. It reads zk's settings from
// the base branch's latest commit through internal/git, never from the
// working tree or the current branch, and hands them to internal/config, so
// a pull request cannot change the settings it is judged by.
//
// It then gets the files that the current commit changed since it forked
// from the base branch, also through internal/git, and runs the checks on
// them: so far, internal/check's protected-files check. internal/report
// writes up the checks that failed. When the flow cannot finish, the error
// says what went wrong for people: the missing base branch or file, or the
// settings' error with the offending line quoted.
package verify

import (
	"context"
	"fmt"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/report"
)

// Flow runs zk verify in one repository.
type Flow struct {
	repo git.Repo
}

// New returns the flow that verifies repo.
func New(repo git.Repo) Flow {
	return Flow{repo: repo}
}

// Run checks the current commit against the settings on the commit that
// base names. It returns the report of the checks that failed, or "" when
// every check passed.
func (f Flow) Run(ctx context.Context, base string) (string, error) {
	settings, err := f.settings(ctx, base)
	var changed []string
	if err == nil {
		changed, err = f.repo.ChangedFiles(ctx, base)
	}
	if err != nil {
		return "", err
	}
	touched := check.Protected(settings.Protected, changed)
	if len(touched) == 0 {
		return "", nil
	}
	return report.Protected(touched), nil
}

// settings reads and parses the settings on the commit that base names.
func (f Flow) settings(
	ctx context.Context, base string,
) (config.Config, error) {
	ok, err := f.repo.HasCommit(ctx, base)
	if err == nil && !ok {
		err = fmt.Errorf("base branch %s not found", base)
	}
	if err != nil {
		return config.Config{}, err
	}
	data, found, err := f.repo.FileAt(ctx, base, config.Path)
	if err == nil && !found {
		err = fmt.Errorf("no %s on %s", config.Path, base)
	}
	if err != nil {
		return config.Config{}, err
	}
	settings, err := config.Parse(data)
	if err != nil {
		return config.Config{}, fmt.Errorf("%s on %s:\n%w", config.Path, base, err)
	}
	return settings, nil
}
