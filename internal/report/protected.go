// Package report writes up what zk's checks found, for people to read.
//
// The checks that find problems in the code, so far only lint, share one
// format for them, Finding: which rule, where, and what is wrong. Reports
// list findings in one order, whatever found them: by file, then by line
// and column, then by rule and message.
package report

import "strings"

// Protected returns the protected-files check's report on paths, the
// protected files that a change touched. Its first line says what failed,
// and each path follows on a line of its own, indented by two spaces.
func Protected(paths []string) string {
	var b strings.Builder
	b.WriteString("protected files changed:\n")
	for _, p := range paths {
		b.WriteString("  " + p + "\n")
	}
	return b.String()
}
