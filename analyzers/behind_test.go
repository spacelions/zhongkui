package analyzers_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// behindTheDoor lists each name that the front door in dir exports and that
// names a type from behind the door: from the package at the door's own path
// and /internal, or one below it. Each entry reads "Name names path.Type".
// It walks the door's exported types, with what each of its own types is
// defined as, their exported fields, the fields and methods promoted from
// embedded ones and their exported methods, and its functions, variables and
// constants, down to the door's own unexported types that they reach. It
// runs go list once in dir, for the door's path and the compiled export data
// of what it imports, and type-checks the door's Go files that are not
// tests.
func behindTheDoor(ctx context.Context, dir string) ([]string, error) {
	door, exports, err := listed(ctx, dir)
	if err != nil {
		return nil, err
	}
	pkg, defined, err := checked(dir, door, exports)
	if err != nil {
		return nil, err
	}
	w := walker{door: door, behind: door + "/internal", defined: defined}
	scope := pkg.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if obj.Exported() {
			w.seen = map[types.Type]bool{}
			w.walk(name, obj.Type())
		}
	}
	return w.found, nil
}

// listed runs go list on the package in dir, and returns its path, the last
// line, and the export data file of each package by path.
func listed(
	ctx context.Context, dir string,
) (string, map[string]string, error) {
	cmd := exec.CommandContext(ctx, "go", "list", "-buildvcs=false",
		"-export", "-deps", "-f", "{{.ImportPath}}\t{{.Export}}", ".")
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", nil, fmt.Errorf("go list: %w: %s", err, stderr.Bytes())
	}
	exports := map[string]string{}
	var door string
	for line := range strings.Lines(strings.TrimSpace(string(out))) {
		path, file, _ := strings.Cut(strings.TrimSpace(line), "\t")
		exports[path], door = file, path
	}
	return door, exports, nil
}

// checked type-checks the Go files in dir that are not tests as the package
// door, importing from the export data in exports. It also returns what each
// type that the door defines, not as an alias, is defined as: the type on
// the right of its declaration.
func checked(
	dir, door string, exports map[string]string,
) (*types.Package, map[*types.TypeName]types.Type, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.go"))
	if err != nil {
		return nil, nil, err
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			return nil, nil, err
		}
		files = append(files, f)
	}
	lookup := func(path string) (io.ReadCloser, error) {
		file := exports[path]
		if file == "" {
			return nil, errors.New("go list gave no export data for " + path)
		}
		return os.Open(filepath.Clean(file))
	}
	config := types.Config{Importer: importer.ForCompiler(fset, "gc", lookup)}
	info := &types.Info{
		Defs:  map[*ast.Ident]types.Object{},
		Types: map[ast.Expr]types.TypeAndValue{},
	}
	pkg, err := config.Check(door, fset, files, info)
	return pkg, definitions(files, info), err
}

// definitions returns, by its name, the type on the right of each type
// declaration in files that is not an alias.
func definitions(
	files []*ast.File, info *types.Info,
) map[*types.TypeName]types.Type {
	defined := map[*types.TypeName]types.Type{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			spec, ok := n.(*ast.TypeSpec)
			if !ok || spec.Assign.IsValid() {
				return true
			}
			if obj, ok := info.Defs[spec.Name].(*types.TypeName); ok {
				defined[obj] = info.Types[spec.Type].Type
			}
			return true
		})
	}
	return defined
}

// walker walks what a front door exports, and notes each type from behind
// it.
type walker struct {
	door, behind string
	// defined holds what each type that the door defines is defined as.
	defined map[*types.TypeName]types.Type
	// seen holds the types walked for the exported name at hand.
	seen  map[types.Type]bool
	found []string
}

// walk notes each type from behind the door that t names, for name.
func (w *walker) walk(name string, t types.Type) {
	if w.seen[t] {
		return
	}
	w.seen[t] = true
	switch t := t.(type) {
	case *types.Named:
		w.named(name, t)
	case *types.Alias:
		if !w.note(name, t.Obj()) {
			w.walkTypeParams(name, t.TypeParams())
			w.walkTypes(name, t.TypeArgs())
			w.walk(name, t.Rhs())
		}
	case *types.Signature:
		w.walkTypeParams(name, t.TypeParams())
		w.walk(name, t.Params())
		w.walk(name, t.Results())
	case *types.Struct:
		w.fields(name, t)
	case *types.Interface:
		w.methods(name, t)
	case *types.TypeParam:
		w.walk(name, t.Constraint())
	default:
		for _, part := range parts(t) {
			w.walk(name, part)
		}
	}
}

// parts returns the types that t is made of, when it is a pointer, a slice,
// an array, a channel, a map, a tuple or a union.
func parts(t types.Type) []types.Type {
	var all []types.Type
	switch t := t.(type) {
	case *types.Map:
		all = append(all, t.Key(), t.Elem())
	case interface{ Elem() types.Type }:
		all = append(all, t.Elem())
	case *types.Tuple:
		for v := range t.Variables() {
			all = append(all, v.Type())
		}
	case *types.Union:
		for term := range t.Terms() {
			all = append(all, term.Type())
		}
	}
	return all
}

// note notes obj for name when it is from behind the door, and says whether
// it is.
func (w *walker) note(name string, obj *types.TypeName) bool {
	if obj.Pkg() == nil {
		return false
	}
	path := obj.Pkg().Path()
	if path != w.behind && !strings.HasPrefix(path, w.behind+"/") {
		return false
	}
	w.found = append(w.found,
		name+" names "+obj.Pkg().Path()+"."+obj.Name())
	return true
}

// named walks a named type's type arguments and, for one of the door's own,
// its type parameters, what it is defined as, what it is made of and its
// exported methods, promoted ones included.
func (w *walker) named(name string, t *types.Named) {
	if w.note(name, t.Obj()) {
		return
	}
	w.walkTypes(name, t.TypeArgs())
	if t.Obj().Pkg() == nil || t.Obj().Pkg().Path() != w.door {
		return
	}
	w.walkTypeParams(name, t.TypeParams())
	w.walk(name, w.defined[t.Origin().Obj()])
	w.walk(name, t.Underlying())
	for m := range types.NewMethodSet(types.NewPointer(t)).Methods() {
		if m.Obj().Exported() {
			w.walk(name+"."+m.Obj().Name(), m.Obj().Type())
		}
	}
}

// walkTypes walks each of list, such as a type's type arguments.
func (w *walker) walkTypes(name string, list *types.TypeList) {
	for t := range list.Types() {
		w.walk(name, t)
	}
}

// walkTypeParams walks the constraint of each of params.
func (w *walker) walkTypeParams(name string, params *types.TypeParamList) {
	for param := range params.TypeParams() {
		w.walk(name, param)
	}
}

// fields walks the exported fields of s, and its embedded ones, exported or
// not, for the fields and methods that they promote.
func (w *walker) fields(name string, s *types.Struct) {
	for f := range s.Fields() {
		if f.Exported() || f.Embedded() {
			w.walk(name+"."+f.Name(), f.Type())
		}
	}
}

// methods walks the exported methods of t and the types that it embeds, such
// as a constraint's terms.
func (w *walker) methods(name string, t *types.Interface) {
	for m := range t.ExplicitMethods() {
		if m.Exported() {
			w.walk(name+"."+m.Name(), m.Type())
		}
	}
	for embedded := range t.EmbeddedTypes() {
		w.walk(name, embedded)
	}
}
