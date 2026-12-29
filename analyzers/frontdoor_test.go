package analyzers_test

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestFrontDoors checks every front door of the repository: a package right
// under internal/ with rooms under an internal/ of its own, such as
// internal/github. In a front door, only types.go declares types, a
// command_xxx.go file declares only XxxCommand and a query_xxx.go file only
// XxxQuery, and nothing the door exports names a type from behind it, the
// packages under its internal/ (AGENTS.md rule 25, SPA-294), or of the
// store or bun, but the store itself taken by one of its constructors
// (SPA-295). A new door is checked as soon as it has rooms.
func TestFrontDoors(t *testing.T) {
	found, err := frontDoors(t.Context(), "..")
	if err != nil {
		t.Fatal(err)
	}
	for _, problem := range found {
		t.Error(problem)
	}
}

// TestFrontDoorsCatch runs the check on the planted repository in
// testdata/repo. Its door, internal/door, lets a type from behind it out in
// each way that the check must find, and keeps two that are not a leak. It
// lets the stand-in store, internal/store, out through a piece's method,
// which its constructor's result shows too, a function New… that makes no
// piece, a function that is no constructor and a constructor that takes
// another type of the store, and takes it in a constructor, which is no
// leak. It lets out a type of the stand-in store/tables, named and by
// inference, and the stand-in bun's handle by inference; testdata/repo/bun
// stands in for bun, so the test needs no network. It declares shapes in a
// piece's file, some spelled almost as the piece, in a file with an empty
// stem and in another file, and has a package beside it next to a testdata
// and an underscore directory, which may stand there. internal/plain has no
// rooms, so it is no door, whatever it declares.
func TestFrontDoorsCatch(t *testing.T) {
	got, err := frontDoors(t.Context(), filepath.Join("testdata", "repo"))
	if err != nil {
		t.Fatal(err)
	}
	const (
		door   = "internal/door: "
		inside = " names example.com/repo/internal/door/internal/inside."
		leak   = " from behind the front door; " +
			"translate it into a type of types.go"
		store  = " names example.com/repo/internal/store."
		tables = " names example.com/repo/internal/store/tables.Write"
		shows  = "; a front door shows nothing of the store or bun, and " +
			"only its constructors take the store"
	)
	const only = "; only the file's own piece, exported, poll in any " +
		"case and then Command, may be declared there, and shapes go in " +
		"types.go"
	want := []string{
		"internal/door/side is a package beside the front door; " +
			"put it under internal/door/internal/",
		"internal/door/command_.go declares type Command; " +
			"shapes go in types.go",
		"internal/door/command_poll.go declares type Extra" + only,
		"internal/door/command_poll.go declares type pollCommand" + only,
		"internal/door/command_poll.go declares type Pollcommand" + only,
		"internal/door/door.go declares type Stray; shapes go in types.go",
	}
	for _, name := range []string{
		"Alias" + inside + "T" + leak,
		"Argument" + inside + "T" + leak,
		"Constrained" + inside + "Constraint" + leak,
		"Field.X" + inside + "T" + leak,
		"Handle names github.com/uptrace/bun.IDB" + shows,
		"Hidden.Z" + inside + "T" + leak,
		"Inferred" + tables + shows,
		"Instance" + inside + "T" + leak,
		"Method.Get" + inside + "T" + leak,
		"NewPollCommand.Store" + store + "Store" + shows,
		"NewPullRequestsQuery" + store + "Poll" + shows,
		"NewTypes" + store + "Store" + shows,
		"Open" + store + "Store" + shows,
		"PollCommand.Store" + store + "Store" + shows,
		"Posted" + inside + "T" + leak,
		"Promoted.embedded.Y" + inside + "T" + leak,
		"Result" + inside + "T" + leak,
		"Rooted names example.com/repo/internal/door/internal.Root" + leak,
		"Status" + inside + "Status" + leak,
		"Tabled" + tables + shows,
		"Unused" + inside + "Constraint" + leak,
		"Variable" + inside + "T" + leak,
	} {
		want = append(want, door+name)
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

// TestFrontDoorsNeedADoor checks that the check fails where it finds no
// front door, rather than check nothing.
func TestFrontDoorsNeedADoor(t *testing.T) {
	root := t.TempDir()
	plain := filepath.Join(root, "internal", "plain")
	if err := os.MkdirAll(plain, 0o750); err != nil {
		t.Fatal(err)
	}
	if _, err := frontDoors(t.Context(), root); err == nil {
		t.Error("found no front door, and got no error")
	}
}

// frontDoors returns what breaks the front-door rules in each front door
// of the repository at root, in the order of the doors' names. It fails when
// it finds no front door.
func frontDoors(ctx context.Context, root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, "internal"))
	if err != nil {
		return nil, err
	}
	var found []string
	doors := 0
	for _, entry := range entries {
		door := path.Join("internal", entry.Name())
		dir := filepath.Join(root, filepath.FromSlash(door))
		if rooms, err := os.Stat(filepath.Join(dir, "internal")); err != nil ||
			!rooms.IsDir() {
			continue
		}
		doors++
		sides, err := sideDoors(door, dir)
		if err != nil {
			return nil, err
		}
		shapes, err := strayShapes(door, dir)
		if err != nil {
			return nil, err
		}
		leaks, err := behindTheDoor(ctx, dir)
		if err != nil {
			return nil, err
		}
		found = append(append(found, sides...), shapes...)
		for _, leak := range leaks {
			found = append(found, door+": "+leak)
		}
	}
	if doors == 0 {
		return nil, errors.New("found no front door: no package right " +
			"under internal/ has rooms under an internal/ of its own")
	}
	return found, nil
}

