package codemap

import (
	"strings"
	"testing"
)

const nestedPy = "from limits import allowed\nfrom units import quantity\n"

func TestNestedCallerInputPython(t *testing.T) {
	for _, tc := range []struct{ dir, src string }{
		{"", nestedPy + "def include(row):\n    return allowed(quantity(row))\n"},
		{"", nestedPy + "accepted = allowed(customer, quantity(order.count), True)\n"},
		{"", nestedPy + "accepted = allowed(value=quantity(amount=order.units), mode='regular')\n"},
		{"", nestedPy + "allowed(\n    quantity(\n        row,\n    ),\n)\n"},
		{"", "# file\n\n\"\"\"allowed(quantity(fake))\"\"\"\n" + nestedPy + "allowed(quantity()) # quantity = other\n"},
		{"pkg/", "from .units import quantity\nfrom .limits import allowed\n\ndef ok(row): return allowed(quantity(row))"},
		{"app/pkg/", "from app.pkg.limits import allowed\r\nfrom app.pkg.units import quantity\r\nallowed(quantity(5))"},
	} {
		if !nestedCallerInput([]byte(tc.src), tc.dir+"widget.py", tc.dir+"limits.py", tc.dir+"units.py") {
			t.Errorf("missed direct Python argument %q", tc.src)
		}
	}
	if !nestedCallerInput([]byte("from gates import accept\nfrom shapes import length\naccept(length(segment))"),
		"display.py", "gates.py", "shapes.py") {
		t.Fatal("matching must depend on imported bindings")
	}
}

func TestNestedCallerInputNoIncidentalReferences(t *testing.T) {
	for _, body := range []string{
		"# allowed(quantity(row))", "'allowed(quantity(row))'", "\"\"\"allowed(quantity(row))\"\"\"",
		"note = f'allowed(quantity(row))'", "note = 'allowed(quantity(row))'\nallowed(row)",
		"allowed('quantity(row)')", "quantity(allowed(row))", "allowed(row)\nquantity(row)",
		"total = quantity(row)\nallowed(total)", "allowed(row, quantity)", "allowed(row) or quantity(row)",
		"allowed(wrap(quantity(row)))", "allowed(quantity(row) + 1)", "allowed(quantity(row).count)",
		"allowed(quantity(row) if flag else 0)", "allowed(*quantity(row))", "allowed(quantity(**kwargs))",
		"allowed(quantity(getattr(row, key)))", "allowed(quantity(record[key]))", "allowed(lambda: quantity(row))",
		"allowed(quantity(return))", "allowed(quantity(row), if)",
		"allowed(**quantity(row))", "allowed(service.quantity(row))", "service.allowed(quantity(row))",
		"result = (service.\n\nallowed(quantity(row)))", "allowed(value=quantity(row), value=other)",
		"allowed(value=quantity(row), other)", "allowed(quantity(value=row, other))",
		"debug = f'{(quantity := replacement)}'\nallowed(quantity(row))",
		"match row:\n    case [allowed(quantity(row))]: pass",
		"allowed\n(quantity(row))", "allowed(quantity(row)", "allowed(quantity(row))}", "allowed(quantity(row))\n'unterminated",
		"def check(quantity): return allowed(quantity(row))", "def check(allowed): return allowed(quantity(row))",
		"def quantity(row): return row\nallowed(quantity(row))", "quantity = replacement\nallowed(quantity(row))",
		"allowed(quantity(row))\nallowed = replacement", "alias = quantity\nallowed(alias(row))",
		"from fallback import *\nallowed(quantity(row))", "globals()['allowed']=other\nallowed(quantity(row))",
		"exec(source)\nallowed(quantity(row))", "class allowed(quantity(row)): pass", "allowed(quantity(row))\nquantity(row)",
		"allowed(quantity(row))\x00", "allowed\r(quantity(row))", "allowed(quantity(row))\xff",
	} {
		if nestedCallerInput([]byte(nestedPy+body), "widget.py", "limits.py", "units.py") {
			t.Errorf("ambiguous or non-nested expression accepted: %q", body)
		}
	}
}

func TestNestedCallerInputIncomplete(t *testing.T) {
	for _, tc := range []struct{ src, ext string }{
		{nestedPy + "allowed(quantity(row))", ".py"},
		{"import {allowed} from './limits'; import {quantity} from './units'; allowed(quantity(row))", ".js"},
	} {
		for i := range len(tc.src) {
			if nestedCallerInput([]byte(tc.src[:i]), "widget"+tc.ext, "limits"+tc.ext, "units"+tc.ext) {
				t.Errorf("incomplete input accepted: %q", tc.src[:i])
			}
		}
	}
	if nestedCallerInput([]byte("from limits import if\nfrom units import quantity\nif(quantity(row)): pass"),
		"widget.py", "limits.py", "units.py") {
		t.Fatal("control flow mistaken for function binding")
	}
}

