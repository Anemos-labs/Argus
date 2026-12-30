package codemap

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const maxFileFacts = 1536

type reference struct {
	Path string `json:"path"`
	Name string `json:"name,omitempty"` // language-specific alias, member or import form
}

// A file records unresolved facts. Binding these to the current tree again is
// necessary even for unchanged files: their dependencies may have moved.
type file struct {
	lines       int         // transient, for local measurement bounds only
	OID         string      `json:"oid"`
	Size        int         `json:"size"`
	Name        string      `json:"name,omitempty"` // package, module or crate name
	Imports     []reference `json:"imports,omitempty"`
	Embeds      []string    `json:"embeds,omitempty"` // Go file patterns, relative to the package
	Defs        []string    `json:"defs,omitempty"`   // named declarations
	Local       []string    `json:"local,omitempty"`  // declarations visible only in the owning project
	Uses        []string    `json:"uses,omitempty"`   // unqualified and qualified references
	BaseURL     string      `json:"base_url,omitempty"`
	Test        bool        `json:"test,omitempty"`
	CustomItems bool        `json:"custom_items,omitempty"` // custom C# source membership
	Partial     bool        `json:"partial,omitempty"`
}

func language(name string) string {
	// Local workspace dependencies live in nested packages. A root manifest
	// on its own provides no cross-package relationship.
	if name != "package.json" && path.Base(name) == "package.json" {
		return "JavaScript"
	}
	switch path.Base(name) {
	case "go.mod":
		return "Go"
	case "Cargo.toml":
		return "Rust"
	case "tsconfig.json":
		return "TypeScript"
	case "jsconfig.json":
		return "JavaScript"
	}
	switch path.Ext(name) {
	case ".go":
		return "Go"
	case ".java":
		return "Java"
	case ".rs":
		return "Rust"
	case ".ts", ".tsx", ".mts", ".cts":
		return "TypeScript"
	case ".js", ".jsx", ".mjs", ".cjs":
		return "JavaScript"
	case ".html", ".htm":
		return "HTML"
	case ".css":
		return "CSS"
	case ".vue":
		return "Vue"
	case ".svelte":
		return "Svelte"
	case ".py", ".pyi":
		return "Python"
	}
	if ext := path.Ext(name); strings.EqualFold(ext, ".cs") || strings.EqualFold(ext, ".csproj") {
		return "C#"
	}
	return ""
}

func parserKind(name string) string {
	switch p := path.Base(name); p {
	case "go.mod", "tsconfig.json", "jsconfig.json", "package.json", "Cargo.toml":
		return p
	}
	if strings.EqualFold(path.Ext(name), ".csproj") {
		return "csproj"
	}
	return language(name)
}

func excluded(name string) bool {
	cs := language(name) == "C#"
	for component := range strings.SplitSeq(name, "/") {
		if cs && (strings.EqualFold(component, "obj") || strings.EqualFold(component, "bin")) {
			return true
		}
		switch component {
		case ".git", ".sleipnir", ".venv", "__pycache__", "node_modules", "vendor":
			return true
		}
	}
	return false
}

func (f *file) factCount() int {
	return len(f.Imports) + len(f.Embeds) + len(f.Defs) + len(f.Local) + len(f.Uses)
}

func (f *file) keep(s string) bool {
	if len(s) > maxPathBytes || len(s) == 0 || f.factCount() >= maxFileFacts {
		f.Partial = true
		return false
	}
	return true
}

func (f *file) addImport(spec, name string) {
	// External URLs, data URIs and query parameters cannot resolve within
	// the local source tree. They can also contain private material.
	if strings.ContainsAny(spec, ":\\\x00\r\n") || strings.HasPrefix(spec, "/") {
		return
	}
	spec, _, _ = strings.Cut(spec, "?")
	if f.keep(spec) && (name == "" || f.keep(name)) {
		f.Imports = append(f.Imports, reference{strings.Clone(spec), strings.Clone(name)})
	}
}

func parseFile(name, id string, src []byte) *file {
	if bytes.IndexByte(src, 0) >= 0 || !utf8.Valid(src) {
		return nil
	}
	f := &file{OID: id, Size: len(src)}
	f.lines = bytes.Count(src, []byte{'\n'})
	if len(src) != 0 && src[len(src)-1] != '\n' {
		f.lines++
	}
	switch parserKind(name) {
	case "go.mod":
		for line := range strings.SplitSeq(string(src), "\n") {
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[0] == "module" {
				p := fields[1]
				if unquoted, err := strconv.Unquote(p); err == nil {
					p = unquoted
				}
				if f.keep(p) && !strings.ContainsAny(p, "?:") {
					f.Name = strings.Clone(p)
				}
				break
			}
		}
		f.Partial = f.Name == ""
	case "Go":
		f.parseGo(src)
	case "Java":
		f.parseJava(src)
	case "C#":
		f.parseCSharp(src)
	case "csproj":
		f.parseCSProject(src)
	case "Rust":
		f.parseRust(src)
	case "Cargo.toml":
		f.parseCargo(src)
	case "TypeScript", "JavaScript":
		f.parseJS(src)
	case "HTML", "Vue", "Svelte":
		f.parseMarkup(parserKind(name), string(src))
	case "CSS":
		f.parseCSS(string(src))
	case "Python":
		f.parsePython(src)
	case "tsconfig.json", "jsconfig.json":
		f.parseConfig(src)
	case "package.json":
		f.parsePackage(src)
	}
	if len(f.Imports) > 1 {
		// Keep the original order of alias fallbacks while deduplicating
		// repeated import calls within a file.
		seen := make(map[reference]bool, len(f.Imports))
		unique := f.Imports[:0]
		for _, ref := range f.Imports {
			if !seen[ref] {
				seen[ref] = true
				unique = append(unique, ref)
			}
		}
		f.Imports = unique
	}
	return f
}

