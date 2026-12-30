package codemap

import (
	"go/ast"
	"path"
	"strconv"
	"strings"
)

// Keep symbolic method references short, even across a long series of
// local assignments. Only names and punctuation are kept, never arguments.
const maxGoSteps = 8

// A key is a function, method or field, e.g. New(), Store#Find() or Row#ID.
// Values are named types, optionally prefixed by [] for the
// element type of an array, slice or map. An import alias in a declaration is
// meaningful only in that file and must not be rebound in another file.
type goTypeHint struct {
	Key  string `json:"key"`
	Type string `json:"type"`
}

func (g *goReferences) declared(expr ast.Expr) string {
	var item ast.Expr
	switch t := ast.Unparen(expr).(type) {
	case *ast.ArrayType:
		item = t.Elt
	case *ast.MapType:
		item = t.Value
	case *ast.Ellipsis:
		item = t.Elt
	default:
		return g.named(expr)
	}
	if elem := g.named(item); elem != "" && len(elem)+2 <= maxPathBytes {
		return "[]" + elem
	}
	return ""
}

// A nonzero result position identifies another value from the same call.
// Use only a position number, never an argument from the source.
func goCall(name string, pos int) string {
	if pos == 0 {
		return name + "()"
	}
	return name + "(" + strconv.Itoa(pos+1) + ")"
}

// Returning a primitive type cannot lead to a method defined in the
// package. Avoid caching those common signatures. As with dynamic dispatch,
// an unusual redeclaration of a predeclared name can leave a gap.
func goPrimitive(typ string) bool {
	switch strings.TrimPrefix(typ, "[]") {
	case "any", "bool", "byte", "error", "rune", "string", "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "uintptr", "float32", "float64", "complex64", "complex128":
		return true
	}
	return false
}

func (g *goReferences) results(name *ast.Ident, recv, results *ast.FieldList) {
	if name == nil || results == nil {
		return
	}
	key := name.Name
	if recv != nil {
		if len(recv.List) != 1 {
			return
		}
		receiver := typeName(recv.List[0].Type)
		if receiver == "" || len(receiver) > maxPathBytes {
			return
		}
		key = receiver + "#" + key
	}
	if len(key) > maxPathBytes {
		return
	}
	pos := 0
	for _, result := range results.List {
		typ := g.declared(result.Type)
		for range max(1, len(result.Names)) {
			if pos >= maxGoSteps {
				return
			}
			if typ != "" && !goPrimitive(typ) {
				g.hint(goCall(key, pos), typ)
			}
			pos++
		}
	}
}

func (g *goReferences) hint(key, typ string) {
	if g.file.keep(key) {
		g.file.GoTypes = append(g.file.GoTypes, goTypeHint{key, typ})
	}
}

func (g *goReferences) fields(owner string, expr ast.Expr) {
	t, ok := ast.Unparen(expr).(*ast.StructType)
	if !ok || t.Fields == nil || len(owner) > maxPathBytes {
		return
	}
	embeds := 0
	var embedded string
	for _, field := range t.Fields.List {
		typ := g.declared(field.Type)
		if len(field.Names) == 0 {
			embeds++
			embedded = typ
			if typ != "" {
				name := typ
				if _, short, ok := strings.Cut(typ, "."); ok {
					name = short
				}
				g.hint(owner+"#"+name, typ)
			}
		}
		for _, id := range field.Names {
			if id.Name != "_" {
				g.hint(owner+"#"+id.Name, typ)
			}
		}
	}
	// A single embedded type can supply a promoted field or method.
	// With multiple candidates, do not infer which one wins.
	if embeds == 1 && embedded != "" {
		g.hint(owner+"#", embedded)
	}
}

func elementOf(value string) string {
	if elem, ok := strings.CutPrefix(value, "[]"); ok {
		return elem
	}
	if len(value)+2 <= maxPathBytes && (strings.HasSuffix(value, ")") || strings.Contains(value, "#")) && !strings.HasSuffix(value, "[]") {
		return value + "[]"
	}
	return ""
}

type goResult struct {
	owner            *goPackage
	typ              string
	collection, test bool
}

