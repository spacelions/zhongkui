package verdict

import (
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/spacelions/zhongkui/internal/report"
)

// readResults reads every file whose name ends in .json in dir, the
// directory that holds the results of CI's parallel jobs, and in every
// directory below it, and hands each to internal/report to read the result
// in it. It skips other files, and reads no directory as a file, even one
// whose name ends in .json. dir may be a symbolic link to the directory.
// The files come sorted by their paths from dir, with slashes, which name
// them in the results. When dir is not a directory, or a directory or file
// in it cannot be read, the error says why, and there are no results.
func readResults(dir string) ([]report.ResultFile, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("cannot read the results: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("cannot read the results: %s is not a directory",
			dir)
	}
	// os.DirFS, unlike filepath.WalkDir, reads the directory that a
	// symbolic link at dir points to, and names its files by their paths
	// from dir.
	fsys := os.DirFS(dir)
	var files []report.ResultFile
	err = fs.WalkDir(fsys, ".",
		func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				return nil
			}
			if !strings.HasSuffix(name, ".json") {
				return nil
			}
			data, err := fs.ReadFile(fsys, name)
			if err != nil {
				return err
			}
			files = append(files, report.ReadResult(name, data))
			return nil
		})
	if err != nil {
		return nil, fmt.Errorf("cannot read the results in %s: %w", dir, err)
	}
	// WalkDir goes into a directory before the files next to it that sort
	// after it, so a/b.json would come before a.json.
	slices.SortFunc(files, func(a, b report.ResultFile) int {
		return strings.Compare(a.Path, b.Path)
	})
	return files, nil
}
