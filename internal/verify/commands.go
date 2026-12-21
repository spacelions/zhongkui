package verify

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/git"
	"github.com/spacelions/zhongkui/internal/lang/golang"
	"github.com/spacelions/zhongkui/internal/report"
)

// lintRun is the declared lint command, as its line, and the .golangci.yml
// it runs with. Its line is empty when no lint command is declared.
type lintRun struct {
	line   string
	config []byte
}

// lintCommand returns line, the declared lint command, with the
// .golangci.yml on base's latest commit, or nothing when line is empty.
func (f Flow) lintCommand(
	ctx context.Context, base git.Branch, line string,
) (lintRun, error) {
	if line == "" {
		return lintRun{}, nil
	}
	data, err := f.repo.BaseFile(ctx, base, golang.LintConfig)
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
			golang.LintConfig, err)
	}
	res, err := f.shell.RunApart(ctx, dir, cmd.line, golang.LintArgs(path)...)
	if err != nil {
		return nil, err
	}
	return golang.LintFindings(res.Stdout, res.Stderr, res.ExitCode)
}

// tempCopy writes data to a new temporary file whose name ends with the
// extension of golang.LintConfig, and returns its path, or "" when it could
// not create one. When it created the file but could not write it, it
// returns the path with the error, so the file can be removed.
func tempCopy(data []byte) (string, error) {
	file, err := os.CreateTemp("", "zk-lint-*"+filepath.Ext(golang.LintConfig))
	if err != nil {
		return "", err
	}
	_, err = file.Write(data)
	return file.Name(), errors.Join(err, file.Close())
}
