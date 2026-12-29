package codemap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestActivityCadenceAndIsolation(t *testing.T) {
	now := time.Unix(123, 0)
	var got []Activity
	tracker := &activityTracker{
		now:    func() time.Time { return now },
		notify: func(a Activity) { got = append(got, a) },
		state:  Activity{Phase: "indexing"},
	}
	tracker.publish()
	now = now.Add(250*time.Millisecond - time.Nanosecond)
	tracker.indexed("a.ts", 1, 0)
	if len(got) != 1 {
		t.Fatal("indexed file bypassed the rate limit")
	}
	now = now.Add(time.Nanosecond)
	tracker.indexed("b.ts", 1, 1)
	tracker.linking(Report{Files: 2, Parsed: 1, Reused: 1}, graph{})
	if len(got) != 3 || got[1].Files != 2 || got[1].Parsed != 1 || got[1].Reused != 1 ||
		got[2].Phase != "linking" || !slices.Equal(got[2].Paths, []string{"a.ts", "b.ts"}) {
		t.Fatal("missing throttled progress or immediate transition")
	}
	got[1].Paths[0] = "modified.ts"
	if got[2].Paths[0] != "a.ts" || tracker.state.Paths[0] != "a.ts" {
		t.Fatal("successive snapshots share mutable paths")
	}
	paths := []string{"a.ts", "b.ts"}
	links := []Link{{"a.ts", "b.ts", "imports"}}
	tracker.linked(paths, links, len(paths))
	if len(got) != 3 {
		t.Fatal("link update bypassed the rate limit")
	}
	now = now.Add(250 * time.Millisecond)
	tracker.linked(paths, links, len(paths))
	links[0].To = "modified.ts"
	if len(got) != 4 || got[3].Edges != 1 || len(got[3].Links) != 1 || got[3].Links[0].To != "b.ts" {
		t.Fatal("link progress is missing or aliases the live graph")
	}
	tracker.overlay(1, tree{files: []entry{{path: "b.ts"}}})
	tracker.indexed("b.ts", 1, 0)
	now = now.Add(250 * time.Millisecond)
	tracker.linked(paths, []Link{{"a.ts", "b.ts", "imports"}, {"c.ts", "d.ts", "imports"}}, 4)
	if len(got) != 6 || got[4].Phase != "overlay" || got[5].HeadParsed != 1 ||
		got[5].Files != 2 || got[5].Edges != 1 || got[5].NodesTotal != 4 || got[5].LinksTotal != 2 || len(got[5].Links) != 1 || got[5].Links[0].To != "b.ts" {
		t.Fatal("overlay lost baseline counts or surfaced unrelated links")
	}
	report := Report{Files: 2, Edges: 1, Parsed: 1, Reused: 1, HeadParsed: 1, Paths: paths,
		Links: []Link{{"a.ts", "b.ts", "imports"}}, ChangedPaths: []string{"b.ts"}}
	tracker.complete(report, graph{paths: report.Paths, links: report.Links})
	if len(got) != 7 || got[6].Phase != "complete" {
		t.Fatal("final event was throttled")
	}
	got[6].ChangedPaths[0], got[6].Links[0].To, got[6].Paths[0] = "modified.ts", "modified.ts", "modified.ts"
	if report.ChangedPaths[0] != "b.ts" || report.Links[0].To != "b.ts" || report.Paths[0] != "a.ts" {
		t.Fatal("consumer mutation escaped the activity snapshot")
	}
}

