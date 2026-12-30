package codemap

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestGoMethodUsesFollowLocalBindings(t *testing.T) {
	for _, tc := range []struct {
		name, src string
		want      []string
	}{
		{"literals and aliases", `func f() { a := page{}; b := &model.Page[int]{}; c := b; var d *page; var e = (page{}); a.Show(); b.Show(); c.Hide(); d.Edit(); e.Save(); (model.Page[int]{}).Send() }`,
			[]string{"model.Page#Hide", "model.Page#Send", "model.Page#Show", "page#Edit", "page#Save", "page#Show"}},
		{"typed parameters and named results", `func (s *Store[T]) f(a, b *model.Value[T]) (result *Response) { s.Get(); a.Send(); b.Wait(); result.Use(); return }`,
			[]string{"Response#Use", "Store#Get", "model.Value#Send", "model.Value#Wait"}},
		{"multiple assignment", `func f(a *A, b *B) { x,y := b,a; x.Get(); y.Set(); a, err := factory(); a.Open(); err.Error() }`,
			[]string{"A#Open", "A#Set", "B#Get"}},
		{"shadow and restore", `func f(p *Page) { p.Before(); { p := other{}; p.Inner() }; if p := unknown(); p.Ok() { p.Hidden() } else { p.Unknown() }; p.After() }`,
			[]string{"Page#After", "Page#Before", "other#Inner"}},
		{"initializer sees outer", `func f(p *Page) { if p := p.New(); p.Ok() { p.Hidden() }; { var p Box = p.Load(); p.Read() }; p.After() }`,
			[]string{"Box#Read", "Page#After", "Page#Load", "Page#New"}},
		{"scope of loop variables", `func f(p *Page) { for _,p := range p.Rows() { p.Hidden() }; for p:=(cursor{});p.More();p.Step(){p.Take()}; p.After() }`,
			[]string{"Page#After", "Page#Rows", "cursor#More", "cursor#Step", "cursor#Take"}},
		{"select and switch clauses", `func f(p *Page) { select { case p := <-p.Stream(): p.Hidden(); default: p.Wait() }; switch p := (other{}); p.Count() { case 1: p:=unknown(); p.Hidden(); default: p.Show() }; p.After() }`,
			[]string{"Page#After", "Page#Stream", "Page#Wait", "other#Count", "other#Show"}},
		{"assertions", `func f(x any) { if v,ok:=x.(*parser); ok {v.Parse()}; a:= x.(module.Row[int]); a.Render() }`,
			[]string{"module.Row#Render", "parser#Parse"}},
		{"closures and shadowing", `func f(p Page){ run(func(x Packet){ p.Open(); x.Send() }); func(p Other){ p.Play() }(Other{}); func(p interface{ Try() }){ p.Try() }(p); p.Done() }`,
			[]string{"Other#Play", "Packet#Send", "Page#Done", "Page#Open"}},
		{"type switch", `func f(p *Page){ switch p:=p.Any().(type) { case *Book: p.Read(); case *Pen, *Ink: p.Write(); default:p.Hidden() }; p.After() }`,
			[]string{"Book#Read", "Page#After", "Page#Any"}},
		{"unknown receivers", `func f() { p := factory(); p.Show(); v:= []Page{}; v.Show(); x := view.item; x.Show() }`, nil},
		{"type parameters", `func f[T any](x T) { x.Show() }; func (r *Row[T]) m(x T){ x.Show(); r.Read() }`, []string{"Row#Read"}},
		{"local type shadows package type", `func f() { type Page struct{}; p:=Page{}; p.Show(); var q Page; q.Write() }`, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := parseFile("fixture.go", "", []byte("package sample\n"+tc.src+"\n"))
			if file == nil || file.Partial {
				t.Fatal("incomplete fixture", tc.src)
			}
			var got []string
			for _, name := range file.Uses {
				// References through factories and fields need the package
				// index. This table checks only explicit receiver types.
				if strings.Count(name, "#") == 1 && !strings.Contains(name, "(") {
					got = append(got, name)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("got methods %q, want %q", got, tc.want)
			}
		})
	}
}

func TestGoMethodUseNeverBindsShadowedImportsOrLocalNames(t *testing.T) {
	f := parseFile("main.go", "", []byte(`package test
import model "example.org/api"

func f(model Other, count int) {
	count = count + 1
	model.Show()
	other := model
	other.Send()
	if err:=run(); err!=nil { err.Error() }
}
func use() {
	a:=model.Page{}
	a.Render()
}
`))
	if f == nil || f.Partial {
		t.Fatal("incomplete fixture")
	}
	for _, absent := range []string{"count", "other", "err", "err.Error", "model.Show", "other.Send", "a.Render", "a", "Show", "Render"} {
		if slices.Contains(f.Uses, absent) {
			t.Fatalf("local name or selector leaked %q into %q", absent, f.Uses)
		}
	}
	for _, want := range []string{"Other", "Other#Show", "Other#Send", "model.Page", "model.Page#Render", "run"} {
		if !slices.Contains(f.Uses, want) {
			t.Fatalf("missing %s from %v", want, f.Uses)
		}
	}
}