func TestNestedCallerInputRejectsUncertainImports(t *testing.T) {
	const call = "\nallowed(quantity(row))"
	for _, imports := range []string{
		"from limits import allowed", "from units import quantity",
		"import limits\nimport units", "from limits import *\nfrom units import quantity",
		"from limits import allowed as allowed\nfrom units import quantity",
		"from limits import allowed\nfrom units import value as quantity",
		"from limits import allowed, extra\nfrom units import quantity",
		"from limits import allowed\nfrom units import allowed",
		"from other.limits import allowed\nfrom units import quantity",
		"from limits import allowed\nfrom units_extra import quantity",
		"from limits import allowed\nfrom ..units import quantity",
		"from limits import allowed\nfrom limits import quantity",
		"from limits import allowed\n# from units import quantity",
		"from limits import allowed\n'from units import quantity'",
		"if enabled:\n    from limits import allowed\n    from units import quantity",
		"from limits import allowed\nquantity = __import__('units')",
	} {
		if nestedCallerInput([]byte(imports+call), "widget.py", "limits.py", "units.py") {
			t.Errorf("ambiguous import accepted: %q", imports)
		}
	}
}

func TestNestedCallerInputScript(t *testing.T) {
	const imports = "import { size } from './shape';\nimport { fits } from './check';\n"
	for _, tc := range []struct{ ext, src string }{
		{".js", imports + "export function accept(box) { return fits(size(box)); }"},
		{".ts", imports + "export const accept = (box: Box) => fits(size(box.width), 12);"},
		{".js", "import {fits} from './check.js'\nimport {size} from './shape.js'\nfits(size(box));"},
		{".js", imports + "const result = fits(size(this.box), true, null);"},
		{".ts", imports + "/* fits(size(a)) */\nconst answer = fits('size',size(box));"},
	} {
		if !nestedCallerInput([]byte(tc.src), "lib/display"+tc.ext, "lib/check"+tc.ext, "lib/shape"+tc.ext) {
			t.Errorf("missed direct script argument %q", tc.src)
		}
	}
	for _, src := range []string{
		imports + "const text='fits(size(x))';", imports + "const re=/fits(size(x))/;",
		imports + "const text=\x60fits(size(x))\x60;", imports + "/* fits(size(x)) */", imports + "// fits(size(x))",
		imports + "fits(size(x)); /*", imports + "fits(box.size(x));", imports + "target.fits(size(x));",
		imports + "new fits(size(x));", imports + "fits(size(...x));", imports + "fits(size(x) + 5);",
		imports + "const label = 'return' fits(size(x));", imports + "fits(size(x) '\n');",
		imports + "fits(size(x)); size = other;", imports + "function go(size){return fits(size(x));}",
		imports + "const other = require('./another'); fits(size(x));", imports + "import('./other'); fits(size(x));",
		"import size from './shape'; import {fits} from './check'; fits(size(x));",
		"import {size as size} from './shape'; import {fits} from './check'; fits(size(x));",
		"import {size} from 'shape'; import {fits} from './check'; fits(size(x));",
		"import {size} from './shape'; import {fits} from './check' + suffix; fits(size(x));",
		"import {size} from '../shape'; import {fits} from './check'; fits(size(x));",
		"import {size} from './shape.ts'; import {fits} from './check'; fits(size(x));",
	} {
		if nestedCallerInput([]byte(src), "display.js", "check.js", "shape.js") {
			t.Errorf("ambiguous script accepted %q", src)
		}
	}
}

func TestNestedCallerInputBoundsAndPaths(t *testing.T) {
	const body = nestedPy + "allowed(quantity(row))\n"
	atLimit := []byte(body + strings.Repeat("#", 4096-len(body)))
	if !nestedCallerInput(atLimit, "widget.py", "limits.py", "units.py") ||
		nestedCallerInput(append(atLimit, '#'), "widget.py", "limits.py", "units.py") {
		t.Fatal("unexpected body size limit")
	}
	for _, p := range [][3]string{
		{"", "limits.py", "units.py"}, {"widget.py", "limits.py", "limits.py"},
		{"limits.py", "limits.py", "units.py"}, {"units.py", "limits.py", "units.py"},
		{"widget.py", "units.py", "limits.py"}, {"widget.py", "limits.py", "units.js"},
		{"widget.py", "limits.pyi", "units.py"}, {"widget.go", "limits.go", "units.go"},
		{"widget.py", "limits.py", "other/units.py"}, {"a/widget.py", "limits.py", "units.py"},
		{"../widget.py", "../limits.py", "../units.py"}, {"vendor/widget.py", "vendor/limits.py", "vendor/units.py"},
	} {
		if nestedCallerInput([]byte(body), p[0], p[1], p[2]) {
			t.Errorf("unsupported paths accepted %q", p)
		}
	}
}

func TestNestedCallerInputQualifiedSiblings(t *testing.T) {
	const call = "allowed(quantity(row))"
	for _, tc := range []struct{ outer, inner string }{
		{"limits", "units"}, {".limits", ".units"}, {"pkg.limits", "other.units"},
		{"pkg.limits", "units"}, {"other.limits", "pkg.units"},
	} {
		src := "from " + tc.outer + " import allowed\nfrom " + tc.inner + " import quantity\n" + call
		if nestedCallerInput([]byte(src), "widget.py", "pkg/limits.py", "pkg/units.py") {
			t.Errorf("accepted inexact sibling imports %q", src)
		}
	}
	js := []byte("import {allowed} from './limits'; import {quantity} from './units';" + call)
	if nestedCallerInput(js, "widget.js", "pkg/limits.js", "pkg/units.js") {
		t.Fatal("relative script import omitted the shared directory")
	}
}
