// Coverage check report formatting: every group with its statements, its
// percentage and its threshold, and what is not covered in those too low.

package report

import (
	"cmp"
	"slices"
	"strconv"
	"strings"
)

// CoveragePlace is where a block of code is.
type CoveragePlace struct {
	// File is the file's path from the repository's top directory.
	File string
	// Line and Column are where the block starts, EndLine and EndColumn
	// where it ends.
	Line, Column, EndLine, EndColumn int
}

// CoverageBlock is a block of code that runs as a whole.
type CoverageBlock struct {
	CoveragePlace
	Statements int
	Covered    bool
}

// CoverageGroup is the code that one threshold applies to.
type CoverageGroup struct {
	Name string
	// Threshold is in percent.
	Threshold int
	// Covered of its Total statements ran. With a Total of 0, the group
	// matched no code.
	Covered, Total int
	TooLow         bool
	// Uncovered holds the blocks with statements that did not run.
	Uncovered []CoverageBlock
}

// CoverageReport is the outcome of the coverage check.
type CoverageReport struct {
	Groups []CoverageGroup
	// TooLow is whether any group is.
	TooLow bool
}

// Coverage returns the coverage check's report, on a run that passes too. Its
// first line says whether a group is too low. Every group follows, in the
// order given and indented by two spaces. A percentage is cut to one decimal,
// never rounded up, and a group that matched no code has none. Then, for each
// group that is too low, come the blocks that are not covered, by file, line
// and column.
func Coverage(r CoverageReport) string {
	var b strings.Builder
	if r.TooLow {
		b.WriteString("coverage too low:\n")
	} else {
		b.WriteString("coverage:\n")
	}
	for _, g := range r.Groups {
		b.WriteString("  " + g.Name + ": " + amount(g) +
			" (threshold " + strconv.Itoa(g.Threshold) + "%)")
		if g.TooLow {
			b.WriteString(", too low")
		}
		b.WriteString("\n")
	}
	for _, g := range r.Groups {
		if !g.TooLow {
			continue
		}
		b.WriteString("not covered in " + g.Name + ":\n")
		for _, block := range slices.SortedFunc(
			slices.Values(g.Uncovered), byPlace,
		) {
			b.WriteString("  " + block.File + ":" +
				position(block.Line, block.Column) + "," +
				position(block.EndLine, block.EndColumn) + "\n")
		}
	}
	return b.String()
}

// amount says how much of g is covered.
func amount(g CoverageGroup) string {
	if g.Total == 0 {
		return "matched no code"
	}
	tenths := g.Covered * 1000 / g.Total
	return strconv.Itoa(g.Covered) + " of " + strconv.Itoa(g.Total) +
		" statements, " + strconv.Itoa(tenths/10) + "." +
		strconv.Itoa(tenths%10) + "%"
}

// position returns a line and a column as Go's coverage data writes them.
func position(line, column int) string {
	return strconv.Itoa(line) + "." + strconv.Itoa(column)
}

// byPlace orders blocks by file, then by line and column as numbers.
func byPlace(a, b CoverageBlock) int {
	return cmp.Or(
		cmp.Compare(a.File, b.File),
		cmp.Compare(a.Line, b.Line),
		cmp.Compare(a.Column, b.Column),
		cmp.Compare(a.EndLine, b.EndLine),
		cmp.Compare(a.EndColumn, b.EndColumn),
	)
}
