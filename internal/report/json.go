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
	// Ran holds the part's commands that ran, each as declared, in the
	// order they ran. It is an empty list, never null, when none ran.
	Ran []string `json:"ran"`
	// Failed holds the part's commands that failed, each as declared, in
	// the order they ran. It is an empty list, never null, when every
	// command passed.
	Failed []string `json:"failed"`
}

// LintResult is the result of the lint part of zk verify.
type LintResult struct {
	// Part is lint.
	Part string `json:"part"`
	// Ran holds the lint command, as declared, when it ran: one line, or
	// an empty list, never null, when it did not.
	Ran []string `json:"ran"`
	// Findings holds the problems that the linter found, in the order that
	// reports list findings. It is an empty list, never null, when there
	// are none.
	Findings []Finding `json:"findings"`
}

// CommandsJSON returns part's result as JSON, given ran, the part's
// commands that ran, and failed, those of them that failed, each in the
// order they ran.
func CommandsJSON(part string, ran, failed []Command) string {
	return encode(CommandsResult{
		Part: part, Ran: lines(ran), Failed: lines(failed),
	})
}

// lines returns the command line of each of cmds, as declared: an empty
// list, never nil, for no commands.
func lines(cmds []Command) []string {
	list := make([]string, 0, len(cmds))
	for _, c := range cmds {
		list = append(list, c.Line)
	}
	return list
}

// LintJSON returns the lint part's result as JSON, given ran, the lint
// command as declared once it ran, and findings, the problems that the
// linter found.
func LintJSON(ran []string, findings []Finding) string {
	// sorted gives nil for no findings, and ran can be nil: either would
	// encode as null.
	return encode(LintResult{
		Part:     "lint",
		Ran:      append([]string{}, ran...),
		Findings: append([]Finding{}, sorted(findings)...),
	})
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
