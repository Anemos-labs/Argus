package codemap

import (
	"go/ast"
	"go/token"
	"strings"
)

// goReferences tracks only types visible in the syntax of this file. A
// binding with an unknown type still hides a parameter or imported package.
// The undo list makes lookup constant time even in deeply nested code.
type goReferences struct {
	file   *file
	use    func(string)
	locals map[string]goBinding
	undo   []goShadow
	depth  int
}

type goBinding struct {
	depth int
	typ   string
}

type goShadow struct {
	name string
	old  goBinding
}

func (g *goReferences) scope() func() {
	start := len(g.undo)
	g.depth++
	return func() {
		for i := len(g.undo) - 1; i >= start; i-- {
			entry := g.undo[i]
			if entry.old.depth == 0 {
				delete(g.locals, entry.name)
			} else {
				g.locals[entry.name] = entry.old
			}
		}
		g.undo = g.undo[:start]
		g.depth--
	}
}

func (g *goReferences) bind(id *ast.Ident, typ string) {
	if id == nil || id.Name == "_" || g.depth == 0 {
		return
	}
	old := g.locals[id.Name]
	if old.depth == g.depth {
		// A short declaration may reuse a variable in its current block.
		// Its static type, including an unknown interface, stays the same.
		return
	}
	g.undo = append(g.undo, goShadow{id.Name, old})
	g.locals[id.Name] = goBinding{g.depth, typ}
}

func (g *goReferences) named(expr ast.Expr) string {
	name := typeName(expr)
	if name == "" || len(name) > maxPathBytes {
		return ""
	}
	base, _, _ := strings.Cut(name, ".")
	if _, local := g.locals[base]; local {
		return ""
	}
	return name
}

// A local can keep a reference to a constructor or a field whose type
// comes from a different file. Resolve that part only after indexing the
// full package. A later PR can change the type without editing the caller.
func (g *goReferences) receiver(expr ast.Expr) string {
	return g.value(expr, maxGoSteps)
}

func (g *goReferences) value(expr ast.Expr, remaining int) string {
	if remaining == 0 {
		return ""
	}
	switch e := ast.Unparen(expr).(type) {
	case *ast.Ident:
		return g.locals[e.Name].typ
	case *ast.CompositeLit:
		return g.declared(e.Type)
	case *ast.TypeAssertExpr:
		return g.declared(e.Type)
	case *ast.StarExpr:
		return g.value(e.X, remaining-1)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return g.value(e.X, remaining-1)
		}
	case *ast.IndexExpr:
		return elementOf(g.value(e.X, remaining-1))
	case *ast.SelectorExpr:
		// A package variable like api.Default does not tell us its type.
		if field := g.selector(e, remaining-1); strings.Contains(field, "#") {
			return field
		}
	case *ast.CallExpr:
		callee := ast.Unparen(e.Fun)
		switch inst := callee.(type) {
		case *ast.IndexExpr:
			callee = ast.Unparen(inst.X)
		case *ast.IndexListExpr:
			callee = ast.Unparen(inst.X)
		}
		switch fn := callee.(type) {
		case *ast.Ident:
			if _, local := g.locals[fn.Name]; !local && len(fn.Name)+2 <= maxPathBytes {
				if fn.Name == "new" && len(e.Args) == 1 {
					if name := g.named(e.Args[0]); name != "" && len(name) < maxPathBytes && !strings.Contains(name, ".") {
						// Check that the package hasn't defined its own new.
						return "+" + name
					}
				}
				return fn.Name + "()"
			}
		case *ast.SelectorExpr:
			if name := g.selector(fn, remaining-1); name != "" && len(name)+2 <= maxPathBytes {
				return name + "()"
			}
		}
	}
	return ""
}

