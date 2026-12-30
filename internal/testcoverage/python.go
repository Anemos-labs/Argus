package testcoverage

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Decode validates the value and advances to its end. Keep only its size
// so nested objects can reuse the original input without retaining any
// decoder-owned memory or copying a multi-megabyte "files" field.
type valueSize int64

func (n *valueSize) UnmarshalJSON(data []byte) error {
	*n = valueSize(len(data))
	return nil
}

// Visit the top-level fields, files and contexts without materializing the
// entire per-line test matrix. The same path or line cannot silently replace
// an earlier entry in a JSON object. Never return a decoder error to the user.
func (r *reader) object(data []byte, visit func(string, json.RawMessage) error) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return errFormat
	}
	seen := map[string]bool{}
	for dec.More() {
		if err := r.ctx.Err(); err != nil {
			return err
		}
		if len(seen) >= maxRecords {
			return errLimit
		}
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok || key == "" || seen[key] {
			return errFormat
		}
		seen[key] = true
		var size valueSize
		if dec.Decode(&size) != nil {
			return errFormat
		}
		end := dec.InputOffset()
		if err := visit(key, data[end-int64(size):end]); err != nil {
			return err
		}
	}
	if end, err := dec.Token(); err != nil || end != json.Delim('}') || len(bytes.TrimSpace(data[dec.InputOffset():])) != 0 {
		return errFormat
	}
	return nil
}

// coverage.py exports statements at file scope. Functions and classes below
// them repeat those statements, sometimes several times. Ignore those copies.
func (r *reader) python(data []byte) error {
	var version string
	var showContexts bool
	var files json.RawMessage
	err := r.object(data, func(key string, value json.RawMessage) error {
		switch key {
		case "meta":
			return r.object(value, func(k string, field json.RawMessage) error {
				switch k {
				case "version":
					if json.Unmarshal(field, &version) != nil {
						return errFormat
					}
				case "format":
					// Reports before format 2 have no format number.
					if string(field) != "2" && string(field) != "3" {
						return errFormat
					}
				case "show_contexts":
					if string(field) != "true" && string(field) != "false" {
						return errFormat
					}
					showContexts = string(field) == "true"
				}
				return nil
			})
		case "files":
			files = value
		}
		return nil
	})
	if err != nil {
		return err
	}
	if version == "" {
		return errFormat
	}
	if r.test != nil && showContexts {
		return errTestContexts
	}
	if showContexts {
		r.out.TestReports++
	}
	return r.object(files, func(name string, raw json.RawMessage) error {
		var lines, missing, contexts json.RawMessage
		err := r.object(raw, func(key string, value json.RawMessage) error {
			switch key {
			case "executed_lines":
				lines = value
			case "missing_lines":
				missing = value
			case "contexts":
				contexts = value
			}
			return nil
		})
		if err != nil {
			return err
		}
		if showContexts != (contexts != nil) {
			return errFormat
		}
		return r.pythonFile(r.match(name, nil, ""), lines, missing, contexts)
	})
}

func (r *reader) pythonFile(t *target, lines, missing, contexts json.RawMessage) error {
	current := map[int]bool{}
	for i, raw := range []json.RawMessage{lines, missing} {
		// The outer JSON decoder already validated the array syntax. Check
		// the budget before growing a slice for a long list of line numbers.
		if len(raw) < 2 || raw[0] != '[' || raw[len(raw)-1] != ']' {
			return errFormat
		}
		content := bytes.TrimSpace(raw[1 : len(raw)-1])
		if len(content) == 0 {
			continue
		}
		for num := range bytes.SplitSeq(content, []byte(",")) {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			n, ok := positive(string(bytes.TrimSpace(num)))
			if _, seen := current[n]; !ok || seen {
				return errFormat
			}
			hit := i == 0
			current[n] = hit
			if err := r.measure(t, position{start: n, end: n}, measurement{hit: hit}); err != nil {
				return err
			}
		}
	}
	if contexts == nil {
		return nil
	}
	return r.object(contexts, func(num string, labels json.RawMessage) error {
		n, ok := positive(num)
		if !ok || num[0] == '0' {
			return errFormat
		}
		dec := json.NewDecoder(bytes.NewReader(labels))
		if token, err := dec.Token(); err != nil || token != json.Delim('[') {
			return errFormat
		}
		// Coverage contexts also include executed lines explicitly excluded
		// from coverage. Require an actual hit here and in this report.
		p := position{start: n, end: n}
		eligible := current[n] && t != nil && t.results[p].hit
		for dec.More() {
			if err := r.ctx.Err(); err != nil {
				return err
			}
			if r.contexts >= maxRecords {
				return errContext
			}
			r.contexts++
			token, err := dec.Token()
			label, ok := token.(string)
			if err != nil || !ok {
				return errFormat
			}
			if !eligible {
				continue
			}
			if test := r.pytestFile(label); test != nil {
				if err := r.attribute(t, test, p); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// pytest-cov can include parameter values in node IDs. Look only for the
// test file before the first "::" and the execution phase at the very end.
// Fixture setup and teardown do not prove the test body exercised the code.
func (r *reader) pytestFile(label string) *target {
	node, run := strings.CutSuffix(label, "|run")
	file, name, ok := strings.Cut(node, "::")
	// Pipes inside parameters are data. An extra separator before the
	// parameters makes the test ID ambiguous (for instance, a static
	// coverage context that looks like the start of another node ID).
	method, _, _ := strings.Cut(name, "[")
	if !run || !ok || method == "" || strings.Contains(method, "|") || !strings.HasSuffix(file, ".py") {
		return nil
	}
	if _, rest, static := strings.Cut(file, "|"); static {
		if strings.Contains(rest, "|") {
			return nil
		}
		file = rest
	}
	return r.testFile(file)
}
