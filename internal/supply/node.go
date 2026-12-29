package supply

import (
	"bytes"
	"encoding/json"
	"io"
	"net/url"
	"strings"
	"unicode/utf8"
)

// Decode exact, case-sensitive names. Every object, including ignored package
// metadata and objects nested inside arrays, must have unique decoded keys.
type object map[string]any
type jsonReader struct {
	*json.Decoder
	values int
}

func (r *jsonReader) value(depth int) (any, bool) {
	if depth > 32 || r.values >= 100000 {
		return nil, false
	}
	r.values++
	token, err := r.Token()
	if err != nil {
		return nil, false
	}
	switch token {
	case json.Delim('{'):
		out := object{}
		for r.More() {
			key, err := r.Token()
			name, ok := key.(string)
			if err != nil || !ok || len(name) > 2048 || strings.ContainsRune(name, utf8.RuneError) {
				return nil, false
			}
			if _, exists := out[name]; exists {
				return nil, false
			}
			value, ok := r.value(depth + 1)
			if !ok {
				return nil, false
			}
			out[name] = value
		}
		end, err := r.Token()
		return out, err == nil && end == json.Delim('}')
	case json.Delim('['):
		for r.More() {
			if _, ok := r.value(depth + 1); !ok {
				return nil, false
			}
		}
		end, err := r.Token()
		return struct{}{}, err == nil && end == json.Delim(']')
	default:
		if text, ok := token.(string); ok && (len(text) > 65536 || strings.ContainsRune(text, utf8.RuneError)) {
			return nil, false
		}
		return token, true
	}
}

func (s *snapshot) parseNode(file string, data []byte) bool {
	reader := jsonReader{Decoder: json.NewDecoder(bytes.NewReader(data))}
	reader.UseNumber()
	value, valid := reader.value(0)
	root, ok := value.(object)
	if !valid || !ok {
		return false
	}
	if _, err := reader.Token(); err != io.EOF {
		return false
	}
	if file == "package-lock.json" {
		return s.lock(root)
	}
	for _, section := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"} {
		value, exists := root[section]
		if !exists {
			continue
		}
		deps, ok := value.(object)
		if !ok {
			return false
		}
		for name, dep := range deps {
			spec, ok := dep.(string)
			if !ok {
				return false
			}
			p := pin{}
			if npmName(name) && npmSpec.MatchString(spec) {
				p.name, p.version = name, spec
			}
			if !s.add(section, name, p) {
				return false
			}
		}
	}
	return true
}

func (s *snapshot) lock(root object) bool {
	version, ok := root["lockfileVersion"].(json.Number)
	if !ok || version != "2" && version != "3" {
		return false
	}
	packages, ok := root["packages"].(object)
	if !ok {
		return false
	}
	for location, raw := range packages {
		pkg, ok := raw.(object)
		if !ok {
			return false
		}
		if location == "" {
			continue // The root is project metadata.
		}
		p, ok := lockPin(location, pkg)
		if !ok || !s.add("packages", location, p) {
			return false
		}
	}
	return true
}

func lockPin(location string, pkg object) (pin, bool) {
	for _, key := range []string{"name", "version", "resolved", "integrity"} {
		if value, exists := pkg[key]; exists {
			if _, ok := value.(string); !ok {
				return pin{}, false
			}
		}
	}
	if value, exists := pkg["link"]; exists {
		link, ok := value.(bool)
		if !ok || link {
			return pin{}, ok
		}
	}
	name := installationName(location)
	if name == "" {
		return pin{}, true
	}
	if declared, exists := pkg["name"]; exists && declared != name {
		return pin{}, true // aliases
	}
	version, _ := pkg["version"].(string)
	if version == "" {
		return pin{}, false
	}
	if !npmVersion.MatchString(version) {
		return pin{}, true
	}
	p := pin{name: name, version: version}
	if integrity, ok := pkg["integrity"].(string); ok {
		if !validIntegrity(integrity) {
			return pin{}, false
		}
		p.checksum = integrity
	}
	if resolved, ok := pkg["resolved"].(string); ok {
		uri, err := url.Parse(resolved)
		if err != nil || uri.Scheme != "https" && uri.Scheme != "http" || uri.User != nil ||
			uri.Hostname() == "" || uri.RawQuery != "" || uri.ForceQuery || uri.Fragment != "" {
			return pin{}, true
		}
		// Compare only the declared authority and scheme, never expose it.
		p.registry = uri.Scheme + "://" + strings.ToLower(uri.Host)
	}
	return p, true
}

func installationName(location string) string {
	rest, ok := strings.CutPrefix(location, "node_modules/")
	if !ok {
		return ""
	}
	for {
		name, tail, nested := strings.Cut(rest, "/node_modules/")
		if !npmName(name) {
			return ""
		}
		if !nested {
			return name
		}
		rest = tail
	}
}

func validIntegrity(integrity string) bool {
	algorithm, hash, _ := strings.Cut(integrity, "-")
	switch algorithm {
	case "sha1":
		return digestOK(hash, 20)
	case "sha256":
		return digestOK(hash, 32)
	case "sha384":
		return digestOK(hash, 48)
	case "sha512":
		return digestOK(hash, 64)
	}
	return false
}
