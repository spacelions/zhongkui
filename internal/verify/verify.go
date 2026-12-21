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
// The lint command runs as declared, with three arguments after it:
// --output.json.path=stdout and --show-stats=false, so golangci-lint
// writes its results as JSON to stdout and nothing else there, and
// --config with a temporary copy of the base branch's .golangci.yml, which
// is removed afterwards. golangci-lint picks a parser by the file's
// extension, so the copy's name ends with .yml. A copy outside the
// repository works because zhongkui's .golangci.yml sets
// run.relative-path-mode to gomod, so paths count from go.mod; with the
// default, they would count from the copy's directory. internal/lang/golang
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
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/check"
	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/lang/golang"
	"github.com/spacelions/zhongkui/internal/nix"
	"github.com/spacelions/zhongkui/internal/report"
)

// lintConfig is where golangci-lint's configuration lives, from the
// repository's top directory.
const lintConfig = ".golangci.yml"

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
	changed, err := f.repo.ChangedFiles(ctx, base)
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
	ok, err := f.repo.HasCommit(ctx, base)
	if err != nil {
		return config.Config{}, err
	}
	if !ok {
		return config.Config{}, fmt.Errorf("base branch %s not found", base)
	}
	data, err := f.fileAt(ctx, base, config.Path)
	if err != nil {
		return config.Config{}, err
	}
	settings, err := config.Parse(data)
	if err != nil {
		return config.Config{}, fmt.Errorf("%s on %s:\n%w", config.Path, base, err)
	}
	return settings, nil
}

// fileAt returns the content of the file at path on the commit that base
// names; when that commit has no file there, the error says so.
func (f Flow) fileAt(ctx context.Context, base, path string) ([]byte, error) {
	data, found, err := f.repo.FileAt(ctx, base, path)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("no %s on %s", path, base)
	}
	return data, nil
}

// lintRun is the declared lint command, as its line, and the .golangci.yml
// it runs with. Its line is empty when no lint command is declared.
type lintRun struct {
	line   string
	config []byte
}

// lintCommand returns line, the declared lint command, with the
// .golangci.yml on the commit that base names, or nothing when line is
// empty.
func (f Flow) lintCommand(
	ctx context.Context, base, line string,
) (lintRun, error) {
	if line == "" {
		return lintRun{}, nil
	}
	data, err := f.fileAt(ctx, base, lintConfig)
	if err != nil {
		return lintRun{}, err
	}
	return lintRun{line: line, config: data}, nil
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

// runCommands runs the declared commands inside the Nix dev shell, from
// the repository's top directory, after checking once that nix can enter
// the dev shell: cmds in order, then lint, when declared. It returns what
// each of cmds did and the findings in lint's results. A command joins the
// result only once it ran, so one that did not run cannot count as
// passing. With no command declared it runs nothing, not even nix.
func (f Flow) runCommands(
	ctx context.Context, cmds []declaredCommand, lint lintRun,
) ([]report.Command, []report.Finding, error) {
	if len(cmds) == 0 && lint.line == "" {
		return nil, nil, nil
	}
	root, err := f.repo.Root(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err := f.shell.Enter(ctx, root); err != nil {
		return nil, nil, err
	}
	ran := make([]report.Command, 0, len(cmds))
	for _, c := range cmds {
		res, err := f.shell.Run(ctx, root, c.line)
		if err != nil {
			return nil, nil, err
		}
		ran = append(ran, report.Command{
			Key:      c.key,
			Line:     c.line,
			ExitCode: res.ExitCode,
			Output:   string(res.Output),
		})
	}
	if lint.line == "" {
		return ran, nil, nil
	}
	findings, err := f.lint(ctx, root, lint)
	if err != nil {
		return nil, nil, err
	}
	return ran, findings, nil
}

// lint runs the lint command inside the Nix dev shell, from dir, with a
// temporary copy of its .golangci.yml, and returns the findings in
// golangci-lint's results.
func (f Flow) lint(
	ctx context.Context, dir string, cmd lintRun,
) ([]report.Finding, error) {
	path, err := tempCopy(cmd.config)
	if path != "" {
		// A copy left behind changes no result, so failing to remove it is
		// no error.
		defer func() { _ = os.Remove(path) }()
	}
	if err != nil {
		return nil, fmt.Errorf("cannot copy %s to a temporary file: %w",
			lintConfig, err)
	}
	// Without --show-stats=false, golangci-lint writes a line of statistics
	// to stdout after the JSON.
	res, err := f.shell.RunApart(ctx, dir, cmd.line,
		"--output.json.path=stdout", "--show-stats=false", "--config="+path)
	if err != nil {
		return nil, err
	}
	return golang.LintFindings(res.Stdout, res.Stderr, res.ExitCode)
}

// tempCopy writes data to a new temporary file whose name ends with .yml,
// and returns its path, or "" when it could not create one. When it created
// the file but could not write it, it returns the path with the error, so
// the file can be removed.
func tempCopy(data []byte) (string, error) {
	file, err := os.CreateTemp("", "zk-golangci-*.yml")
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	return file.Name(), errors.Join(err, file.Close())
}
