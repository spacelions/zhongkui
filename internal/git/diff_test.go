package git

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDiffStatsBasicAndSpecialPaths(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir
	mkdirAll(t, filepath.Join(dir, "internal"))
	deleteLines := strings.Repeat("delete\n", 10)
	renameLines := strings.Repeat("rename\n", 10)
	pureLines := strings.Repeat("pure\n", 10)
	writeFile(t, dir, "internal/modify.go", "one\ntwo\n")
	writeFile(t, dir, "internal/delete.go", deleteLines)
	writeFile(t, dir, "internal/rename.go", renameLines)
	writeFile(t, dir, "internal/pure.go", pureLines)
	writeFile(t, dir, "internal/bin.dat", "\x00\x01\x02\x03\x04\x05\x06\x07")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "seed")

	// Empty diff returns empty slice.
	got, err := repo.DiffStats(t.Context(), "main", "main", "HEAD", nil)
	if err != nil || len(got) != 0 {
		t.Fatalf("DiffStats(main, HEAD) = %+v, %v; want empty", got, err)
	}

	runGit(t, dir, "checkout", "-q", "-b", "topic")
	writeFile(t, dir, "internal/modify.go", "one\ntwo\nthree\nfour\n")
	runGit(t, dir, "rm", "-q", "internal/delete.go")
	runGit(t, dir, "mv", "internal/rename.go", "internal/renamed.go")
	writeFile(t, dir, "internal/renamed.go", renameLines+"extra1\nextra2\n")
	runGit(t, dir, "mv", "internal/pure.go", "internal/pure2.go")
	runGit(t, dir, "mv", "internal/bin.dat", "internal/bin2.dat")
	writeFile(t, dir, "internal/new.bin", "\x00\xff\xfe\xfd")
	specialPath := "internal/with space \"quote\" and\ttab.go"
	writeFile(t, dir, specialPath, "a\nb\nc\n")
	writeFile(t, dir, "internal/中文.go", "x\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "topic changes")

	// Changes on main after the fork and uncommitted edits do not count.
	runGit(t, dir, "checkout", "-q", "main")
	writeFile(t, dir, "internal/onmain.go", deleteLines)
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "main change")
	runGit(t, dir, "checkout", "-q", "topic")
	writeFile(t, dir, "internal/modify.go", "uncommitted\n")

	want := []FileDiffStat{
		{Path: "internal/bin2.dat", Binary: true},
		{Path: "internal/delete.go", Deleted: 10},
		{Path: "internal/modify.go", Added: 2},
		{Path: "internal/new.bin", Binary: true},
		{Path: "internal/pure2.go"},
		{Path: "internal/renamed.go", Added: 2},
		{Path: specialPath, Added: 3},
		{Path: "internal/中文.go", Added: 1},
	}

	// Hostile config and subdirectory execution do not skew paths or renames.
	runGit(t, dir, "config", "diff.relative", "true")
	runGit(t, dir, "config", "diff.renames", "false")
	runGit(t, dir, "config", "core.quotePath", "true")
	sub := Repo{Dir: filepath.Join(dir, "internal")}
	got, err = sub.DiffStats(t.Context(), "main", "main", "HEAD", nil)
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("DiffStats from subdir =\n%+v, %v\nwant:\n%+v",
			got, err, want)
	}
}

