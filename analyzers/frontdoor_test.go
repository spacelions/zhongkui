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
// packages under its internal/ (AGENTS.md rule 25, SPA-294). A new door is
// checked as soon as it has rooms.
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
// each way that the check must find, keeps two that are not a leak, and
// declares a shape in a piece's file and in another file; internal/plain has
// no rooms, so it is no door, whatever it declares.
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
	)
	want := []string{
		"internal/door/command_poll.go declares type Extra; only the " +
			"file's own piece, poll and Command in any case, may be " +
			"declared there, and shapes go in types.go",
		"internal/door/door.go declares type Stray; shapes go in types.go",
	}
	for _, name := range []string{
		"Alias" + inside + "T",
		"Argument" + inside + "T",
		"Constrained" + inside + "Constraint",
		"Field.X" + inside + "T",
		"Hidden.Z" + inside + "T",
		"Instance" + inside + "T",
		"Method.Get" + inside + "T",
		"Posted" + inside + "T",
		"Promoted.embedded.Y" + inside + "T",
		"Result" + inside + "T",
		"Rooted names example.com/repo/internal/door/internal.Root",
		"Status" + inside + "Status",
		"Unused" + inside + "Constraint",
		"Variable" + inside + "T",
	} {
		want = append(want, door+name+leak)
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
		shapes, err := strayShapes(door, dir)
		if err != nil {
			return nil, err
		}
		leaks, err := behindTheDoor(ctx, dir)
		if err != nil {
			return nil, err
		}
		found = append(found, shapes...)
		for _, leak := range leaks {
			found = append(found, door+": "+leak+" from behind the front "+
				"door; translate it into a type of types.go")
		}
	}
	if doors == 0 {
		return nil, errors.New("found no front door: no package right " +
			"under internal/ has rooms under an internal/ of its own")
	}
	return found, nil
}

// strayShapes returns each type that a Go file of the front door in dir,
// named door from the repository's top directory, declares outside types.go
// and that is not the file's own piece: XxxCommand for command_xxx.go and
// XxxQuery for query_xxx.go, matched in any case.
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
				case !strings.EqualFold(got, stem+suffix):
					found = append(found, path.Join(door, base)+
						" declares type "+got+"; only the file's own piece, "+
						stem+" and "+suffix+" in any case, may be declared "+
						"there, and shapes go in types.go")
				}
			}
		}
	}
	return found, nil
}

// piece returns the stem and the suffix of the one type that a front-door
// file may declare: poll and Command for command_poll.go, pullrequests and
// Query for query_pullrequests.go, and no suffix for any other file.
func piece(file string) (string, string) {
	stem := strings.TrimSuffix(file, ".go")
	if rest, ok := strings.CutPrefix(stem, "command_"); ok {
		return rest, "Command"
	}
	if rest, ok := strings.CutPrefix(stem, "query_"); ok {
		return rest, "Query"
	}
	return stem, ""
}
