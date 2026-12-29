package codemap

import (
	"slices"
	"time"
)

const (
	activityInterval   = 250 * time.Millisecond
	maxActivityChanges = 60
)

// Activity is a detached sample of a map in progress. File and edge counts
// describe the trusted baseline. NodesTotal and LinksTotal count the current
// graph before sampling, including a resolved PR overlay at completion.
// HeadParsed counts new work for a PR. Paths and links are untrusted
// repository metadata, never source or commit IDs.
type Activity struct {
	Phase        string   `json:"phase"`
	Files        int      `json:"files"`
	Edges        int      `json:"edges"`
	NodesTotal   int      `json:"nodesTotal"`
	LinksTotal   int      `json:"linksTotal"`
	Parsed       int      `json:"parsed"`
	Reused       int      `json:"reused"`
	HeadParsed   int      `json:"headParsed"`
	Paths        []string `json:"paths"`
	Links        []Link   `json:"links"`
	ChangedPaths []string `json:"changedPaths"`
}

// Only the tracker borrows analysis slices. The recipient can safely retain
// or modify every snapshot, even while subsequent files are being resolved.
type activityTracker struct {
	notify  func(Activity)
	now     func() time.Time
	next    time.Time
	last    string
	state   Activity
	changes []entry
}

func startActivity(notify func(Activity)) *activityTracker {
	t := &activityTracker{notify: notify, now: time.Now}
	t.state.Phase = "indexing"
	t.publish()
	return t
}

func (t *activityTracker) publish() {
	now := t.now()
	if t.last == t.state.Phase && now.Before(t.next) {
		return
	}
	t.last = t.state.Phase
	t.next = now.Add(activityInterval)
	t.notify(t.state.sample())
}

func (t *activityTracker) indexed(p string, parsed, reused int) {
	if t.state.Phase == "overlay" {
		t.state.HeadParsed = parsed
	} else {
		t.state.Files, t.state.Parsed, t.state.Reused = parsed+reused, parsed, reused
		t.state.NodesTotal = t.state.Files
		if len(t.state.Paths) < maxPaths {
			t.state.Paths = append(t.state.Paths, p)
		}
	}
	t.publish()
}

func (t *activityTracker) linking(r Report, cached graph) {
	t.state.Phase = "linking"
	t.state.Files, t.state.Parsed, t.state.Reused = r.Files, r.Parsed, r.Reused
	t.state.NodesTotal, t.state.LinksTotal = r.Files, len(cached.links)
	if len(cached.paths) != 0 {
		t.state.Paths, t.state.Links, t.state.Edges = cached.paths, cached.links, len(cached.links)
	}
	t.publish()
}

func (t *activityTracker) linked(paths []string, links []Link, total int) {
	t.state.NodesTotal, t.state.LinksTotal = total, len(links)
	if t.state.Phase == "linking" {
		t.state.Edges = len(links)
		t.state.Paths = paths[max(0, len(paths)-maxPaths):]
	}
	t.state.Links = links[max(0, len(links)-maxLinks):]
	t.publish()
}

func (t *activityTracker) overlay(edges int, delta tree) {
	t.state.Phase, t.state.Edges = "overlay", edges
	t.state.NodesTotal, t.state.LinksTotal = t.state.Files, edges
	t.changes = delta.files
	t.state.Paths, t.state.Links = nil, nil
	for _, change := range delta.files[:min(len(delta.files), maxActivityChanges)] {
		t.state.ChangedPaths = append(t.state.ChangedPaths, change.path)
	}
	t.publish()
}

func (t *activityTracker) complete(r Report, current graph) {
	// Build this larger sample once. It never enters a report or the cache.
	t.notify(completedActivity(r, current, t.changes))
}

// Prefer connected nodes to a prefix of the file list. Keep both endpoints
// of each displayed edge, including those outside the report's path sample.
func (a Activity) sample() Activity {
	out := a
	out.Paths, out.Links, out.ChangedPaths = []string{}, []Link{}, []string{}
	changed := make(map[string]bool, min(len(a.ChangedPaths), maxActivityChanges))
	for _, p := range a.ChangedPaths[:min(len(a.ChangedPaths), maxActivityChanges)] {
		if !changed[p] && safePath(p) {
			changed[p] = true
			out.ChangedPaths = append(out.ChangedPaths, p)
		}
	}
	seen := make(map[string]bool)
	add := func(p string) {
		if !seen[p] && len(out.Paths) < maxPaths {
			seen[p] = true
			out.Paths = append(out.Paths, p)
		}
	}
	for _, l := range a.Links[:min(len(a.Links), maxLinks)] {
		// During re-resolution, show direct PR edges only. Completion
		// samples the entire current graph separately.
		if a.Phase == "overlay" && !changed[l.From] && !changed[l.To] {
			continue
		}
		if l.From == l.To || !safePath(l.From) || !safePath(l.To) || !slices.Contains(linkKinds, l.Kind) {
			continue
		}
		room := maxPaths - len(out.Paths)
		if !seen[l.From] {
			room--
		}
		if !seen[l.To] {
			room--
		}
		if room >= 0 {
			add(l.From)
			add(l.To)
			out.Links = append(out.Links, l)
		}
	}
	for _, p := range out.ChangedPaths {
		add(p)
	}
	for _, p := range a.Paths[:min(len(a.Paths), maxPaths)] {
		if safePath(p) {
			add(p)
		}
	}
	return out
}
