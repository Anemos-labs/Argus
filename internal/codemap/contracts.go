package codemap

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// ContractEdit is a source-level observation, not a compatibility verdict.
// Names and field values are private to this comparison. Line is a candidate
// in the proposed version. The review still has to verify that it was edited.
type ContractEdit struct {
	Kind          string
	Before, After int
	Line          int
}

const (
	PythonRequired = "python_required"
	PythonDefaults = "python_defaults"
	JSParameters   = "js_parameters"
	GoParameters   = "go_parameters"
	TSParameters   = "ts_parameters"
	TSProperties   = "ts_properties"
	JSONFields     = "json_fields"
)

// ContractFile accepts supported source paths outside common test and
// generated declaration conventions. Live admission checks run separately.
func ContractFile(name string) bool {
	switch path.Ext(name) {
	case ".go":
		return !strings.HasSuffix(name, "_test.go")
	case ".py":
		base := path.Base(name)
		return !strings.HasPrefix(base, "test_") && !strings.HasSuffix(base, "_test.py") && base != "conftest.py"
	case ".ts", ".tsx", ".mts", ".cts", ".js", ".jsx", ".mjs", ".cjs":
		stem := strings.TrimSuffix(name, path.Ext(name))
		return !strings.HasSuffix(stem, ".d") && !strings.HasSuffix(stem, ".test") && !strings.HasSuffix(stem, ".spec") && !strings.Contains("/"+name, "/__tests__/")
	}
	return false
}

type declaration struct {
	count  int
	line   int
	fields map[string]int
}
type contractKey struct{ kind, name string }
type declarations map[contractKey]declaration

// A repeated name can describe an overload or merged interface. Never
// select a single declaration as representative in that case.
func (d declarations) add(kind, name string, v declaration) {
	key := contractKey{kind, name}
	if _, exists := d[key]; exists {
		v = declaration{}
	}
	d[key] = v
}

// ContractEdits compares the same named declaration in the same path.
// Additions, deletions, unsupported syntax and invalid pairs give no hint.
// Work is bounded by the number of bytes in the selected snapshots.
func ContractEdits(name string, before, after []byte) []ContractEdit {
	if !ContractFile(name) || len(before) == 0 || len(after) == 0 || max(len(before), len(after)) > 256<<10 ||
		!utf8.Valid(before) || !utf8.Valid(after) || bytes.IndexByte(before, 0) >= 0 || bytes.IndexByte(after, 0) >= 0 {
		return nil
	}
	read := tsDeclarations
	switch path.Ext(name) {
	case ".go":
		read = goDeclarations
	case ".py":
		read = pythonDeclarations
	case ".js", ".jsx", ".mjs", ".cjs":
		read = jsDeclarations
	}
	left := read(before)
	if len(left) == 0 {
		return nil
	}
	var edits []ContractEdit
	for key, b := range read(after) {
		a := left[key]
		if a.line <= 0 || b.line <= 0 || a.count == b.count {
			continue
		}
		line := b.line
		if b.fields != nil {
			// Cite a new parameter, property or JSON field where
			// possible. A removed property has no such HEAD location.
			first := 0
			for name, l := range b.fields {
				if _, old := a.fields[name]; !old && (first == 0 || l < first) {
					first = l
				}
			}
			if first > 0 {
				line = first
			}
		}
		edits = append(edits, ContractEdit{Kind: key.kind, Before: a.count, After: b.count, Line: line})
	}
	slices.SortFunc(edits, func(a, b ContractEdit) int {
		if a.Line != b.Line {
			return a.Line - b.Line
		}
		return strings.Compare(a.Kind, b.Kind)
	})
	return edits
}

func goDeclarations(src []byte) declarations {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.SkipObjectResolution)
	if err != nil {
		return nil
	}
	// Never let a //line directive redirect a GitHub link.
	line := func(pos token.Pos) int { return fset.PositionFor(pos, false).Line }
	out := declarations{}
	for _, obj := range file.Decls {
		switch d := obj.(type) {
		case *ast.FuncDecl:
			if !d.Name.IsExported() || d.Body == nil {
				continue
			}
			params := d.Type.Params
			if n := len(params.List); n > 0 {
				if _, variadic := params.List[n-1].Type.(*ast.Ellipsis); variadic {
					continue
				}
			}
			key := d.Name.Name
			if d.Recv != nil {
				if len(d.Recv.List) != 1 {
					continue
				}
				recv := d.Recv.List[0].Type
				if ptr, ok := recv.(*ast.StarExpr); ok {
					recv = ptr.X
				}
				typ, ok := recv.(*ast.Ident)
				if !ok {
					continue
				}
				key = typ.Name + "." + key
			}
			v := declaration{count: params.NumFields(), line: line(d.Name.Pos()), fields: map[string]int{}}
			for _, param := range params.List {
				for _, id := range param.Names {
					if id.Name != "_" {
						v.fields[id.Name] = line(id.Pos())
					}
				}
			}
			out.add(GoParameters, key, v)
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				t, ok := spec.(*ast.TypeSpec)
				if !ok || t.Assign.IsValid() || t.Name.Name == "_" {
					continue
				}
				st, ok := t.Type.(*ast.StructType)
				if !ok {
					continue
				}
				fields, ok := jsonMembers(st, line)
				if ok {
					out.add(JSONFields, t.Name.Name, declaration{count: len(fields), line: line(t.Name.Pos()), fields: fields})
				}
			}
		}
	}
	return out
}

// Count explicitly named JSON tags on exported fields. A custom encoder,
// embedding or tag option can affect the wire format. Never promise that a
// field is serialized or that a decoder requires it.
func jsonMembers(st *ast.StructType, line func(token.Pos) int) (map[string]int, bool) {
	fields := map[string]int{}
	for _, f := range st.Fields.List {
		if len(f.Names) == 0 {
			return nil, false
		}
		if f.Tag == nil {
			continue
		}
		raw, err := strconv.Unquote(f.Tag.Value)
		if err != nil {
			return nil, false
		}
		value, ok := reflect.StructTag(raw).Lookup("json")
		if !ok || value == "-" {
			continue
		}
		name, _, _ := strings.Cut(value, ",")
		if name == "" {
			continue
		}
		if len(f.Names) != 1 || fields[name] > 0 {
			return nil, false
		}
		if f.Names[0].IsExported() {
			fields[name] = line(f.Tag.Pos())
		}
	}
	return fields, true
}