func (g *goReferences) selector(sel *ast.SelectorExpr, remaining int) string {
	if sel.Sel == nil || remaining == 0 {
		return ""
	}
	if typ := g.value(sel.X, remaining); typ != "" {
		if !strings.HasPrefix(typ, "[]") && len(typ)+1+len(sel.Sel.Name) <= maxPathBytes && strings.Count(typ, "#") < maxGoSteps {
			return typ + "#" + sel.Sel.Name
		}
	} else if id, ok := ast.Unparen(sel.X).(*ast.Ident); ok {
		if _, local := g.locals[id.Name]; !local && len(id.Name)+len(sel.Sel.Name)+1 <= maxPathBytes {
			return id.Name + "." + sel.Sel.Name
		}
	}
	return ""
}

// In Row{Total: n}, Total is a field. In Counts{Total: n} it could
// instead be a map key referring to a package constant. A declaration
// in another file may be the only way to tell those cases apart.
func (g *goReferences) literal(lit *ast.CompositeLit, implied ast.Expr) {
	typ := lit.Type
	if typ == nil {
		typ = implied
	} else {
		g.walk(typ)
	}
	var element ast.Expr
	switch t := ast.Unparen(typ).(type) {
	case *ast.ArrayType:
		element = t.Elt
	case *ast.MapType:
		element = t.Value
	}
	name := g.named(typ)
	for _, item := range lit.Elts {
		if pair, ok := item.(*ast.KeyValueExpr); ok {
			if id, ok := pair.Key.(*ast.Ident); ok && name != "" && !strings.Contains(name, ".") {
				if _, local := g.locals[id.Name]; !local {
					g.use(name + ":" + id.Name)
				}
			} else {
				g.walk(pair.Key)
			}
			item = pair.Value
		}
		if nested, ok := item.(*ast.CompositeLit); ok && nested.Type == nil {
			g.literal(nested, element)
		} else {
			g.walk(item)
		}
	}
}

// All initializers see the outer names, even in a parallel declaration.
func (g *goReferences) declare(names []*ast.Ident, typ ast.Expr, values []ast.Expr) {
	if typ != nil {
		g.walk(typ)
	}
	for _, value := range values {
		g.walk(value)
	}
	if g.depth == 0 {
		return
	}
	types := make([]string, len(names))
	switch {
	case typ != nil:
		t := g.declared(typ)
		for i := range names {
			types[i] = t
		}
	case len(names) == len(values):
		for i, v := range values {
			types[i] = g.receiver(v)
		}
	case len(names) > 1 && len(values) == 1:
		types[0] = g.receiver(values[0])
		if first, ok := strings.CutSuffix(types[0], "()"); ok {
			for i := 1; i < min(len(types), maxGoSteps); i++ {
				types[i] = goCall(first, i)
			}
		}
	}
	for i, name := range names {
		g.bind(name, types[i])
	}
}

func (g *goReferences) params(list *ast.FieldList) {
	if list != nil {
		for _, field := range list.List {
			for _, id := range field.Names {
				g.bind(id, "")
			}
		}
		g.walk(list)
	}
}

// A method on a generic type declares type parameters on the receiver.
func (g *goReferences) receiverParams(expr ast.Expr) {
	switch x := ast.Unparen(expr).(type) {
	case *ast.StarExpr:
		g.receiverParams(x.X)
	case *ast.IndexExpr:
		id, _ := x.Index.(*ast.Ident)
		g.bind(id, "")
	case *ast.IndexListExpr:
		for _, index := range x.Indices {
			id, _ := index.(*ast.Ident)
			g.bind(id, "")
		}
	}
}

func (g *goReferences) function(name *ast.Ident, recv *ast.FieldList, typ *ast.FuncType, body *ast.BlockStmt) {
	if typ == nil {
		return
	}
	defer g.scope()()
	if recv != nil && len(recv.List) == 1 {
		g.receiverParams(recv.List[0].Type)
	}
	g.params(typ.TypeParams)
	g.results(name, recv, typ.Results)
	// Parameter names enter scope only in the body. One parameter can
	// have the same name as another parameter's type or import.
	var names []*ast.Ident
	var types []string
	for _, list := range []*ast.FieldList{recv, typ.Params, typ.Results} {
		if list == nil {
			continue
		}
		g.walk(list)
		for _, field := range list.List {
			name := g.declared(field.Type)
			for _, id := range field.Names {
				names = append(names, id)
				types = append(types, name)
			}
		}
	}
	for i, id := range names {
		g.bind(id, types[i])
	}
	if body != nil {
		for _, s := range body.List {
			g.walk(s)
		}
	}
}