func TestGoMethodUsesStillBounded(t *testing.T) {
	var src strings.Builder
	src.WriteString("package example\nfunc test() { r:=page{}\n")
	for i := 0; i < maxFileFacts+50; i++ {
		fmt.Fprintf(&src, "r.Show%d()\n", i)
	}
	src.WriteString("}\n")
	f := parseFile("many.go", "", []byte(src.String()))
	if !f.Partial || f.factCount() > maxFileFacts || !slices.Contains(f.Uses, "page#Show1") {
		t.Fatalf("partial=%v facts=%d", f.Partial, f.factCount())
	}
}

// Compare the map with Go's own type checker on a closed, synthetic package.
// The product only reads syntax. No compiler or dependencies are needed to
// map the project being reviewed.
func TestGoMethodLinksMatchTypeChecker(t *testing.T) {
	src := map[string]string{
		"entities.go": `type page struct { Total int }
			type bag struct { Items map[string]*page }
			type wrapper struct { *bag }
			type draft struct{}
			type response struct{ page }
			type other struct{}
			type amounts map[int]int`,
		"construct.go": `func create[T any]() (bool, *wrapper, *draft) {return true,nil,nil}
			func (b *bag) list() []*page {return nil}
			func pair()(first,second *page){return nil,nil}`,
		"save.go":              `func (*page) Save(){}`,
		"render.go":            `func (*draft) Save(){}`,
		"display.go":           `func (*other) Save(){}`,
		"constant.go":          `const Total = 5`,
		"test_helpers_test.go": `func sample() *wrapper { return &wrapper{} }`,
		"literal_test.go": `func Literal() {
			_ = []page{{Total: 2}}
			_ = page{Total: 1}
			new(page).Save()
			_ = &response{}
		}`,
		"named_map.go": `var values = amounts{Total: 3}`,
		"factory_test.go": `func Factory(){
			_,w,d := create[int]()
			copy:=w
			copy.Items["sample"].Save()
			d.Save()
		}`,
		"range_test.go": `func Ranges(){
			for _, p := range sample().list(){ p.Save() }
		}`,
		"index.go": `func Index(b bag) {b.list()[0].Save()}`,
		"named.go": `func Named(){ _,p:=pair(); p.Save() }`,
		"closure.go": `func Closure(p *other){
			func(){ p:=draft{}; p.Save() }()
			func(p *response){ p.Save() }(&response{})
		}`,
		"shadow.go": `func Shadow(p *page) {
			if p:=(&other{}); p!=nil { p.Save() }
		}`,
	}
	set := token.NewFileSet()
	var trees []*ast.File
	files := make(map[string]*file)
	for _, p := range slices.Sorted(maps.Keys(src)) {
		body := []byte("package sample\n" + src[p] + "\n")
		tree, err := parser.ParseFile(set, p, body, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		trees = append(trees, tree)
		files[p] = parseFile(p, "", body)
	}
	info := types.Info{Uses: make(map[*ast.Ident]types.Object)}
	cfg := types.Config{}
	if _, err := cfg.Check("sample", set, trees, &info); err != nil {
		t.Fatal(err)
	}
	want := map[Link]bool{}
	for id, obj := range info.Uses {
		_, method := obj.(*types.Func)
		if !method && (obj.Pkg() == nil || obj.Parent() != obj.Pkg().Scope()) {
			continue
		}
		from, to := set.Position(id.Pos()).Filename, set.Position(obj.Pos()).Filename
		if from != to {
			want[Link{from, to, "uses"}] = true
		}
	}
	got, err := resolve(t.Context(), files)
	if err != nil || got.partial {
		t.Fatal(got.partial, err)
	}
	for _, link := range got.links {
		if !want[link] {
			t.Errorf("unrelated link %+v", link)
		}
		delete(want, link)
	}
	for link := range want {
		t.Errorf("missing link %+v", link)
	}
}

func TestGoMethodUsesDeclarationImports(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"go.mod":        "module example.invalid/app\n",
		"lib/name.go":   "package storage\ntype Row struct{}\n",
		"lib/save.go":   "package storage\nfunc (*Row) Save() int { return 1 }\n",
		"other/name.go": "package other\ntype Row struct{}\n",
		"other/save.go": "package other\nfunc (*Row) Save() int { return 2 }\n",
		"fixture.go": `package app
			import data "example.invalid/app/lib"
			type Store struct { Rows []*data.Row }
			func New() *Store { return &Store{} }`,
		"browse.go": `package app
			import data "example.invalid/app/other"
			func browse(_ data.Row) int { return New().Rows[0].Save() }`,
		"read_test.go": `package app
			func TestRead(){ for _,r:=range New().Rows { r.Save() } }`,
		"external_test.go": `package app_test
			import a "example.invalid/app"
			func TestSave(){ a.New().Rows[0].Save() }`,
	})
	base := readReport(t, r.req)
	assertLink(t, base, "browse.go", "lib/save.go", "uses")
	assertLink(t, base, "read_test.go", "lib/save.go", "uses")
	assertLink(t, base, "external_test.go", "lib/save.go", "uses")
	assertLink(t, base, "external_test.go", "fixture.go", "imports")
	for _, link := range base.Links {
		if link.To == "other/save.go" {
			t.Fatal("used the caller's conflicting import alias", link)
		}
	}
	r.req.Head = r.commit(map[string]string{"lib/save.go": "package storage\nfunc (*Row) Save() int { return 3 }\n"})
	report := readReport(t, r.req)
	if report.Partial || report.Parsed != 0 || report.HeadParsed != 1 || !slices.Equal(report.TestPaths, []string{"external_test.go", "read_test.go"}) {
		t.Fatalf("method change did not reach its tests in a warm review: %+v", report)
	}
	if context := report.Context(16384); !strings.Contains(context, "read_test.go") || strings.Contains(context, "New()#") {
		t.Fatalf("review should see test paths only: %s", context)
	}
}

