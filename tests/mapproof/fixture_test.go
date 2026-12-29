// Package mapproof scores maps against synthetic source trees with known
// relationships. The fixture declares dependencies before rendering code.
// It never reads another checkout, executes fixture code or contacts a model.
package mapproof

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"slices"
	"strings"
)

var languages = []string{"Go", "Python", "TypeScript", "JavaScript", "Java", "Rust"}

type node struct {
	value int
	deps  []string
	test  bool
}

type plan map[string]node

func rule(n int, deps ...string) node { return node{value: n, deps: deps} }
func check(dep string) node           { return node{test: true, deps: []string{dep}} }

// Keep values unchanged during a move so identical source blobs are reusable
// where the language permits a move without renaming the declaration.
func (p plan) rename(from, to string) {
	p[to] = p[from]
	delete(p, from)
	for key, n := range p {
		for i, d := range n.deps {
			if d == from {
				n.deps[i] = to
			}
		}
		p[key] = n
	}
}

func release(stage int) plan {
	p := plan{
		"limit": rule(30), "tax": rule(7),
		"rate": rule(1, "limit"), "cards": rule(2, "rate"), "summary": rule(3, "rate"),
		"preview": rule(4, "limit"), "legacy": rule(5, "limit"), "reserve": rule(6, "tax"),
		"boundary": check("limit"), "snapshot": check("cards"), "legacycase": check("legacy"), "reservecheck": check("reserve"),
	}
	if stage >= 1 {
		p.rename("rate", "charge")
	}
	if stage >= 2 {
		delete(p, "legacy")
		delete(p, "legacycase")
		p["insight"] = rule(8, "limit")
		p["insightcase"] = check("insight")
	}
	if stage >= 3 {
		p.rename("cards", "board")
		p["preview"] = rule(4, "tax")
		p["summary"] = rule(3, "charge", "tax")
	}
	return p
}

// A seeded directed acyclic graph has a known route through billing plus
// disconnected records exporting precisely the same names. Branches and
// shared dependencies vary with the seed, independently of the parser.
func seeded(seed uint64) plan {
	rng := rand.New(rand.NewPCG(7193, seed))
	p := plan{
		"limit": rule(int(seed) + 1), "tax": rule(17), "rate": rule(2, "limit"),
		"cards": rule(3, "rate"), "reserve": rule(4, "tax"),
		"boundary": check("limit"), "snapshot": check("cards"), "reservecheck": check("reserve"),
	}
	keys := []string{"limit", "rate", "cards", "tax", "reserve"}
	for i := range 9 {
		name := fmt.Sprintf("stage%d", i)
		d := rng.IntN(len(keys))
		deps := []string{keys[d]}
		if rng.IntN(3) != 0 {
			deps = append(deps, keys[(d+1+rng.IntN(len(keys)-1))%len(keys)])
		}
		p[name] = rule(10+i, deps...)
		keys = append(keys, name)
	}
	p["branchcheck"] = check(keys[5+rng.IntN(len(keys)-5)])
	return p
}

type source struct {
	lang, body string
	deps       []string
	test       bool
}
type tree map[string]source
type module struct{ lang, group string }

