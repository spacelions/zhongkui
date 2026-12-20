// Package report writes up what zk's checks found, for people to read.
//
// There is one report so far, Protected, for the protected-files check. Its
// first line says what failed, and each path follows on a line of its own,
// indented by two spaces.
package report

import "strings"

// Protected returns the report for paths, the protected files that a change
// touched.
func Protected(paths []string) string {
	var b strings.Builder
	b.WriteString("protected files changed:\n")
	for _, p := range paths {
		b.WriteString("  " + p + "\n")
	}
	return b.String()
}
