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
	Version     int
	Scope, Base string
	Partial     bool
	Paths       []string
	Links       []byte
}

const edgeBytes = 5

// The order is part of the versioned snapshot format.
var linkKinds = []string{"imports", "uses", "module", "config"}

func (s *snapshot) encodeIndex() ([]byte, error) {
	g := s.resolved
	if len(g.paths) > maxFiles || len(g.links) > maxEdges {
		return nil, errors.New("codemap: graph exceeds index limit")
	}
	view := searchIndex{Version: cacheVersion, Scope: s.Scope, Base: s.Base, Paths: g.paths, Partial: g.partial}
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

// Validate the search portion before returning the remainder for optional
// decoding. The entire file checksum has already been verified by load.
func (c *cache) decodeIndex(data []byte) (*snapshot, []byte) {
	if len(data) < 4 {
		return nil, nil
	}
	n := int(binary.BigEndian.Uint32(data))
	data = data[4:]
	if n <= 0 || n >= len(data) {
		return nil, nil
	}
	var view searchIndex
	if json.Unmarshal(data[:n], &view) != nil || view.Version != cacheVersion || view.Scope != c.key ||
		!isOID(view.Base) || len(view.Paths) > maxFiles || len(view.Links) > maxEdges*edgeBytes || len(view.Links)%edgeBytes != 0 {
		return nil, nil
	}
	for i, p := range view.Paths {
		if !safePath(p) || language(p) == "" || i > 0 && view.Paths[i-1] >= p {
			return nil, nil
		}
	}
	g := graph{paths: view.Paths, partial: view.Partial, links: make([]Link, 0, len(view.Links)/edgeBytes)}
	for row := view.Links; len(row) > 0; row = row[edgeBytes:] {
		from, to, kind := int(binary.BigEndian.Uint16(row)), int(binary.BigEndian.Uint16(row[2:])), int(row[4])
		if from >= len(g.paths) || to >= len(g.paths) || from == to || kind >= len(linkKinds) {
			return nil, nil
		}
		g.links = append(g.links, Link{g.paths[from], g.paths[to], linkKinds[kind]})
	}
	return &snapshot{Version: view.Version, Scope: view.Scope, Base: view.Base, resolved: g}, data[n:]
}
