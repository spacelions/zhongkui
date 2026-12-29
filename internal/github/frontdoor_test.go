package github

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spacelions/zhongkui/internal/testutil"
)

// TestShapesLiveInTypes checks that every shape that crosses the front door
// is defined once, in types.go: a command_ file declares only its command, a
// query_ file only its query, and no other file of the front door declares a
// type.
func TestShapesLiveInTypes(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") || name == "types.go" {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				typ, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				got := typ.Name.Name
				if want := pieceOf(name); got != want {
					t.Errorf("%s declares type %s; only %q may be declared there,"+
						" and shapes go in types.go", name, got, want)
				}
			}
		}
	}
}

// pieceOf returns the one type that a front-door file may declare:
// FooCommand for command_foo.go, FooQuery for query_foo.go, else none,
// also for a file that pieces does not spell.
func pieceOf(file string) string {
	stem := strings.TrimSuffix(file, ".go")
	for prefix, suffix := range map[string]string{
		"command_": "Command", "query_": "Query",
	} {
		if piece, ok := pieces[strings.TrimPrefix(stem, prefix)]; ok &&
			strings.HasPrefix(stem, prefix) {
			return piece + suffix
		}
	}
	return ""
}

// pieces spells each file's stem as its type does.
var pieces = map[string]string{
	"poll": "Poll", "checkrun": "CheckRun", "review": "Review",
	"pullrequests": "PullRequests", "repository": "Repository",
}

// TestNothingFromBehindTheDoor checks that nothing the front door exports
// names a type from behind it, the packages under its internal/.
func TestNothingFromBehindTheDoor(t *testing.T) {
	leaks, err := testutil.BehindTheDoor(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, leak := range leaks {
		t.Errorf("%s from behind the front door; "+
			"translate it into a type of types.go", leak)
	}
}
