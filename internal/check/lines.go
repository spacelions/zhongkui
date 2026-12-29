// Pull request line check: totals added lines across non-excluded files and
// reports whether they exceed the configured limit, without reading files or
// running external programs.

package check

import (
	"cmp"
	"slices"

	"github.com/spacelions/zhongkui/internal/report"
)

// PullRequestLines is the pull request line check. It totals the added lines
// across files, drops entries with no added lines, and sorts the rest by added
// lines descending and path ascending. When limit is 0 or negative, the check
// is disabled and reports no excess.
func PullRequestLines(limit int, files []report.LinesFile) report.LinesReport {
	if limit <= 0 {
		return report.LinesReport{Limit: limit}
	}
	var counted []report.LinesFile
	total := 0
	for _, f := range files {
		if f.Added <= 0 {
			continue
		}
		counted = append(counted, f)
		total += f.Added
	}
	slices.SortFunc(counted, func(a, b report.LinesFile) int {
		return cmp.Or(
			cmp.Compare(b.Added, a.Added),
			cmp.Compare(a.Path, b.Path),
		)
	})
	return report.LinesReport{
		Limit:      limit,
		TotalAdded: total,
		Exceeded:   total > limit,
		Files:      counted,
	}
}