func (g *goReferences) typeSwitch(s *ast.TypeSwitchStmt) {
	defer g.scope()()
	g.walk(s.Init)
	var id *ast.Ident
	if a, ok := s.Assign.(*ast.AssignStmt); ok && a.Tok == token.DEFINE && len(a.Lhs) == 1 {
		id, _ = a.Lhs[0].(*ast.Ident)
		for _, v := range a.Rhs {
			g.walk(v)
		}
	} else {
		g.walk(s.Assign)
	}
	if s.Body == nil {
		return
	}
	for _, stmt := range s.Body.List {
		c, ok := stmt.(*ast.CaseClause)
		if !ok {
			continue
		}
		for _, t := range c.List {
			g.walk(t)
		}
		name := ""
		if len(c.List) == 1 {
			name = g.named(c.List[0])
		}
		restore := g.scope()
		g.bind(id, name)
		for _, stmt := range c.Body {
			g.walk(stmt)
		}
		restore()
	}
}

func (g *goReferences) walk(node ast.Node) {
	if node != nil {
		ast.Inspect(node, g.visit)
	}
}

func (g *goReferences) visit(node ast.Node) bool {
	if node == nil {
		return false
	}
	if g.file.factCount() >= maxFileFacts {
		g.file.Partial = true
		return false
	}
	switch n := node.(type) {
	case *ast.ImportSpec, *ast.BranchStmt:
		// Imports are recorded separately. Labels are local to a function.
	case *ast.LabeledStmt:
		g.walk(n.Stmt)
	case *ast.Ident:
		if _, local := g.locals[n.Name]; !local {
			g.use(n.Name)
		}
	case *ast.SelectorExpr:
		if name := g.selector(n, maxGoSteps); name != "" {
			g.use(name)
		}
		g.walk(n.X)
	case *ast.Field:
		g.walk(n.Type)
	case *ast.CompositeLit:
		g.literal(n, nil)
	case *ast.FuncDecl:
		g.function(n.Name, n.Recv, n.Type, n.Body)
	case *ast.FuncLit:
		g.function(nil, nil, n.Type, n.Body)
	case *ast.TypeSpec:
		g.bind(n.Name, "")
		defer g.scope()()
		g.params(n.TypeParams)
		if g.depth == 1 && n.Name != nil {
			g.fields(n.Name.Name, n.Type)
		}
		g.walk(n.Type)
	case *ast.ValueSpec:
		g.declare(n.Names, n.Type, n.Values)
	case *ast.AssignStmt:
		if n.Tok != token.DEFINE {
			return true
		}
		names := make([]*ast.Ident, len(n.Lhs))
		for i, x := range n.Lhs {
			names[i], _ = x.(*ast.Ident)
		}
		g.declare(names, nil, n.Rhs)
	case *ast.RangeStmt:
		if n.Tok != token.DEFINE {
			return true
		}
		g.walk(n.X)
		defer g.scope()()
		key, _ := n.Key.(*ast.Ident)
		value, _ := n.Value.(*ast.Ident)
		element := elementOf(g.receiver(n.X))
		g.bind(key, "")
		g.bind(value, element)
		if n.Body != nil {
			g.walk(n.Body)
		}
	case *ast.TypeSwitchStmt:
		g.typeSwitch(n)
	case *ast.BlockStmt, *ast.IfStmt, *ast.ForStmt, *ast.SwitchStmt, *ast.CaseClause, *ast.CommClause:
		defer g.scope()()
		// Use the standard child order, including the initializer before
		// its condition. Each switch or select clause has a separate scope.
		ast.Inspect(node, func(child ast.Node) bool { return child == node || g.visit(child) })
	default:
		return true
	}
	return false
}
