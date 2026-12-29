package check

import (
	"slices"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/report"
)

// coverageSettings returns the settings in data, as config reads them.
func coverageSettings(t *testing.T, data string) config.Coverage {
	t.Helper()
	cfg, err := config.Parse([]byte(data), "main")
	if err != nil {
		t.Fatal(err)
	}
	return cfg.Coverage
}

// ran returns a block of file with that many statements that ran, and missed
// one that did not.
func ran(file string, statements int) report.CoverageBlock {
	return report.CoverageBlock{
		File: file, Line: 1, Statements: statements, Covered: true,
	}
}

func missed(file string, statements int) report.CoverageBlock {
	return report.CoverageBlock{File: file, Line: 2, Statements: statements}
}

func TestCoverageGroups(t *testing.T) {
	cfg := coverageSettings(t, `
[coverage]
threshold = 95
exclude = ["./a/left/...", "./cmd"]

[coverage.overrides]
"./a/..." = 100
"./a/left/out" = 100
"./gone/..." = 100
`)
	got, err := Coverage(cfg, []report.CoverageBlock{
		ran("top.go", 960), missed("b/b.go", 40), ran("a/a.go", 9),
		missed("a/deep/a.go", 1), missed("a/a.go", 0), ran("a/a.go", 0),
		// Left out first, though an override names the same folder.
		missed("a/left/out/x.go", 100), missed("cmd/main.go", 100),
		// Only cmd itself is left out.
		ran("cmd/sub/main.go", 1),
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []report.CoverageGroup{
		{
			Name: "./a/...", Threshold: 100, Covered: 9, Total: 10, TooLow: true,
			Uncovered: []report.CoverageBlock{missed("a/deep/a.go", 1)},
		},
		{Name: "./a/left/out", Threshold: 100},
		{Name: "./gone/...", Threshold: 100},
		{
			Name: "default", Threshold: 95, Covered: 961, Total: 1001,
			Uncovered: []report.CoverageBlock{missed("b/b.go", 40)},
		},
	}
	if !got.TooLow || !slices.EqualFunc(got.Groups, want, sameGroup) {
		t.Errorf("Coverage = %+v, want %+v", got, want)
	}
}

func sameGroup(a, b report.CoverageGroup) bool {
	return a.Name == b.Name && a.Threshold == b.Threshold &&
		a.Covered == b.Covered && a.Total == b.Total && a.TooLow == b.TooLow &&
		slices.Equal(a.Uncovered, b.Uncovered)
}

// The narrowest override that holds a file takes it, whatever the order.
func TestCoveragePrecedence(t *testing.T) {
	names := []string{".", "./...", "./a", "./a/...", "./a/b", "./a/b/..."}
	for file, want := range map[string]string{
		"x.go":       ".",
		"c/x.go":     "./...",
		"ab/x.go":    "./...",
		"a/x.go":     "./a",
		"a/c/x.go":   "./a/...",
		"a/bc/x.go":  "./a/...",
		"a/b/x.go":   "./a/b",
		"a/b/c/x.go": "./a/b/...",
		"a.go":       ".",
	} {
		cfg := coverageSettings(t, "[coverage]\nthreshold = 0\n"+
			"[coverage.overrides]\n\""+strings.Join(names, "\" = 1\n\"")+
			"\" = 1\n")
		for range 2 {
			got, err := Coverage(cfg, []report.CoverageBlock{ran(file, 1)})
			if err != nil {
				t.Fatal(err)
			}
			for _, g := range got.Groups {
				if (g.Total == 1) != (g.Name == want) {
					t.Errorf("%s: group %s has %d statements, want it in %s",
						file, g.Name, g.Total, want)
				}
			}
			slices.Reverse(cfg.Overrides)
		}
	}
}

// Nothing is rounded into a pass.
func TestCoverageThresholds(t *testing.T) {
	for _, tt := range []struct {
		threshold, covered, total int
		low                       bool
	}{
		{95, 95, 100, false},
		{95, 94, 100, true},
		{95, 9499, 10000, true},
		{95, 9500, 10000, false},
		{100, 99999, 100000, true},
		{100, 1, 1, false},
		{1, 0, 1, true},
		{0, 0, 1, false},
		{67, 2, 3, true},
		{66, 2, 3, false},
	} {
		cfg := config.Coverage{Threshold: &tt.threshold}
		got, err := Coverage(cfg, []report.CoverageBlock{
			ran("a.go", tt.covered), missed("a.go", tt.total-tt.covered),
		})
		if err != nil || got.TooLow != tt.low ||
			got.Groups[0].TooLow != tt.low {
			t.Errorf("Coverage(%+v) = %+v, %v", tt, got, err)
		}
	}
}

func TestCoverageCannotJudge(t *testing.T) {
	const nothing = "the coverage data has no statement outside " +
		"coverage.exclude"
	some := []report.CoverageBlock{ran("a.go", 1)}
	for _, tt := range []struct {
		settings string
		blocks   []report.CoverageBlock
		want     string
	}{
		{"", some, "coverage.threshold is not set"},
		{
			"[coverage.overrides]\n\"./...\" = 100\n", some,
			"coverage.threshold is not set",
		},
		{
			"[coverage]\nthreshold = 0\nexclude = [\"./...\"]\n",
			some, nothing,
		},
		{"[coverage]\nthreshold = 0\n", nil, nothing},
		{
			"[coverage]\nthreshold = 0\n",
			[]report.CoverageBlock{ran("a.go", 0), missed("a.go", 0)},
			nothing,
		},
	} {
		got, err := Coverage(coverageSettings(t, tt.settings), tt.blocks)
		if err == nil || err.Error() != tt.want || got.Groups != nil {
			t.Errorf("Coverage(%q) = %+v, %v; want error %q",
				tt.settings, got, err, tt.want)
		}
	}
}
