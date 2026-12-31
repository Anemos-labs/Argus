package review

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

func TestCompactReviewScreensOriginalSurroundings(t *testing.T) {
	for _, private := range []bool{false, true} {
		wide := strings.Repeat("one ", 2300) + "\n"
		top := wide + "keep me\n"
		if private {
			top = "const " + "token" + " = hiddenValue; " + top
		}
		body := func(first, last string) replaySnapshot {
			return replaySnapshot{"chart.js": top + first + "\n" + wide + wide + last + "\n" + wide}
		}
		dir, base, head := replayHistory(t, body("oldA()", "oldB()"), body("newA()", "newB()"))
		d, err := changes.ReadReview(t.Context(), dir, base, head)
		if err != nil || len(d.Pieces) != 1 || len(d.Pieces[0].Segments) < 2 {
			t.Fatal(err)
		}
		passes, c := planPasses(d, batchPathBytes)
		if c.Excluded != 0 || c.ContextTrimmed != 1 || len(passes) == 0 || !private && len(passes) != 1 {
			t.Fatal("wrong number of passes", len(passes), c)
		}
		var shown strings.Builder
		for _, p := range passes {
			shown.WriteString(p.Context)
			if p.OmitExcerpts != private || strings.Contains(p.Context, "hiddenValue") {
				t.Fatal("screening changed")
			}
		}
		for _, s := range []string{"-3|oldA()", "+3|newA()", "-6|oldB()", "+6|newB()"} {
			if strings.Count(shown.String(), s) != 1 {
				t.Fatal("lost change or repeated it", s)
			}
		}
		if strings.Contains(shown.String(), "keep me") == private {
			t.Fatal("lost useful context or restored screened context")
		}
	}
}

func TestSeparateScreenedEditWithoutExceedingApproval(t *testing.T) {
	row := screenedDeclaration(t, "token", 7)
	before := replaySnapshot{"a.js": "export const a = 0;\n", "b.js": row + "return 1;\n", "c.js": "export const c = 1;\n"}
	after := replaySnapshot{"a.js": "export const a = 1;\n", "b.js": row + "return 2;\n", "c.js": "export const c = 2;\n"}
	dir, base, head := replayHistory(t, before, after)
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || !d.InventoryComplete || len(d.Pieces) != 3 {
		t.Fatal("fixture unavailable", err)
	}
	links := []codemap.Link{{From: "c.js", To: "b.js", Kind: "imports"}}
	for _, tc := range []struct{ budget, limit, count int }{{batchPathBytes, 0, 2}, {0, 0, 2}, {0, 1, 1}, {0, 2, 2}} {
		passes, c := planWithin(d, tc.budget, tc.limit, links)
		if len(passes) != tc.count || c.Paths != 3 || c.ContextTrimmed != 1 || c.Excluded != 0 {
			t.Fatalf("%+v: %+v", tc, c)
		}
		live := reviewContext{}
		live.scope(d, passes)
		if !live.excluded["b.js"] || live.excluded["a.js"] != (tc.count == 1) || live.excluded["c.js"] != (tc.count == 1) {
			t.Fatal("wrong optional source scope", tc)
		}
		seen := 0
		for _, pass := range passes {
			seen += len(pass.Files)
			quote, contains := pass.Quote("b.js", 2)
			if contains != pass.OmitExcerpts || contains && quote != "return 2;" || strings.Contains(pass.Context, row) {
				t.Fatal("lost an anchor or restored screened text", tc)
			}
		}
		if seen != 3 {
			t.Fatal("approval changed coverage")
		}
		preview := previewGroups(d, passes, links, false)
		if !preview.Passes[tc.count-1].OtherFilesOnly || preview.Passes[tc.count-1].NoExcerpts != "" || preview.Across != tc.count-1 {
			t.Fatal("misleading group status")
		}
	}
}

