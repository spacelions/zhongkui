package report

import (
	"fmt"
	"strings"
	"testing"
)

func TestLinesReportWithinCap(t *testing.T) {
	got := PullRequestLines(LinesReport{
		Limit:      1000,
		TotalAdded: 1200,
		Exceeded:   true,
		Files: []LinesFile{
			{Path: "internal/big.go", Added: 800},
			{Path: "internal/other.go", Added: 400},
		},
	})
	want := "product code too large: 1200 added lines (limit 1000)\n" +
		"  internal/big.go: +800\n" +
		"  internal/other.go: +400\n" +
		"split this change into smaller pull requests.\n"
	if got != want {
		t.Errorf("PullRequestLines =\n%q\nwant:\n%q", got, want)
	}
}

func TestLinesReportCapAndOverflow(t *testing.T) {
	makeFiles := func(n int) []LinesFile {
		files := make([]LinesFile, n)
		for i := range n {
			files[i] = LinesFile{
				Path:  fmt.Sprintf("internal/f%02d.go", i+1),
				Added: 100 - i,
			}
		}
		return files
	}

	exact := PullRequestLines(LinesReport{
		Limit:      100,
		TotalAdded: 1810,
		Exceeded:   true,
		Files:      makeFiles(MaxLinesReportFiles),
	})
	if strings.Contains(exact, "... and") {
		t.Errorf("exact cap report unexpectedly truncated:\n%s", exact)
	}

	oneExtra := PullRequestLines(LinesReport{
		Limit:      100,
		TotalAdded: 1890,
		Exceeded:   true,
		Files:      makeFiles(MaxLinesReportFiles + 1),
	})
	if !strings.Contains(oneExtra, "  ... and 1 more file\n") ||
		strings.Contains(oneExtra, "f21.go") {
		t.Errorf("one extra file report wrong:\n%s", oneExtra)
	}

	threeExtra := PullRequestLines(LinesReport{
		Limit:      100,
		TotalAdded: 2047,
		Exceeded:   true,
		Files:      makeFiles(MaxLinesReportFiles + 3),
	})
	if !strings.Contains(threeExtra, "  ... and 3 more files\n") ||
		strings.Contains(threeExtra, "f21.go") ||
		!strings.HasSuffix(
			threeExtra, "split this change into smaller pull requests.\n",
		) {
		t.Errorf("three extra files report wrong:\n%s", threeExtra)
	}
}