// sideDoors returns each directory right under the front door in dir, named
// door from the repository's top directory, other than its internal/ and
// those that skip leaves out: a package there would be a way past the door.
// It follows symbolic links.
func sideDoors(door, dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var found []string
	for _, entry := range entries {
		name := path.Join(door, entry.Name())
		if entry.Name() == "internal" || skip(name) != nil {
			continue
		}
		info, err := os.Stat(filepath.Join(dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			found = append(found, name+" is a package beside the front "+
				"door; put it under "+door+"/internal/")
		}
	}
	return found, nil
}

// strayShapes returns each type that a Go file of the front door in dir,
// named door from the repository's top directory, declares outside types.go
// and that is not the file's own piece: an exported XxxCommand for
// command_xxx.go and XxxQuery for query_xxx.go, with xxx in any case.
func strayShapes(door, dir string) ([]string, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, err
	}
	var found []string
	for _, name := range names {
		base := filepath.Base(name)
		if !product(base) || base == "types.go" {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			return nil, err
		}
		stem, suffix := piece(base)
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
				switch {
				case suffix == "":
					found = append(found, path.Join(door, base)+
						" declares type "+got+"; shapes go in types.go")
				case !isPiece(got, stem, suffix):
					found = append(found, path.Join(door, base)+
						" declares type "+got+"; only the file's own piece, "+
						"exported, "+stem+" in any case and then "+suffix+
						", may be declared there, and shapes go in types.go")
				}
			}
		}
	}
	return found, nil
}

// isPiece reports whether the type name is the piece of a file with stem
// and suffix: exported, and stem in any case followed by suffix.
func isPiece(name, stem, suffix string) bool {
	rest, ok := strings.CutSuffix(name, suffix)
	return ok && token.IsExported(name) && strings.EqualFold(rest, stem)
}

// piece returns the stem and the suffix of the one type that a front-door
// file may declare: poll and Command for command_poll.go, pullrequests and
// Query for query_pullrequests.go, and no suffix for any other file, such as
// command_.go.
func piece(file string) (string, string) {
	stem := strings.TrimSuffix(file, ".go")
	for prefix, suffix := range map[string]string{
		"command_": "Command", "query_": "Query",
	} {
		if rest, ok := strings.CutPrefix(stem, prefix); ok && rest != "" {
			return rest, suffix
		}
	}
	return stem, ""
}
