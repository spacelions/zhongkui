package report

import (
	"strconv"
	"strings"
)

// Lint returns the lint check's report on findings, the problems that the
// linter found. Its first line says what failed. Each finding follows on a
// line of its own, indented by two spaces, as findingText writes it. The
// findings are sorted by file, then by line and column as numbers, then by
// rule and message, and none are merged: findings at the same place are
// each listed.
func Lint(findings []Finding) string {
	var b strings.Builder
	b.WriteString("lint findings:\n")
	for _, f := range sorted(findings) {
		b.WriteString("  " + findingText(f) + "\n")
	}
	return b.String()
}

// findingText returns f as reports write it: file:line:column: rule:
// message, without the column when it is 0. A message of several lines
// goes on below, every further line indented by four spaces; a newline
// that ends the message starts no line of its own.
func findingText(f Finding) string {
	var b strings.Builder
	b.WriteString(f.File + ":" + strconv.Itoa(f.Line))
	if f.Column != 0 {
		b.WriteString(":" + strconv.Itoa(f.Column))
	}
	message := strings.TrimSuffix(f.Message, "\n")
	message = strings.ReplaceAll(message, "\n", "\n    ")
	b.WriteString(": " + f.Rule + ": " + message)
	return b.String()
}
