package report

import "testing"

func TestCoverageReportPasses(t *testing.T) {
	got := Coverage(CoverageReport{Groups: []CoverageGroup{
		{Name: "./a/...", Threshold: 100, Covered: 262, Total: 262},
		{Name: "./gone", Threshold: 100},
		{
			Name: "default", Threshold: 95, Covered: 4431, Total: 4540,
			// Allowed gaps are not listed.
			Uncovered: []CoverageBlock{{File: "b.go", Statements: 109}},
		},
	}})
	want := "coverage:\n" +
		"  ./a/...: 262 of 262 statements, 100.0% (threshold 100%)\n" +
		"  ./gone: matched no code (threshold 100%)\n" +
		"  default: 4431 of 4540 statements, 97.5% (threshold 95%)\n"
	if got != want {
		t.Errorf("Coverage =\n%s\nwant:\n%s", got, want)
	}
}

func TestCoverageReportTooLow(t *testing.T) {
	got := Coverage(CoverageReport{TooLow: true, Groups: []CoverageGroup{
		{
			Name: "./a/...", Threshold: 100, Covered: 246, Total: 248,
			TooLow: true,
			// By file, then line and column as numbers, whatever the order.
			Uncovered: []CoverageBlock{
				{File: "a/b.go", Line: 1, Column: 1, EndLine: 2, EndColumn: 1},
				{File: "a/a.go", Line: 21, Column: 9, EndLine: 23, EndColumn: 3},
				{File: "a/a.go", Line: 3, Column: 17, EndLine: 4, EndColumn: 12},
				{File: "a/a.go", Line: 3, Column: 17, EndLine: 4, EndColumn: 3},
				{File: "a/a.go", Line: 3, Column: 17, EndLine: 3, EndColumn: 20},
				{File: "a/a.go", Line: 3, Column: 4, EndLine: 9, EndColumn: 9},
			},
		},
		{
			Name: "./b", Threshold: 95, Covered: 96, Total: 100,
			Uncovered: []CoverageBlock{{File: "b/allowed.go"}},
		},
		{
			Name: "default", Threshold: 95, Covered: 0, Total: 3, TooLow: true,
			Uncovered: []CoverageBlock{
				{File: "c.go", Line: 1, Column: 2, EndLine: 3, EndColumn: 4},
			},
		},
	}})
	want := "coverage too low:\n" +
		"  ./a/...: 246 of 248 statements, 99.1% (threshold 100%), too low\n" +
		"  ./b: 96 of 100 statements, 96.0% (threshold 95%)\n" +
		"  default: 0 of 3 statements, 0.0% (threshold 95%), too low\n" +
		"not covered in ./a/...:\n" +
		"  a/a.go:3.4,9.9\n" +
		"  a/a.go:3.17,3.20\n" +
		"  a/a.go:3.17,4.3\n" +
		"  a/a.go:3.17,4.12\n" +
		"  a/a.go:21.9,23.3\n" +
		"  a/b.go:1.1,2.1\n" +
		"not covered in default:\n" +
		"  c.go:1.2,3.4\n"
	if got != want {
		t.Errorf("Coverage =\n%s\nwant:\n%s", got, want)
	}
}

// A percentage is cut, so what is below a threshold never reads as if it
// reached it.
func TestCoverageReportCutsPercentages(t *testing.T) {
	for _, tt := range []struct {
		covered, total int
		want           string
	}{
		{9496, 10000, "9496 of 10000 statements, 94.9%"},
		{99999, 100000, "99999 of 100000 statements, 99.9%"},
		{2, 3, "2 of 3 statements, 66.6%"},
		{1, 1000, "1 of 1000 statements, 0.1%"},
		{1, 1001, "1 of 1001 statements, 0.0%"},
	} {
		got := Coverage(CoverageReport{Groups: []CoverageGroup{
			{Name: "default", Covered: tt.covered, Total: tt.total},
		}})
		want := "coverage:\n  default: " + tt.want + " (threshold 0%)\n"
		if got != want {
			t.Errorf("Coverage = %q, want %q", got, want)
		}
	}
}
