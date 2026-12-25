package report

import (
	"strconv"
	"strings"
)

// Lint returns the lint check's report on findings, the problems that the
// linter found. Its first line says what failed. Each finding follows on a
// line of its own, indented by two spaces, as file:line:column: rule:
// message, with the location only as far as it is known: without the column
// when it is 0, without line and column when the line is 0, and no location
// when there is no file. A message of several lines goes on below, every
// further line indented by four spaces; a newline that ends the message
// starts no line of its own. The findings are sorted by file, then by line
// and column as numbers, then by rule and message, and none are merged:
// findings at the same place are each listed.
func Lint(findings []Finding) string {
	var b strings.Builder
	b.WriteString("lint findings:\n")
	for _, f := range sorted(findings) {
		message := strings.TrimSuffix(f.Message, "\n")
		message = strings.ReplaceAll(message, "\n", "\n    ")
		b.WriteString("  " + location(f) + f.Rule + ": " + message + "\n")
	}
	return b.String()
}

// location returns where f is, as far as it is known, with the colon and
// space that set it off from the rule. It is empty when f has no file.
func location(f Finding) string {
	if f.File == "" {
		return ""
	}
	where := f.File
	if f.Line != 0 {
		where += ":" + strconv.Itoa(f.Line)
		if f.Column != 0 {
			where += ":" + strconv.Itoa(f.Column)
		}
	}
	return where + ": "
}
