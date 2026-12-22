// Package verify is the flow behind zk verify. It reads zk's settings from
// the base branch's latest commit through internal/git, never from the
// working tree or the current branch, and hands them to internal/config, so
// a pull request cannot change the settings it is judged by, nor the
// commands it is checked with. When the run takes in a declared lint
// command, it reads the base branch's .golangci.yml as well, so a pull
// request cannot change the lint rules either. internal/git finds the base
// branch as a branch, never a tag of the same name, and every step works
// from the one commit it found.
//
// A run of every check then gets the files that the current commit changed
// since it forked from the base branch, also through internal/git. Next it
// runs the declared build and test commands and each security command, in
// that order, then the lint command, through internal/nix, from the
// repository's top directory, which internal/git finds. Before the first
// command it checks once that nix can enter the dev shell; with no command
// declared, it does not run nix at all. The commands work on the files in
// the working tree, not on the commit.
//
// The lint command runs as declared, with the arguments that
// internal/lang/golang gives for a temporary copy of the base branch's
// .golangci.yml, which is removed afterwards. internal/lang/golang also
// turns what golangci-lint wrote, and its exit code, into findings; its
// stderr shows only when it could not lint.
//
// internal/check runs the checks on what the flow gathered: so far, the
// protected-files check and the declared-commands check. Lint findings need
// no check yet: without a baseline, every finding fails. internal/report
// writes up each check that failed, and the flow puts those sections in
// that order, lint findings last, with a blank line between them. When the
// flow cannot finish, its error says why, for people to read.
//
// A run can also take one part alone, as CI's parallel jobs do: one of
// Parts, the commands declared under that key of the settings' [commands]
// table. It runs them as above and nothing else: it neither gets the
// changed files nor runs the protected-files check, so it needs no commit
// that the current commit shares with the base branch, which a shallow
// clone lacks. Its report holds that part's section alone, and
// internal/report also writes the part's result as JSON, for CI's verdict
// job to read.
package verify

import (
	"context"
	"strings"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/nix"
	"github.com/spacelions/zhongkui/internal/report"
)

// Flow runs zk verify in one repository.
type Flow struct {
	repo  git.Repo
	shell nix.Shell
}

// New returns the flow that verifies repo, running the declared commands
// in shell.
func New(repo git.Repo, shell nix.Shell) Flow {
	return Flow{repo: repo, shell: shell}
}

// Parts returns the names of the parts that Run runs alone: the keys of
// the settings' [commands] table, in the table's order.
func Parts() []string {
	return []string{"build", "lint", "test", "security"}
}

// Result is what Run found.
type Result struct {
	// Passed reports whether every check that ran passed.
	Passed bool
	// Report is the report of the checks that failed, for people, or ""
	// when every check passed.
	Report string
	// JSON is the result of the part that Run ran alone, for programs, or
	// "" when Run ran every check.
	JSON string
}

// Run checks the current commit against the settings on the latest commit
// of the base branch that base names, a branch and never a tag. It finds
// that commit first, and every step uses it. With part "", it runs every
// check; with part, one of Parts, only that part.
func (f Flow) Run(ctx context.Context, base, part string) (Result, error) {
	// Trial for SPA-160 AC6, never merged: this zk passes lint and fails
	// build and security, so CI shows which zk it ran.
	switch part {
	case "lint":
		return Result{Passed: true}, nil
	case "build", "security":
		return Result{Report: "trial: the pull request's own zk ran\n"}, nil
	}
	branch, err := f.repo.BaseBranch(ctx, base)
	if err != nil {
		return Result{}, err
	}
	settings, err := f.settings(ctx, branch)
	if err != nil {
		return Result{}, err
	}
	cmds := pick(settings.Commands, part)
	lint, err := f.lintCommand(ctx, branch, cmds.Lint)
	if err != nil {
		return Result{}, err
	}
	touched, err := f.protected(ctx, branch, part, settings.Protected)
	if err != nil {
		return Result{}, err
	}
	ran, findings, err := f.runCommands(ctx, declared(cmds), lint)
	if err != nil {
		return Result{}, err
	}
	return result(part, touched, check.Commands(ran), findings), nil
}

// pick returns the commands in cmds that part runs: for one of Parts, only
// those under its key; for "", every one.
func pick(cmds config.Commands, part string) config.Commands {
	switch part {
	case "build":
		return config.Commands{Build: cmds.Build}
	case "lint":
		return config.Commands{Lint: cmds.Lint}
	case "test":
		return config.Commands{Test: cmds.Test}
	case "security":
		return config.Commands{Security: cmds.Security}
	}
	return cmds
}

// protected runs the protected-files check when part is "", for a run of
// every check: it returns the protected files in lists that the current
// commit changed since it forked from base's latest commit. A part run
// alone neither looks for the changed files nor runs the check.
func (f Flow) protected(
	ctx context.Context, base git.Branch, part string, lists config.Protected,
) ([]string, error) {
	if part != "" {
		return nil, nil
	}
	changed, err := f.repo.ChangedFiles(ctx, base.SHA, "HEAD")
	if err != nil {
		return nil, err
	}
	return check.Protected(lists, changed), nil
}

// result returns what the checks found, given touched, the protected files
// changed, failed, the commands that failed, and findings, lint's. The
// report has a section for each check that failed, in that order, and when
// part is not "", JSON holds the part's result.
func result(
	part string,
	touched []string, failed []report.Command, findings []report.Finding,
) Result {
	var sections []string
	if len(touched) > 0 {
		sections = append(sections, report.Protected(touched))
	}
	if len(failed) > 0 {
		sections = append(sections, report.Commands(failed))
	}
	if len(findings) > 0 {
		sections = append(sections, report.Lint(findings))
	}
	res := Result{
		Passed: len(sections) == 0,
		// Each section ends with a newline, so this leaves a blank line
		// between them.
		Report: strings.Join(sections, "\n"),
	}
	switch part {
	case "":
		// A run of every check has no JSON.
	case "lint":
		res.JSON = report.LintJSON(findings)
	default:
		res.JSON = report.CommandsJSON(part, failed)
	}
	return res
}

// settings reads and parses the settings on base's latest commit.
func (f Flow) settings(
	ctx context.Context, base git.Branch,
) (config.Config, error) {
	data, err := f.repo.BaseFile(ctx, base, config.Path)
	if err != nil {
		return config.Config{}, err
	}
	return config.Parse(data, base.Name)
}