func (f *file) parseGo(src []byte) {
	positions := token.NewFileSet()
	mode := parser.SkipObjectResolution
	if bytes.Contains(src, []byte("//go:embed")) {
		mode |= parser.ParseComments
	}
	tree, err := parser.ParseFile(positions, "", src, mode)
	if err != nil {
		f.Partial = true
	}
	if tree == nil || tree.Name == nil {
		return
	}
	if f.keep(tree.Name.Name) {
		f.Name = tree.Name.Name
	}
	embed := false
	for _, imp := range tree.Imports {
		if imp.Path == nil {
			continue
		}
		if p, err := strconv.Unquote(imp.Path.Value); err == nil {
			embed = embed || p == "embed"
			var alias string
			if imp.Name != nil {
				alias = imp.Name.Name
			}
			f.addImport(p, alias)
		}
	}
	if embed && len(tree.Comments) != 0 {
		f.parseGoEmbeds(src, positions.File(tree.Pos()), tree)
	}
	define := func(ident *ast.Ident) {
		if ident != nil && ident.Name != "_" && f.keep(ident.Name) {
			f.Defs = append(f.Defs, ident.Name)
		}
	}
	for _, decl := range tree.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil {
				define(d.Name)
			} else if len(d.Recv.List) == 1 && d.Name != nil {
				if receiver := typeName(d.Recv.List[0].Type); receiver != "" {
					symbol := receiver + "#" + d.Name.Name
					if f.keep(symbol) {
						f.Defs = append(f.Defs, symbol)
					}
				}
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				switch s := spec.(type) {
				case *ast.TypeSpec:
					define(s.Name)
				case *ast.ValueSpec:
					for _, id := range s.Names {
						define(id)
					}
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, name := range f.Defs {
		seen[name] = true
	}
	use := func(name string) {
		if name != "_" && !seen[name] && f.keep(name) {
			seen[name] = true
			f.Uses = append(f.Uses, name)
		}
	}
	// Retain qualifier/member pairs for cross-package symbol resolution and
	// bare references for same-package consumers. Never retain string values.
	selectorNames := map[*ast.Ident]bool{}
	ast.Inspect(tree, func(node ast.Node) bool {
		if f.factCount() >= maxFileFacts {
			f.Partial = true
			return false
		}
		switch n := node.(type) {
		case *ast.FuncDecl:
			if n.Body != nil && n.Type != nil {
				methodUses(n, use)
			}
		case *ast.SelectorExpr:
			if n.Sel != nil {
				selectorNames[n.Sel] = true
				if ident, ok := n.X.(*ast.Ident); ok {
					use(ident.Name + "." + n.Sel.Name)
				}
			}
		case *ast.Ident:
			if !selectorNames[n] && n != tree.Name {
				use(n.Name)
			}
		}
		return true
	})
	slices.Sort(f.Defs)
	slices.Sort(f.Uses)
}

// typeName strips pointers and generic parameters without resolving any
// packages. It only accepts named types with an optional package qualifier.
func typeName(expr ast.Expr) string {
	for {
		switch n := expr.(type) {
		case *ast.Ident:
			return n.Name
		case *ast.StarExpr:
			expr = n.X
		case *ast.ParenExpr:
			expr = n.X
		case *ast.IndexExpr:
			expr = n.X
		case *ast.IndexListExpr:
			expr = n.X
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok && n.Sel != nil {
				return x.Name + "." + n.Sel.Name
			}
			return ""
		default:
			return ""
		}
	}
}

// Use declared receiver and argument types to relate method calls to their
// implementation file. The separator cannot occur in a Go identifier.
func methodUses(fn *ast.FuncDecl, use func(string)) {
	bound := map[string]string{}
	for _, list := range []*ast.FieldList{fn.Recv, fn.Type.Params, fn.Type.Results} {
		if list == nil {
			continue
		}
		for _, field := range list.List {
			if typ := typeName(field.Type); typ != "" && len(typ) <= maxPathBytes {
				for _, name := range field.Names {
					bound[name.Name] = typ
				}
			}
		}
	}
	if len(bound) == 0 {
		return
	}
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		switch n := node.(type) {
		case *ast.FuncLit:
			return false
		case *ast.SelectorExpr:
			if receiver, ok := n.X.(*ast.Ident); ok && n.Sel != nil {
				if typ := bound[receiver.Name]; typ != "" {
					use(typ + "#" + n.Sel.Name)
				}
			}
		}
		return true
	})
}
