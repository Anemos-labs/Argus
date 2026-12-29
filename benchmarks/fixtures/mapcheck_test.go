package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestPromptCoverage(t *testing.T) {
	g := knownGraph{ImportChain: []string{"a", "b", "c"}, Unrelated: []string{"lost", "other"}}
	hit, noise, err := promptHits(g, `Code map. Header
caller "lost"
edge {"from":"a","to":"b","kind":"import"}
edge {"from":"a","to":"b","kind":"uses"}
edge {"from":"c","to":"b","kind":"reverse"}
edge {"from":"lost","to":"other","kind":"import"}
`)
	if err != nil || hit != 1 || noise != 2 {
		t.Fatalf("hits=%d noise=%d err=%v", hit, noise, err)
	}
	if _, _, err := promptHits(g, "edge invalid"); err == nil {
		t.Fatal("accepted malformed edge")
	}
}

func TestCoreContextMaps(t *testing.T) {
	// The zero-hop corpus is the original set of development context pairs.
	// Copy only their source and manifest. No Python, Node, model or sandbox.
	dst := t.TempDir()
	for _, id := range []string{"coral-42", "coral-89", "moss-19", "moss-28", "salt-33", "salt-52"} {
		if err := os.CopyFS(filepath.Join(dst, id), os.DirFS(id)); err != nil {
			t.Fatal(err)
		}
	}
	m := metadata{Pairs: map[string]knownGraph{
		"ink":     {ImportChain: []string{"preview/prepare.go", "layout/layout.go"}},
		"cabinet": {ImportChain: []string{"route.js", "catalog.js"}},
		"mosaic":  {ImportChain: []string{"mosaic.py", "parts/display.py"}},
	}}
	data, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dst, "stress.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := diagnose(t.Context(), dst, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 6 {
		t.Fatalf("checked %d cases", len(rows))
	}
	for _, r := range rows {
		if r.ChainEdges != 1 || r.MapEdges != 1 || r.PromptEdges != 1 || r.Unrelated != 0 ||
			r.BaseFiles == 0 || r.WarmReused != r.BaseFiles || r.HeadParsed != 1 {
			t.Errorf("unexpected retrieval for %s: %+v", r.ID, r)
		}
	}
}

func TestRefuseInvalidGraph(t *testing.T) {
	path := t.TempDir()
	if _, err := diagnose(t.Context(), path, 2); err == nil {
		t.Fatal("even sample count accepted")
	}
	if _, err := readMetadata(path); err == nil {
		t.Fatal("missing manifest accepted")
	}
	invalid := `{"pairs":{"cabinet":{"importChain":["a","a"]},"mosaic":{"importChain":["b","c"]},"ink":{"importChain":["e","f"]}}}`
	if err := os.WriteFile(filepath.Join(path, "stress.json"), []byte(invalid), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readMetadata(path); err == nil {
		t.Fatal("duplicate chain path accepted")
	}
}
