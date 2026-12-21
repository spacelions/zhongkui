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
// counts the changes from the one commit it found.
//
// When it is given the directory that holds the results of CI's parallel
// jobs, it also reads every file there whose name ends in .json, in that
// directory and every one below it, and hands each file's path from the
// directory and its content to internal/report, which reads the result
// back. It never reads a result itself, and runs nothing: running the
// pull request's code is the parallel jobs' work. internal/check's
// hard-checks check judges those results against the commands that the
// settings declare, part by part. When the directory or a file in it
// cannot be read, CI itself is broken, and the flow posts nothing.
//
// internal/report writes each result's title and summary, and the flow
// posts them on the head commit through internal/github, each a success
// or a failure: first the "protected files" check run, then, with the
// results, the "hard checks" check run. It judges everything before it
// posts anything, and the two check runs are judged apart, so one failing
// changes nothing in the other.
//
// A failed check is a result to post, not an error. Run returns an error
// only when it cannot judge the commit or read the results, so it posts
// nothing, or when GitHub does not take a check run. When GitHub takes
// the first and not the second, the error says so.
package verdict

import (
	"context"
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
	client     github.Client
	repository string
}

// New returns the flow that judges commits in repo and posts the results
// through client on repository, owner/name on GitHub.
func New(repo git.Repo, client github.Client, repository string) Flow {
	return Flow{repo: repo, client: client, repository: repository}
}

// Run judges the commit that head names and posts the protected-files
// check result on it. When results is not "", it also judges the results
// that CI's parallel jobs left in the directory that results names, and
// then posts the hard-checks check result too. It judges both before it
// posts either.
func (f Flow) Run(ctx context.Context, head, results string) error {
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
	protected := checkRun(report.ProtectedFilesCheck, sha, len(touched) == 0,
		report.ProtectedCheckRun(touched))
	if results == "" {
		return f.client.CreateCheckRun(ctx, f.repository, protected)
	}
	files, err := readResults(results)
	if err != nil {
		return err
	}
	outcome := check.Hard(settings.Commands, files)
	hard := checkRun(report.HardChecksCheck, sha, outcome.Passed(),
		report.HardChecksCheckRun(outcome))
	return f.post(ctx, protected, hard)
}

// post posts protected, then hard. When GitHub does not take hard, the
// error says that protected is posted.
func (f Flow) post(ctx context.Context, protected, hard github.CheckRun) error {
	if err := f.client.CreateCheckRun(ctx, f.repository, protected); err != nil {
		return err
	}
	if err := f.client.CreateCheckRun(ctx, f.repository, hard); err != nil {
		return fmt.Errorf("posted the %q check result, but not %q: %w",
			protected.Name, hard.Name, err)
	}
	return nil
}

// checkRun returns the completed check run named name on the commit sha,
// a success when passed is set and a failure otherwise, with text's title
// and summary.
func checkRun(
	name, sha string, passed bool, text report.CheckRun,
) github.CheckRun {
	return github.CheckRun{
		Name:       name,
		HeadSHA:    sha,
		Status:     "completed",
		Conclusion: conclusion(passed),
		Output:     github.Output{Title: text.Title, Summary: text.Summary},
	}
}

// conclusion returns how a check ended: success when it passed, and
// failure otherwise.
func conclusion(passed bool) string {
	if passed {
		return "success"
	}
	return "failure"
}
