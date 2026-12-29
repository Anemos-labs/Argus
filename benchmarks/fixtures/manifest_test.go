package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Catch label drift before a slow model run. The loader checks the shape and
// diff hunk. These extra checks concern this corpus's human-written references.
func TestBehavioralReferences(t *testing.T) {
	manifests, err := filepath.Glob("*/case.json")
	if err != nil || len(manifests) == 0 {
		t.Fatalf("read manifests: %v", err)
	}
	pairRE := regexp.MustCompile(`^[a-z0-9-]+$`)
	for _, path := range manifests {
		t.Run(filepath.Dir(path), func(t *testing.T) {
			var c struct {
				Pair, Language string
				Expected       []struct{ Category, Pattern, Description string }
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(data, &c); err != nil {
				t.Fatal(err)
			}
			if !pairRE.MatchString(c.Pair) {
				t.Fatal("invalid pair ID")
			}
			ext := map[string]string{"go": ".go", "javascript": ".js", "python": ".py"}[c.Language]
			proof, err := os.Lstat(filepath.Join(".proofs", c.Pair+ext))
			if err != nil || !proof.Mode().IsRegular() || proof.Size() == 0 {
				t.Fatalf("missing behavioral reference for %s", c.Pair)
			}
			seen := map[string]bool{}
			for _, e := range c.Expected {
				if seen[e.Category] {
					t.Errorf("duplicate reference category %s", e.Category)
				}
				seen[e.Category] = true
				match, err := regexp.Compile(e.Pattern)
				if err != nil {
					t.Fatal(err)
				}
				if !match.MatchString(strings.Join(strings.Fields(e.Description), " ")) {
					t.Errorf("%s scorer misses its reference explanation", e.Category)
				}
			}
		})
	}
}