func TestActivityBoundsAndWireFields(t *testing.T) {
	a := Activity{Phase: "linking"}
	for i := range 200 {
		a.Paths = append(a.Paths, fmt.Sprintf("unrelated/%03d.ts", i))
		a.ChangedPaths = append(a.ChangedPaths, fmt.Sprintf("change/%03d.ts", i))
		// More links than the cap, sharing a small set of endpoints.
		a.Links = append(a.Links, Link{fmt.Sprintf("from/%02d.ts", i/20), fmt.Sprintf("to/%02d.ts", i%20), "imports"})
	}
	out := a.sample()
	if len(out.Paths) != 80 || len(out.Links) != 160 || len(out.ChangedPaths) != 60 {
		t.Fatal("incorrect sample bounds")
	}
	for _, l := range out.Links {
		if !slices.Contains(out.Paths, l.From) || !slices.Contains(out.Paths, l.To) {
			t.Fatal("an edge lost its endpoint to unrelated paths")
		}
	}
	bad := Activity{Paths: []string{"../escape", "/root", "line\nfeed", "safe.ts"},
		ChangedPaths: []string{"bad\tpath", "safe.ts"},
		Links:        []Link{{"safe.ts", "../outside", "uses"}, {"safe.ts", "other.ts", "untrusted-kind"}}}.sample()
	if len(bad.Links) != 0 || !slices.Equal(bad.Paths, []string{"safe.ts"}) || !slices.Equal(bad.ChangedPaths, bad.Paths) {
		t.Fatal("invalid activity metadata")
	}
	data, err := json.Marshal(Activity{Phase: "indexing"}.sample())
	var fields map[string]json.RawMessage
	if err != nil || json.Unmarshal(data, &fields) != nil || len(fields) != 11 {
		t.Fatal("unexpected activity wire shape")
	}
	for _, key := range []string{"phase", "files", "edges", "nodesTotal", "linksTotal", "parsed", "reused", "headParsed", "paths", "links", "changedPaths"} {
		if v := fields[key]; len(v) == 0 || string(v) == "null" {
			t.Fatalf("missing activity field %q", key)
		}
	}
	if data, err := json.Marshal(Request{Progress: func(Activity) {}}); err != nil || strings.Contains(string(data), "Progress") {
		t.Fatal("request included its callback")
	}
}

func TestAnalyzeActivityColdWarmAndOverlay(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{
		"lib.ts":   "export const value = 1",
		"app.ts":   "import {value} from './lib';",
		"other.ts": "export const other = 0",
	})
	head := r.commit(map[string]string{"lib.ts": "export const value = 'synthetic-body-marker';"})
	for _, run := range []struct {
		head   string
		parsed int
	}{
		{head, 3}, {head, 0}, {"", 0},
	} {
		r.req.Head = run.head
		var phases []string
		var last Activity
		r.req.Progress = func(a Activity) {
			phases = append(phases, a.Phase)
			last = a
			data, err := json.Marshal(a)
			if err != nil || strings.Contains(string(data), "synthetic-body-marker") ||
				strings.Contains(string(data), r.req.Base) || strings.Contains(string(data), head) {
				t.Fatal("progress included source or revision data")
			}
		}
		report := readReport(t, r.req)
		want := []string{"indexing", "linking", "complete"}
		if run.head != "" {
			want = []string{"indexing", "linking", "overlay", "complete"}
		}
		if !slices.Equal(slices.Compact(phases), want) || last.Parsed != run.parsed || last.Files != report.Files ||
			last.Edges != report.Edges || last.NodesTotal != report.Files || last.LinksTotal != report.Edges ||
			last.Parsed != report.Parsed || last.Reused != report.Reused ||
			last.HeadParsed != report.HeadParsed || !slices.Equal(last.ChangedPaths, report.ChangedPaths) ||
			!slices.Equal(last.Links, report.Links) || len(last.Links) == 0 {
			t.Fatalf("activity diverged from analysis for phases %v", want)
		}
		last.Links[0].To = "modified.ts"
		assertLink(t, report, "app.ts", "lib.ts", "imports")
	}
}

func TestAnalyzeCancellationHasNoCompleteActivity(t *testing.T) {
	r := synthetic(t)
	r.req.Base = r.commit(map[string]string{"lib.ts": "export const value = 1"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var phases []string
	r.req.Progress = func(a Activity) {
		phases = append(phases, a.Phase)
		if a.Phase == "linking" {
			cancel()
		}
	}
	if _, err := Analyze(ctx, r.req); !errors.Is(err, context.Canceled) ||
		!slices.Contains(phases, "linking") || slices.Contains(phases, "complete") {
		t.Fatal("canceled analysis published completion")
	}
}
