package report

import "testing"

// notVerified is how the hard-checks summary ends.
const notVerified = "Not verified yet:\n\n" +
	"- coverage, which CI still checks in a step of its own\n" +
	"- an end-to-end test for every acceptance criterion\n" +
	"- a test that fails before a bug fix and passes after it"

func TestHardChecksCheckRunPassed(t *testing.T) {
	got := HardChecksCheckRun(HardChecks{Parts: []PartCheck{
		{Part: "build"}, {Part: "lint"}, {Part: "test"}, {Part: "security"},
	}})
	want := CheckRun{
		Title: "Hard checks passed",
		Summary: "build: passed\n\nlint: passed\n\ntest: passed\n\n" +
			"security: passed\n\n" + notVerified,
	}
	if got != want {
		t.Errorf("HardChecksCheckRun =\n%+v\nwant\n%+v", got, want)
	}
}

func TestHardChecksCheckRunNoneDeclared(t *testing.T) {
	got := HardChecksCheckRun(HardChecks{})
	want := CheckRun{
		Title:   "No commands declared",
		Summary: "The base branch declares no commands.\n\n" + notVerified,
	}
	if got != want {
		t.Errorf("HardChecksCheckRun =\n%+v\nwant\n%+v", got, want)
	}
	got = HardChecksCheckRun(HardChecks{
		Unreadable: []ResultFile{{Path: "a.json", Problem: "the file is empty"}},
	})
	want = CheckRun{
		Title: "Hard checks failed",
		Summary: "The base branch declares no commands.\n\n" +
			"These files hold no result that zk can read:\n\n" +
			"```\na.json: the file is empty\n```\n\n" + notVerified,
	}
	if got != want {
		t.Errorf("HardChecksCheckRun =\n%+v\nwant\n%+v", got, want)
	}
}

func TestHardChecksCheckRunFailed(t *testing.T) {
	got := HardChecksCheckRun(HardChecks{
		Parts: []PartCheck{
			{Part: "build", Missing: true},
			{
				Part:   "lint",
				NotRan: []string{"golangci-lint run ./..."},
				// Not in the reports' order.
				Findings: []Finding{
					{Rule: "lll", File: "b.go", Line: 2, Column: 1, Message: "long"},
					{Rule: "typecheck", File: "a.go", Line: 1, Message: "x\ny\n"},
				},
			},
			{Part: "test", Files: []string{"test.json", "x/test.json"}},
			{Part: "security", Failed: []string{"echo ```", "exit 1"}},
		},
		Unreadable: []ResultFile{
			{Path: "a.json", Problem: "the file is empty"},
			{Path: "b/c.json", Problem: `unknown part "deploy"`},
		},
		Repeated: []Repeat{
			{Part: "security", Files: []string{"s1.json", "s2.json"}},
		},
	})
	want := CheckRun{
		Title: "Hard checks failed",
		Summary: "build: failed\n\nNo result was handed in.\n\n" +
			"lint: failed\n\n" +
			"These declared commands did not run:\n\n" +
			"```\ngolangci-lint run ./...\n```\n\n" +
			"Lint found these problems:\n\n" +
			"```\na.go:1: typecheck: x\n    y\nb.go:2:1: lll: long\n```\n\n" +
			"test: failed\n\n" +
			"Its result is in more than one file:\n\n" +
			"```\ntest.json\nx/test.json\n```\n\n" +
			"security: failed\n\n" +
			"These commands failed:\n\n" +
			"````\necho ```\nexit 1\n````\n\n" +
			"These files hold no result that zk can read:\n\n" +
			"```\na.json: the file is empty\n" +
			"b/c.json: unknown part \"deploy\"\n```\n\n" +
			"security, which the base branch does not declare, has a result " +
			"in more than one file:\n\n" +
			"```\ns1.json\ns2.json\n```\n\n" + notVerified,
	}
	if got != want {
		t.Errorf("HardChecksCheckRun =\n%s\nwant\n%s", got.Summary, want.Summary)
	}
	if got.Title != want.Title {
		t.Errorf("title %q, want %q", got.Title, want.Title)
	}
}

func TestPassed(t *testing.T) {
	failing := []PartCheck{
		{Part: "build", Missing: true},
		{Part: "build", Files: []string{"a.json", "b.json"}},
		{Part: "build", NotRan: []string{"go build ./..."}},
		{Part: "build", Failed: []string{"go build ./..."}},
		{Part: "lint", Findings: []Finding{{Rule: "lll"}}},
	}
	for _, p := range failing {
		if p.Passed() {
			t.Errorf("%+v passed", p)
		}
		h := HardChecks{Parts: []PartCheck{{Part: "test"}, p}}
		if h.Passed() {
			t.Errorf("%+v passed", h)
		}
	}
	passing := HardChecks{Parts: []PartCheck{{Part: "build"}, {Part: "test"}}}
	if !passing.Parts[0].Passed() || !passing.Passed() {
		t.Errorf("%+v failed", passing)
	}
	if !(HardChecks{}).Passed() {
		t.Error("no parts and no files failed")
	}
	for _, h := range []HardChecks{
		{Unreadable: []ResultFile{{Path: "a.json", Problem: "empty"}}},
		{Repeated: []Repeat{{Part: "lint", Files: []string{"a", "b"}}}},
	} {
		if h.Passed() {
			t.Errorf("%+v passed", h)
		}
	}
}
