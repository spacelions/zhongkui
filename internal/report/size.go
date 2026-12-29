// Product code size check report formatting: summarizes total added lines
// against the configured limit and lists the largest files up to a fixed cap.

package report

import (
	"strconv"
	"strings"
)

// MaxSizeReportFiles is the most files listed individually in a size report
// before the remaining files are summarized on one line.
const MaxSizeReportFiles = 20

// SizeFile is one file counted toward the product code size limit.
type SizeFile struct {
	Path  string
	Added int
}

// SizeReport is the outcome of the product code size check.
type SizeReport struct {
	Limit      int
	TotalAdded int
	Exceeded   bool
	Files      []SizeFile
}

// Size returns the product code size check's report for an exceeded limit.
// Its first line gives the total added lines and the limit, followed by up to
// MaxSizeReportFiles files indented by two spaces, an overflow line when more
// files were counted, and a closing instruction.
func Size(r SizeReport) string {
	var b strings.Builder
	b.WriteString("product code too large: " + strconv.Itoa(r.TotalAdded) +
		" added lines (limit " + strconv.Itoa(r.Limit) + ")\n")
	shown := min(len(r.Files), MaxSizeReportFiles)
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

// Throwaway probe layer 2.
