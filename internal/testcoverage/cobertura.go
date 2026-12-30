package testcoverage

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
)

func attribute(tag xml.StartElement, key string) string {
	var value string
	for _, a := range tag.Attr {
		if a.Name.Local == key {
			if value != "" {
				return ""
			}
			value = a.Value
		}
	}
	return value
}

// Coverlet and coverage.py both emit class-level line data. Ignore method
// copies, branch percentages and summary rates. The decoder has no external
// entity resolver. Paths in <source> are only lookup prefixes.
func (r *reader) cobertura(data []byte) error {
	d := xml.NewDecoder(bytes.NewReader(data))
	var stack []string
	roots := []string{} // An empty list still identifies a Cobertura class.
	var source strings.Builder
	var file *target
	var pkg string
	var root, found bool
	var attempts int
	for {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errFormat
		}
		switch t := token.(type) {
		case xml.StartElement:
			if len(stack) == 0 {
				if root || t.Name.Local != "coverage" {
					return errFormat
				}
				root = true
			}
			if len(stack) >= 32 || len(t.Name.Local) > 128 {
				return errLimit
			}
			stack = append(stack, t.Name.Local)
			switch strings.Join(stack, "/") {
			case "coverage/sources/source":
				if found {
					return errFormat
				}
				source.Reset()
			case "coverage/packages/package":
				pkg = attribute(t, "name")
				if len(pkg) > 4096 {
					return errLimit
				}
			case "coverage/packages/package/classes/class":
				found = true
				name := attribute(t, "filename")
				if name == "" {
					return errFormat
				}
				attempts += len(roots) + 1
				if attempts > maxRecords {
					return errLimit
				}
				file = r.match(name, roots, pkg)
			case "coverage/packages/package/classes/class/lines/line":
				line, a := positive(attribute(t, "number"))
				hit, b := hits(attribute(t, "hits"))
				if !a || !b {
					return errFormat
				}
				if err := r.measure(file, position{start: line, end: line}, measurement{hit: hit}); err != nil {
					return err
				}
			}
		case xml.CharData:
			if len(stack) == 0 && len(bytes.TrimSpace(t)) != 0 {
				return errFormat
			}
			if len(stack) == 3 && stack[1] == "sources" && stack[2] == "source" {
				if source.Len()+len(t) > 4096 {
					return errLimit
				}
				source.Write(t)
			}
		case xml.EndElement:
			if len(stack) == 3 && stack[1] == "sources" && stack[2] == "source" {
				if dir, _ := r.relative(strings.TrimSpace(source.String())); dir != "" {
					if len(roots) >= 100 {
						return errLimit
					}
					roots = append(roots, dir)
				}
			}
			stack = stack[:len(stack)-1]
		}
	}
	if !found || len(stack) != 0 {
		return errFormat
	}
	return nil
}
