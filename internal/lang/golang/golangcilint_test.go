package golang

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/spacelions/zhongkui/internal/report"
)

// The files in testdata are what golangci-lint 2.16.0 wrote to standard
// output, run with --output.json.path=stdout and --show-stats=false unless
// a test says otherwise. Each is cut down to a few entries of the long list
// of linters at its end.

// fixture returns the content of the file name in testdata.
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// issues are the findings in testdata/issues.json: zhongkui's own
// configuration on a file with six issues, two of them at one place.
var issues = []report.Finding{
	{
		Rule: "depguard", File: "internal/check/bad.go", Line: 4, Column: 2,
		Message: "import 'os/exec' is not allowed from list " +
			"'judging-stays-pure': judging code never starts a process",
	},
	{
		Rule: "depguard", File: "internal/check/bad.go", Line: 4, Column: 2,
		Message: "import 'os/exec' is not allowed from list " +
			"'processes-and-http-stay-outside': " +
			"only the outside-world packages start processes",
	},
	{
		Rule: "gofumpt", File: "internal/check/bad.go", Line: 7, Column: 1,
		Message: "File is not properly formatted",
	},
	{
		Rule: "lll", File: "internal/check/bad.go", Line: 9, Column: 1,
		Message: "The line is 82 characters long, " +
			"which exceeds the maximum of 80 characters.",
	},
	{
		Rule: "noctx", File: "internal/check/bad.go", Line: 8, Column: 18,
		Message: "os/exec.Command must not be called. " +
			"use os/exec.CommandContext",
	},
	{
		Rule: "revive", File: "internal/check/bad.go", Line: 7, Column: 1,
		Message: "exported: exported function Bad should have comment " +
			"or be unexported",
	},
}

// compileErrors are the findings in testdata/typecheck.json: two packages
// that do not compile. golangci-lint gives no column for them.
var compileErrors = []report.Finding{
	{
		Rule: "typecheck", File: "a.go", Line: 1,
		Message: ": # example.com/m\n" +
			"./a.go:5:2: declared and not used: x\n" +
			"./a.go:6:2: declared and not used: y",
	},
	{
		Rule: "typecheck", File: "b/b.go", Line: 1,
		Message: ": # example.com/m/b\n" +
			"b/b.go:3:12: undefined: undefinedThing",
	},
}

func TestLintFindings(t *testing.T) {
	tests := []struct {
		name    string
		fixture string
		code    int
		want    []report.Finding
	}{
		{"issues", "issues.json", 1, issues},
		// As with run.issues-exit-code: 0 in the configuration.
		{"issues with exit code 0", "issues.json", 0, issues},
		{"compile errors", "typecheck.json", 1, compileErrors},
		{"no issues", "clean.json", 0, nil},
		{"no issues with exit code 1", "clean.json", 1, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Whatever the lint command wrote to standard error, here a
			// warning from nix, says nothing about the results.
			stderr := []byte("warning: Git tree '/src/m' is dirty\n")
			got, err := LintFindings(fixture(t, tt.fixture), stderr, tt.code)
			if err != nil {
				t.Fatalf("LintFindings: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("LintFindings =\n%v\nwant\n%v", got, tt.want)
			}
		})
	}
}

func TestLintFindingsErrors(t *testing.T) {
	// What golangci-lint wrote to standard error for a configuration that
	// enables an unknown linter.
	unknownLinter := "Error: unknown linters: 'nosuchlinter', " +
		"run 'golangci-lint help linters' to see the list of " +
		"supported linters\n" +
		"The command is terminated due to an error: unknown linters: " +
		"'nosuchlinter', run 'golangci-lint help linters' to see the " +
		"list of supported linters"
	// And for the package pattern ./nosuch/..., which matches nothing.
	nosuch := `level=error msg="[linters_context] typechecking error: ` +
		`pattern ./nosuch/...: lstat ./nosuch/: no such file or directory"`
	tests := []struct {
		name   string
		stdout []byte
		stderr string
		code   int
		want   string
	}{
		{
			name:   "could not lint",
			stderr: unknownLinter + "\n",
			code:   3,
			want:   "golangci-lint exited with code 3:\n" + unknownLinter,
		},
		{
			name:   "results with exit code 7",
			stdout: fixture(t, "nosuch.json"),
			stderr: nosuch + "\n",
			code:   7,
			want:   "golangci-lint exited with code 7:\n" + nosuch,
		},
		{
			// os/exec gives -1 for a program that a signal killed.
			name: "killed without a word",
			code: -1,
			want: "golangci-lint exited with code -1:",
		},
		{
			// As when nix cannot enter the dev shell.
			name:   "nothing on standard output",
			stderr: "error: syntax error, unexpected ';'\n",
			code:   1,
			want: "cannot read golangci-lint's results: " +
				"unexpected end of JSON input\n" +
				"error: syntax error, unexpected ';'",
		},
		{
			// Without --show-stats=false.
			name:   "statistics after the results",
			stdout: fixture(t, "with-stats.txt"),
			code:   0,
			want: "cannot read golangci-lint's results: " +
				"invalid character '0' after top-level value",
		},
		{
			// As when the configuration also asks for text on standard
			// output.
			name:   "text before the results",
			stdout: fixture(t, "with-text.txt"),
			code:   1,
			want: "cannot read golangci-lint's results: " +
				"invalid character 'i' looking for beginning of value",
		},
		{
			// As from another tool that writes JSON, and leaves its
			// standard error without a last newline.
			name:   "no list of issues",
			stdout: []byte(`{"Report":{"Linters":[]}}` + "\n"),
			stderr: "3 files checked",
			code:   0,
			want: `cannot read golangci-lint's results: no "Issues" list` +
				"\n3 files checked",
		},
		{
			name:   "null for the list of issues",
			stdout: []byte(`{"Issues":null,"Report":{"Linters":[]}}` + "\n"),
			code:   1,
			want:   `cannot read golangci-lint's results: no "Issues" list`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := LintFindings(tt.stdout, []byte(tt.stderr), tt.code)
			if err == nil {
				t.Fatalf("LintFindings = %v, want an error", got)
			}
			if err.Error() != tt.want {
				t.Errorf("error =\n%s\nwant\n%s", err, tt.want)
			}
		})
	}
}
