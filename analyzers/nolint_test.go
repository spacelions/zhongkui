// Package analyzers_test holds the checks on this repository's own code
// that no linter can make.
package analyzers_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"regexp"
	"strings"
	"testing"
)

// directive matches what golangci-lint takes for its own directive: a
// comment that, without its leading slashes and spaces, starts with nolint
// and then a space, a colon or nothing.
var directive = regexp.MustCompile(`^nolint( |:|$)`)

// native matches the comments with which the linters that .golangci.yml
// enables let themselves be silenced, in the forms each one honors.
var native = regexp.MustCompile(strings.Join([]string{
	// The gosec tag, at the start of any line of a comment.
	`(?m)(\A/[/*]|^)[ \t]*#nosec`,
	// The other gosec form, and those of gocyclo and exhaustive.
	`^//gosec:disable(\s|$)`,
	`^//gocyclo:\s*ignore\s*$`,
	`^//exhaustive:ignore\s*$`,
	// revive, whose "enable" only ends what a "disable" began.
	`^//\s*revive:(enable|disable)(-line|-next-line)?(:\S+)?(\s|$)`,
	// staticcheck's forms: golangci-lint ignores them for staticcheck, but
	// unused and nilerr honor them.
	`^//\s*lint:ignore\s`,
	`^//lint:file-ignore\s`,
	// bodyclose, in a function's doc comment.
	`^//\s*bodyclose:handled\s*$`,
}, "|"))

// TestNoNolint checks that no product code silences a linter with a comment,
// either golangci-lint's own "nolint" or one that a linter reads itself, so
// that what a linter finds there gets fixed (AGENTS.md rule 10, SPA-231). A
// linter cannot check this itself: the comment would silence it too. Product
// code is every Go file but tests and test helpers: _test.go files, e2e/ and
// internal/testutil/. Like the go command, the test skips testdata
// directories and those whose names start with a dot or an underscore.
func TestNoNolint(t *testing.T) {
	root := os.DirFS("..")
	fset := token.NewFileSet()
	files := 0
	err := fs.WalkDir(root, ".", func(
		name string, entry fs.DirEntry, err error,
	) error {
		switch {
		case err != nil:
			return err
		case entry.IsDir():
			return skip(name)
		case !product(name):
			return nil
		}
		src, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(fset, name, src, parser.ParseComments)
		if err != nil {
			return err
		}
		files++
		for _, group := range file.Comments {
			for _, c := range group.List {
				if directive.MatchString(strings.TrimLeft(c.Text, "/ ")) ||
					native.MatchString(c.Text) {
					t.Errorf("%s: no comment in product code may silence a "+
						"linter; fix what it found: %s",
						fset.Position(c.Pos()), c.Text)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("found no product code")
	}
}

// skip returns fs.SkipDir for the directory name, a path from the
// repository's top directory, when it holds no product code, and nil
// otherwise.
func skip(name string) error {
	base := path.Base(name)
	hidden := name != "." &&
		(strings.HasPrefix(base, ".") || strings.HasPrefix(base, "_"))
	if hidden || base == "testdata" ||
		name == "e2e" || name == "internal/testutil" {
		return fs.SkipDir
	}
	return nil
}

// product reports whether the file name, in a directory that skip keeps, is
// Go product code: a .go file that is not a test.
func product(name string) bool {
	return path.Ext(name) == ".go" && !strings.HasSuffix(name, "_test.go")
}