func (r *resolver) goTypes(p string, f *file) {
	pkg := r.packages[path.Dir(p)+"\x00"+f.Name]
	if pkg == nil {
		return
	}
	if pkg.types == nil {
		pkg.types = map[string]goResult{}
	}
	var aliases map[string]*goPackage
	for _, hint := range f.GoTypes {
		typ, collection := strings.CutPrefix(hint.Type, "[]")
		owner := pkg
		if alias, name, ok := strings.Cut(typ, "."); ok {
			if aliases == nil {
				aliases = r.goTypeAliases(p, f)
			}
			owner, typ = aliases[alias], name
		}
		v := goResult{owner: owner, typ: typ, collection: collection, test: strings.HasSuffix(p, "_test.go")}
		// Conflicting declarations can be selected by build tags.
		if prev, ok := pkg.types[hint.Key]; ok && prev != v {
			v = goResult{}
		}
		pkg.types[hint.Key] = v
	}
}

// Follow a qualified result only within the declaration's own module.
// Never borrow a type from a second copy or choose between candidates.
func (r *resolver) goTypeAliases(p string, f *file) map[string]*goPackage {
	aliases := map[string]*goPackage{}
	mod := r.ancestor(p, "go.mod")
	if mod == "" {
		return aliases
	}
	for _, ref := range f.Imports {
		options := r.modules[goImport{mod, ref.Path}]
		if len(options) != 1 || ref.Name == "." || ref.Name == "_" {
			continue
		}
		name := ref.Name
		if name == "" {
			name = options[0].name
		}
		if _, exists := aliases[name]; exists {
			aliases[name] = nil
		} else {
			aliases[name] = options[0]
		}
	}
	return aliases
}

// For New()#Rows[]#Save, first find the declared return type of New,
// then the element type of its Rows field, then that type's Save method.
func (pkg *goPackage) definition(use string, caller *goPackage, tests bool) []string {
	if !strings.Contains(use, "#") {
		if name, key, ok := strings.Cut(use, ":"); ok {
			if _, field := pkg.types[name+"#"+key]; field || pkg != caller {
				return nil
			}
			use = key
		}
		return pkg.lookup(use, tests && pkg == caller)
	}
	root, rest, _ := strings.Cut(use, "#")
	// A literal or parameter already supplies its type. A call needs
	// the first result of its declaration before we can follow a member.
	owner := ""
	if !strings.HasSuffix(root, ")") && !strings.HasSuffix(root, "[]") {
		owner = root
		if name, builtin := strings.CutPrefix(root, "+"); builtin {
			if pkg != caller || pkg.lookup("new", tests) != nil {
				return nil
			}
			owner = name
		}
		use = rest
	}
	for step := 0; step <= maxGoSteps; step++ {
		member, next, more := strings.Cut(use, "#")
		if pkg != caller && !ast.IsExported(member) {
			return nil
		}
		key := member
		if owner != "" {
			key = owner + "#" + member
		}
		canTest := tests && pkg == caller
		if !more {
			if to := pkg.lookup(key, canTest); to != nil {
				return to
			}
		}
		name, indexed := strings.CutSuffix(key, "[]")
		plain, _, _ := strings.Cut(name, "(")
		if len(pkg.lookup(owner, canTest)) > 1 || len(pkg.lookup(plain, canTest)) > 1 {
			// Do not infer a result from just one of several build variants.
			return nil
		}
		hint, known := pkg.types[name]
		if known && more {
			if hint.owner == nil || hint.typ == "" || hint.collection != indexed || hint.test && !canTest {
				return nil
			}
			pkg, owner, use = hint.owner, hint.typ, next
			continue
		}
		// An explicit field or method hides any promoted declaration.
		if _, field := pkg.types[plain]; owner == "" || field || pkg.lookup(plain, canTest) != nil {
			return nil
		}
		embedded := pkg.types[owner+"#"]
		if embedded.owner == nil || embedded.test && !canTest {
			return nil
		}
		pkg, owner = embedded.owner, embedded.typ
	}
	return nil
}

func (pkg *goPackage) lookup(key string, tests bool) []string {
	to := pkg.defs[key]
	if !tests && len(to) > 0 && strings.HasSuffix(to[0], "_test.go") {
		return nil
	}
	return to
}
