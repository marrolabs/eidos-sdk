package eidos

import (
	"encoding/json"
	"go/importer"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strings"
	"sync"
	"testing"
)

const (
	modulePath  = "github.com/marrolabs/eidos-sdk/go"
	decimalPath = modulePath + "/internal/decimal"
	genPath     = modulePath + "/internal/gen"
)

var loadPkg = sync.OnceValues(func() (*types.Package, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	imp := importer.ForCompiler(token.NewFileSet(), "source", nil).(types.ImporterFrom)
	return imp.ImportFrom(modulePath, wd, 0)
})

func publicPackage(t *testing.T) *types.Package {
	t.Helper()
	if testing.Short() {
		t.Skip("type-checks the generated layer from source")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool")
	}
	pkg, err := loadPkg()
	if err != nil {
		t.Fatalf("type-checking %s: %v", modulePath, err)
	}
	return pkg
}

type schemaDoc struct {
	Components struct {
		Schemas map[string]struct {
			Properties map[string]struct {
				Format string `json:"format"`
				Items  struct {
					Format string `json:"format"`
				} `json:"items"`
			} `json:"properties"`
		} `json:"schemas"`
	} `json:"components"`
}

func loadContract(t *testing.T) schemaDoc {
	t.Helper()
	raw, err := os.ReadFile("internal/fakeapi/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc schemaDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func jsonName(tag string) string {
	const tagPrefix = `json:"`
	i := strings.Index(tag, tagPrefix)
	if i < 0 {
		return ""
	}
	rest := tag[i+len(tagPrefix):]
	return strings.Split(rest[:strings.Index(rest, `"`)], ",")[0]
}

func isDecimal(t types.Type) bool {
	n, ok := types.Unalias(t).(*types.Named)
	return ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == decimalPath && n.Obj().Name() == "Decimal"
}

func TestGeneratedDecimalFields(t *testing.T) {
	pkg := publicPackage(t)
	doc := loadContract(t)
	checked := 0
	for name, schema := range doc.Components.Schemas {
		for prop, p := range schema.Properties {
			list := p.Items.Format == "decimal"
			if p.Format != "decimal" && !list {
				continue
			}
			obj := pkg.Scope().Lookup(name)
			if obj == nil {
				t.Errorf("schema %s has no public type", name)
				continue
			}
			st, ok := types.Unalias(obj.Type()).Underlying().(*types.Struct)
			if !ok {
				t.Errorf("%s is not a struct", name)
				continue
			}
			var field *types.Var
			for i := 0; i < st.NumFields(); i++ {
				if jsonName(st.Tag(i)) == prop {
					field = st.Field(i)
				}
			}
			if field == nil {
				t.Errorf("%s has no field with JSON name %s", name, prop)
				continue
			}
			ft := field.Type()
			if p, ok := ft.(*types.Pointer); ok {
				ft = p.Elem()
			}
			if s, ok := ft.(*types.Slice); ok {
				ft = s.Elem()
			}
			if !isDecimal(ft) {
				t.Errorf("%s.%s is %s, want Decimal, *Decimal or []Decimal", name, field.Name(), field.Type())
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatal("the contract has no format: decimal property")
	}
}

func aliasTarget(obj types.Object) (*types.Named, bool) {
	tn, ok := obj.(*types.TypeName)
	if !ok || !tn.IsAlias() {
		return nil, false
	}
	n, ok := types.Unalias(tn.Type()).(*types.Named)
	return n, ok
}

func TestEverySchemaHasAPublicAlias(t *testing.T) {
	pkg := publicPackage(t)
	doc := loadContract(t)
	var names []string
	for name := range doc.Components.Schemas {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		// The name normalizer spells initialisms in capitals (SriMessage is
		// SRIMessage): the alias is the one public name equal to the schema's
		// ignoring case.
		var found []string
		for _, n := range pkg.Scope().Names() {
			if strings.EqualFold(n, name) {
				found = append(found, n)
			}
		}
		if len(found) != 1 {
			t.Errorf("schema %s: public names %v, want exactly one", name, found)
			continue
		}
		target, ok := aliasTarget(pkg.Scope().Lookup(found[0]))
		if !ok {
			t.Errorf("schema %s is not an alias in package eidos", name)
			continue
		}
		if target.Obj().Pkg().Path() != genPath {
			t.Errorf("alias %s points to %s, want %s", name, target.Obj().Pkg().Path(), genPath)
		}
	}
	// The constants of an enumeration are re-exported too.
	c, ok := pkg.Scope().Lookup("ReissueRequestTypeInvoice").(*types.Const)
	if !ok || c.Val().String() != `"invoice"` {
		t.Errorf("ReissueRequestTypeInvoice = %v, want the constant \"invoice\"", pkg.Scope().Lookup("ReissueRequestTypeInvoice"))
	}
	if c != nil && c.Type().String() != genPath+".ReissueRequestType" {
		t.Errorf("constant type = %s", c.Type())
	}
}

func inStdlib(path string) bool {
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

// aliased returns the named types that package eidos can name.
func aliased(pkg *types.Package) map[*types.Named]bool {
	set := map[*types.Named]bool{}
	for _, name := range pkg.Scope().Names() {
		if n, ok := aliasTarget(pkg.Scope().Lookup(name)); ok {
			set[n] = true
		}
	}
	return set
}

func TestPublicTypesAreReachable(t *testing.T) {
	pkg := publicPackage(t)
	named := aliased(pkg)
	var walk func(owner string, ty types.Type, seen map[types.Type]bool)
	walk = func(owner string, ty types.Type, seen map[types.Type]bool) {
		ty = types.Unalias(ty)
		if seen[ty] {
			return
		}
		seen[ty] = true
		switch x := ty.(type) {
		case *types.Pointer:
			walk(owner, x.Elem(), seen)
		case *types.Slice:
			walk(owner, x.Elem(), seen)
		case *types.Array:
			walk(owner, x.Elem(), seen)
		case *types.Map:
			walk(owner, x.Key(), seen)
			walk(owner, x.Elem(), seen)
		case *types.Struct:
			for i := 0; i < x.NumFields(); i++ {
				if x.Field(i).Exported() {
					walk(owner, x.Field(i).Type(), seen)
				}
			}
		case *types.Named:
			p := x.Obj().Pkg()
			switch {
			case p == nil, inStdlib(p.Path()), p.Path() == decimalPath, p.Path() == modulePath, named[x]:
			default:
				t.Errorf("%s exposes %s, which package eidos cannot name", owner, x)
			}
		}
	}
	for n := range named {
		walk(n.Obj().Name(), n.Underlying(), map[types.Type]bool{})
	}
}

func TestNoFloatInPublicAPI(t *testing.T) {
	pkg := publicPackage(t)
	seen := map[types.Type]bool{}
	var walk func(where string, ty types.Type)
	walkSig := func(where string, s *types.Signature) {
		for i := 0; i < s.Params().Len(); i++ {
			walk(where, s.Params().At(i).Type())
		}
		for i := 0; i < s.Results().Len(); i++ {
			walk(where, s.Results().At(i).Type())
		}
	}
	walk = func(where string, ty types.Type) {
		ty = types.Unalias(ty)
		if seen[ty] {
			return
		}
		seen[ty] = true
		switch x := ty.(type) {
		case *types.Basic:
			if x.Info()&types.IsFloat != 0 {
				t.Errorf("%s exposes %s", where, x)
			}
		case *types.Pointer:
			walk(where, x.Elem())
		case *types.Slice:
			walk(where, x.Elem())
		case *types.Array:
			walk(where, x.Elem())
		case *types.Chan:
			walk(where, x.Elem())
		case *types.Map:
			walk(where, x.Key())
			walk(where, x.Elem())
		case *types.Signature:
			walkSig(where, x)
		case *types.Struct:
			for i := 0; i < x.NumFields(); i++ {
				if x.Field(i).Exported() {
					walk(where+"."+x.Field(i).Name(), x.Field(i).Type())
				}
			}
		case *types.Named:
			// Only the module's own types: the standard library and third-party
			// packages (shopspring/decimal has Float64) are not ours to police.
			if p := x.Obj().Pkg(); p == nil || !strings.HasPrefix(p.Path(), modulePath) {
				return
			}
			walk(where, x.Underlying())
			for _, ptr := range []bool{false, true} {
				var recv types.Type = x
				if ptr {
					recv = types.NewPointer(x)
				}
				ms := types.NewMethodSet(recv)
				for i := 0; i < ms.Len(); i++ {
					if m := ms.At(i).Obj(); m.Exported() {
						walkSig(where+"."+m.Name(), m.Type().(*types.Signature))
					}
				}
			}
		}
	}
	exported := 0
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if !obj.Exported() {
			continue
		}
		exported++
		walk(name, obj.Type())
	}
	if exported == 0 {
		t.Fatal("no exported names")
	}
}

// lowerInitialism finds a word Go spells in capitals written in mixed case
// (IssuerId, UploadUrl, Ruc, SriMessage): the generated names must read like
// the hand-written ones (IssuerID, RequestID).
var lowerInitialism = regexp.MustCompile(`(Id|Url|Uri|Ruc|Sri|Iva|Smtp|Api|Xml|Html|Json|Http)([A-Z0-9]|$)`)

func TestGeneratedNamesFollowGoConventions(t *testing.T) {
	pkg := publicPackage(t)
	scope := pkg.Scope()
	consts := 0
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		if !obj.Exported() {
			continue
		}
		if lowerInitialism.MatchString(name) {
			t.Errorf("%s spells an initialism in mixed case", name)
		}
		if c, ok := obj.(*types.Const); ok {
			// An enumeration constant carries its type's name, so a value such
			// as "removed" or "30" never becomes a bare eidos.Removed or eidos.N30.
			if n, ok := c.Type().(*types.Named); ok && n.Obj().Pkg() != nil && n.Obj().Pkg().Path() == genPath {
				consts++
				if !strings.HasPrefix(name, n.Obj().Name()) {
					t.Errorf("constant %s lacks the prefix of its type %s", name, n.Obj().Name())
				}
			}
			continue
		}
		target, ok := aliasTarget(obj)
		if !ok || target.Obj().Pkg().Path() != genPath {
			continue
		}
		st, ok := target.Underlying().(*types.Struct)
		if !ok {
			continue
		}
		for field := range st.Fields() {
			if field.Exported() && lowerInitialism.MatchString(field.Name()) {
				t.Errorf("%s.%s spells an initialism in mixed case", name, field.Name())
			}
		}
	}
	if consts == 0 {
		t.Fatal("no enumeration constant was re-exported")
	}
}
