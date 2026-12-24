package report

import "testing"

// TestLintMessageEndingInNewline checks that a newline at the end of a
// message does not print a line of bare spaces.
func TestLintMessageEndingInNewline(t *testing.T) {
	got := Lint([]Finding{{
		Rule: "lll", File: "a.go", Line: 1, Column: 1,
		Message: "line 1\nline 2\n",
	}})
	want := "lint findings:\n  a.go:1:1: lll: line 1\n    line 2\n"
	if got != want {
		t.Errorf("Lint = %q, want %q", got, want)
	}
}
