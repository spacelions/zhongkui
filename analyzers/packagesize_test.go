package analyzers_test

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"slices"
	"testing"
	"testing/fstest"
)

// limit is the most Go files of product code that one directory may hold.
const limit = 8

// TestPackageSize fails for each directory that holds more than eight Go
// files of product code, so that a package is split by what its parts belong
// to before it grows past that (SPA-294). Product code is what TestNoNolint
// checks: the same directories, and the same files in them.
func TestPackageSize(t *testing.T) {
	over, err := oversized(os.DirFS(".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, msg := range over {
		t.Error(msg)
	}
}

// TestPackageSizeCounts runs the walk on a tree in memory: eight product
// files in a directory pass, whatever else is around them, and a ninth one
// names its directory.
func TestPackageSizeCounts(t *testing.T) {
	tree := fstest.MapFS{"README.md": {}, "internal/a/notes.txt": {}}
	plant := func(dir, format string, n int) {
		for i := range n {
			tree[path.Join(dir, fmt.Sprintf(format, i))] = &fstest.MapFile{}
		}
	}
	plant("cmd/zk", "main%d.go", limit)
	plant("internal/a", "a%d.go", limit)
	plant("internal/a", "a%d_test.go", 2*limit)
	for _, dir := range []string{
		"internal/a/testdata", "internal/a/.hidden", "internal/a/_old",
		"e2e", "e2e/sub", "internal/testutil", ".git", "_tools",
	} {
		plant(dir, "x%d.go", 2*limit)
	}
	if over, err := oversized(tree); err != nil || len(over) != 0 {
		t.Fatalf("eight product files in a directory: got %q, %v; "+
			"want nothing", over, err)
	}

	plant("internal/a", "b%d.go", 1)
	plant("cmd/zk", "extra%d.go", 1)
	want := []string{
		"cmd/zk holds 9 Go files of product code, more than 8; " +
			"split it by what its parts belong to",
		"internal/a holds 9 Go files of product code, more than 8; " +
			"split it by what its parts belong to",
	}
	if over, err := oversized(tree); err != nil || !slices.Equal(over, want) {
		t.Fatalf("a ninth product file: got %q, %v; want %q", over, err, want)
	}
}

// oversized walks root with skip and returns, in the order of their names,
// one message for each directory that holds more than limit Go files of
// product code.
func oversized(root fs.FS) ([]string, error) {
	count := map[string]int{}
	err := fs.WalkDir(root, ".", func(
		name string, entry fs.DirEntry, err error,
	) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir():
			return skip(name)
		case product(name):
			count[path.Dir(name)]++
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	var over []string
	for _, dir := range slices.Sorted(maps.Keys(count)) {
		if count[dir] > limit {
			over = append(over, fmt.Sprintf("%s holds %d Go files of product "+
				"code, more than %d; split it by what its parts belong to",
				dir, count[dir], limit))
		}
	}
	return over, nil
}
