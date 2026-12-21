// Package golang is zk's language pack for Go. Like the rest of judging, it
// judges only the data it is handed: it reads no files and runs no
// programs.
//
// So far it reads golangci-lint's results. golangci-lint run, given
// --output.json.path=stdout and --show-stats=false, writes them as JSON to
// standard output, and nothing else there. It exits with 0 when it found no
// issues and with 1 when it found some, code that does not compile
// included. Any other exit code means that it could not lint, even when it
// wrote results: for a package pattern that matches nothing, it writes an
// empty list and exits with 7. When it exits with 0 or 1, only the results
// say what it found, since a configuration can change the exit code for
// issues (run.issues-exit-code).
//
// Of each issue, only the linter, the text, and the file, line and column
// are read. The linter becomes the finding's rule and the text its message,
// verbatim, so a sub-rule such as revive's file-length-limit stays at the
// start of the message. Every other field, known or new, is ignored: this
// is a tool's output, not zk's settings. But the list of issues must be
// there, even when it is empty, so that a change in golangci-lint's format
// fails instead of passing as no findings.
package golang

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/spacelions/zhongkui/internal/report"
)

// results is the part of golangci-lint's JSON that zk reads. Issues is a
// pointer so that a missing list, or null, differs from an empty one.
type results struct {
	Issues *[]issue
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
// and stderr follows verbatim, without its last newline.
func LintFindings(stdout, stderr []byte, code int) ([]report.Finding, error) {
	if code != 0 && code != 1 {
		return nil, fmt.Errorf("golangci-lint exited with code %d:%s",
			code, below(stderr))
	}
	var r results
	if err := json.Unmarshal(stdout, &r); err != nil {
		return nil, fmt.Errorf("cannot read golangci-lint's results: %w%s",
			err, below(stderr))
	}
	if r.Issues == nil {
		return nil, fmt.Errorf(
			`cannot read golangci-lint's results: no "Issues" list%s`,
			below(stderr),
		)
	}
	findings := make([]report.Finding, 0, len(*r.Issues))
	for _, item := range *r.Issues {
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

// below returns stderr as the lines below an error's first line: a newline,
// then stderr without its last newline. When stderr is empty, so is below.
func below(stderr []byte) string {
	s := strings.TrimSuffix(string(stderr), "\n")
	if s == "" {
		return ""
	}
	return "\n" + s
}
