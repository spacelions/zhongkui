package report

import (
	"fmt"
	"strings"
	"testing"
)

func TestFoldersReport(t *testing.T) {
	got := Folders(FolderReport{
		Limit: 8,
		Over: []Folder{
			{Path: ".", Files: 12},
			{Path: "internal/example", Files: 9},
		},
	})
	want := "folders over the product file limit (limit 8):\n" +
		"  .: 12 files\n" +
		"  internal/example: 9 files\n" +
		"split each folder by what its parts belong to.\n"
	if got != want {
		t.Errorf("Folders =\n%q\nwant:\n%q", got, want)
	}
}

// Unlike the files of a report on added lines, every folder is listed.
func TestFoldersReportListsEveryFolder(t *testing.T) {
	over := make([]Folder, 3*MaxLinesReportFiles)
	for i := range over {
		over[i] = Folder{Path: fmt.Sprintf("d%02d", i), Files: 2}
	}
	got := Folders(FolderReport{Limit: 1, Over: over})
	if strings.Count(got, ": 2 files\n") != len(over) ||
		strings.Contains(got, "more") {
		t.Errorf("Folders =\n%s", got)
	}
}
