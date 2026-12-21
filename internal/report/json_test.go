package report

import (
	"reflect"
	"testing"
)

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

func TestReadResult(t *testing.T) {
	tests := []struct {
		data string
		want Result
	}{
		{
			`{"part": "build", "ran": ["go build ./..."], "failed": []}`,
			Result{Part: "build", Ran: []string{"go build ./..."}, Failed: []string{}},
		},
		// White space around it is fine, and so is a result that zk verify
		// wrote.
		{
			"\n " + CommandsJSON("security",
				[]Command{{Line: "a"}, {Line: "b", ExitCode: 1}},
				[]Command{{Line: "b", ExitCode: 1}}) + "\n",
			Result{
				Part: "security", Ran: []string{"a", "b"}, Failed: []string{"b"},
			},
		},
		{
			`{"part": "test", "ran": [], "failed": ["go test ./..."]}`,
			Result{Part: "test", Ran: []string{}, Failed: []string{"go test ./..."}},
		},
		{
			LintJSON([]string{"golangci-lint run ./..."}, []Finding{
				{Rule: "lll", File: "a.go", Line: 3, Message: "long"},
			}),
			Result{
				Part: "lint", Ran: []string{"golangci-lint run ./..."},
				Findings: []Finding{
					{Rule: "lll", File: "a.go", Line: 3, Message: "long"},
				},
			},
		},
	}
	for _, tt := range tests {
		got := ReadResult("dir/r.json", []byte(tt.data))
		want := ResultFile{Path: "dir/r.json", Result: tt.want}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("ReadResult(%q) = %#v, want %#v", tt.data, got, want)
		}
	}
}

// finding is a finding as LintJSON writes it.
const finding = `{"rule": "lll", "file": "a.go", "line": 3, "column": 0,` +
	` "message": "long"}`

