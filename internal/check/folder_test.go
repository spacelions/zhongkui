package check

import (
	"slices"
	"testing"

	"github.com/spacelions/zhongkui/internal/report"
)

func TestFolderFilesDisabled(t *testing.T) {
	paths := []string{"a.go", "b.go"}
	for _, limit := range []int{0, -10} {
		got := FolderFiles(limit, paths)
		if got.Limit != limit || len(got.Over) != 0 {
			t.Errorf("FolderFiles(%d) = %+v, want none over", limit, got)
		}
	}
}

func TestFolderFilesCountsEachFolder(t *testing.T) {
	paths := []string{
		"z/1.go", "z/2.go", "z/3.go",
		"top1.go", "top2.go", "top3.go",
		// A folder and the one below it are counted apart.
		"a/1.go", "a/2.go", "a/b/1.go", "a/b/2.go",
		// Only Go source counts.
		"a/README.md", "a/x.txt", "a/x.GO", "a/go.mod",
	}
	orig := slices.Clone(paths)

	// Every folder is at or below the limit.
	got := FolderFiles(3, paths)
	if got.Limit != 3 || len(got.Over) != 0 {
		t.Fatalf("FolderFiles(3) = %+v, want none over", got)
	}

	// Those over it come by name, the top folder as ".".
	got = FolderFiles(2, paths)
	want := []report.Folder{{Path: ".", Files: 3}, {Path: "z", Files: 3}}
	if got.Limit != 2 || !slices.Equal(got.Over, want) {
		t.Errorf("FolderFiles(2) = %+v, want %+v", got, want)
	}

	got = FolderFiles(1, paths)
	want = []report.Folder{
		{Path: ".", Files: 3},
		{Path: "a", Files: 2},
		{Path: "a/b", Files: 2},
		{Path: "z", Files: 3},
	}
	if !slices.Equal(got.Over, want) {
		t.Errorf("FolderFiles(1) = %+v, want %+v", got, want)
	}
	if !slices.Equal(paths, orig) {
		t.Errorf("FolderFiles changed its input: %q", paths)
	}
}
