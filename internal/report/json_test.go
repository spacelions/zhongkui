package report

import "testing"

func TestCommandsJSON(t *testing.T) {
	ran := []Command{
		{
			Key: "security", Line: `echo "<a> & <b>" >&2; exit 1`,
			ExitCode: 1, Output: "<a> & <b>\n",
		},
		{Key: "security", Line: "echo ok", Output: "ok\n"},
		{Key: "security", Line: "exit 2", ExitCode: 2},
	}
	got := CommandsJSON("security", ran, []Command{ran[0], ran[2]})
	want := `{
  "part": "security",
  "ran": [
    "echo \"<a> & <b>\" >&2; exit 1",
    "echo ok",
    "exit 2"
  ],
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
	ran := []Command{{Key: "build", Line: "go build ./..."}}
	want := "{\n  \"part\": \"build\",\n" +
		"  \"ran\": [\n    \"go build ./...\"\n  ],\n  \"failed\": []\n}\n"
	for _, failed := range [][]Command{nil, {}} {
		if got := CommandsJSON("build", ran, failed); got != want {
			t.Errorf("CommandsJSON(%#v) = %q, want %q", failed, got, want)
		}
	}
}

// TestCommandsJSONNoneRan checks that no commands that ran give empty
// lists, not null.
func TestCommandsJSONNoneRan(t *testing.T) {
	want := "{\n  \"part\": \"build\",\n  \"ran\": [],\n  \"failed\": []\n}\n"
	for _, ran := range [][]Command{nil, {}} {
		if got := CommandsJSON("build", ran, nil); got != want {
			t.Errorf("CommandsJSON(%#v) = %q, want %q", ran, got, want)
		}
	}
}

func TestLintJSON(t *testing.T) {
	// In golangci-lint's own order, by linter, not in the reports' order.
	got := LintJSON([]string{"golangci-lint run ./..."}, []Finding{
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
  "ran": [
    "golangci-lint run ./..."
  ],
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

// TestLintJSONNoFindings checks that no findings, and no lint command
// that ran, give empty lists, not null.
func TestLintJSONNoFindings(t *testing.T) {
	want := "{\n  \"part\": \"lint\",\n  \"ran\": [],\n  \"findings\": []\n}\n"
	for _, ran := range [][]string{nil, {}} {
		for _, findings := range [][]Finding{nil, {}} {
			if got := LintJSON(ran, findings); got != want {
				t.Errorf("LintJSON(%#v, %#v) = %q, want %q", ran, findings, got,
					want)
			}
		}
	}
}
