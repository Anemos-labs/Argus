package codemap

import (
	"slices"
	"strings"
	"testing"
)

func TestContractEditsCompareRealDeclarations(t *testing.T) {
	for _, pair := range []struct {
		path, before, after string
		want                []ContractEdit
	}{
		{"v.go",
			"package p\nfunc Serve(a int) {}\ntype Meta struct {\n Old int `json:\"old\"`\n}",
			"package p\n//line elsewhere.go:320\nfunc Serve(a, b int) {}\ntype Meta struct {\n Old int `json:\"old\"`\n New int `json:\"new,omitempty\"`\n Extra int `json:\",omitempty\"`\n Ignore int `json:\"-\"`\n hidden int `json:\"hidden\"`\n}",
			[]ContractEdit{{GoParameters, 1, 2, 3}, {JSONFields, 1, 2, 6}}},
		{"types.ts",
			"interface Order { readonly id: string; price?: number; currency?: string }\nexport function send(id:string) {}",
			"// 🚚\r\ninterface Order {\r\n readonly id: string\r\n price: number\r\n currency?: string\r\n}\r\nexport function send(id:string, q:number, trace=true) {}",
			[]ContractEdit{{TSProperties, 1, 2, 4}, {TSParameters, 1, 2, 7}}},
		{"page.tsx", "export const send = async (sku:string,user:string) => 0;", "export const send = async (sku:string, user?:string) => 0;",
			[]ContractEdit{{TSParameters, 2, 1, 1}}},
		{"shop.mts", "export default function send() {}", "export default function send(x=0, y:number, opt?:string) {}", []ContractEdit{{TSParameters, 0, 2, 1}}},
		{"shop.cts", "export interface Order { id: string; code: string | null; }", "export interface Order { id: string; }", []ContractEdit{{TSProperties, 2, 1, 1}}},
		{"api.go", "package p\ntype Order struct { ID int `json:\"id\"` }", "package p\ntype Order struct { ID int }", []ContractEdit{{JSONFields, 1, 0, 2}}},
	} {
		got := ContractEdits(pair.path, []byte(pair.before), []byte(pair.after))
		if !slices.Equal(got, pair.want) {
			t.Errorf("%s: got %v, want %v", pair.path, got, pair.want)
		}
	}
}

func TestContractEditsDeclineAmbiguousChanges(t *testing.T) {
	const start = "export function send() {}\ninterface Order { id: string }"
	for _, after := range []string{
		"export function send(s?:string) {}",
		"export function send(s = 1) {}",
		"export function send(...ids:string[]) {}",
		"export function send({a}:Options) {}",
		"export function send(this:Client) {}",
		"export function send(ids:Map<number,string>) {}",
		"export function send<T>(arg:T) {}",
		"export function send(s:string):void;\nexport function send(s:number):void;\nexport function send(s:any) {}",
		"function send(id:number) {}",
		"export const send = factory(1)",
		"const note = 'export function send(x) {}';",
		"/* export function send(x:number) {} */",
		"namespace n { export function send(id:string) {} }",
		"interface Order { id: string, value: number }\ninterface Order { total: number }",
		"interface Order extends Vendor { id:string, value:number }",
		"interface Order { id: string; price():number }",
		"interface Order { [x:string]:number; id: number; code: number }",
		"interface Order { id: string; id:number }",
		"export function send(x:number) {",
		"export function send(x:number) {}\x00",
		"export function send(x:number) {}" + strings.Repeat(" ", 256<<10),
	} {
		if edits := ContractEdits("test.ts", []byte(start), []byte(after)); len(edits) != 0 {
			t.Errorf("%.72s: %v", after, edits)
		}
	}
	for _, path := range []string{"foo.test.ts", "foo.spec.tsx", "src/__tests__/lib.ts", "lib.d.ts", "type.d.mts", "mock.test.js", "test_main.py", "core_test.py", "conftest.py", "mod_test.go"} {
		if ContractFile(path) {
			t.Error(path)
		}
	}
	for _, after := range []string{
		"func (s Server) Send(a int) {}",
		"func Send(a ...int) {}",
		"func Send(a int)",
		"func Send(a int){",
		"type Order struct {Other; Price int `json:\"price\"`}",
		"type Order struct {X, Y int `json:\"x\"`}",
		"type Order struct {X int `json:\"price\"`; Y int `json:\"price\"`}",
	} {
		if edits := ContractEdits("lib.go", []byte("package p\nfunc Send() {}\ntype Order struct{}"), []byte("package p\n"+after)); len(edits) != 0 {
			t.Errorf("%s: %v", after, edits)
		}
	}
}

func TestCallSitesWithMultilineSignatures(t *testing.T) {
	for _, tc := range []struct {
		path, before, after string
		want                ContractEdit
	}{
		{"api.go", "package p\nfunc (s *Store) Load(k int) {}\nfunc (b Book) Load() {}",
			"package p\nfunc (s *Store) Load(\n k int,\n rate int,\n) {}\nfunc (b Book) Load() {}", ContractEdit{GoParameters, 1, 2, 4}},
		{"types.ts", "export function f(x:number) {}", "export function f(\n x:number,\n q:number,\n flag=false) {}", ContractEdit{TSParameters, 1, 2, 3}},
		{"count.js", "function f(x) {}", "function f(\n x,\n q=1) {}", ContractEdit{JSParameters, 1, 2, 3}},
		{"count.mjs", "export const f = (x,y) => x+y", "export const f = (x) => x", ContractEdit{JSParameters, 2, 1, 1}},
		{"app.py", "def load(x, /, *, y): pass\n", "def load(\n    x, /, *, y,\n    z: str,\n): pass\n", ContractEdit{PythonRequired, 2, 3, 3}},
		{"tools.py", "class Store:\n    async def send(self,a=1): pass", "class Store:\n    async def send(self,a=1,\n                   data=make(x=2,y=3)) -> None: pass", ContractEdit{PythonDefaults, 1, 2, 3}},
		{"tools.py", "def save(key, *args, **kwargs): pass", "def save(key, *args, parent=None, **kwargs): pass", ContractEdit{PythonDefaults, 0, 1, 1}},
	} {
		got := ContractEdits(tc.path, []byte(tc.before), []byte(tc.after))
		if len(got) != 1 || got[0] != tc.want {
			t.Errorf("%s: got %v want %v", tc.path, got, tc.want)
		}
	}
}

func TestUnsupportedScriptSignatures(t *testing.T) {
	for _, tc := range []struct{ path, before, after string }{
		{"api.py", "def call(): pass", "def call(f=lambda x,y: x+y): pass"},
		{"api.py", "def call(): pass", "def call(x): pass\ndef call(y,z): pass"},
		{"api.py", "def call(): pass", "def outer():\n    def call(x): pass"},
		{"api.py", "def call(): pass", "'''def call(x): pass'''"},
		{"api.py", "class A:\n    def get(self): pass", "class B:\n    def get(self,x): pass"},
		{"api.py", "def call(): pass", "def call(*args,**kw): pass"},
		{"api.js", "function call() {}", "function call(...args) {}"},
		{"api.js", "function call() {}", "function call({x,y}) {}"},
		{"api.ts", "export function call() {}", "export function call(x:void) {}"},
	} {
		if got := ContractEdits(tc.path, []byte(tc.before), []byte(tc.after)); len(got) > 0 {
			t.Errorf("unexpected change in %s: %v", tc.after, got)
		}
	}
}
