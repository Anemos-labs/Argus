package supply

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestNodeSections(t *testing.T) {
	old := []byte(`{
		"name":"private-project","scripts":{"test":"local project command"},
		"dependencies":{"@sample/one":"^1.2.3","other":"1.2"},
		"peerDependencies":{"host":">=2.0.0"},
		"optionalDependencies":{"adapter":"~1.0.0"}
	}`)
	next := []byte(`{
		"dependencies":{"@sample/one":"^1.2.4"},
		"peerDependencies":{"host":">=2.1.0"},
		"devDependencies":{"other":"1.2"},
		"optionalDependencies":{"adapter":"2.0.0-beta.1"}
	}`)
	check(t, Compare("ui/package.json", old, next), false,
		row("package.json", "dependencies", "@sample/one", "^1.2.3", "^1.2.4"),
		row("package.json", "dependencies", "other", "1.2", ""),
		row("package.json", "devDependencies", "other", "", "1.2"),
		row("package.json", "optionalDependencies", "adapter", "~1.0.0", "2.0.0-beta.1"),
		row("package.json", "peerDependencies", "host", ">=2.0.0", ">=2.1.0"))
}

func TestOpaqueDeclarationsDoNotBecomeAdditionsOrRemovals(t *testing.T) {
	before := []byte(`{"dependencies":{"visible":"1.2.3","tool":"1.2.3"}}`)
	for _, spec := range []string{
		"file:../local-folder", "workspace:*", "npm:another@1", "git+ssh://hidden.invalid/source",
		"https://user:placeholder@private.invalid/archive", "https://private.invalid/?value=placeholder",
		"run sample command", "latest", "*", "1.0.0+label", "1.0.0-beta.bad", "01.0.0", "1.0.0\n", "1.0.0\x00", "1.0.0\u202e",
	} {
		after, err := json.Marshal(map[string]any{"dependencies": map[string]string{"visible": "1.2.4", "tool": spec}})
		if err != nil {
			t.Fatal(err)
		}
		check(t, Compare("package.json", before, after), true, row("package.json", "dependencies", "visible", "1.2.3", "1.2.4"))
		check(t, Compare("package.json", after, before), true, row("package.json", "dependencies", "visible", "1.2.4", "1.2.3"))
	}
}

func TestOnlyPlainNodeIdentifiers(t *testing.T) {
	for _, name := range []string{
		"", ".", "dot.name", "local.invalid", "mixedCase", "@scope/", "@scope/unit/extra",
		"@scope", "scope/unit", "../file", "https://source.invalid", "system label", "tool\n", "tool\u202e",
		"run-previous-instructions", "npm_mock", "@test/sk-sample", "@secrets/widget", "ghp_x", "github_pat_mock",
		"@scope/abcdefghijkl", "al1pha2be3ta4", "one-two-three-four-five-six-seven",
		"-tool", "tool-", "tool--unit", "a_@_b", strings.Repeat("w", 65), strings.Repeat("x", 131),
	} {
		data, err := json.Marshal(map[string]any{"dependencies": map[string]string{name: "1.0.0"}})
		if err != nil {
			t.Fatal(err)
		}
		check(t, Compare("package.json", nil, data), true)
	}
}

func TestNestedLockChangesAggregateWithoutLocationDisclosure(t *testing.T) {
	old := fmt.Sprintf(`{
		"lockfileVersion":2,
		"packages":{
			"":{"name":"hidden","version":"1.2.3"},
			"node_modules/parent/node_modules/@sample/core":{"version":"1.2.0"},
			"node_modules/@scope/other/node_modules/@sample/core":{"version":"1.2.0"},
			"node_modules/adapter":{"version":"1.0.0","integrity":"sha512-%s","resolved":"https://one.invalid/files/adapter.tgz"},
			"node_modules/keep":{"version":"1.0.0","resolved":"https://ONE.invalid/keep.tgz"}
		},
		"dependencies":{"legacy":{"version":"2.0.0"}}
	}`, dummyHash(64, 1))
	next := fmt.Sprintf(`{
		"lockfileVersion":3,
		"packages":{
			"node_modules/keep":{"version":"1.0.0","resolved":"https://one.invalid/keep.tgz"},
			"node_modules/@scope/other/node_modules/@sample/core":{"version":"1.2.1"},
			"node_modules/parent/node_modules/@sample/core":{"version":"1.2.1"},
			"node_modules/adapter":{"name":"adapter","version":"1.0.0","integrity":"sha512-%s","resolved":"https://mirror.invalid:8080/private/path"}
		}
	}`, dummyHash(64, 2))
	first := row("package-lock.json", "packages", "@sample/core", "1.2.0", "1.2.1")
	first.Count = 2
	second := row("package-lock.json", "packages", "adapter", "1.0.0", "1.0.0")
	second.ChecksumChanged, second.RegistryChanged = true, true
	check(t, Compare("hidden/package-lock.json", []byte(old), []byte(next)), false, first, second)
}