func TestGoMethodRebindsUnchangedTests(t *testing.T) {
	r := synthetic(t)
	makePair := func(a, b string) string {
		return fmt.Sprintf("package p\nfunc first() *%s {return nil}\nfunc second() *%s {return nil}\n", a, b)
	}
	before, after := makePair("A", "B"), makePair("B", "A")
	a, b := parseFile("pair.go", "", []byte(before)), parseFile("pair.go", "", []byte(after))
	if !slices.Equal(a.Uses, b.Uses) || !slices.Equal(a.Defs, b.Defs) || sameBindings(a, b) {
		t.Fatal("changing only result bindings must invalidate the graph")
	}
	r.req.Base = r.commit(map[string]string{
		"types.go":      "package p\ntype A struct{}\ntype B struct{}\n",
		"pair.go":       before,
		"one.go":        "package p\nfunc (*A) Save(){}\n",
		"two.go":        "package p\nfunc (*B) Save(){}\n",
		"check_test.go": "package p\nfunc TestSave(){ first().Save() }\n",
	})
	assertLink(t, readReport(t, r.req), "check_test.go", "one.go", "uses")
	r.req.Head = r.commit(map[string]string{"pair.go": after})
	r.req.Base, r.req.Head = r.req.Head, ""
	rebuilt := readReport(t, r.req)
	assertLink(t, rebuilt, "check_test.go", "two.go", "uses")
	if rebuilt.Parsed != 1 || rebuilt.Reused != 4 || slices.Contains(rebuilt.Links, Link{"check_test.go", "one.go", "uses"}) {
		t.Fatalf("stale graph %+v", rebuilt)
	}
	scan, err := Scan(t.Context(), r.req, nil)
	if err != nil || scan.Partial {
		t.Fatal(err)
	}
	for _, f := range scan.Files {
		if f.Path == "one.go" && f.TestDistance != 0 || f.Path == "two.go" && f.TestDistance != 1 {
			t.Fatal("stale test suggestion", f)
		}
	}
}

