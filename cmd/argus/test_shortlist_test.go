package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/localcheck"
)

func TestFirstTestsAtTheReviewedCommits(t *testing.T) {
	dir, git, write := cliRepo(t)
	write("price.ts", "export const price = 10;\n")
	write("cart.ts", "import './price';\n")
	write("checkout.test.ts", "import './cart';\n")
	write("price.test.ts", "import './price';\n")
	write("old.test.ts", "import './price';\n")
	git("add", ".")
	git("commit", "-qm", "price and callers")
	base := git("rev-parse", "HEAD")
	write("price.ts", "export const price = 8;\n")
	write("price.test.ts", "import './price';\n// New price\n")
	write("old.test.ts", "// Removed the import\n")
	git("commit", "-qam", "discount")
	head := git("rev-parse", "HEAD")
	write("checkout.test.ts", "// unrelated staged change\n")
	git("add", ".")
	args := []string{"check", "--base", base, "--head", head}
	get := func(option string) string { return invoke(t, dir, 0, append(args, option)...) }
	short := get("--tests=first")
	for _, want := range []string{"3 of 3 candidates", "price.test.ts  ·  changed test  → price.ts", "checkout.test.ts  ·  unchanged test → price.ts", "No tests ran.", base[:8] + " → " + head[:8]} {
		if !strings.Contains(short, want) {
			t.Fatalf("missing %q in %s", want, short)
		}
	}
	if strings.Count(short, "checkout.test.ts") != 1 || strings.Contains(short, "cart.ts") {
		t.Fatal(short)
	}
	if full := get("--tests"); !strings.Contains(full, "checkout.test.ts → cart.ts → price.ts") || full != get("--tests=true") {
		t.Fatal(full)
	}
	if get("--tests=false") != invoke(t, dir, 0, args...) {
		t.Fatal("boolean flag behavior changed")
	}
	for _, cmd := range [][]string{{"check", "--tests=private-example"}, {"scan", "--tests=first"}} {
		out := invoke(t, dir, 2, cmd...)
		if strings.Contains(out, "private-example") || !strings.Contains(out, "--tests=first") {
			t.Fatal(out)
		}
	}
}

func TestFirstTestsStayShortAndSeparateCurrentRoutes(t *testing.T) {
	r := localcheck.Report{TestPlan: &localcheck.TestPlan{Limited: true, Steps: map[string][]string{"pkg.ts": {"launches"}}}, Depth: 3}
	for i := 0; i < 12; i++ {
		path := fmt.Sprintf("change%d.test.ts", i)
		r.Changes = append(r.Changes, localcheck.Change{Path: path, Mapped: true, Test: true})
		r.Tests = append(r.Tests, localcheck.Impact{Path: path, Route: []string{path}})
		r.TestPlan.First = append(r.TestPlan.First, localcheck.TestPick{Path: path, Routes: [][]string{{path}}})
	}
	for i, path := range []string{"pkg.ts", "app.ts", "more.ts", "asset.ts"} {
		pick := &r.TestPlan.First[i]
		route := []string{pick.Path, path}
		pick.Routes = append(pick.Routes, route)
		r.Changes = append(r.Changes, localcheck.Change{Path: path, Mapped: true, TestRoute: route, TestViaEmbed: i == 3})
	}
	r.TestPlan.ViaEmbed = []string{"asset.ts"}
	for _, v := range [][2]string{{"old", "pkg.ts"}, {"embed", "asset.ts"}, {"a", "pkg.ts"}, {"b", "pkg.ts"}, {"c", "app.ts"}, {"d", "more.ts"}} {
		r.Tests = append(r.Tests, localcheck.Impact{Path: v[0], Route: []string{v[0], v[1]}, Previous: v[0] == "old"})
	}
	if got := unchangedTests(r); len(got) != 2 || got[0].Path != "a" || got[1].Path != "c" {
		t.Fatal(got)
	}
	var b strings.Builder
	testOrder(&b, r, firstTests)
	for _, want := range []string{"8 of 18 candidates", "8. a  ·  unchanged test → pkg.ts", " ·  through a launch → pkg.ts", "via Go embed → asset.ts", "5 more tests", "search limit", "--tests instead"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %q in %s", want, b.String())
		}
	}
	if strings.Contains(b.String(), "9. ") || strings.Count(b.String(), "unchanged test") != 1 {
		t.Fatal(b.String())
	}
	r.FollowUp = &localcheck.FollowUpReport{}
	b.Reset()
	testOrder(&b, r, firstTests)
	if !strings.Contains(b.String(), "in fix plan") || strings.Contains(b.String(), "unchanged test") {
		t.Fatal(b.String())
	}
}

func TestCheckPointsToOneCompatibilityTest(t *testing.T) {
	dir, git, write := cliRepo(t)
	write("delivery.ts", "export interface Parcel { size: number }\n")
	git("add", ".")
	git("commit", "-qm", "Add parcel type")
	base := git("rev-parse", "HEAD")
	write("delivery.ts", "export interface Parcel {\n  size:number;\n  units:string;\n}\n")
	git("add", ".")
	for _, option := range []string{"--tests=first", "--tests", "--task", "--json"} {
		text := invoke(t, dir, 0, "check", "--staged", option)
		if !strings.Contains(text, "delivery.ts") || !strings.Contains(text, "Required properties on one TypeScript interface 1 → 2") ||
			strings.Contains(text, "Parcel") || strings.Contains(text, "units:string") {
			t.Errorf("wrong suggestion in %s: %s", option, text)
		}
	}
	git("commit", "-qm", "Add unit")
	head := git("rev-parse", "HEAD")
	write("delivery.ts", "export interface Parcel {}\n")
	pinned := invoke(t, dir, 0, "check", "--base", base, "--head", head, "--tests=first")
	if !strings.Contains(pinned, "What to test  ·  delivery.ts:3") || !strings.Contains(pinned, "1 → 2") {
		t.Fatal(pinned)
	}
}