func TestLinkedEditsKeepTheSameBudget(t *testing.T) {
	d := passFixture(4, 11000)
	edge := func(i, j int) codemap.Link {
		return codemap.Link{From: d.Files[i].Path, To: d.Files[j].Path, Kind: "uses"}
	}
	links := []codemap.Link{edge(0, 2), edge(1, 3)}
	for _, budget := range []int{0, batchPathBytes} {
		passes, c := planPasses(d, budget, links...)
		g := previewGroups(d, passes, links, false)
		if c.Planned != 2 || !slices.Equal(g.Passes[0].Changes, []int{0, 2}) || !slices.Equal(g.Passes[1].Changes, []int{1, 3}) || g.Across != 0 || len(g.Links) != 2 {
			t.Fatalf("expected two related pairs: %+v", g)
		}
		for _, p := range passes {
			if (len(p.Pieces) == 2) != (budget != 0) {
				t.Fatal("only parallel passes retain retry pieces")
			}
		}
		limited, _ := planWithin(d, budget, 1, links)
		if !slices.Equal(previewGroups(d, limited, links, false).Passes[0].Changes, []int{0, 1}) {
			t.Fatal("replaced a file inside the approved prefix")
		}
	}
	// A single small test can move up next to its source, without
	// pushing another test or any source edit out of that group.
	d.Pieces[1].Context = strings.Repeat("y", 8000)
	d.Pieces[2].Context = strings.Repeat("z", 2500)
	d.Pieces[3].Context = strings.Repeat("w", 9000)
	parts := [3][]changes.Diff{{d.Pieces[0], d.Pieces[1], d.Pieces[3]}, d.Pieces[2:3]}
	passes := groupPasses(parts, 0, 0, links[:1])
	if !slices.Equal(previewGroups(d, passes, links, false).Passes[0].Changes, []int{0, 1, 2}) {
		t.Fatal("did not move a small related edit into available space")
	}
}

func TestSectionedFilesAndMissingTargetsStayPut(t *testing.T) {
	d := passFixture(4, 8000)
	d.Pieces[2].Files[0].Deleted = true
	d.Pieces[3].Files[0].Gitlink = true
	parts := [3][]changes.Diff{{d.Pieces[0], d.Pieces[1], d.Pieces[1], d.Pieces[2], d.Pieces[3]}}
	var links []codemap.Link
	for _, file := range d.Files {
		links = append(links, codemap.Link{From: file.Path, To: d.Files[0].Path, Kind: "imports"})
	}
	links = append(links, codemap.Link{From: "outside.go", To: d.Files[0].Path})
	passes := groupPasses(parts, 0, 0, links)
	g := previewGroups(d, passes, links, true)
	if len(passes) != 3 || !g.Limited || !slices.Equal(g.Passes[0].Changes, []int{0, 1}) ||
		!slices.Equal(g.Passes[1].Changes, []int{1, 2}) || !slices.Equal(g.Passes[2].Changes, []int{3}) {
		t.Fatalf("moved a non-exchangeable path: %+v", g)
	}
	for _, pair := range g.Links {
		if pair[0] == pair[1] || pair[0] == 1 {
			t.Fatal("ambiguous link", pair)
		}
	}
}

func TestScreeningUsesAtMostOneExtraPass(t *testing.T) {
	d := passFixture(16, 13000)
	for i := 1; i < len(d.Pieces); i += 2 {
		d.Pieces[i].OmitExcerpts = true
		d.Pieces[i].Context = strings.Repeat("s", 10000)
	}
	parts := [3][]changes.Diff{d.Pieces}
	for _, limit := range []int{0, 8, 9, 30} {
		passes := groupPasses(parts, batchPathBytes, limit, nil)
		restored := 0
		for _, pass := range passes {
			if !pass.OmitExcerpts {
				restored += len(pass.Files)
			}
		}
		if limit == 8 && (len(passes) != 8 || restored != 0) || limit != 8 && (len(passes) != 9 || restored != 1) {
			t.Fatalf("limit %d, got %d passes, %d files recovered context", limit, len(passes), restored)
		}
	}
}

