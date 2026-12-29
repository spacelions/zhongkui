// Package golang is zk's language pack for Go. Like the rest of judging, it
// judges only the data it is handed: it reads no files and runs no
// programs.
//
// So far it knows which files are Go source, IsSource; the module's name,
// ModulePath; how to read coverage data, CoverageBlocks; and golangci-lint:
// where its configuration lives, LintConfig; the arguments that zk adds to
// the project's lint command, LintArgs; and how to read what golangci-lint
// did, LintFindings.
//
// With --output.json.path=stdout and --show-stats=false, golangci-lint run
// writes its results as JSON to standard output, and nothing else there:
// without the second, a line of statistics follows the JSON. --config
// names the configuration to use, so a flow can hand it the base branch's
// copy. golangci-lint picks a parser by that file's extension, so a copy
// keeps LintConfig's. A copy outside the repository works when the
// configuration sets run.relative-path-mode to gomod (not the default,
// cfg), as zhongkui's does: paths then count from go.mod, not from the
// copy's directory.
//
// golangci-lint exits with 0 when it found no issues and with 1 when it
// found some, code that does not compile included. Any other exit code
// means that it could not lint, even when it wrote results: for a package
// pattern that matches nothing, it writes an empty list and exits with 7.
// When it exits with 0 or 1, only the results say what it found, since a
// configuration can change the exit code for issues
// (run.issues-exit-code).
//
// The results are a JSON object whose Issues key, in exactly that case,
// holds a list of objects, each naming its linter in FromLinter. Anything
// else, such as {"issues":[]}, a null list or issue, or an issue in a
// changed format, fails instead of passing as no findings or as findings
// with no rule. Of each issue, only the linter, the text, and the file,
// line and column are read; the file can be empty. The linter becomes the
// finding's rule and the text its message, verbatim, so a sub-rule such as
// revive's file-length-limit stays at the start of the message. Every
// other field, known or new, is ignored: this is a tool's output, not zk's
// settings.
package golang

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spacelions/zhongkui/internal/report"
)

// LintConfig is where golangci-lint's configuration lives, from the
// repository's top directory.
const LintConfig = ".golangci.yml"

// LintArgs returns the arguments that zk adds to the lint command, so that
// golangci-lint lints with the configuration at configPath and writes its
// results as JSON, and nothing else, to standard output.
func LintArgs(configPath string) []string {
	return []string{
		"--output.json.path=stdout",
		"--show-stats=false",
		"--config=" + configPath,
	}
}

// issue is one of the issues that golangci-lint found, with only the fields
// that zk reads.
type issue struct {
	FromLinter string
	Text       string
	Pos        struct {
		Filename string
		Line     int
		Column   int
	}
}

// LintFindings returns the findings in the results of golangci-lint run, in
// golangci-lint's order, given what it wrote to standard output and to
// standard error and its exit code. When golangci-lint could not lint, or
// stdout does not hold its results, the error says why on its first line,
// and stderr follows verbatim, without its last newline. When stderr is
// empty, the error is that one line, and it ends without a colon.
func LintFindings(stdout, stderr []byte, code int) ([]report.Finding, error) {
	if code != 0 && code != 1 {
		lines := below(stderr)
		if lines == "" {
			return nil, fmt.Errorf("golangci-lint exited with code %d", code)
		}
		return nil, fmt.Errorf("golangci-lint exited with code %d:%s",
			code, lines)
	}
	issues, err := readIssues(stdout)
	if err != nil {
		return nil, fmt.Errorf("cannot read golangci-lint's results: %w%s",
			err, below(stderr))
	}
	findings := make([]report.Finding, 0, len(issues))
	for _, item := range issues {
		findings = append(findings, report.Finding{
			Rule:    item.FromLinter,
			File:    item.Pos.Filename,
			Line:    item.Pos.Line,
			Column:  item.Pos.Column,
			Message: item.Text,
		})
	}
	return findings, nil
}

// readIssues returns the issues in golangci-lint's results, which out
// holds as JSON. encoding/json matches a struct's fields to keys in any
// case, so the top level is read as a map, where Issues must match
// exactly.
func readIssues(out []byte) ([]*issue, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(out, &top); err != nil {
		return nil, err
	}
	list, ok := top["Issues"]
	if !ok {
		return nil, errors.New(`no "Issues" list`)
	}
	var issues []*issue
	if err := json.Unmarshal(list, &issues); err != nil {
		return nil, err
	}
	if issues == nil {
		return nil, errors.New(`"Issues" is null`)
	}
	for i, item := range issues {
		if item == nil {
			return nil, fmt.Errorf("issue %d is null", i+1)
		}
		if item.FromLinter == "" {
			return nil, fmt.Errorf(`issue %d has no "FromLinter"`, i+1)
		}
	}
	return issues, nil
}

// below returns stderr as the lines below an error's first line: a newline,
// then stderr without its last newline. When stderr is empty, so is below.
func below(stderr []byte) string {
	s := strings.TrimSuffix(string(stderr), "\n")
	if s == "" {
		return ""
	}
	return "\n" + s
}
