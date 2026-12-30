package localcheck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/codemap"
)

func (r repo) report(scope Scope) Report {
	r.t.Helper()
	report, err := Run(r.t.Context(), Request{Dir: r.dir, Scope: scope})
	if err != nil {
		r.t.Fatal(err)
	}
	return report
}

func hasCheck(r Report, kind, name string) bool {
	return slices.ContainsFunc(r.Checks, func(c Check) bool { return c.Kind == kind && c.Path == name })
}

func TestDeletedModuleFindsSurvivingCallerAndTest(t *testing.T) {
	r := newRepo(t)
	r.write("src/round.ts", "export const round = Math.round;\n")
	r.write("src/cart.ts", "import {round} from './round.js';\nexport const total = round(4.5);\n")
	r.write("tests/cart.test.ts", "import {total} from '../src/cart';\nconsole.log(total);\n")
	r.save()
	r.cmd("rm", "-q", "src/round.ts")
	p := r.report(Staged)
	if p.Gaps || p.Review == nil || p.Review.Paths != 1 || p.Review.StandardPasses != 1 || p.Review.ParallelPasses != 1 ||
		!hasCheck(p, "lost_import", "src/cart.ts") || len(p.Callers) != 1 || !p.Callers[0].Previous ||
		len(p.Tests) != 1 || !p.Tests[0].Previous ||
		!slices.Equal(p.Tests[0].Route, []string{"tests/cart.test.ts", "src/cart.ts", "src/round.ts"}) {
		t.Fatalf("lost dependency report %+v", p)
	}
	r.write("src/round.js", "export const round = Math.floor;\n")
	r.cmd("add", "src/round.js")
	p = r.report(Staged)
	if hasCheck(p, "lost_import", "src/cart.ts") || len(p.Tests) != 1 || p.Tests[0].Previous || p.Tests[0].Route[2] != "src/round.js" {
		t.Fatal("alternative target still resolves", p.Checks, p.Tests)
	}
}

func TestChangeFocusExcludesOldGroupsAndRetainsLostTestLinks(t *testing.T) {
	r := newRepo(t)
	r.write("old1.ts", "import './old2';\n")
	r.write("old2.ts", "import './old1';\n")
	r.write("alpha.ts", "export const alpha = 3;\n")
	r.write("beta.ts", "import './alpha';\n")
	r.write("price.py", "def total(): return 43\n")
	r.write("test_price.py", "from price import total\ndef test_price(): assert total()==43\n")
	const same = "export function original(){return 'example'}\n"
	content := same + strings.Repeat("// retained synthetic item\n", 12)
	r.write("copy1.ts", content)
	r.write("copy2.ts", content)
	r.save()
	r.write("alpha.ts", "import './beta';\n")
	r.cmd("rm", "-q", "test_price.py")
	r.cmd("add", "alpha.ts")
	p := r.report(Tracked)
	if !hasCheck(p, "import_cycle", "alpha.ts") || hasCheck(p, "import_cycle", "old1.ts") || hasCheck(p, "identical_files", "copy1.ts") ||
		!hasCheck(p, "removed_test", "test_price.py") || !hasCheck(p, "test_link_lost", "price.py") {
		t.Fatal("unexpected change checks", p.Checks)
	}
	p = r.report(Scan)
	if p.Review != nil || p.Map == nil || len(p.Files) != 8 || !hasCheck(p, "import_cycle", "old1.ts") ||
		hasCheck(p, "import_cycle", "alpha.ts") || !hasCheck(p, "identical_files", "copy1.ts") {
		t.Fatal("scan does not represent HEAD", p.Checks, p.Map)
	}
	r.write("copy3.ts", content)
	r.cmd("add", "copy3.ts")
	if p = r.report(Staged); !hasCheck(p, "identical_files", "copy1.ts") {
		t.Fatal("expanded duplicate group missing")
	}
}

func TestReviewPreviewReportsGapsWithoutSource(t *testing.T) {
	r := newRepo(t)
	r.write("first.ts", "export const n = 0;\n")
	r.save()
	sentinel := "EXAMPLE_ONLY_SHOULD_STAY_LOCAL"
	r.write("first.ts", "const "+"pass"+"word"+" = '"+sentinel+"';\n")
	r.write("binary.bin", "a\x00b")
	r.write("package.json", "{\"name\":\"sample\",\"dependencies\":{\"other\":\"1.0\"}}\n")
	r.cmd("add", "--all")
	p := r.report(Staged)
	c := p.Review
	if c == nil || !p.Gaps || !c.InventoryComplete || c.Paths != 3 || c.Excluded != 1 || c.Binary != 1 || len(c.Requirements) == 0 || len(c.Omissions) != 2 {
		t.Fatalf("expected two gaps and separate human requirement %+v", c)
	}
	found := false
	for _, o := range c.Omissions {
		if o.Path == "first.ts" && o.Line == 1 && o.Reason == "withheld" {
			found = true
		}
	}
	if !found {
		t.Fatal("missing actionable line", c.Omissions)
	}
	data, err := json.Marshal(p)
	if err != nil || bytes.Contains(data, []byte(sentinel)) || bytes.Contains(data, []byte("dependencies\"")) || bytes.Contains(data, []byte(r.dir)) {
		t.Fatal("unexpected raw output")
	}
}

func TestImpactNeverJoinsTwoRevisionsOrReturnsDeletedTests(t *testing.T) {
	before := codemap.ScanReport{Files: []codemap.ScanFile{
		{Path: "x", Callers: []int{1, 3}}, {Path: "a"}, {Path: "test", Test: true}, {Path: "removed", Test: true},
	}}
	after := codemap.ScanReport{Files: []codemap.ScanFile{
		{Path: "x"}, {Path: "a", Callers: []int{2}}, {Path: "test", Test: true},
	}}
	p := Report{Depth: 3}
	p.impact(before, after, index(after), map[string]bool{"x": true})
	if len(p.Tests) != 0 || len(p.Callers) != 1 || !p.Callers[0].Previous {
		t.Fatal("invented a mixed revision route")
	}
}

func TestRunsCleanUpPrivateState(t *testing.T) {
	r := newRepo(t)
	r.write("src/start.js", "export const n = 1;\n")
	r.save()
	scratch := t.TempDir()
	t.Setenv("TMPDIR", scratch)
	if result := r.report(Tracked); result.Review != nil || result.Map != nil || result.Gaps {
		t.Fatal("empty check", result)
	}
	for _, ref := range []string{"--help", "not-present", "branch:file", "..", ""} {
		if _, err := Run(t.Context(), Request{Dir: r.dir, Scope: Base, Ref: ref}); !errors.Is(err, errRef) {
			t.Fatal("invalid ref", ref, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Run(ctx, Request{Dir: r.dir}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation", err)
	}
	paths, err := os.ReadDir(filepath.Clean(scratch))
	if err != nil || len(paths) != 0 {
		t.Fatal("temporary data remained")
	}
}