func TestDiffStatsExcludesAndBypassResistance(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir
	mkdirAll(t, filepath.Join(dir, "internal"))
	mkdirAll(t, filepath.Join(dir, "testdata"))
	tenLines := strings.Repeat("line\n", 10)
	writeFile(t, dir, "testdata/tmp.go", tenLines)
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")

	runGit(t, dir, "checkout", "-q", "-b", "topic")
	// Excluded test and markdown files.
	writeFile(t, dir, "root_test.go", tenLines)
	writeFile(t, dir, "internal/sub_test.go", tenLines)
	writeFile(t, dir, "notes.md", tenLines)
	// Case-sensitive test file must still be counted.
	writeFile(t, dir, "big_TEST.go", "a\nb\nc\n")
	// File inside a directory named README.md must still be counted.
	mkdirAll(t, filepath.Join(dir, "README.md"))
	writeFile(t, dir, "README.md/big.go", "a\nb\nc\nd\n")
	// Moving a file out of excluded testdata into product code counts in full.
	runGit(t, dir, "mv", "testdata/tmp.go", "internal/moved.go")
	// Adding .gitattributes marking Go files binary must be ignored because
	// attributes come from the base commit.
	writeFile(t, dir, ".gitattributes", "*.go -diff\n")
	writeFile(t, dir, "internal/.gitattributes", "*.go -diff\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "bypass attempts")

	exclude := []string{
		"**/*_test.go",
		"**/testdata/**",
		"*.md",
	}
	got, err := repo.DiffStats(t.Context(), "main", "main", "HEAD", exclude)
	want := []FileDiffStat{
		{Path: ".gitattributes", Added: 1},
		{Path: "README.md/big.go", Added: 4},
		{Path: "big_TEST.go", Added: 3},
		{Path: "internal/.gitattributes", Added: 1},
		{Path: "internal/moved.go", Added: 10},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("DiffStats =\n%+v, %v\nwant:\n%+v", got, err, want)
	}
}

func TestDiffStatsIgnoresPathspecEnv(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir
	mkdirAll(t, filepath.Join(dir, "internal"))
	runGit(t, dir, "checkout", "-q", "-b", "topic")
	writeFile(t, dir, "small_test.go", strings.Repeat("t\n", 10))
	writeFile(t, dir, "big_TEST.go", "a\nb\nc\n")
	writeFile(t, dir, "internal/prod.go", "1\n2\n3\n4\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "pathspec env test")

	want := []FileDiffStat{
		{Path: "big_TEST.go", Added: 3},
		{Path: "internal/prod.go", Added: 4},
	}
	exclude := []string{"**/*_test.go"}
	for _, envVar := range []string{
		"GIT_LITERAL_PATHSPECS",
		"GIT_ICASE_PATHSPECS",
		"GIT_NOGLOB_PATHSPECS",
		"GIT_GLOB_PATHSPECS",
	} {
		t.Run(envVar, func(t *testing.T) {
			t.Setenv(envVar, "1")
			got, err := repo.DiffStats(t.Context(), "main", "main", "HEAD", exclude)
			if err != nil || !slices.Equal(got, want) {
				t.Fatalf("DiffStats with %s=1 = %+v, %v; want %+v",
					envVar, got, err, want)
			}
		})
	}
	t.Run("GIT_CONFIG_COUNT", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_COUNT", "1")
		t.Setenv("GIT_CONFIG_KEY_0", "core.bigFileThreshold")
		t.Setenv("GIT_CONFIG_VALUE_0", "1")
		got, err := repo.DiffStats(t.Context(), "main", "main", "HEAD", exclude)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("DiffStats with GIT_CONFIG_COUNT = %+v, %v; want %+v",
				got, err, want)
		}
	})
	t.Run("GIT_CONFIG_PARAMETERS", func(t *testing.T) {
		t.Setenv("GIT_CONFIG_PARAMETERS", "'core.bigFileThreshold=1'")
		got, err := repo.DiffStats(t.Context(), "main", "main", "HEAD", exclude)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("DiffStats with GIT_CONFIG_PARAMETERS = %+v, %v; want %+v",
				got, err, want)
		}
	})
}

func TestDiffStatsSeparatesAttrsFromBase(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir
	runGit(t, dir, "checkout", "-q", "-b", "lower")
	writeFile(t, dir, ".gitattributes", "*.go -diff\n")
	writeFile(t, dir, "low.go", "1\n2\n3\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "lower")
	runGit(t, dir, "checkout", "-q", "-b", "upper")
	writeFile(t, dir, "up.go", "1\n2\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "upper")

	for _, tt := range []struct {
		attrs, base string
		want        []FileDiffStat
	}{
		// Counted from lower, so without its lines, and with main's
		// attributes, so lower's do not hide up.go.
		{"main", "lower", []FileDiffStat{{Path: "up.go", Added: 2}}},
		// The attributes are attrs', whatever the count starts from.
		{"lower", "main", []FileDiffStat{
			{Path: ".gitattributes", Added: 1},
			{Path: "low.go", Binary: true},
			{Path: "up.go", Binary: true},
		}},
	} {
		got, err := repo.DiffStats(t.Context(), tt.attrs, tt.base, "HEAD", nil)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("DiffStats(%s, %s, HEAD) = %+v, %v; want %+v",
				tt.attrs, tt.base, got, err, tt.want)
		}
	}
}

func TestBranchOrCommit(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir
	first := revParse(t, dir, "main")
	runGit(t, dir, "commit", "-q", "--allow-empty", "-m", "second")
	second := revParse(t, dir, "main")
	runGit(t, dir, "update-ref", "refs/remotes/stack/parent", second)
	// Tags of the branches' names point at the first commit.
	for _, tag := range []string{"main", "stack/parent", "release"} {
		runGit(t, dir, "tag", tag, first)
	}
	for _, tt := range []struct{ name, want string }{
		// The local branch, and with none the remote-tracking one, not
		// the tag.
		{"main", second},
		{"stack/parent", second},
		// A name of no branch is whatever commit git takes it for.
		{"release", first},
		{first, first},
		{first[:7], first},
		{"HEAD~1", first},
	} {
		got, found, err := repo.BranchOrCommit(t.Context(), tt.name)
		if err != nil || !found || got != tt.want {
			t.Errorf("BranchOrCommit(%q) = %q, %v, %v; want %q",
				tt.name, got, found, err, tt.want)
		}
	}
	for _, name := range []string{"nosuch", "main:a/b.txt", "--help"} {
		got, found, err := repo.BranchOrCommit(t.Context(), name)
		if err != nil || found || got != "" {
			t.Errorf("BranchOrCommit(%q) = %q, %v, %v; want not found",
				name, got, found, err)
		}
	}
	// An empty name is not found, and git is not asked: in a missing
	// directory it could not even start, as for any other name.
	missing := Repo{Dir: filepath.Join(t.TempDir(), "missing")}
	got, found, err := missing.BranchOrCommit(t.Context(), "")
	if err != nil || found || got != "" {
		t.Errorf("BranchOrCommit of no name = %q, %v, %v; want not found",
			got, found, err)
	}
	_, _, err = missing.BranchOrCommit(t.Context(), "main")
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("BranchOrCommit in a missing directory: %v", err)
	}
	// A branch that points to no commit is an error, never the tag of its
	// name.
	runGit(t, dir, "update-ref", "refs/remotes/origin/tree",
		revParse(t, dir, "main^{tree}"))
	runGit(t, dir, "tag", "origin/tree", first)
	got, _, err = repo.BranchOrCommit(t.Context(), "origin/tree")
	if err == nil || !strings.HasPrefix(err.Error(), "git rev-parse: ") {
		t.Errorf("BranchOrCommit(origin/tree), a tree: %q, %v", got, err)
	}
}

