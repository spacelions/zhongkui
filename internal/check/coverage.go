// Coverage check: groups the statements that tests can cover by the threshold
// that applies to them, and judges each group, without reading files or
// running external programs.

package check

import (
	"errors"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/config"
	"github.com/spacelions/zhongkui/internal/report"
)

// defaultGroup names the group of the code that no override takes. An
// override's name starts with a dot, so none has this one.
const defaultGroup = "default"

// Coverage is the coverage check. It leaves out the blocks in cfg's excluded
// areas first, then puts each other block in the group of the narrowest
// override that holds its file, or else in the default group, which comes
// last. A group is too low when less than its threshold is covered, of all
// its statements together. One without statements matched no code, and is
// never too low.
//
// It cannot judge without a default threshold, or when no statement is left.
func Coverage(
	cfg config.Coverage, blocks []report.CoverageBlock,
) (report.CoverageReport, error) {
	if cfg.Threshold == nil {
		return report.CoverageReport{},
			errors.New("coverage.threshold is not set")
	}
	groups := make([]report.CoverageGroup, 0, len(cfg.Overrides)+1)
	for _, o := range cfg.Overrides {
		groups = append(groups,
			report.CoverageGroup{Name: o.Name, Threshold: o.Threshold})
	}
	groups = append(groups,
		report.CoverageGroup{Name: defaultGroup, Threshold: *cfg.Threshold})
	total := 0
	for _, b := range blocks {
		if slices.ContainsFunc(cfg.Exclude, func(a config.Area) bool {
			return holds(a, b.File)
		}) {
			continue
		}
		total += b.Statements
		g := &groups[groupOf(cfg.Overrides, b.File)]
		g.Total += b.Statements
		switch {
		case b.Covered:
			g.Covered += b.Statements
		case b.Statements > 0:
			g.Uncovered = append(g.Uncovered, b)
		}
	}
	if total == 0 {
		return report.CoverageReport{}, errors.New(
			"the coverage data has no statement outside coverage.exclude",
		)
	}
	low := false
	for i, g := range groups {
		// Whole numbers, so nothing is rounded into a pass.
		groups[i].TooLow = g.Covered*100 < g.Threshold*g.Total
		low = low || groups[i].TooLow
	}
	return report.CoverageReport{Groups: groups, TooLow: low}, nil
}

// groupOf returns the index of the narrowest of overrides that holds file, or
// the number of overrides, the default group's index, when none does.
func groupOf(overrides []config.Override, file string) int {
	best := len(overrides)
	for i, o := range overrides {
		if holds(o.Area, file) &&
			(best == len(overrides) || narrower(o.Area, overrides[best].Area)) {
			best = i
		}
	}
	return best
}

// narrower reports whether a is narrower than b, when both hold one file: its
// folder is deeper, or it is the same folder without what is below.
func narrower(a, b config.Area) bool {
	if len(a.Folder) != len(b.Folder) {
		return len(a.Folder) > len(b.Folder)
	}
	return !a.Below
}

// holds reports whether file, a path from the top directory, is in a.
func holds(a config.Area, file string) bool {
	rest, ok := strings.CutPrefix(file, a.Folder)
	return ok && (a.Below || !strings.Contains(rest, "/"))
}