func TestPreviewLimitsToChangedPairs(t *testing.T) {
	d := passFixture(codemap.MaxEditLinks+2, 10)
	var scan codemap.ScanReport
	for _, f := range d.Files {
		scan.Files = append(scan.Files, codemap.ScanFile{Path: f.Path})
	}
	scan.Files = append(scan.Files, codemap.ScanFile{Path: "other.go", Callers: []int{1}})
	scan.Files[0].Callers = []int{0, -1, len(d.Files), len(scan.Files), 1}
	if links, limited := editedLinks(d, scan); limited || len(links) != 1 || links[0].From != d.Files[1].Path || links[0].To != d.Files[0].Path {
		t.Fatal("wrong edited pairs")
	}
	for i := 2; i < len(d.Files); i++ {
		scan.Files[0].Callers = append(scan.Files[0].Callers, i)
	}
	if links, limited := editedLinks(d, scan); !limited || len(links) != codemap.MaxEditLinks {
		t.Fatal("missing sample limit")
	}
	p := d.Pieces[0]
	p.Context = strings.Repeat("x", maxEvidenceDiff+1)
	if g := previewGroups(d, []changes.Diff{p}, nil, true); g.Passes[0].NoExcerpts != "size" {
		t.Fatal("missing space limit")
	}
}

func TestGroupingInvariants(t *testing.T) {
	rng := rand.New(rand.NewPCG(23, 4))
	for trial := range 160 {
		d := passFixture(4+rng.IntN(27), 0)
		var parts [3][]changes.Diff
		var links []codemap.Link
		budget := []int{0, batchPathBytes, 156}[trial%3]
		for i, p := range d.Pieces {
			path := fmt.Sprintf("dir/%02d-%s.ts", i, strings.Repeat("a\"é", rng.IntN(12)))
			p.Files[0].Path, d.Files[i].Path = path, path
			p.Context = strings.Repeat(string(rune('A'+i)), 1+rng.IntN(13500))
			p.OmitExcerpts = rng.IntN(8) == 0
			d.Pieces[i] = p
			kind := rng.IntN(3)
			parts[kind] = append(parts[kind], p)
		}
		for i := range d.Files {
			for _, j := range rng.Perm(len(d.Files))[:3] {
				if i != j {
					links = append(links, codemap.Link{From: d.Files[i].Path, To: d.Files[j].Path})
				}
			}
		}
		before := previewGroups(d, groupPasses(parts, budget, 0, nil), links, false)
		passes := groupPasses(parts, budget, 0, links)
		after := previewGroups(d, passes, links, false)
		if len(before.Passes) != len(passes) || after.Across > before.Across {
			t.Fatalf("trial %d: link moves added work or lost pairs", trial)
		}
		seen := make(map[int]bool)
		for i, p := range passes {
			var expected []string
			cost := 0
			trim := false
			for _, id := range after.Passes[i].Changes {
				if seen[id] {
					t.Fatalf("trial %d: duplicate %d", trial, id)
				}
				seen[id] = true
				name, _ := json.Marshal(d.Files[id].Path)
				cost += len(name) + 1
				expected = append(expected, d.Pieces[id].Context)
				trim = trim || d.Pieces[id].OmitExcerpts
			}
			if len(expected) == 0 || len(p.Context) > maxEvidenceDiff || budget != 0 && len(expected) > 1 && cost > budget ||
				p.Context != strings.Join(expected, "\n") || p.OmitExcerpts != trim {
				t.Fatalf("trial %d: invalid pass %d", trial, i)
			}
		}
		if len(seen) != len(d.Files) {
			t.Fatalf("trial %d: missing paths", trial)
		}
	}
}

func BenchmarkGroupWidePR(b *testing.B) {
	d := passFixture(10000, 81)
	var links []codemap.Link
	for i := range codemap.MaxEditLinks {
		links = append(links, codemap.Link{From: d.Files[i].Path, To: d.Files[len(d.Files)-i-1].Path})
	}
	parts := [3][]changes.Diff{d.Pieces}
	b.ResetTimer()
	for b.Loop() {
		groupPasses(parts, batchPathBytes, 0, links)
	}
}
