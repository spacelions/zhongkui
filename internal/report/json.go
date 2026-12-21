package report

import (
	"encoding/json"
	"strings"
)

// CommandsResult is the result of one part of zk verify whose commands
// pass or fail by their exit codes: build, test or security.
type CommandsResult struct {
	// Part names the part.
	Part string `json:"part"`
	// Failed holds the part's commands that failed, each as declared, in
	// the order they ran. It is an empty list, never null, when every
	// command passed.
	Failed []string `json:"failed"`
}

// LintResult is the result of the lint part of zk verify.
type LintResult struct {
	// Part is lint.
	Part string `json:"part"`
	// Findings holds the problems that the linter found, in the order that
	// reports list findings. It is an empty list, never null, when there
	// are none.
	Findings []Finding `json:"findings"`
}

// CommandsJSON returns part's result as JSON, given failed, the part's
// commands that failed, in the order they ran.
func CommandsJSON(part string, failed []Command) string {
	lines := make([]string, 0, len(failed))
	for _, c := range failed {
		lines = append(lines, c.Line)
	}
	return encode(CommandsResult{Part: part, Failed: lines})
}

// LintJSON returns the lint part's result as JSON, given findings, the
// problems that the linter found.
func LintJSON(findings []Finding) string {
	// sorted gives nil for no findings, which would encode as null.
	list := append([]Finding{}, sorted(findings)...)
	return encode(LintResult{Part: "lint", Findings: list})
}

// encode returns v as JSON, each level indented by two more spaces, ending
// with a newline. <, > and & stay as they are: the JSON goes to a program,
// not into HTML.
func encode(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	// v holds only strings, integers and lists of them, which always
	// encode, and a strings.Builder takes every write, so Encode cannot
	// fail.
	_ = enc.Encode(v)
	return b.String()
}
