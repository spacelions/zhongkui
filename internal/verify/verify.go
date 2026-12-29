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
// The size check can count from another commit, a size base, such as the
// parent of a stacked pull request. Only where the count starts moves: the
// limit, the excluded paths, the git attributes and everything else still
// come from the base branch's commit.
//
// A run of every check then gets the files that the current commit changed
// since it forked from the base branch, also through internal/git, and when
// the settings configure a [size] limit, gets per-file added line counts since
// it forked from the size base, the base branch by default, from git diff-tree
// using base-commit attributes and excludes. Next it runs the declared build
// and test commands and each security command, in that order, then the lint
// command, through internal/nix, from the repository's top directory, which
// internal/git finds. Before the first command it checks once that nix can
// enter the dev shell; with no command declared, it does not run nix at all.
// The commands work on the files in the working tree, not on the commit.
//
// The lint command runs as declared, with the arguments that
// internal/lang/golang gives for a temporary copy of the base branch's
// .golangci.yml, which is removed afterwards. internal/lang/golang also
// turns what golangci-lint wrote, and its exit code, into findings; its
// stderr shows only when it could not lint.
//
// internal/check runs the checks on what the flow gathered: the
// protected-files check, the product code size check and the
// declared-commands check. Lint findings need no check yet: without a
// baseline, every finding fails. internal/report writes up each check that
// failed, and the flow puts those sections in that order, lint findings last,
// with a blank line between them. When the flow cannot finish, its error says
// why, for people to read.
//
// A run can also take one part alone, as CI's parallel jobs do: one of Parts,
// either a key of the settings' [commands] table or "size". Command parts run
// their commands as above and nothing else: they neither get the changed files
// nor run the protected-files or size checks, so they need no commit that the
// current commit shares with the base branch, which a shallow clone lacks. The
// "size" part runs only the product code size check without starting nix, and
// needs the merge-base with the size base. Each part's report holds that
// part's section alone.
package verify

import (
	"context"
	"fmt"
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
// the settings' [commands] table, in the table's order, plus size for the
// product code size check.
func Parts() []string {
	return []string{"build", "lint", "test", "security", "size"}
}

// Run checks the current commit against the settings on the latest commit
// of the base branch that base names, a branch and never a tag. It finds
// that commit first, and every step uses it. The size check alone counts
// added lines from sizeBase, a branch or else a commit, which Run also
// finds before any check, so an unknown one stops the run whatever part is.
// With part "", it runs every check; with part, one of Parts, only that
// part. It returns the report of the checks that failed, for people, or ""
// when every check that ran passed.
func (f Flow) Run(
	ctx context.Context, base, sizeBase, part string,
) (string, error) {
	branch, err := f.repo.BaseBranch(ctx, base)
	if err != nil {
		return "", err
	}
	from, err := f.sizeFrom(ctx, branch, sizeBase)
	if err != nil {
		return "", err
	}
	settings, err := f.settings(ctx, branch)
	if err != nil {
		return "", err
	}
	cmds := pick(settings.Commands, part)
	lint, err := f.lintCommand(ctx, branch, cmds.Lint)
	if err != nil {
		return "", err
	}
	touched, err := f.protected(ctx, branch, part, settings.Protected)
	if err != nil {
		return "", err
	}
	sizeRes, err := f.size(ctx, branch, from, part, settings.Size)
	if err != nil {
		return "", err
	}
	ran, findings, err := f.runCommands(ctx, declared(cmds), lint)
	if err != nil {
		return "", err
	}
	return result(touched, sizeRes, check.Commands(ran), findings), nil
}

// pick returns the commands in cmds that part runs: for a command part in
// Parts, only those under its key; for "size", none; for "", every one.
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
	case "size":
		return config.Commands{}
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

// sizeFrom returns the SHA of the commit that the size check counts added
// lines from: base's, when name is base's own, or else the commit of the
// branch or commit that name stands for.
func (f Flow) sizeFrom(
	ctx context.Context, base git.Branch, name string,
) (string, error) {
	if name == base.Name {
		return base.SHA, nil
	}
	sha, found, err := f.repo.BranchOrCommit(ctx, name)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("size base %q not found", name)
	}
	return sha, nil
}

// size runs the product code size check when part is "" or "size" and the
// settings configure a positive line limit. It counts from where the current
// commit forked from the commit from, with the git attributes of base's
// latest commit. Other single-part runs skip it so they need no merge-base.
func (f Flow) size(
	ctx context.Context, base git.Branch, from, part string, cfg config.Size,
) (report.SizeReport, error) {
	if (part != "" && part != "size") || cfg.MaxAddedLines <= 0 {
		return report.SizeReport{}, nil
	}
	stats, err := f.repo.DiffStats(ctx, base.SHA, from, "HEAD", cfg.Exclude)
	if err != nil {
		return report.SizeReport{}, err
	}
	files := make([]report.SizeFile, len(stats))
	for i, s := range stats {
		files[i] = report.SizeFile{Path: s.Path, Added: s.Added}
	}
	return check.Size(cfg.MaxAddedLines, files), nil
}

// result returns the report of the checks that failed, given touched, the
// protected files changed, sizeRes, the product code size check result,
// failed, the commands that failed, and findings, lint's: a section for each
// check that failed, in that order, or "" when none did.
func result(
	touched []string, sizeRes report.SizeReport,
	failed []report.Command, findings []report.Finding,
) string {
	var sections []string
	if len(touched) > 0 {
		sections = append(sections, report.Protected(touched))
	}
	if sizeRes.Exceeded {
		sections = append(sections, report.Size(sizeRes))
	}
	if len(failed) > 0 {
		sections = append(sections, report.Commands(failed))
	}
	if len(findings) > 0 {
		sections = append(sections, report.Lint(findings))
	}
	// Each section ends with a newline, so this leaves a blank line
	// between them.
	return strings.Join(sections, "\n")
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
