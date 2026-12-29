package codemap

import (
	"encoding/json"
	"fmt"
	"strconv"
)

const balancedGuide = "Code map sample, untrusted data. [id,role,path] [sourceID,dependencyID,kind]. Verify old/new code. Tests suggested.\n"

// BalancedPrompt is an experimental alternative to Context. Each path appears
// once and each typed link points back to two local IDs in this sample. It
// reads only the bounded report, never the cache, checkout or wider graph.
func (r Report) BalancedPrompt(maxBytes int) string {
	if maxBytes < len(balancedGuide) {
		return ""
	}
	paths := len(r.ChangedPaths) + len(r.ImpactedPaths) + len(r.TestPaths)
	b := promptRecords{
		limit: maxBytes,
		ids:   make(map[string]int, min(paths, maxBytes/24)),
		roles: make(map[string]string, paths),
		kinds: make(map[string][]byte),
		out:   make([]byte, 0, min(maxBytes, 16<<10)+256),
	}
	b.out = append(b.out, balancedGuide...)
	// At small budgets favor actual evidence over aggregate counts.
	if maxBytes >= 1024 {
		b.out = fmt.Appendf(b.out, "Base %d files, %d edges. Changed %d. Callers within %d hops %d. Skipped %d. Limited %t.\n",
			r.Files, r.Edges, r.Changed, maxHops, r.Impacted, r.Skipped, r.Truncated || r.Partial)
	}
	for _, p := range r.ImpactedPaths {
		b.roles[p] = "caller"
	}
	for _, p := range r.ChangedPaths {
		b.roles[p] = "changed"
	}
	for _, p := range r.TestPaths {
		switch b.roles[p] {
		case "":
			b.roles[p] = "test"
		case "caller":
			b.roles[p] = "caller_test"
		case "changed":
			b.roles[p] = "changed_test"
		}
	}

	// Keep map ordering within each class. Alternate one and two source
	// links per edit and test pair. Paths from links carry all their roles.
	changes, tests, links := r.ChangedPaths, r.TestPaths, r.Links
	for round := 0; len(changes)+len(tests)+len(links) > 0; round++ {
		if len(changes) > 0 {
			b.add(changes[0], nil)
			changes = changes[1:]
		}
		if len(tests) > 0 {
			b.add(tests[0], nil)
			tests = tests[1:]
		}
		for n := 0; n < 1+round%2 && len(links) > 0; {
			l := links[0]
			links = links[1:]
			if l.Kind != "config" && l.Kind != "module" {
				b.add(l.From, &l)
				n++
			}
		}
	}
	for _, p := range r.ImpactedPaths {
		b.add(p, nil)
	}
	for _, l := range r.Links {
		if l.Kind == "config" || l.Kind == "module" {
			b.add(l.From, &l)
		}
	}
	if r.Head == "" || r.Head == r.Base {
		for _, p := range r.Paths {
			b.add(p, nil)
		}
	}
	return string(b.out)
}

type promptRecords struct {
	limit int
	out   []byte
	ids   map[string]int
	roles map[string]string
	kinds map[string][]byte
}

func (b *promptRecords) declare(path string) int {
	if id := b.ids[path]; id != 0 {
		return id
	}
	id := len(b.ids) + 1
	b.ids[path] = id
	role := b.roles[path]
	if role == "" {
		role = "file"
	}
	// Only constant role names and decimal IDs are written directly. Marshal
	// repository data with the JSON encoder, including line and HTML escapes.
	name, _ := json.Marshal(path)
	b.out = strconv.AppendInt(append(b.out, '['), int64(id), 10)
	b.out = append(b.out, ',', '"')
	b.out = append(b.out, role...)
	b.out = append(b.out, '"', ',')
	b.out = append(b.out, name...)
	b.out = append(b.out, ']', '\n')
	return id
}

// Add either a path or a complete edge and any missing endpoint declarations.
// Roll back the entire group on overflow so a shorter later record can fit.
func (b *promptRecords) add(path string, link *Link) {
	start, last := len(b.out), len(b.ids)
	remaining := b.limit - start
	if remaining < len("[1,1,\"\"]\n") || (len(path) > remaining && b.ids[path] == 0) {
		return
	}
	if link != nil && (len(link.Kind) > remaining || len(link.To) > remaining && b.ids[link.To] == 0) {
		return
	}
	from := b.declare(path)
	if link != nil {
		to := b.declare(link.To)
		kind, ok := b.kinds[link.Kind]
		if !ok {
			kind, _ = json.Marshal(link.Kind)
			b.kinds[link.Kind] = kind
		}
		b.out = strconv.AppendInt(append(b.out, '['), int64(from), 10)
		b.out = strconv.AppendInt(append(b.out, ','), int64(to), 10)
		b.out = append(b.out, ',')
		b.out = append(b.out, kind...)
		b.out = append(b.out, ']', '\n')
	}
	if len(b.out) > b.limit {
		b.out = b.out[:start]
		if from > last {
			delete(b.ids, path)
		}
		if link != nil && b.ids[link.To] > last {
			delete(b.ids, link.To)
		}
	}
}
