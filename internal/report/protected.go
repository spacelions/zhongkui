// Package report writes up what zk's checks found, for people to read, and
// as JSON for programs, and reads that JSON back.
//
// The checks that find problems in the code, so far only lint, share one
// format for them, Finding: which rule, where, and what is wrong. Reports
// list findings in one order, whatever found them: by file, then by line
// and column, then by rule and message.
//
// The result of one part of zk verify run alone, which CI's verdict job
// reads, is JSON: CommandsResult for build, test and security, and
// LintResult for lint, whose findings come in the reports' order. Each
// lists the part's commands that ran, as declared. Its lists are never
// null, and <, > and & stay as they are. ReadResult reads such a file back
// from the bytes it is handed, strictly: anything but exactly one result
// of a part that internal/config lists, with exactly that part's keys,
// each once and spelled as it is, its lists present and holding no null,
// and findings that are objects with exactly a finding's keys, holds no
// result, and ReadResult says why. It reads each object token by token,
// because encoding/json alone would let the last of two values under one
// key win, match keys in any case, and read a null item as an empty one.
//
// zk verdict posts two check results on GitHub, named ProtectedFilesCheck
// and HardChecksCheck. ProtectedCheckRun and HardChecksCheckRun write
// their titles and Markdown summaries. HardChecks holds what
// internal/check found in the results, and NotVerified lists the hard
// checks that zk does not verify yet. Code blocks have fences longer than
// any run of backticks inside them, so nothing inside closes them. A
// summary stays within GitHub's limit of 65535 bytes in UTF-8: what always
// appears, such as each part's line and the notes on what is not listed,
// takes its room first, and the lists of files, commands and findings
// share the rest, in order. Each list says how many items it could not
// list, and one item too long to list whole is cut short, on a character
// boundary, with a note.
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