func title(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func (m module) file(key string, test bool) string {
	id := m.group
	switch m.lang {
	case "Go":
		if test {
			return "go/" + id + "/checks/" + key + "_test.go"
		}
		return "go/" + id + "/" + key + "/value.go"
	case "Python":
		if test {
			key = "test_" + key
		}
		return "py" + id + "/" + key + ".py"
	case "TypeScript":
		if test {
			key += ".spec"
		}
		return "ts/" + id + "/" + key + ".ts"
	case "JavaScript":
		if test {
			key += ".test"
		}
		return "js/" + id + "/" + key + ".js"
	case "Java":
		dir := "main"
		if test {
			dir = "test"
			key += "Test"
		}
		return "j/" + id + "/src/" + dir + "/java/com/" + id + "/" + title(key) + ".java"
	case "Rust":
		dir := "src"
		if test {
			dir = "tests"
		}
		return "r/" + id + "/" + dir + "/" + key + ".rs"
	default:
		panic("unsupported fixture language")
	}
}

func (m module) body(key string, n node) string {
	var b strings.Builder
	id := m.group
	expr := fmt.Sprint(n.value)
	switch m.lang {
	case "Go":
		if n.test {
			b.WriteString("package checks_test\nimport \"testing\"\n")
		} else {
			b.WriteString("package metric\n")
		}
		for i, dep := range n.deps {
			fmt.Fprintf(&b, "import m%d \"example.invalid/ledger/go/%s/%s\"\n", i, id, dep)
			expr += fmt.Sprintf(" + m%d.Value()", i)
		}
		if n.test {
			fmt.Fprintf(&b, "func Test%s(t *testing.T){if %s <= 0 { t.Fatal(\"empty\") }}\n", title(key), expr)
		} else {
			fmt.Fprintf(&b, "func Value() int { return %s }\n", expr)
		}
	case "Python":
		for i, dep := range n.deps {
			fmt.Fprintf(&b, "from py%s.%s import value as fn%d\n", id, dep, i)
			expr += fmt.Sprintf(" + fn%d()", i)
		}
		if n.test {
			fmt.Fprintf(&b, "def test_%s():\n    assert %s > 0\n", key, expr)
		} else {
			fmt.Fprintf(&b, "def value():\n    return %s\n", expr)
		}
	case "TypeScript", "JavaScript":
		ts := m.lang == "TypeScript"
		for i, dep := range n.deps {
			if ts {
				fmt.Fprintf(&b, "import { value as fn%d } from './%s';\n", i, dep)
			} else {
				fmt.Fprintf(&b, "const { value: fn%d } = require('./%s');\n", i, dep)
			}
			expr += fmt.Sprintf(" + fn%d()", i)
		}
		switch {
		case n.test:
			fmt.Fprintf(&b, "if (%s <= 0) throw Error('empty');\n", expr)
		case ts:
			fmt.Fprintf(&b, "export function value() { return %s; }\n", expr)
		default:
			fmt.Fprintf(&b, "exports.value = () => %s;\n", expr)
		}
	case "Java":
		fmt.Fprintf(&b, "package com.%s;\n", id)
		for _, dep := range n.deps {
			expr += " + " + title(dep) + ".value()"
		}
		if n.test {
			fmt.Fprintf(&b, "class %sTest { @org.junit.jupiter.api.Test void check() { assert %s > 0; } }\n", title(key), expr)
		} else {
			fmt.Fprintf(&b, "public class %s { public static int value() { return %s; } }\n", title(key), expr)
		}
	case "Rust":
		root := "crate"
		if n.test {
			root = "ledger_" + id
		}
		for i, dep := range n.deps {
			fmt.Fprintf(&b, "use %s::%s::value as fn%d;\n", root, dep, i)
			expr += fmt.Sprintf(" + fn%d()", i)
		}
		if n.test {
			fmt.Fprintf(&b, "#[test] fn check_%s() { assert!(%s > 0); }\n", key, expr)
		} else {
			fmt.Fprintf(&b, "pub fn value() -> i32 { %s }\n", expr)
		}
	}
	return b.String()
}

func (m module) render(p plan) tree {
	files := tree{}
	root := "r/" + m.group + "/"
	manifest := root + "Cargo.toml"
	crate := source{lang: "Rust", deps: []string{manifest}}
	for _, key := range slices.Sorted(maps.Keys(p)) {
		n := p[key]
		name := m.file(key, n.test)
		s := source{lang: m.lang, body: m.body(key, n), test: n.test}
		for _, dep := range n.deps {
			if target, ok := p[dep]; !ok || target.test {
				panic("fixture has an unresolved dependency: " + dep)
			}
			s.deps = append(s.deps, m.file(dep, false))
		}
		switch m.lang {
		case "Go":
			s.deps = append(s.deps, "go.mod")
		case "Rust":
			s.deps = append(s.deps, manifest)
			if !n.test {
				crate.body += "pub mod " + key + ";\n"
				crate.deps = append(crate.deps, name)
			}
		}
		files[name] = s
	}
	if m.lang == "Rust" {
		files[manifest] = source{lang: "Rust", body: "[package]\nname='ledger-" + m.group + "'\nversion='0.1.0'\nedition='2021'\n"}
		files[root+"src/lib.rs"] = crate
	}
	return files
}

func baseline(stage, groups int) tree {
	files := tree{"go.mod": {lang: "Go", body: "module example.invalid/ledger\n\ngo 1.23\n"}}
	for i, lang := range languages {
		maps.Copy(files, module{lang, "north"}.render(release(stage)))
		maps.Copy(files, module{lang, "south"}.render(release(0)))
		for j := range groups {
			group := fmt.Sprintf("g%03d", j)
			maps.Copy(files, module{lang, group}.render(seeded(uint64(500+j*11+i))))
		}
	}
	// A typed UI imports the JavaScript package's public function. The
	// consumer and its spec count as TypeScript callers of a JS edit.
	files["ts/north/bridge.ts"] = source{lang: "TypeScript", body: "import {value} from '../../js/north/limit.js';\nexport const show = () => value();\n", deps: []string{"js/north/limit.js"}}
	files["ts/north/bridge.spec.ts"] = source{lang: "TypeScript", test: true, body: "import {show} from './bridge';\nif (show() <= 0) throw Error('empty');\n", deps: []string{"ts/north/bridge.ts"}}
	return files
}
