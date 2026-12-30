package codemap

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"slices"
)

// The search index shares the snapshot's checksum and atomic replacement.
// It can be opened without deserializing per-file symbol tables or resolving
// every dependency. Each link uses two 16-bit path indices plus one kind.
type searchIndex struct {
	Parser        int
	Version       int
	Scope, Base   string
	Partial       bool
	ResolutionGap bool
	Unresolved    int
	Paths         []string
	Links         []byte
}

const edgeBytes = 5

// The order is part of the versioned snapshot format.
var linkKinds = []string{"imports", "uses", "module", "config", "candidate", "embeds", "launches"}

func (s *snapshot) encodeIndex() ([]byte, error) {
	g := s.resolved
	if len(g.paths) > maxFiles || len(g.links) > maxEdges {
		return nil, errors.New("codemap: graph exceeds index limit")
	}
	view := searchIndex{Version: cacheVersion, Scope: s.Scope, Base: s.Base, Paths: g.paths, Partial: g.partial,
		ResolutionGap: g.resolutionGap, Unresolved: g.unresolved, Parser: s.parser}
	index := make(map[string]uint16, len(g.paths))
	for i, p := range g.paths {
		index[p] = uint16(i)
	}
	view.Links = make([]byte, 0, edgeBytes*len(g.links))
	for _, l := range g.links {
		from, a := index[l.From]
		to, b := index[l.To]
		kind := slices.Index(linkKinds, l.Kind)
		if !a || !b || kind < 0 {
			return nil, errors.New("codemap: invalid graph link")
		}
		view.Links = binary.BigEndian.AppendUint16(view.Links, from)
		view.Links = binary.BigEndian.AppendUint16(view.Links, to)
		view.Links = append(view.Links, byte(kind))
	}
	data, err := json.Marshal(view)
	if err != nil {
		return nil, err
	}
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(data))), data...), nil
}

// The entire file checksum has already been verified by load.
func (c *cache) decodeIndex(data []byte, mode cacheRead) *snapshot {
	var view searchIndex
	if json.Unmarshal(data, &view) != nil || view.Version != cacheVersion || view.Scope != c.key ||
		view.Unresolved < 0 || view.Unresolved > maxFacts || view.ResolutionGap && !view.Partial ||
		!isOID(view.Base) || len(view.Paths) > maxFiles || len(view.Links) > maxEdges*edgeBytes || len(view.Links)%edgeBytes != 0 {
		return nil
	}
	for i, p := range view.Paths {
		if !safePath(p) || language(p) == "" || i > 0 && view.Paths[i-1] >= p {
			return nil
		}
	}
	g := graph{paths: view.Paths, partial: view.Partial, resolutionGap: view.ResolutionGap, unresolved: view.Unresolved}
	if mode != checkIndex {
		g.links = make([]Link, 0, len(view.Links)/edgeBytes)
	}
	// Every consumer relies on the resolver's unique, ordered (from, to)
	// pairs. Check the compact indices before serving a map as healthy.
	prevFrom, prevTo, degree := -1, -1, 0
	for row := view.Links; len(row) > 0; row = row[edgeBytes:] {
		from, to, kind := int(binary.BigEndian.Uint16(row)), int(binary.BigEndian.Uint16(row[2:])), int(row[4])
		if from >= len(g.paths) || to >= len(g.paths) || from == to || kind >= len(linkKinds) {
			return nil
		}
		if from < prevFrom || from == prevFrom && to <= prevTo {
			return nil
		}
		if from != prevFrom {
			degree = 0
		}
		degree++
		if degree > maxFileEdges {
			return nil
		}
		prevFrom, prevTo = from, to
		if mode != checkIndex {
			g.links = append(g.links, Link{g.paths[from], g.paths[to], linkKinds[kind]})
		}
	}
	return &snapshot{Version: view.Version, Scope: view.Scope, Base: view.Base, resolved: g, parser: view.Parser}
}
