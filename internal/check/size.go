// Product code size check: totals added lines across non-excluded files and
// reports whether they exceed the configured limit, without reading files or
// running external programs.

package check

import (
	"cmp"
	"slices"

	"github.com/spacelions/zhongkui/internal/report"
)

// Size is the product code size check. It totals the added lines across
// files, drops entries with no added lines, and sorts the rest by added lines
// descending and path ascending. When limit is 0 or negative, the check is
// disabled and reports no excess.
func Size(limit int, files []report.SizeFile) report.SizeReport {
	if limit <= 0 {
		return report.SizeReport{Limit: limit}
	}
	var counted []report.SizeFile
	total := 0
	for _, f := range files {
		if f.Added <= 0 {
			continue
		}
		counted = append(counted, f)
		total += f.Added
	}
	slices.SortFunc(counted, func(a, b report.SizeFile) int {
		return cmp.Or(
			cmp.Compare(b.Added, a.Added),
			cmp.Compare(a.Path, b.Path),
		)
	})
	return report.SizeReport{
		Limit:      limit,
		TotalAdded: total,
		Exceeded:   total > limit,
		Files:      counted,
	}
}

// Throwaway probe layer 1.