func TestReadResultProblems(t *testing.T) {
	tests := []struct {
		name, data, want string
	}{
		{"empty", "", "the file is empty"},
		{"white space", " \n\t", "the file is empty"},
		{
			"not JSON", "build passed",
			"not JSON: invalid character 'b' looking for beginning of value",
		},
		{"cut short", `{"part": "build"`, "not JSON: unexpected end of JSON input"},
		{"cut after a key", `{"part":`, "not JSON: unexpected end of JSON input"},
		{
			"closed with a bracket", `{"part": "build"]`,
			"not JSON: invalid character ']' after object key:value pair",
		},
		{
			"key not a string", `{1: "build"}`,
			"not JSON: object member name must be a string",
		},
		{
			"a list", `[{"part": "build", "ran": [], "failed": []}]`,
			"not a JSON object",
		},
		{"a string", `"build"`, "not a JSON object"},
		{"null", "null", "not a JSON object"},
		{"no part", `{"ran": [], "failed": []}`, `no "part"`},
		{"null part", `{"part": null, "ran": [], "failed": []}`, `no "part"`},
		{
			"part not a string", `{"part": 1, "ran": [], "failed": []}`,
			`"part" is not a string`,
		},
		{
			"unknown part", `{"part": "deploy", "ran": [], "failed": []}`,
			`unknown part "deploy"`,
		},
		{
			"part in another case", `{"part": "Build", "ran": [], "failed": []}`,
			`unknown part "Build"`,
		},
		{
			"extra field",
			`{"part": "build", "ran": [], "failed": [], "passed": true}`,
			`build: unknown field "passed"`,
		},
		// encoding/json would take a key in another case for the field.
		{
			"field in another case",
			`{"part": "build", "ran": [], "Failed": ["go build ./..."]}`,
			`build: unknown field "Failed"`,
		},
		{
			"two extra fields, first by name",
			`{"part": "build", "ran": [], "failed": [], "z": 1, "a": 1}`,
			`build: unknown field "a"`,
		},
		{"no failed", `{"part": "build", "ran": []}`, `build: no "failed" list`},
		{
			"null failed", `{"part": "test", "ran": [], "failed": null}`,
			`test: no "failed" list`,
		},
		// SPA-154's results had no "ran".
		{"no ran", `{"part": "build", "failed": []}`, `build: no "ran" list`},
		{
			"null ran", `{"part": "security", "ran": null, "failed": []}`,
			`security: no "ran" list`,
		},
		{
			"lint without ran", `{"part": "lint", "findings": []}`,
			`lint: no "ran" list`,
		},
		{
			"lint with null ran", `{"part": "lint", "ran": null, "findings": []}`,
			`lint: no "ran" list`,
		},
		{
			"lint without findings", `{"part": "lint", "ran": []}`,
			`lint: no "findings" list`,
		},
		{
			"lint with null findings",
			`{"part": "lint", "ran": [], "findings": null}`,
			`lint: no "findings" list`,
		},
		{
			"lint with failed",
			`{"part": "lint", "ran": [], "failed": []}`,
			`lint: unknown field "failed"`,
		},
		{
			"build with findings",
			`{"part": "build", "ran": [], "findings": []}`,
			`build: unknown field "findings"`,
		},
		{
			"two results",
			`{"part": "build", "ran": [], "failed": []}` +
				`{"part": "build", "ran": [], "failed": []}`,
			"something follows the result",
		},
		{
			"text after it",
			`{"part": "build", "ran": [], "failed": []} ok`,
			"something follows the result",
		},
		{
			"ran not a list",
			`{"part": "build", "ran": "go build ./...", "failed": []}`,
			`build: "ran" is not a list`,
		},
		{
			"finding line not a number",
			`{"part": "lint", "ran": [], "findings": [` +
				`{"rule": "lll", "file": "a.go", "line": "3", "column": 0,` +
				` "message": "long"}]}`,
			`lint: finding 1: "line" is not a whole number`,
		},
		{
			"finding with an extra field",
			`{"part": "lint", "ran": [], "findings": [` +
				`{"rule": "lll", "file": "a.go", "line": 3, "column": 0,` +
				` "message": "long", "severity": "error"}]}`,
			`lint: finding 1: unknown field "severity"`,
		},
		// encoding/json would let the last value under a key win.
		{
			"failed twice",
			`{"part": "build", "ran": ["go build ./..."],` +
				` "failed": ["go build ./..."], "failed": []}`,
			`duplicate field "failed"`,
		},
		{
			"ran twice",
			`{"part": "build", "ran": [], "ran": ["go build ./..."],` +
				` "failed": []}`,
			`duplicate field "ran"`,
		},
		{
			"part twice",
			`{"part": "test", "part": "build", "ran": ["go build ./..."],` +
				` "failed": []}`,
			`duplicate field "part"`,
		},
		{
			"findings twice",
			`{"part": "lint", "ran": ["golangci-lint run ./..."],` +
				` "findings": [` + finding + `], "findings": []}`,
			`duplicate field "findings"`,
		},
		{
			"a finding's key twice",
			`{"part": "lint", "ran": [], "findings": [{"rule": "lll",` +
				` "rule": "", "file": "a.go", "line": 3, "column": 0,` +
				` "message": "long"}]}`,
			`lint: finding 1: duplicate field "rule"`,
		},
		// encoding/json would decode a null item as a zero value.
		{
			"null in ran",
			`{"part": "build", "ran": ["go build ./...", null], "failed": []}`,
			`build: item 2 of "ran" is null`,
		},
		{
			"null in failed", `{"part": "test", "ran": [], "failed": [null]}`,
			`test: item 1 of "failed" is null`,
		},
		{
			"null in findings",
			`{"part": "lint", "ran": [], "findings": [null]}`,
			`lint: item 1 of "findings" is null`,
		},
		{
			"ran item not a string",
			`{"part": "build", "ran": [1], "failed": []}`,
			`build: item 1 of "ran" is not a string`,
		},
		{
			"failed not a list", `{"part": "test", "ran": [], "failed": {}}`,
			`test: "failed" is not a list`,
		},
		{
			"finding key in another case",
			`{"part": "lint", "ran": [], "findings": [{"Rule": "lll",` +
				` "file": "a.go", "line": 3, "column": 0, "message": "long"}]}`,
			`lint: finding 1: unknown field "Rule"`,
		},
		{
			"finding without a key",
			`{"part": "lint", "ran": [], "findings": [{"rule": "lll",` +
				` "file": "a.go", "line": 3, "message": "long"}]}`,
			`lint: finding 1: no "column"`,
		},
		{
			"finding with a null value",
			`{"part": "lint", "ran": [], "findings": [{"rule": "lll",` +
				` "file": "a.go", "line": 3, "column": 0, "message": null}]}`,
			`lint: finding 1: "message" is null`,
		},
		{
			"finding not an object",
			`{"part": "lint", "ran": [], "findings": [` + finding + `, 3]}`,
			`lint: finding 2: not a JSON object`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ReadResult("r.json", []byte(tt.data))
			want := ResultFile{Path: "r.json", Problem: tt.want}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("ReadResult(%q) = %#v, want %#v", tt.data, got, want)
			}
		})
	}
}
