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
// The pull request line check can count from another commit, a lines base,
// such as the parent of a stacked pull request. Only where the count starts
// moves: the limit, the excluded paths, the git attributes and everything
// else still come from the base branch's commit.
//
// A run of every check then gets the files that the current commit changed
// since it forked from the base branch, also through internal/git, and when
// the settings limit a pull request, in [pull_request], gets per-file added
// line counts since it forked from the lines base, the base branch by
// default, from git diff-tree using base-commit attributes and the
// [product_code] excludes. When they limit a folder, in [folder], it lists
// the current commit's files, but the excluded ones. Next it runs the declared
// build and test commands and each security command, in that order, then the
// lint command, through internal/nix, from the repository's top directory,
// which internal/git finds. Before the first command it checks once that nix
// can enter the dev shell; with no command declared, it does not run nix at
// all. The commands work on the files in the working tree, not on the commit.
//
// The lint command runs as declared, with the arguments that
// internal/lang/golang gives for a temporary copy of the base branch's
// .golangci.yml, which is removed afterwards. internal/lang/golang also
// turns what golangci-lint wrote, and its exit code, into findings; its
// stderr shows only when it could not lint.
//
// internal/check runs the checks on what the flow gathered: the
// protected-files check, the pull request line check, the folder limit check
// and the declared-commands check. Lint findings need no check yet: without a
// baseline, every finding fails. internal/report writes up each check that
// failed, and the flow puts those sections in that order, lint findings last,
// with a blank line between them. When the flow cannot finish, its error says
// why, for people to read.
//
// A run can also take one part alone, as CI's parallel jobs do, by a name in
// Parts: a key of the settings' [commands] table, one of the limits,
// pull-request-lines or folder-files, or coverage. Command parts run their
// commands as above and nothing else: they neither get the changed files nor
// run the protected-files check or a limit, so they need no commit that the
// current commit shares with the base branch, which a shallow clone lacks. The
// pull-request-lines part runs only the pull request line check without
// starting nix, and needs the merge-base with the lines base. The folder-files
// part runs only the folder limit check, without starting nix or needing a
// merge-base. Each part's report holds that part's section alone.
//
// The coverage part runs on its own only: a run of every check leaves it out
// until zk runs the tests with coverage itself (M4). It judges the coverage
// data that the tests already wrote, in the files that the caller names, by
// the settings and the go.mod on the base branch's commit. It starts no
// program but git and needs no merge-base, nor a current commit. Its report
// also says what it found when it passes.
package verify

import (
	"context"
	"fmt"
	"slices"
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

// The parts that run one limit alone.
const (
	linesPart   = "pull-request-lines"
	foldersPart = "folder-files"
)

// CoveragePart is the part that judges coverage data. It alone takes
// Options.CoverageData.
const CoveragePart = "coverage"

// Parts returns the names of the parts that Run runs alone: the keys of the
// settings' [commands] table, in the table's order, then the two limits, then
// coverage.
func Parts() []string {
	return []string{
		"build", "lint", "test", "security",
		linesPart, foldersPart, CoveragePart,
	}
}

// Options says what one run checks, and against what.
type Options struct {
	// Base names the base branch, whose latest commit holds the settings: a
	// branch, never a tag.
	Base string
	// LinesBase is the branch, or else the commit, that the pull request
	// line check alone counts added lines from.
	LinesBase string
	// Part is the part to run alone, a name in Parts, or "" for every check
	// but coverage.
	Part string
	// CoverageData names the files that the coverage part judges.
	CoverageData []string
}

// Result is what a run found.
type Result struct {
	// Report says it for people. When no check failed, only the coverage part
	// has one, and it is "" otherwise.
	Report string
	// Failed is whether a check failed.
	Failed bool
}

// Run checks the current commit against the settings on the latest commit
// of the base branch. A part that Parts does not list stops it before
// anything starts, so no name can skip the protected-files check. It finds
// the base branch's commit first, and every step uses it. It also finds the
// lines base before any check, so an unknown one stops the run whatever the
// part is.
func (f Flow) Run(ctx context.Context, o Options) (Result, error) {
	if o.Part != "" && !slices.Contains(Parts(), o.Part) {
		return Result{}, fmt.Errorf("unknown part %q: must be one of %s",
			o.Part, strings.Join(Parts(), ", "))
	}
	branch, err := f.repo.BaseBranch(ctx, o.Base)
	if err != nil {
		return Result{}, err
	}
	from, err := f.linesFrom(ctx, branch, o.LinesBase)
	if err != nil {
		return Result{}, err
	}
	settings, err := f.settings(ctx, branch)
	if err != nil {
		return Result{}, err
	}
	if o.Part == CoveragePart {
		return f.coverage(ctx, branch, settings.Coverage, o.CoverageData)
	}
	cmds := pick(settings.Commands, o.Part)
	lint, err := f.lintCommand(ctx, branch, cmds.Lint)
	if err != nil {
		return Result{}, err
	}
	touched, err := f.protected(ctx, branch, o.Part, settings.Protected)
	if err != nil {
		return Result{}, err
	}
	lines, err := f.pullRequestLines(ctx, branch, from, o.Part,
		settings.PullRequest, settings.ProductCode)
	if err != nil {
		return Result{}, err
	}
	folders, err := f.folders(ctx, o.Part, settings.Folder,
		settings.ProductCode)
	if err != nil {
		return Result{}, err
	}
	ran, findings, err := f.runCommands(ctx, declared(cmds), lint)
	if err != nil {
		return Result{}, err
	}
	text := failures(touched, lines, folders, check.Commands(ran), findings)
	return Result{Report: text, Failed: text != ""}, nil
}

// pick returns the commands in cmds that part runs: for a command part in
// Parts, only those under its key; for a limit, none; for "", every one.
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
	case linesPart, foldersPart:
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

// failures returns the report of the checks that failed, given touched, the
// protected files changed, lines, the pull request line check's result,
// folders, the folder limit check's, failed, the commands that failed, and
// findings, lint's: a section for each check that failed, in that order, or
// "" when none did.
func failures(
	touched []string, lines report.LinesReport, folders report.FolderReport,
	failed []report.Command, findings []report.Finding,
) string {
	var sections []string
	if len(touched) > 0 {
		sections = append(sections, report.Protected(touched))
	}
	if lines.Exceeded {
		sections = append(sections, report.PullRequestLines(lines))
	}
	if len(folders.Over) > 0 {
		sections = append(sections, report.Folders(folders))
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
