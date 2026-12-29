package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestEmbeddedToolSources(t *testing.T) {
	dir := t.TempDir()
	if err := writeToolSources(dir); err != nil {
		t.Fatal(err)
	}
	for filename, required := range map[string][]string{
		"argus_restricted.go":      {"argusModeFor", "argusVisible", "argusRegistry", "argusNewAgent", "Spec", "Run"},
		"argus_restricted_test.go": {"TestArgusRestrictedSelection", "TestArgusOrdinaryPreserved", "TestArgusPanelHasNoTools", "TestArgusInternalReview", "TestArgusCoordinationContract"},
	} {
		source, err := os.ReadFile(filepath.Join(dir, filename))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.HasPrefix(source, []byte("package session\n")) {
			t.Fatalf("unexpected package or build tag on %s", filename)
		}
		file, err := parser.ParseFile(token.NewFileSet(), filename, source, parser.AllErrors)
		if err != nil {
			t.Fatal(err)
		}
		var functions []string
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				functions = append(functions, fn.Name.Name)
			}
		}
		for _, name := range required {
			if !slices.Contains(functions, name) {
				t.Errorf("%s missing %s", filename, name)
			}
		}
	}
	if err := writeToolSources(dir); !os.IsExist(err) {
		t.Fatal("existing overlay was replaced")
	}
	for _, required := range []string{module, sum, "Restricted reviews", "delegation"} {
		if !strings.Contains(notice, required) {
			t.Errorf("missing provenance for %s", required)
		}
	}
}

func TestPatchesRequireUniqueCallSites(t *testing.T) {
	dir := t.TempDir()
	name := "fixture.go"
	path := filepath.Join(dir, name)
	write := func(src string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() string {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	original := "package fixture\nfunc Init(){ original() }\n"
	write(original)
	for _, edit := range []change{{"missing()", "replacement()"}, {"original()", "()"}} {
		if err := updateSource(dir, name, []change{edit}); err == nil || read() != original {
			t.Fatal("accepted missing or malformed replacement")
		}
	}
	for _, edit := range toolChanges() {
		duplicate := edit.from + "\n" + edit.from
		write(duplicate)
		err := updateSource(dir, name, []change{edit})
		if err == nil || !strings.Contains(err.Error(), "unexpected compatibility call site") || read() != duplicate {
			t.Fatal("accepted ambiguous upstream call site")
		}
	}
	write(original)
	if err := updateSource(dir, name, []change{{"original()", "replacement()"}}); err != nil || !strings.Contains(read(), "replacement()") {
		t.Fatalf("expected sole replacement: %v", err)
	}
}
