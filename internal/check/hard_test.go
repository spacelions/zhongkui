package check

import (
	"reflect"
	"testing"

	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/report"
)

// every declares a command for each part, two for security.
var every = config.Commands{
	Build:    "go build ./...",
	Lint:     "golangci-lint run ./...",
	Test:     "go test ./...",
	Security: []string{"gitleaks git", "govulncheck ./..."},
}

// file returns a file that holds the result of part, with ran and failed,
// or for lint the findings.
func file(
	path, part string, ran, failed []string, findings ...report.Finding,
) report.ResultFile {
	return report.ResultFile{Path: path, Result: report.Result{
		Part: part, Ran: ran, Failed: failed, Findings: findings,
	}}
}

func TestHardPassed(t *testing.T) {
	files := []report.ResultFile{
		file("build.json", "build", []string{"go build ./..."}, []string{}),
		file("lint.json", "lint", []string{"golangci-lint run ./..."}, nil),
		file("test.json", "test", []string{"go test ./..."}, []string{}),
		// In another order than declared, and with a command more.
		file("security.json", "security",
			[]string{"govulncheck ./...", "trivy", "gitleaks git"}, []string{}),
	}
	got := Hard(every, files)
	want := report.HardChecks{Parts: []report.PartCheck{
		{Part: "build", Failed: []string{}},
		{Part: "lint"},
		{Part: "test", Failed: []string{}},
		{Part: "security", Failed: []string{}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Hard =\n%+v\nwant\n%+v", got, want)
	}
	if !got.Passed() {
		t.Errorf("Hard = %+v, want it to pass", got)
	}
}

func TestHardFailed(t *testing.T) {
	finding := report.Finding{Rule: "lll", File: "a.go", Line: 1}
	files := []report.ResultFile{
		// lint ran an older command, and found a problem.
		file("lint.json", "lint", []string{"golangci-lint run"}, nil, finding),
		file("test.json", "test", []string{"go test ./..."},
			[]string{"go test ./..."}),
		file("security.json", "security", []string{"gitleaks git"},
			[]string{}),
	}
	got := Hard(every, files)
	want := report.HardChecks{Parts: []report.PartCheck{
		{Part: "build", Missing: true},
		{
			Part:     "lint",
			NotRan:   []string{"golangci-lint run ./..."},
			Findings: []report.Finding{finding},
		},
		{Part: "test", Failed: []string{"go test ./..."}},
		{
			Part:   "security",
			NotRan: []string{"govulncheck ./..."},
			Failed: []string{},
		},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Hard =\n%+v\nwant\n%+v", got, want)
	}
}

// TestHardDeclaredTwice checks that a command declared twice must have
// run twice.
func TestHardDeclaredTwice(t *testing.T) {
	cmds := config.Commands{Security: []string{"scan", "scan"}}
	got := Hard(cmds, []report.ResultFile{
		file("s.json", "security", []string{"scan"}, []string{}),
	})
	want := []report.PartCheck{
		{Part: "security", NotRan: []string{"scan"}, Failed: []string{}},
	}
	if !reflect.DeepEqual(got.Parts, want) {
		t.Errorf("Hard = %+v, want parts %+v", got, want)
	}
}

func TestHardFiles(t *testing.T) {
	cmds := config.Commands{Build: "go build ./...", Test: "go test ./..."}
	unreadable := []report.ResultFile{
		{Path: "a.json", Problem: "the file is empty"},
		{Path: "x/b.json", Problem: `unknown part "deploy"`},
	}
	files := []report.ResultFile{
		unreadable[0],
		// build twice, both passing: neither is judged.
		file("build.json", "build", []string{"go build ./..."}, []string{}),
		file("x/build.json", "build", []string{"go build ./..."}, []string{}),
		file("test.json", "test", []string{"go test ./..."}, []string{}),
		unreadable[1],
		// security, not declared, once failing and twice passing.
		file("lint.json", "lint", []string{}, nil, report.Finding{Rule: "lll"}),
		file("s1.json", "security", []string{"scan"}, []string{}),
		file("s2.json", "security", []string{"scan"}, []string{}),
	}
	got := Hard(cmds, files)
	want := report.HardChecks{
		Parts: []report.PartCheck{
			{Part: "build", Files: []string{"build.json", "x/build.json"}},
			{Part: "test", Failed: []string{}},
		},
		Unreadable: unreadable,
		Repeated: []report.Repeat{
			{Part: "security", Files: []string{"s1.json", "s2.json"}},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Hard =\n%+v\nwant\n%+v", got, want)
	}
}

// TestHardUndeclared checks that a part that the settings do not declare
// is not judged when it has one result, even a failing one.
func TestHardUndeclared(t *testing.T) {
	cmds := config.Commands{Build: "go build ./...", Security: []string{""}}
	files := []report.ResultFile{
		file("build.json", "build", []string{"go build ./..."}, []string{}),
		file("security.json", "security", []string{"scan"}, []string{"scan"}),
		file("lint.json", "lint", []string{}, nil, report.Finding{Rule: "lll"}),
	}
	got := Hard(cmds, files)
	want := report.HardChecks{Parts: []report.PartCheck{
		{Part: "build", Failed: []string{}},
	}}
	if !reflect.DeepEqual(got, want) || !got.Passed() {
		t.Errorf("Hard =\n%+v\nwant\n%+v", got, want)
	}
	if got := Hard(config.Commands{}, files); !reflect.DeepEqual(
		got, report.HardChecks{},
	) {
		t.Errorf("Hard with nothing declared = %+v, want nothing", got)
	}
}