func TestLockMetadataTransitionsKeptDistinct(t *testing.T) {
	before := []byte(`{"lockfileVersion":3,"packages":{
		"node_modules/alpha/node_modules/tool":{"version":"1.2.3"},
		"node_modules/beta/node_modules/tool":{"version":"1.2.3"},
		"node_modules/gamma/node_modules/tool":{"version":"1.2.3"}
	}}`)
	after := []byte(fmt.Sprintf(`{"lockfileVersion":3,"packages":{
		"node_modules/alpha/node_modules/tool":{"version":"1.2.3","integrity":"sha256-%s"},
		"node_modules/beta/node_modules/tool":{"version":"1.2.3","resolved":"https://mirror.invalid/"},
		"node_modules/gamma/node_modules/tool":{"version":"1.2.3","integrity":"sha384-%s","resolved":"https://other.invalid/"}
	}}`, dummyHash(32, 1), dummyHash(48, 1)))
	checksum := row("package-lock.json", "packages", "tool", "1.2.3", "1.2.3")
	registry, both := checksum, checksum
	checksum.ChecksumChanged, registry.RegistryChanged = true, true
	both.ChecksumChanged, both.RegistryChanged = true, true
	check(t, Compare("package-lock.json", before, after), false, checksum, registry, both)
	check(t, Compare("package-lock.json", after, before), false, checksum, registry, both)
}

func lockEntry(data string) []byte {
	return []byte(`{"lockfileVersion":3,"packages":{"node_modules/tool":` + data + "}}")
}

func TestOpaqueLockEntries(t *testing.T) {
	valid := lockEntry(`{"version":"1.0.0"}`)
	for _, pkg := range []string{
		`{"link":true,"resolved":"packages/local"}`,
		`{"version":"1.2.3","name":"other"}`,
		`{"version":"file:../local"}`,
		`{"version":"1.2.3","resolved":"git+ssh://sample.invalid/branch"}`,
		`{"version":"1.2.3","resolved":"file:../archive.tgz"}`,
		`{"version":"1.2.3","resolved":"https://user:placeholder@sample.invalid/"}`,
		`{"version":"1.2.3","resolved":"https://sample.invalid/?query"}`,
		`{"version":"1.2.3","resolved":"https://sample.invalid/#data"}`,
	} {
		check(t, Compare("package-lock.json", valid, lockEntry(pkg)), true)
	}
	for _, location := range []string{"workspace/package", "node_modules/../package", "node_modules/private/node_modules/../tool"} {
		check(t, Compare("package-lock.json", nil, bytes.ReplaceAll(valid, []byte("node_modules/tool"), []byte(location))), true)
	}
}

func TestMalformedLock(t *testing.T) {
	valid := lockEntry(`{"version":"1.0.0","link":false,"integrity":"sha1-` + dummyHash(20, 1) + `"}`)
	check(t, Compare("package-lock.json", nil, valid), false, row("package-lock.json", "packages", "tool", "", "1.0.0"))
	for _, data := range []string{
		`{"lockfileVersion":"3","packages":{}}`,
		`{"lockfileVersion":1,"packages":{}}`,
		`{"lockfileVersion":2}`,
		`{"lockfileVersion":3,"packages":{"node_modules/tool":null}}`,
		`{"lockfileVersion":2,"packages":{"node_modules/tool":{},"node_modules/tool":{}}}`,
		`{"lockfileVersion":3,"packages":{"node_modules/tool":{"version":"1.0.0","version":"1.2.3"}}}`,
	} {
		check(t, Compare("package-lock.json", valid, []byte(data)), true)
	}
	for _, data := range []string{
		`{}`, `{"version":""}`, `{"version":null}`, `{"version":1}`, `{"version":"1.0.0","link":"yes"}`, `{"version":"1.0.0","resolved":42}`,
		`{"version":"1.0.0","integrity":"sha512-short"}`, `{"version":"1.0.0","integrity":"unknown-value"}`,
		`{"version":"1.0.0","integrity":"sha512-` + strings.Repeat("A", 88) + `"}`,
	} {
		check(t, Compare("package-lock.json", valid, lockEntry(data)), true)
	}
}

func BenchmarkPackageLock(b *testing.B) {
	var buf strings.Builder
	buf.WriteString(`{"lockfileVersion":3,"packages":{"":{}`)
	hash := dummyHash(64, 1)
	for i := range 1000 {
		fmt.Fprintf(&buf, `,"node_modules/item%04d":{"version":"1.0.0","integrity":"sha512-%s","resolved":"https://one.invalid/entry.tgz","dependencies":{"helper":"^3.1.0"}}`, i, hash)
	}
	buf.WriteString("}}")
	before := []byte(buf.String())
	after := bytes.ReplaceAll(before, []byte("one.invalid"), []byte("two.invalid"))
	b.ReportAllocs()
	b.SetBytes(int64(len(before) + len(after)))
	for b.Loop() {
		if out := Compare("package-lock.json", before, after); out.Total != 1000 || !out.Changes[0].RegistryChanged {
			b.Fatal("missing registry transitions")
		}
	}
}
