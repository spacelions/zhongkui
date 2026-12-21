package report

import "testing"

func TestLint(t *testing.T) {
	// In golangci-lint's own order, by linter, with one finding twice.
	findings := []Finding{
		{
			Rule: "depguard", File: "a.go", Line: 3, Column: 2,
			Message: "import 'os/exec' is not allowed from list 'pure'",
		},
		{
			Rule: "lll", File: "a.go", Line: 12, Column: 1,
			Message: "The line is 95 characters long",
		},
		{
			Rule: "noctx", File: "a.go", Line: 9, Column: 18,
			Message: "os/exec.Command must not be called",
		},
		{
			Rule: "revive", File: "b/b.go", Line: 301,
			Message: "file-length-limit: file length is 301 lines",
		},
		{
			Rule: "typecheck", File: "a.go", Line: 1,
			Message: ": # example.com/m\n" +
				"./a.go:5:2: declared and not used: x\n" +
				"./a.go:6:2: declared and not used: y",
		},
		{
			Rule: "lll", File: "a.go", Line: 12, Column: 1,
			Message: "The line is 95 characters long",
		},
	}
	want := "lint findings:\n" +
		"  a.go:1: typecheck: : # example.com/m\n" +
		"    ./a.go:5:2: declared and not used: x\n" +
		"    ./a.go:6:2: declared and not used: y\n" +
		"  a.go:3:2: depguard: import 'os/exec' is not allowed from list 'pure'\n" +
		"  a.go:9:18: noctx: os/exec.Command must not be called\n" +
		"  a.go:12:1: lll: The line is 95 characters long\n" +
		"  a.go:12:1: lll: The line is 95 characters long\n" +
		"  b/b.go:301: revive: file-length-limit: file length is 301 lines\n"
	if got := Lint(findings); got != want {
		t.Errorf("Lint =\n%s\nwant\n%s", got, want)
	}
}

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
