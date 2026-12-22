// Command apireach prints the identifiers of the module's internal/gen package
// that the public API reaches: every internal/gen named type (or alias) found by
// walking the exported objects of the module's public packages, their fields,
// methods and signatures, transitively. scripts/apicheck uses it, on the
// published tree, to ignore changes in generated code the public API never shows.
//
// Limitation: files are selected with go/build for the host GOOS/GOARCH, so a
// file only built for another platform is not seen. The SDK has none.
//
// Usage: apireach DIR   (DIR is the module root, where go.mod lives)
package main

import (
	"bufio"
	"fmt"
	"go/ast"
	"go/build"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "uso: apireach DIR")
		os.Exit(2)
	}
	names, err := reach(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "apireach:", err)
		os.Exit(1)
	}
	for _, n := range names {
		fmt.Println(n)
	}
}

// modulePath reads the module line of dir/go.mod.
func modulePath(dir string) (string, error) {
	f, err := os.Open(filepath.Join(dir, "go.mod"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	return parseModule(f)
}

func parseModule(r io.Reader) (string, error) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(rest), `"`), nil
		}
	}
	return "", fmt.Errorf("go.mod sin línea module")
}

// publicDirs lists the directories under root with Go files that are not
// internal, testdata or hidden.
func publicDirs(root string) ([]string, error) {
	var dirs []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return nil
		}
		n := d.Name()
		if p != root && (n == "internal" || n == "testdata" || strings.HasPrefix(n, ".") || strings.HasPrefix(n, "_")) {
			return filepath.SkipDir
		}
		if pkg, err := build.ImportDir(p, 0); err == nil && len(pkg.GoFiles) > 0 {
			dirs = append(dirs, p)
		}
		return nil
	})
	return dirs, err
}

func reach(root string) ([]string, error) {
	mod, err := modulePath(root)
	if err != nil {
		return nil, err
	}
	dirs, err := publicDirs(root)
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf("no hay paquetes públicos en %s", root)
	}
	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "source", nil).(types.ImporterFrom)
	w := &walker{gen: mod + "/internal/gen", mod: mod, seen: map[types.Type]bool{}, out: map[string]bool{}}
	exported := 0
	for _, dir := range dirs {
		pkg, err := build.ImportDir(dir, 0)
		if err != nil {
			return nil, err
		}
		var files []*ast.File
		for _, name := range pkg.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
			if err != nil {
				return nil, err
			}
			files = append(files, f)
		}
		rel, _ := filepath.Rel(root, dir)
		path := mod
		if rel != "." {
			path += "/" + filepath.ToSlash(rel)
		}
		conf := types.Config{Importer: fromDir{imp, dir}}
		tp, err := conf.Check(path, fset, files, nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		for _, n := range tp.Scope().Names() {
			if o := tp.Scope().Lookup(n); o.Exported() {
				exported++
				w.object(o)
			}
		}
	}
	if exported == 0 {
		return nil, fmt.Errorf("los paquetes públicos no exportan nada: no se puede calcular el alcance")
	}
	var names []string
	for n := range w.out {
		names = append(names, n)
	}
	sort.Strings(names)
	return names, nil
}

// fromDir resolves imports relative to the directory being checked.
type fromDir struct {
	imp types.ImporterFrom
	dir string
}

func (f fromDir) Import(path string) (*types.Package, error) { return f.imp.ImportFrom(path, f.dir, 0) }

type walker struct {
	gen, mod string
	seen     map[types.Type]bool
	out      map[string]bool
}

func (w *walker) object(o types.Object) {
	switch o := o.(type) {
	case *types.TypeName:
		w.typ(o.Type())
	default:
		w.typ(o.Type())
	}
}

func (w *walker) record(o *types.TypeName) {
	if o.Pkg() != nil && o.Pkg().Path() == w.gen && o.Parent() == o.Pkg().Scope() {
		w.out[o.Name()] = true
	}
}

func (w *walker) typ(t types.Type) {
	if t == nil || w.seen[t] {
		return
	}
	w.seen[t] = true
	switch t := t.(type) {
	case *types.Alias:
		w.record(t.Obj())
		w.typ(types.Unalias(t))
		for i := 0; i < t.TypeArgs().Len(); i++ {
			w.typ(t.TypeArgs().At(i))
		}
	case *types.Named:
		w.record(t.Obj())
		for i := 0; i < t.TypeArgs().Len(); i++ {
			w.typ(t.TypeArgs().At(i))
		}
		pkg := t.Obj().Pkg()
		if pkg == nil || !(pkg.Path() == w.mod || strings.HasPrefix(pkg.Path(), w.mod+"/")) {
			return // another module: its API is not ours to compare
		}
		w.typ(t.Underlying())
		w.methods(t)
		w.methods(types.NewPointer(t))
	case *types.Pointer:
		w.typ(t.Elem())
	case *types.Slice:
		w.typ(t.Elem())
	case *types.Array:
		w.typ(t.Elem())
	case *types.Map:
		w.typ(t.Key())
		w.typ(t.Elem())
	case *types.Chan:
		w.typ(t.Elem())
	case *types.Struct:
		for i := 0; i < t.NumFields(); i++ {
			// An unexported embedded struct promotes its exported fields and
			// methods: they are public API.
			if f := t.Field(i); f.Exported() || f.Embedded() {
				w.typ(f.Type())
			}
		}
	case *types.Signature:
		w.tuple(t.Params())
		w.tuple(t.Results())
	case *types.Interface:
		for i := 0; i < t.NumMethods(); i++ {
			if m := t.Method(i); m.Exported() {
				w.typ(m.Type())
			}
		}
		for i := 0; i < t.NumEmbeddeds(); i++ {
			w.typ(t.EmbeddedType(i))
		}
	case *types.Union:
		for i := 0; i < t.Len(); i++ {
			w.typ(t.Term(i).Type())
		}
	}
}

func (w *walker) tuple(t *types.Tuple) {
	for i := 0; i < t.Len(); i++ {
		w.typ(t.At(i).Type())
	}
}

func (w *walker) methods(t types.Type) {
	ms := types.NewMethodSet(t)
	for i := 0; i < ms.Len(); i++ {
		if m := ms.At(i).Obj(); m.Exported() {
			w.typ(m.Type())
		}
	}
}
