// Package verify is the flow behind zk verify. It reads zk's settings from
// the base branch's latest commit through internal/git, never from the
// working tree or the current branch, and hands them to internal/config, so
// a pull request cannot change the settings it is judged by, nor the
// commands it is checked with.
//
// It then gets the files that the current commit changed since it forked
// from the base branch, also through internal/git. Next it runs the
// declared build and test commands and each security command, in that
// order, through internal/nix, from the repository's top directory, which
// internal/git finds. Before the first command it checks once that nix can
// enter the dev shell; with no command declared, it does not run nix at
// all. The commands work on the files in the working tree, not on the
// commit.
//
// internal/check runs the checks on what the flow gathered: so far, the
// protected-files check and the declared-commands check. internal/report
// writes up each check that failed, and the flow puts those sections in
// that order, with a blank line between them. When the flow cannot finish,
// its error says why, for people to read.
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

// Run checks the current commit against the settings on the commit that
// base names. It returns the report of the checks that failed, or "" when
// every check passed.
func (f Flow) Run(ctx context.Context, base string) (string, error) {
	settings, err := f.settings(ctx, base)
	if err != nil {
		return "", err
	}
	changed, err := f.repo.ChangedFiles(ctx, base)
	if err != nil {
		return "", err
	}
	ran, err := f.runCommands(ctx, declared(settings.Commands))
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
	// Each section ends with a newline, so this leaves a blank line
	// between them.
	return strings.Join(sections, "\n"), nil
}

// settings reads and parses the settings on the commit that base names.
func (f Flow) settings(
	ctx context.Context, base string,
) (config.Config, error) {
	ok, err := f.repo.HasCommit(ctx, base)
	if err != nil {
		return config.Config{}, err
	}
	if !ok {
		return config.Config{}, fmt.Errorf("base branch %s not found", base)
	}
	data, found, err := f.repo.FileAt(ctx, base, config.Path)
	if err != nil {
		return config.Config{}, err
	}
	if !found {
		return config.Config{}, fmt.Errorf("no %s on %s", config.Path, base)
	}
	settings, err := config.Parse(data)
	if err != nil {
		return config.Config{}, fmt.Errorf("%s on %s:\n%w", config.Path, base, err)
	}
	return settings, nil
}

// declaredCommand is a command that the settings declare, before it runs:
// its key in the settings and its command line.
type declaredCommand struct {
	key, line string
}

// declared returns the commands in cmds that pass or fail by their exit
// code, in the order they run: build, test, then each security command in
// the order listed. An empty command is not declared.
func declared(cmds config.Commands) []declaredCommand {
	list := []declaredCommand{
		{key: "build", line: cmds.Build},
		{key: "test", line: cmds.Test},
	}
	for _, line := range cmds.Security {
		list = append(list, declaredCommand{key: "security", line: line})
	}
	return slices.DeleteFunc(list, func(c declaredCommand) bool {
		return c.line == ""
	})
}

// runCommands runs cmds in order inside the Nix dev shell, from the
// repository's top directory, after checking that nix can enter the dev
// shell, and returns what each one did. A command joins the result only
// once it ran, so one that did not run cannot count as passing. With no
// commands it runs nothing, not even nix.
func (f Flow) runCommands(
	ctx context.Context, cmds []declaredCommand,
) ([]report.Command, error) {
	if len(cmds) == 0 {
		return nil, nil
	}
	root, err := f.repo.Root(ctx)
	if err != nil {
		return nil, err
	}
	if err := f.shell.Enter(ctx, root); err != nil {
		return nil, err
	}
	ran := make([]report.Command, 0, len(cmds))
	for _, c := range cmds {
		res, err := f.shell.Run(ctx, root, c.line)
		if err != nil {
			return nil, err
		}
		ran = append(ran, report.Command{
			Key:      c.key,
			Line:     c.line,
			ExitCode: res.ExitCode,
			Output:   string(res.Output),
		})
	}
	return ran, nil
}
