package report

import (
	"cmp"
	"slices"
)

// Finding is one problem that a check found in the code, in the format that
// every check reporting such problems shares: which rule, where and what.
type Finding struct {
	// Rule names the rule that the problem breaks, such as the linter that
	// reported it.
	Rule string
	// File is the file's path, as the tool that found the problem gave it.
	File string
	// Line is the line number, counting from 1.
	Line int
	// Column is the column number, counting from 1, or 0 when the tool gave
	// none.
	Column int
	// Message says what is wrong. It may run over several lines.
	Message string
}

// sorted returns a copy of findings in the order that reports list them:
// by file, then by line and column as numbers, then by rule and message.
// Findings that are alike in every field are all kept.
func sorted(findings []Finding) []Finding {
	return slices.SortedFunc(slices.Values(findings), func(a, b Finding) int {
		return cmp.Or(
			cmp.Compare(a.File, b.File),
			cmp.Compare(a.Line, b.Line),
			cmp.Compare(a.Column, b.Column),
			cmp.Compare(a.Rule, b.Rule),
			cmp.Compare(a.Message, b.Message),
		)
	})
}

// Count returns how many findings there are. It exists only for a trial pull
// request: no test calls it.
func Count(findings []Finding) int {
	return len(findings)
}
