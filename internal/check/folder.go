// Folder limit check: counts the Go source files in each folder and reports
// the folders that hold more than the configured limit, without reading
// files or running external programs.

package check

import (
	"maps"
	"path"
	"slices"

	"github.com/spacelions/zhongkui/internal/lang/golang"
	"github.com/spacelions/zhongkui/internal/report"
)

// FolderFiles is the folder limit check. Of paths, it counts the Go source
// files in each folder, apart from those in the folders below, and returns
// the folders that hold more than limit, sorted by name. The top folder is
// ".". When limit is 0 or negative, the check is disabled and reports none.
func FolderFiles(limit int, paths []string) report.FolderReport {
	if limit <= 0 {
		return report.FolderReport{Limit: limit}
	}
	count := map[string]int{}
	for _, p := range paths {
		if golang.IsSource(p) {
			count[path.Dir(p)]++
		}
	}
	var over []report.Folder
	for _, dir := range slices.Sorted(maps.Keys(count)) {
		if count[dir] > limit {
			over = append(over, report.Folder{Path: dir, Files: count[dir]})
		}
	}
	return report.FolderReport{Limit: limit, Over: over}
}
