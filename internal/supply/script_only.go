package supply

import (
	"bytes"
	"encoding/json"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// ScriptOnly reports whether two complete versions of an existing package.json
// differ only in top-level npm scripts.
func ScriptOnly(before, after []byte) bool {
	only, _ := InspectScripts(before, after)
	return only
}

// InspectScripts compares both complete manifests. For a script-only
// change it also identifies any strict removal of literal Node test inputs.
// The caller must confirm each file deletion in the same Git comparison.
func InspectScripts(before, after []byte) (only bool, removed []string) {
	if len(before) == 0 || len(after) == 0 || len(before) > MaxInputBytes || len(after) > MaxInputBytes || bytes.Equal(before, after) {
		return false, nil
	}
	old, ok := scriptManifest(before)
	if !ok {
		return false, nil
	}
	next, ok := scriptManifest(after)
	if !ok || maps.Equal(old.commands, next.commands) ||
		!maps.EqualFunc(old.fields, next.fields, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) }) {
		return false, nil
	}
	return true, removedTestPaths(old.commands, next.commands)
}

func removedTestPaths(old, next map[string]string) []string {
	if len(old) != len(next) || old["test"] == next["test"] {
		return nil
	}
	for name, command := range old {
		if name == "test" {
			continue
		}
		switch strings.ToLower(name) {
		case "test", "pretest", "posttest":
			return nil
		}
		if current, exists := next[name]; !exists || current != command {
			return nil
		}
	}
	oldOption, original := nodeTestList(old["test"])
	newOption, remaining := nodeTestList(next["test"])
	if oldOption != newOption || len(remaining) == 0 || len(remaining) >= len(original) {
		return nil
	}
	removed := make([]string, 0, len(original)-len(remaining))
	kept := 0
	for _, file := range original {
		if kept < len(remaining) && file == remaining[kept] {
			kept++
		} else {
			removed = append(removed, strings.Clone(file))
		}
	}
	if kept != len(remaining) {
		return nil
	}
	return removed
}

var nodeTestPart = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]*(?:\.[A-Za-z0-9_-]+)*$`)

// Split on a single ASCII space. Empty arguments, quoting, substitutions,
// globs and additional options all fall outside this literal grammar.
func nodeTestList(command string) (string, []string) {
	args, ok := strings.CutPrefix(command, "node --test ")
	if !ok {
		return "", nil
	}
	var concurrency string
	if tail, found := strings.CutPrefix(args, "--test-concurrency="); found {
		concurrency, args, ok = strings.Cut(tail, " ")
		if !ok || concurrency == "" || concurrency[0] == '0' {
			return "", nil
		}
		if _, err := strconv.ParseUint(concurrency, 10, 53); err != nil {
			return "", nil
		}
	}
	files := strings.Split(args, " ")
	if len(files) > maxRecords {
		return "", nil
	}
	seen := make(map[string]bool, len(files))
	for _, file := range files {
		if len(file) > 4096 || !(strings.HasSuffix(file, ".js") || strings.HasSuffix(file, ".cjs") || strings.HasSuffix(file, ".mjs")) {
			return "", nil
		}
		for part := range strings.SplitSeq(file, "/") {
			if len(part) > 255 || !nodeTestPart.MatchString(part) {
				return "", nil
			}
		}
		key := strings.ToLower(file)
		if seen[key] {
			return "", nil
		}
		seen[key] = true
	}
	return concurrency, files
}

type manifestScripts struct {
	fields   map[string]json.RawMessage
	commands map[string]string
}

func scriptManifest(data []byte) (manifestScripts, bool) {
	// The shared parser validates UTF-8, nesting, decoded key uniqueness
	// (including objects in arrays) and dependency declaration types.
	if _, ok := parse("package.json", data); !ok {
		return manifestScripts{}, false
	}
	// The dependency snapshot omits arrays and opaque specifications. Retain
	// complete values, including number spellings and the order of conditional
	// exports. Only insignificant JSON whitespace is removed from these values.
	var compact bytes.Buffer
	var out manifestScripts
	if json.Compact(&compact, data) != nil || json.Unmarshal(compact.Bytes(), &out.fields) != nil {
		return manifestScripts{}, false
	}
	for key, value := range out.fields {
		if key != "scripts" && strings.EqualFold(strings.TrimSpace(key), "scripts") {
			return manifestScripts{}, false
		}
		switch key {
		case "name", "version":
			if value[0] != '"' {
				return manifestScripts{}, false
			}
		case "private":
			if value[0] != 't' && value[0] != 'f' {
				return manifestScripts{}, false
			}
		}
	}
	raw, exists := out.fields["scripts"]
	if !exists {
		return out, true
	}
	delete(out.fields, "scripts")
	// A pointer distinguishes null from a string, including an empty command.
	var scripts map[string]*string
	if json.Unmarshal(raw, &scripts) != nil || scripts == nil || len(scripts) > maxRecords {
		return manifestScripts{}, false
	}
	out.commands = make(map[string]string, len(scripts))
	for name, command := range scripts {
		if command == nil || name == "" || strings.TrimSpace(name) != name ||
			strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.ContainsRune(*command, '\x00') {
			return manifestScripts{}, false
		}
		out.commands[name] = *command
	}
	return out, true
}
