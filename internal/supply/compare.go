// Package supply compares selected dependency declarations in complete blobs.
// It reads no files, resolves no packages and makes no trust decisions.
package supply

import (
	"cmp"
	"io/fs"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// MaxInputBytes applies to each side independently.
	MaxInputBytes = 1 << 20
	// MaxChanges bounds the number of distinct rows returned per comparison.
	MaxChanges = 64

	maxRecords = 8192
)

// Delta contains only the canonical filename, a supported declaration section,
// a validated package identifier and literal version strings. An empty version
// denotes an absent declaration. Count groups matching installation changes.
type Delta struct {
	Path            string `json:"path"`
	Package         string `json:"package"`
	Section         string `json:"section"`
	Before          string `json:"before"`
	After           string `json:"after"`
	ChecksumChanged bool   `json:"checksumChanged"`
	RegistryChanged bool   `json:"registryChanged"`
	Count           int    `json:"count"`
}

// Summary reports distinct displayable changes before truncation in Total.
// Partial flags unsupported, invalid or omitted data. Even a complete summary
// describes only the selected fields, never the suitability of a dependency.
type Summary struct {
	Changes []Delta `json:"changes"`
	Partial bool    `json:"partial"`
	Total   int     `json:"total"`
}

// Supported reports whether a repository-relative path has a known format.
// The caller remains responsible for fetching the appropriate complete blob.
func Supported(name string) bool {
	return filename(name) != ""
}

func filename(name string) string {
	if len(name) > 4096 || !fs.ValidPath(name) {
		return ""
	}
	for _, r := range name {
		if r == '\\' || r == ':' || !unicode.IsPrint(r) {
			return ""
		}
	}
	for part := range strings.SplitSeq(name, "/") {
		if strings.HasPrefix(part, " ") || strings.HasSuffix(part, " ") {
			return ""
		}
	}
	base := path.Base(name)
	for _, r := range base {
		if r >= utf8.RuneSelf {
			return ""
		}
	}
	base = strings.ToLower(base)
	switch base {
	case "package.json":
		return "package.json"
	case "package-lock.json":
		return "package-lock.json"
	case "go.mod":
		return "go.mod"
	case "go.sum":
		return "go.sum"
	}
	if action := actionsFilename(name); action != "" {
		return action
	}
	if image := dockerFilename(base); image != "" {
		return image
	}
	return pythonFilename(name, base)
}

// Compare compares two complete versions of name. A nil side means a confirmed
// absence, never a failed read. Invalid syntax on either side discards all rows.
func Compare(name string, before, after []byte) Summary {
	out := Summary{Changes: []Delta{}, Partial: true}
	file := filename(name)
	if file == "" || before == nil && after == nil || len(before) > MaxInputBytes || len(after) > MaxInputBytes {
		return out
	}
	old, ok := parse(file, before)
	if !ok {
		return out
	}
	next, ok := parse(file, after)
	if !ok {
		return out
	}
	out.Partial = old.partial || next.partial
	counts := make(map[Delta]int)
	for key, a := range old.pins {
		b, present := next.pins[key]
		// A present, opaque declaration is not a deletion. Suppress the
		// matched pair instead of guessing about the unknown side.
		if a.name == "" || present && b.name == "" {
			continue
		}
		d := Delta{Path: file, Section: key.section, Package: a.name, Before: a.version, After: b.version}
		if present {
			d.ChecksumChanged = a.checksum != b.checksum
			d.RegistryChanged = a.registry != b.registry
		}
		if d.Before != d.After || d.ChecksumChanged || d.RegistryChanged {
			counts[d]++
		}
	}
	for key, b := range next.pins {
		if _, present := old.pins[key]; !present && b.name != "" {
			counts[Delta{Path: file, Section: key.section, Package: b.name, After: b.version}]++
		}
	}
	out.Total = len(counts)
	out.Changes = make([]Delta, 0, out.Total)
	for d, count := range counts {
		d.Count = count
		out.Changes = append(out.Changes, d)
	}
	slices.SortFunc(out.Changes, compareDelta)
	if out.Total > MaxChanges {
		out.Partial = true
		out.Changes = slices.Clone(out.Changes[:MaxChanges])
	}
	// A short substring of a Go line or a lock installation path should
	// not keep the containing input alive beyond this call.
	for i := range out.Changes {
		d := &out.Changes[i]
		d.Package = strings.Clone(d.Package)
		d.Before = strings.Clone(d.Before)
		d.After = strings.Clone(d.After)
	}
	return out
}

func compareDelta(a, b Delta) int {
	return cmp.Or(cmp.Compare(a.Section, b.Section), cmp.Compare(a.Package, b.Package),
		cmp.Compare(a.Before, b.Before), cmp.Compare(a.After, b.After),
		cmp.Compare(metadata(a), metadata(b)))
}

func metadata(d Delta) int {
	flags := 0
	if d.ChecksumChanged {
		flags |= 1
	}
	if d.RegistryChanged {
		flags |= 2
	}
	return flags
}

// Private keys disambiguate sections, installed locations and Go checksum
// records. None of their raw names, locations or checksums enter the result.
type identity struct{ section, key string }
type pin struct{ name, version, checksum, registry string }
type snapshot struct {
	pins    map[identity]pin
	partial bool
}

func (s *snapshot) add(section, key string, v pin) bool {
	k := identity{section, key}
	if _, duplicate := s.pins[k]; duplicate || len(s.pins) >= maxRecords {
		return false
	}
	if v.name == "" {
		s.partial = true
	}
	s.pins[k] = v
	return true
}

func parse(file string, data []byte) (snapshot, bool) {
	var s snapshot
	if data == nil {
		return s, true
	}
	if !utf8.Valid(data) {
		return s, false
	}
	s.pins = make(map[identity]pin)
	switch file {
	case "go.mod", "go.sum":
		ok := s.parseGo(file, data)
		return s, ok
	case "Dockerfile", "Containerfile":
		ok := s.parseDocker(data)
		return s, ok
	case "workflow.yml", "workflow.yaml":
		ok := s.parseActions(data)
		return s, ok
	case "requirements.txt", "requirements.in", "requirements.pip",
		"constraints.txt", "constraints.in", "constraints.pip":
		ok := s.parsePython(strings.TrimSuffix(file, path.Ext(file)), data)
		return s, ok
	default:
		ok := s.parseNode(file, data)
		return s, ok
	}
}
