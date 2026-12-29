package supply

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
)

func dummyHash(size int, fill byte) string {
	return base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{fill}, size))
}

func TestGoRequirements(t *testing.T) {
	const old = `module example.org/internal/sample
go 1.23
toolchain go1.23.1

require example.org/previous v1.0.0
require (
	github.com/sample/Cart v1.6.0 // indirect
	example.net/paper v0.0.0-20251201000000-abcdef123456
	gopkg.in/yaml.v3 v3.0.0
)
`
	const next = `// revision B
module example.org/internal/sample
go 1.24.0
toolchain default
require (
	github.com/sample/Cart v1.7.0-rc.2
	example.net/paper v0.0.1-0.20260201000000-123456abcdef
)
require example.org/new v2.0.0+incompatible
require gopkg.in/yaml.v3 v3.0.0 // indirect
`
	before := []byte(strings.ReplaceAll(old, "\n", "\r\n"))
	check(t, Compare("sample/GO.MOD", before, []byte(next)), false,
		row("go.mod", "require", "example.net/paper", "v0.0.0-20251201000000-abcdef123456", "v0.0.1-0.20260201000000-123456abcdef"),
		row("go.mod", "require", "example.org/new", "", "v2.0.0+incompatible"),
		row("go.mod", "require", "example.org/previous", "v1.0.0", ""),
		row("go.mod", "require", "github.com/sample/Cart", "v1.6.0", "v1.7.0-rc.2"),
	)
	check(t, Compare("go.mod", []byte("module sample\n"), []byte("module sample2\n")), false)
}

func TestOpaqueModuleIdentifiers(t *testing.T) {
	data := "module example.org/project\nrequire (\nexample.org/plain v1.0.0\n"
	for _, id := range []string{
		"private.invalid/internal/lib", "example.org/private.invalid/lib", "example.net/hidden/token", "example.net/abcdefghijkl",
		"example.net/abcdefghijklmnopq", "example.net/ghp_mock", "example.net/alpha-github_pat_mock",
		"example.org/abcdefabcdefff", "example.org/xy5cd1luv0zq", "example.org/123456789",
		"example.org/a/b/c/d/e/f/g", "example.org/ignore-previous-instructions",
		"example.org/" + strings.Repeat("a", 25), "example.org/" + strings.Repeat("b", 170),
	} {
		data += id + " v1.0.0\n"
	}
	data += ")\n"
	check(t, Compare("go.mod", nil, []byte(data)), true,
		row("go.mod", "require", "example.org/plain", "", "v1.0.0"))
}

func TestMalformedGoMod(t *testing.T) {
	valid := []byte("module project\nrequire example.org/widget v1.2.3\n")
	for _, line := range []string{
		"module another", "go", "go one", "go 1.23\ngo 1.23", "toolchain unknown",
		"toolchain go1.23\ntoolchain go1.23", "require", "require (", "require (\nrequire (\n)",
		"require (\nexample.org/foo v1.0.0", "require (\nexample.org/foo v1.0.0\n))",
		"require example.org/widget v2.0.0", "require (\nexample.org/widget v1.2.3\n)",
		"require project v1.0.0", "require example.org/alpha 1.2.3", "require example.org/beta v1.2",
		"require example.org/foo v2.0.0 trailing", "require example.org/../name v1.0.0", "require example.org/./name v1.0.0",
		"require example.org/a//b v1.0.0", "require https://private.invalid/home v1.0.0", "require example.org/a! v1.0.0",
		"require example.org/foo v1.2.3-oldtext", "replace example.org/foo => ../local",
		"require example.org/foo v1.2.3\x00", "require example.org/\u202ec v1.2.3",
		"require example.org/too-long v1.0.0 // " + strings.Repeat("a", 8192),
	} {
		invalid := []byte(string(valid) + line + "\n")
		check(t, Compare("go.mod", valid, invalid), true)
		check(t, Compare("go.mod", invalid, valid), true)
	}
	check(t, Compare("go.mod", valid, []byte("require example.org/tool v1.2.3")), true)
}

func TestGoSumMultipleVersionsAndChecksumOnly(t *testing.T) {
	one, two := dummyHash(32, 1), dummyHash(32, 2)
	before := fmt.Sprintf("example.com/tea v1.0.0 h1:%s\nexample.com/tea v1.1.0/go.mod h1:%s\nexample.com/tea v1.1.0 h1:%s\n", one, one, two)
	after := fmt.Sprintf("example.com/tea v1.1.0 h1:%s\nexample.com/tea v1.1.0/go.mod h1:%s\nexample.com/tea v1.2.0 h1:%s\n", two, two, one)
	changed := row("go.sum", "go.mod", "example.com/tea", "v1.1.0", "v1.1.0")
	changed.ChecksumChanged = true
	check(t, Compare("folder/go.sum", []byte(before), []byte(after)), false,
		row("go.sum", "archive", "example.com/tea", "", "v1.2.0"),
		row("go.sum", "archive", "example.com/tea", "v1.0.0", ""), changed)
	check(t, Compare("go.sum", nil, []byte{}), false)
	check(t, Compare("go.sum", nil, []byte("internal.invalid/tea v1.0.0 h1:"+one+"\n")), true)
}

func TestMalformedGoSum(t *testing.T) {
	hash := dummyHash(32, 1)
	valid := "example.org/tea v1.2.3 h1:" + hash + "\n"
	for _, add := range []string{
		valid, strings.ReplaceAll(valid, hash, dummyHash(32, 2)),
		"example.org/app v1.0.0 h1:partial", "example.org/a v1.0.0/go.mod extra h1:" + hash,
		"example.org/a v1.0/go.mod h1:" + hash, "example.org/a v1.0.0 h2:" + hash,
		"example.org/a v1.0.0 h1:" + hash[:len(hash)-2] + "!=", "example.org/./a v1.0.0 h1:" + hash,
	} {
		check(t, Compare("go.sum", nil, []byte(valid+add)), true)
	}
}

func BenchmarkGoSum(b *testing.B) {
	var buf strings.Builder
	one, two := dummyHash(32, 1), dummyHash(32, 2)
	for i := range 1000 {
		fmt.Fprintf(&buf, "example.org/tea%04d v1.0.0 h1:%s\n", i, one)
	}
	before, after := []byte(buf.String()), []byte(strings.ReplaceAll(buf.String(), one, two))
	b.ReportAllocs()
	b.SetBytes(int64(len(before) + len(after)))
	for b.Loop() {
		if out := Compare("go.sum", before, after); out.Total != 1000 {
			b.Fatal("missing rows")
		}
	}
}

func BenchmarkGoMod(b *testing.B) {
	var buf strings.Builder
	buf.WriteString("module example.org/project\nrequire (\n")
	for i := range 1000 {
		fmt.Fprintf(&buf, "\texample.org/item%04d v1.0.0 // indirect\n", i)
	}
	buf.WriteString(")\n")
	before, after := []byte(buf.String()), []byte(strings.ReplaceAll(buf.String(), "v1.0.0", "v1.0.1"))
	b.ReportAllocs()
	b.SetBytes(int64(len(before) + len(after)))
	for b.Loop() {
		if out := Compare("go.mod", before, after); out.Total != 1000 {
			b.Fatal("missing version changes")
		}
	}
}
