package supply

import (
	"bytes"
	"encoding/json"
	"maps"
	"strings"
	"unicode"
)

// ScriptOnly reports whether two complete versions of an existing package.json
// differ only in top-level npm scripts. A true result still requires review of
// the build automation. Missing blobs and inconclusive comparisons return false.
func ScriptOnly(before, after []byte) bool {
	if len(before) == 0 || len(after) == 0 || len(before) > MaxInputBytes || len(after) > MaxInputBytes || bytes.Equal(before, after) {
		return false
	}
	old, ok := scriptManifest(before)
	if !ok {
		return false
	}
	next, ok := scriptManifest(after)
	return ok && !maps.Equal(old.commands, next.commands) &&
		maps.EqualFunc(old.fields, next.fields, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) })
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
