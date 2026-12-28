// Package verdict is the flow behind zk verdict, which CI's verdict job
// runs on a pull request's latest commit. That job holds a GitHub App
// token, so the flow never checks out the commit or runs anything from it:
// through internal/git it reads only commits and the files in them, never
// the working tree.
//
// Like zk verify, it reads zk's settings from the base branch's latest
// commit and hands them to internal/config, gets the files that the head
// commit changed since it forked from the base branch, and runs
// internal/check's protected-files check on them. The base branch is
// always origin/main: pull requests merge only into main. internal/git
// finds it as a branch, never a tag, and the flow reads the settings and
// counts the changes from the one commit it found. internal/report writes
// the result's title and summary, and the flow posts it on the head commit
// through internal/github as the "Protected files" check run, a success or
// a failure.
//
// A failed check is a result to post, not an error. Run returns an error
// only when it cannot judge the commit, so it posts nothing, or when
// GitHub does not take the result.
package verdict

import (
	"context"
	"errors"
	"fmt"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/github"
	"github.com/spacelions/zhongkui/internal/report"
)

// base is the base branch: its latest commit holds the settings, and
// changes count from where the head commit forked from it.
const base = "origin/main"

// Flow runs zk verdict in one repository.
type Flow struct {
	repo       git.Repo
	checkRun   github.CheckRunCommand
	repository string
}

// New returns the flow that judges commits in repo and writes the results
// through checkRun on repository, owner/name on GitHub.
func New(
	repo git.Repo, checkRun github.CheckRunCommand, repository string,
) Flow {
	return Flow{repo: repo, checkRun: checkRun, repository: repository}
}

// Run judges the commit that head names and posts the protected-files
// check result on it.
func (f Flow) Run(ctx context.Context, head string) error {
	branch, err := f.repo.BaseBranch(ctx, base)
	if err != nil {
		return err
	}
	sha, found, err := f.repo.Commit(ctx, head)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("head commit %s not found", head)
	}
	data, err := f.repo.BaseFile(ctx, branch, config.Path)
	if err != nil {
		return err
	}
	settings, err := config.Parse(data, base)
	if err != nil {
		return err
	}
	changed, err := f.repo.ChangedFiles(ctx, branch.SHA, sha)
	if err != nil {
		return err
	}
	touched := check.Protected(settings.Protected, changed)
	text := report.ProtectedCheckRun(touched)
	err = f.checkRun.Run(ctx, f.repository, github.CheckResult{
		Name:       report.ProtectedCheckName,
		HeadSHA:    sha,
		Status:     "completed",
		Conclusion: conclusion(touched),
		Title:      text.Title,
		Summary:    text.Summary,
	})
	// The client says what is wrong with the repository; only here is it
	// known where the value came from.
	if errors.Is(err, github.ErrRepository) {
		return fmt.Errorf("GITHUB_REPOSITORY is missing or malformed: %w", err)
	}
	return err
}

// conclusion returns how the protected-files check ended, given touched,
// the protected files that the commit changed.
func conclusion(touched []string) string {
	if len(touched) == 0 {
		return "success"
	}
	return "failure"
}
