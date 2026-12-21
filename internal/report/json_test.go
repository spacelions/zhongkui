package report

import "testing"

func TestCommandsJSON(t *testing.T) {
	got := CommandsJSON("security", []Command{
		{
			Key: "security", Line: `echo "<a> & <b>" >&2; exit 1`,
			ExitCode: 1, Output: "<a> & <b>\n",
		},
		{Key: "security", Line: "exit 2", ExitCode: 2},
	})
	want := `{
  "part": "security",
  "failed": [
    "echo \"<a> & <b>\" >&2; exit 1",
    "exit 2"
  ]
}
`
	if got != want {
		t.Errorf("CommandsJSON =\n%s\nwant\n%s", got, want)
	}
}

// TestCommandsJSONNoneFailed checks that no failed commands give an empty
// list, not null.
func TestCommandsJSONNoneFailed(t *testing.T) {
	want := "{\n  \"part\": \"build\",\n  \"failed\": []\n}\n"
	for _, failed := range [][]Command{nil, {}} {
		if got := CommandsJSON("build", failed); got != want {
			t.Errorf("CommandsJSON(%#v) = %q, want %q", failed, got, want)
		}
	}
}

func TestLintJSON(t *testing.T) {
	// In golangci-lint's own order, by linter, not in the reports' order.
	got := LintJSON([]Finding{
		{
			Rule: "gosec", File: "b.go", Line: 20, Column: 9,
			Message: "G115: integer overflow conversion int -> int32",
		},
		{
			Rule: "lll", File: "a.go", Line: 12, Column: 1,
			Message: "The line is 95 characters long",
		},
		{
			Rule: "typecheck", File: "a.go", Line: 1,
			Message: ": # example.com/m\n./a.go:5:2: declared and not used: x",
		},
	})
	want := `{
  "part": "lint",
  "findings": [
    {
      "rule": "typecheck",
      "file": "a.go",
      "line": 1,
      "column": 0,
      "message": ": # example.com/m\n./a.go:5:2: declared and not used: x"
    },
    {
      "rule": "lll",
      "file": "a.go",
      "line": 12,
      "column": 1,
      "message": "The line is 95 characters long"
    },
    {
      "rule": "gosec",
      "file": "b.go",
      "line": 20,
      "column": 9,
      "message": "G115: integer overflow conversion int -> int32"
    }
  ]
}
`
	if got != want {
		t.Errorf("LintJSON =\n%s\nwant\n%s", got, want)
	}
}

// TestLintJSONNoFindings checks that no findings give an empty list, not
// null.
func TestLintJSONNoFindings(t *testing.T) {
	want := "{\n  \"part\": \"lint\",\n  \"findings\": []\n}\n"
	for _, findings := range [][]Finding{nil, {}} {
		if got := LintJSON(findings); got != want {
			t.Errorf("LintJSON(%#v) = %q, want %q", findings, got, want)
		}
	}
}
