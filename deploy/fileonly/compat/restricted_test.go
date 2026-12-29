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
		"argus_batch.go":           {"argusBatchTasks", "argusBatchOptions", "argusBatchReady", "argusEmit", "RunArgusBatch"},
		"argus_batch_test.go":      {"TestArgusBatchConcurrent256", "TestArgusBatchFailureHasNoTerminalResult", "TestArgusBatchLimits", "TestArgusBatchFraming"},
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
	for _, required := range []string{module, sum, "Restricted reviews", "delegation", "restricted Heimdallm batches"} {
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
	for _, edit := range append(toolChanges(), batchChanges()...) {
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

func TestArgusBatchOptInReturnsBeforeRoot(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "run.go")
	source := `package main
func cmdRun() error {
	session.Version = version

	s, err := session.New(ctx, o)
	if err != nil { return err }
	_, err = s.Run(ctx, prompt)
	return err
}
`
	if err := os.WriteFile(file, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	if err := updateSource(dir, "run.go", batchChanges()); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	patched := string(b)
	guard, root, ok := strings.Cut(patched, "s, err := session.New(ctx, o)")
	if !ok || !strings.Contains(guard, `strings.HasPrefix(prompt, "ARGUS_BATCH_V1")`) ||
		!strings.Contains(guard, `len(words) != 1 || words[0] != "-" || !*asJSON`) ||
		!strings.Contains(guard, "return session.RunArgusBatch(ctx, o, prompt)") ||
		strings.Contains(guard, "s.Run(") || strings.Count(root, "s.Run(ctx, prompt)") != 1 {
		t.Fatal("batch dispatch reached the normal model or changed ordinary execution")
	}
	if err := updateSource(dir, "run.go", batchChanges()); err == nil {
		t.Fatal("batch patch applied twice")
	}
}
