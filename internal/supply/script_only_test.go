package supply

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
)

func scriptsOnly(before, after []byte) bool {
	only, _ := InspectScripts(before, after)
	return only
}

func TestScriptOnly(t *testing.T) {
	for _, tc := range []struct {
		name, before, after string
		want                bool
	}{
		{"test suite extension",
			`{"private":true,"scripts":{"test":"node --test one.cjs"},"devDependencies":{"runner":"workspace:*"}}`,
			`{"devDependencies": {"runner": "workspace:*"}, "scripts": {"test": "node --test one.cjs two.cjs"}, "private": true}`, true},
		{"add or remove whole block", `{"name":"sample"}`, `{"name":"sample","scripts":{"build":"build"}}`, true},
		{"add or remove lifecycle command", `{"scripts":{"build":"one"}}`, `{"scripts":{"build":"one","postinstall":"two"}}`, true},
		{"nested arrays unchanged", `{"scripts":{},"workspaces":["one","two"]}`, `{"workspaces": [ "one", "two" ],"scripts":{"test:ui":"sample"}}`, true},
		{"command whitespace matters", `{"scripts":{"test":"a b"}}`, `{"scripts":{"test":"a  b"}}`, true},
		{"no edit", `{"scripts":{"test":"one"}}`, `{"scripts":{"test":"one"}}`, false},
		{"format only", `{"scripts":{"a":"one","b":"two"}}`, `{ "scripts": {"b":"two", "a":"\u006fne"} }`, false},
		{"empty block", `{}`, `{"scripts":{}}`, false},
		{"only nested scripts", `{"tool":{"scripts":{"test":"one"}}}`, `{"tool":{"scripts":{"test":"two"}}}`, false},
		{"opaque dependency changed", `{"scripts":{},"dependencies":{"pkg":"file:one"}}`, `{"scripts":{"test":"two"},"dependencies":{"pkg":"file:two"}}`, false},
		{"untracked dependency field changed", `{"scripts":{},"overrides":{"pkg":"1"}}`, `{"scripts":{"test":"two"},"overrides":{"pkg":"2"}}`, false},
		{"unrelated field added", `{"scripts":{"a":"one"}}`, `{"scripts":{"a":"two"},"extra":null}`, false},
		{"array order changed", `{"scripts":{},"files":["a","b"]}`, `{"scripts":{"a":"two"},"files":["b","a"]}`, false},
		{"nested array contents changed", `{"scripts":{},"x":[{"scripts":{"a":"one"}}]}`, `{"scripts":{"a":"two"},"x":[{"scripts":{"a":"two"}}]}`, false},
		{"conditional export precedence", `{"scripts":{},"exports":{"node":"a","default":"b"}}`, `{"scripts":{"a":"two"},"exports":{"default":"b","node":"a"}}`, false},
		{"exact numbers", `{"scripts":{},"x":9007199254740992}`, `{"scripts":{"a":"two"},"x":9007199254740993}`, false},
		{"number spelling", `{"scripts":{},"x":1.0}`, `{"scripts":{"a":"two"},"x":1}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before, after := []byte(tc.before), []byte(tc.after)
			if scriptsOnly(before, after) != tc.want || scriptsOnly(after, before) != tc.want {
				t.Fatalf("expected script-only classification %t in both directions", tc.want)
			}
		})
	}
}

func TestScriptOnlyRejectsAmbiguousManifests(t *testing.T) {
	valid := []byte(`{"scripts":{"test":"new"}}`)
	for i, bad := range [][]byte{
		nil, {}, []byte(" "), []byte("null"), []byte("[]"), []byte(`{"scripts":`),
		[]byte(`{"scripts":{}} {}`), []byte(`{"scripts":null}`), []byte(`{"scripts":[]}`),
		[]byte(`{"scripts":"run"}`), []byte(`{"scripts":{"test":null}}`),
		[]byte(`{"scripts":{"test":1}}`), []byte(`{"scripts":{"test":false}}`),
		[]byte(`{"scripts":{"test":[]}}`), []byte(`{"scripts":{"test":{}}}`),
		[]byte(`{"scripts":{"": "old"}}`), []byte(`{"scripts":{"test ":"old"}}`),
		[]byte(`{"scripts":{"test\nname":"old"}}`), []byte(`{"scripts":{"test":"old\u0000"}}`),
		[]byte(`{"scripts":{"test":"old\uD800"}}`),
		[]byte("{\"scripts\":{\"test\":\"\xff\"}}"),
		[]byte(`{"scripts":{},"scripts":{"test":"old"}}`),
		[]byte(`{"scripts":{},"\u0073cripts":{"test":"old"}}`),
		[]byte(`{"scripts":{"test":"old","te\u0073t":"other"}}`),
	} {
		if scriptsOnly(bad, valid) || scriptsOnly(valid, bad) {
			t.Errorf("accepted malformed side %d", i)
		}
	}
	// The same malformed or ambiguous metadata is present on both sides.
	// Comparing every non-script value for equality alone cannot reject it.
	for i, metadata := range []string{
		`"Scripts":{}`, `" scripts ":{}`, `"name":[]`, `"version":42`, `"private":"true"`,
		`"dependencies":null`, `"peerDependencies":[]`, `"devDependencies":{"pkg":false}`,
		`"name":"x","name":"x"`, `"meta":{"x":1,"\u0078":1}`, `"files":[{"a":null,"a":null}]`,
		`"deep":` + strings.Repeat("[", 33) + "0" + strings.Repeat("]", 33),
	} {
		before := []byte(`{` + metadata + `,"scripts":{"test":"old"}}`)
		after := bytes.Replace(before, []byte("old"), []byte("new"), 1)
		if scriptsOnly(before, after) {
			t.Errorf("accepted invalid shared metadata %d", i)
		}
	}
}

func TestScriptOnlyBounds(t *testing.T) {
	before := []byte(`{"scripts":{"test":"old"}}`)
	after := []byte(`{"scripts":{"test":"new"}}`)
	full := append(before, bytes.Repeat([]byte(" "), MaxInputBytes-len(before))...)
	if !scriptsOnly(full, after) {
		t.Fatal("rejected a complete manifest at the byte limit")
	}
	large := append(full, ' ')
	if scriptsOnly(large, after) || scriptsOnly(after, large) {
		t.Fatal("accepted an oversized manifest")
	}
	var scripts strings.Builder
	scripts.WriteString(`{"scripts":{`)
	for i := range maxRecords + 1 {
		if i > 0 {
			scripts.WriteByte(',')
		}
		fmt.Fprintf(&scripts, `"cmd%d":"x"`, i)
	}
	scripts.WriteString("}}")
	if scripts.Len() > MaxInputBytes || scriptsOnly(before, []byte(scripts.String())) {
		t.Fatal("failed to enforce the independent script count limit")
	}
}
