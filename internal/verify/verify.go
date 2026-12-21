// Package verify is the flow behind zk verify. It reads zk's settings from
// the base branch's latest commit through internal/git, never from the
// working tree or the current branch, and hands them to internal/config, so
// a pull request cannot change the settings it is judged by, nor the
// commands it is checked with. When a lint command is declared, it reads
// the base branch's .golangci.yml as well, so a pull request cannot change
// the lint rules either.
//
// It then gets the files that the current commit changed since it forked
// from the base branch, also through internal/git. Next it runs the
// declared build and test commands and each security command, in that
// order, then the lint command, through internal/nix, from the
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

// Run checks the current commit against the settings on the commit that
// base names. It returns the report of the checks that failed, or "" when
// every check passed.
func (f Flow) Run(ctx context.Context, base string) (string, error) {
	settings, err := f.settings(ctx, base)
	if err != nil {
		return "", err
	}
	lint, err := f.lintCommand(ctx, base, settings.Commands.Lint)
	if err != nil {
		return "", err
	}
	changed, err := f.repo.ChangedFiles(ctx, base, "HEAD")
	if err != nil {
		return "", err
	}
	ran, findings, err := f.runCommands(ctx, declared(settings.Commands), lint)
	if err != nil {
		return "", err
	}
	touched := check.Protected(settings.Protected, changed)
	failed := check.Commands(ran)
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
	// Each section ends with a newline, so this leaves a blank line
	// between them.
	return strings.Join(sections, "\n"), nil
}

// settings reads and parses the settings on the commit that base names.
func (f Flow) settings(
	ctx context.Context, base string,
) (config.Config, error) {
	data, err := f.repo.BaseFile(ctx, base, config.Path)
	if err != nil {
		return config.Config{}, err
	}
	return config.Parse(data, base)
}