func TestGoMethodHintsRequireAVisibleDeclaration(t *testing.T) {
	for _, tc := range []struct {
		name, code string
	}{
		{"unknown function", "func f(){ missing().Save() }"},
		{"factory variable", "func f(build func() any){ build().Save() }"},
		{"method value is not a call", "func f(h holder){ x:=h.build; x.Save() }"},
		{"collection is not its element", "func f(h holder){ h.Items.Save() }"},
		{"array access needs an array", "func f(h holder){ h.Page[0].Save() }"},
		{"type parameter is not the package type", "func f[page any](x page){ x.Save() }"},
		{"local new hides builtin", "func f(new func(any) any){ new(page).Save() }"},
		{"test-only factory", "func f(){ testOnly().Save() }"},
		{"dynamic dispatch", "func f(x interface{Save()}){x.Save()}"},
		{"shadowed promotion", "type outer struct{ page; Save func() }; func f(x outer){ x.Save() }"},
		{"multiple embedded fields", "type outer struct{ page; other }; func f(x outer){ x.Save() }"},
		{"recursive embedding", "type loop struct{ *loop }; func f(x loop){ x.Save() }"},
		{"conflicting return types", "func f(){ choose().Save() }"},
		{"one known result across variants", "func f(){ get().Save() }"},
		{"unresolved type from a different package", "func f(){ remote().Save() }"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]*file{}
			for p, body := range map[string]string{
				"types.go": `type page struct{}; type other struct{}; type holder struct{ Page *page; Items []*page }
					func (holder) build() *page {return nil}
					func build() *page { return nil }`,
				"methods.go":        `func (page) Save(){}; func (other) Save(){}`,
				"setup_test.go":     `func testOnly() *page{return nil}`,
				"choose_linux.go":   `func choose() *page {return nil}; func get() *page {return nil}`,
				"choose_windows.go": `func choose() *other {return nil}; func get() int {return 1}`,
				"remote.go": `import path "example.invalid/unmapped"
					func remote() path.page {panic("offline")}`,
				"read.go": tc.code,
			} {
				files[p] = parseFile(p, "", []byte("package p\n"+body+"\n"))
				if files[p] == nil || files[p].Partial {
					t.Fatal(p, "syntax error")
				}
			}
			got, err := resolve(t.Context(), files)
			if err != nil || got.partial {
				t.Fatal(err, got.partial)
			}
			for _, l := range got.links {
				if l.From == "read.go" && (l.To == "methods.go" || l.To == "setup_test.go") {
					t.Fatalf("guessed link %+v", l)
				}
			}
		})
	}
}

func TestGoBuildVariantsStayTentative(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"go.mod":              "module example.invalid/demo\n",
		"ops/worker.go":       "package ops\ntype Worker struct{}\n",
		"ops/open_linux.go":   "package ops\nfunc (Worker) Open() {}\n",
		"ops/open_windows.go": "package ops\nfunc (Worker) Open() {}\n",
		"ops/inside_test.go":  "package ops\nfunc TestOpen(){ w:=Worker{}; w.Open() }\n",
		"app/client.go":       "package app\nimport ops \"example.invalid/demo/ops\"\nfunc run(w ops.Worker){ w.Open() }\n",
	})
	out := readReport(t, r.req)
	for _, from := range []string{"ops/inside_test.go", "app/client.go"} {
		for _, to := range []string{"ops/open_linux.go", "ops/open_windows.go"} {
			assertLink(t, out, from, to, "candidate")
		}
	}
	if out.Partial || out.CandidateLinks != 4 {
		t.Fatalf("build variants: %+v", out)
	}
	scan, err := Scan(t.Context(), r.req, nil)
	if err != nil || scan.Partial || scan.Tentative != 4 {
		t.Fatal(err, scan)
	}
	for _, f := range scan.Files {
		if strings.HasPrefix(f.Path, "ops/open_") && (f.TestDistance != 0 || len(f.Callers) != 0) {
			t.Fatal("possible link became an exact test suggestion", f)
		}
	}
	r.req.SupportingInputs = true
	r.req.Head = r.commit(map[string]string{"app/client.go": "package app\nimport ops \"example.invalid/demo/ops\"\nfunc run(w ops.Worker){ w.Open(); w.Open() }\n"})
	pr := readReport(t, r.req)
	if got := pr.SupportingPaths("", nil); !slices.Equal(got, []string{"ops/worker.go"}) {
		t.Fatalf("unexpected supporting paths %v", got)
	}
}

func TestGoMethodHintBounds(t *testing.T) {
	var s strings.Builder
	s.WriteString("package app\ntype row struct{\n")
	for i := range maxFileFacts + 30 {
		fmt.Fprintf(&s, "F%d *other\n", i)
	}
	s.WriteString("}\n")
	f := parseFile("long.go", "", []byte(s.String()))
	if f == nil || !f.Partial || f.factCount() > maxFileFacts {
		t.Fatal("field budget ignored")
	}
	s.Reset()
	s.WriteString("package app\nfunc f(a0 *item){\n")
	for i := range 500 {
		fmt.Fprintf(&s, "a%d:=a%d.Next\n", i+1, i)
	}
	s.WriteString("a500.Save()}\n")
	f = parseFile("aliases.go", "", []byte(s.String()))
	for _, use := range f.Uses {
		if len(use) > maxPathBytes || strings.Count(use, "#") > maxGoSteps {
			t.Fatal("unbounded selector")
		}
	}
}
