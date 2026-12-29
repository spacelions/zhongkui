// Pull request line check report formatting: summarizes total added lines
// against the configured limit and lists the largest files up to a fixed cap.

package report

import (
	"strconv"
	"strings"
)

// MaxLinesReportFiles is the most files listed individually in the pull
// request line check's report before the remaining files are summarized on one
// line.
const MaxLinesReportFiles = 20

// LinesFile is one file counted toward the limit on added lines.
type LinesFile struct {
	Path  string
	Added int
}

// LinesReport is the outcome of the pull request line check.
type LinesReport struct {
	Limit      int
	TotalAdded int
	Exceeded   bool
	Files      []LinesFile
}

// PullRequestLines returns the pull request line check's report for an
// exceeded limit. Its first line gives the total added lines and the limit,
// followed by up to MaxLinesReportFiles files indented by two spaces, an
// overflow line when more files were counted, and a closing instruction.
func PullRequestLines(r LinesReport) string {
	var b strings.Builder
	b.WriteString("product code too large: " + strconv.Itoa(r.TotalAdded) +
		" added lines (limit " + strconv.Itoa(r.Limit) + ")\n")
	shown := min(len(r.Files), MaxLinesReportFiles)
	for _, f := range r.Files[:shown] {
		b.WriteString("  " + f.Path + ": +" + strconv.Itoa(f.Added) + "\n")
	}
	if extra := len(r.Files) - shown; extra > 0 {
		noun := "files"
		if extra == 1 {
			noun = "file"
		}
		b.WriteString("  ... and " + strconv.Itoa(extra) + " more " +
			noun + "\n")
	}
	b.WriteString("split this change into smaller pull requests.\n")
	return b.String()
}