func TestDiffStatsErrors(t *testing.T) {
	repo := newRepo(t)
	dir := repo.Dir

	// Bad revision keeps the diff-tree subcommand prefix, not --attr-source.
	_, err := repo.DiffStats(t.Context(), "main", "nosuch", "HEAD", nil)
	if err == nil || !strings.HasPrefix(err.Error(), "git diff-tree: ") {
		t.Errorf("DiffStats bad base = %v, want prefix git diff-tree:", err)
	}

	// Orphan branch with no common ancestor reports no merge base found.
	runGit(t, dir, "checkout", "-q", "--orphan", "lonely")
	runGit(t, dir, "commit", "-q", "--allow-empty", "-m", "lonely")
	_, err = repo.DiffStats(t.Context(), "main", "main", "HEAD", nil)
	if err == nil ||
		!strings.HasPrefix(err.Error(), "git diff-tree: ") ||
		!strings.Contains(err.Error(), "no merge base found") {
		t.Errorf("DiffStats orphan = %v, want git diff-tree no merge base", err)
	}
}

func TestParseNumstat(t *testing.T) {
	valid := []byte(
		"12\t3\tinternal/a.go\x00" +
			"1\t0\t\x00old.go\x00new.go\x00" +
			"-\t-\timg.png\x00" +
			"-\t-\t\x00old.png\x00new.png\x00" +
			"2\t0\ta\tb.go\x00",
	)
	got, err := parseNumstat(valid)
	want := []FileDiffStat{
		{Path: "internal/a.go", Added: 12, Deleted: 3},
		{Path: "new.go", Added: 1, Deleted: 0},
		{Path: "img.png", Binary: true},
		{Path: "new.png", Binary: true},
		{Path: "a\tb.go", Added: 2, Deleted: 0},
	}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("parseNumstat valid = %+v, %v; want %+v", got, err, want)
	}

	empty, err := parseNumstat(nil)
	if err != nil || len(empty) != 0 {
		t.Fatalf("parseNumstat(nil) = %+v, %v; want empty", empty, err)
	}

	malformed := []struct {
		name string
		in   []byte
	}{
		{"missing NUL", []byte("1\t0\ta.go")},
		{"missing first tab", []byte("garbage\x00")},
		{"missing second tab", []byte("1\t0\x00")},
		{"rename missing both paths", []byte("1\t0\t\x00")},
		{"rename missing new path", []byte("1\t0\t\x00old.go\x00")},
		{"rename missing new NUL", []byte("1\t0\t\x00old.go\x00new.go")},
		{"rename empty old path", []byte("1\t0\t\x00\x00new.go\x00")},
		{"rename empty new path", []byte("1\t0\t\x00old.go\x00\x00")},
		{"non-integer added", []byte("abc\t0\ta.go\x00")},
		{"negative added", []byte("-1\t0\ta.go\x00")},
		{"non-integer deleted", []byte("1\txyz\ta.go\x00")},
		{"negative deleted", []byte("1\t-2\ta.go\x00")},
		{"half binary added", []byte("-\t1\ta.go\x00")},
		{"half binary deleted", []byte("1\t-\ta.go\x00")},
	}
	for _, tt := range malformed {
		t.Run(tt.name, func(t *testing.T) {
			if got, err := parseNumstat(tt.in); err == nil {
				t.Errorf("parseNumstat(%q) = %+v, nil; want error", tt.in, got)
			}
		})
	}
}

func mkdirAll(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o755); err != nil {
		t.Fatal(err)
	}
}
