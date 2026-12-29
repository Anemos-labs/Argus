package supply

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestPythonPaths(t *testing.T) {
	for _, tc := range []struct{ path, file, section string }{
		{"requirements.txt", "requirements.txt", "requirements"},
		{"python/requirements-dev.TXT", "requirements.txt", "requirements"},
		{"requirements.test.in", "requirements.in", "requirements"},
		{"tests/requirements_ci.pip", "requirements.pip", "requirements"},
		{"test-requirements.txt", "requirements.txt", "requirements"},
		{"dev_requirements.in", "requirements.in", "requirements"},
		{"Requirements/teams/alpha.pip", "requirements.pip", "requirements"},
		{"python/constraints/windows.in", "constraints.in", "constraints"},
		{"ci/CONSTRAINTS-CI.txt", "constraints.txt", "constraints"},
		{"constraints.pip", "constraints.pip", "constraints"},
	} {
		if !Supported(tc.path) {
			t.Errorf("missing format for %q", tc.path)
		}
		check(t, Compare(tc.path, nil, []byte("Demo_Pkg == 1.2")), false,
			row(tc.file, tc.section, "demo-pkg", "", "1.2"))
	}
	for _, name := range []string{"metadata.txt", "requirementsNotes.txt", "requirements.md",
		"requirements/README.md", "reqs/sample.txt", "unrelated-constraints.txt",
		"requirements.txt.bak", "requirements/../local.txt", "./constraints.txt", "constraints\\test.pip",
		"requirements/.env", "requirements/ secret.txt", "requirements/secret\u202e.txt"} {
		if Supported(name) {
			t.Errorf("unexpected support for %q", name)
		}
	}
}

func pythonRow(pkg, before, after string) Delta {
	return row("requirements.txt", "requirements", pkg, before, after)
}

func TestPythonExactPins(t *testing.T) {
	before := []byte("# Notes for tests ☀\r\n\tDemo_Pkg == 1.2.3\t # previous\r\nold==4\nstable==3.1\n")
	after := []byte(" \nStable==3.1\ndemo-Pkg\t==\t1.3.0rc1\nNew==2.1.0.5")
	check(t, Compare("requirements/dev.txt", before, after), false,
		pythonRow("demo-pkg", "1.2.3", "1.3.0rc1"),
		pythonRow("new", "", "2.1.0.5"), pythonRow("old", "4", ""))
	check(t, Compare("requirements.txt", before, before), false)
	check(t, Compare("requirements.txt", []byte{}, []byte("# no pins\n")), false)
	for _, v := range []string{"1", "2.0", "0.0.1a2", "0.0.1b4", "3.2.post1", "1.2.3.dev0"} {
		buf := []byte("demo==" + v)
		check(t, Compare("requirements.txt", nil, buf), false, pythonRow("demo", "", v))
		check(t, Compare("requirements.txt", buf, nil), false, pythonRow("demo", v, ""))
	}
}

func TestPythonChecksumMetadata(t *testing.T) {
	one := []byte("demo==1.0 --hash=sha256:" + strings.Repeat("aF", 32))
	same := []byte("DEMO == 1.0\t--hash=sha256:" + strings.Repeat("af", 32) + " # note")
	two := []byte("demo==1.0 --hash=sha256:" + strings.Repeat("b", 64))
	plain := []byte("demo==1.0")
	changed := pythonRow("demo", "1.0", "1.0")
	changed.ChecksumChanged = true
	check(t, Compare("requirements.txt", one, same), false)
	check(t, Compare("requirements.txt", one, two), false, changed)
	check(t, Compare("requirements.txt", one, plain), false, changed)
	check(t, Compare("requirements.txt", plain, one), false, changed)
	check(t, Compare("requirements.txt", nil, one), false, pythonRow("demo", "", "1.0"))
	check(t, Compare("requirements.txt", one, nil), false, pythonRow("demo", "1.0", ""))
}

func TestPythonOpaqueNamedDeclarations(t *testing.T) {
	before := []byte("demo-kit==1\nstable==1")
	for _, opaque := range []string{
		"Demo_Kit", "demo-kit~=2", "demo-kit>=1,<4", "demo-kit!=2", "demo-kit===3",
		"demo-kit==3.*", "demo-kit==1!3", "demo-kit==1+build", "demo-kit==01.2", "demo-kit==2beta",
		"Demo_Kit[feature]==2", `demo-kit==2 ; python_version < "3.12"`,
		"demo.kit==2", "demo__kit==2", "demo..Kit==2",
	} {
		t.Run(opaque, func(t *testing.T) {
			after := []byte(opaque + "\nstable==2")
			check(t, Compare("requirements.txt", before, after), true, pythonRow("stable", "1", "2"))
			check(t, Compare("requirements.txt", after, before), true, pythonRow("stable", "2", "1"))
		})
	}
}

func TestPythonUnsupportedSourcesDiscardBothSides(t *testing.T) {
	good := []byte("demo==1\nstable==1")
	hash := "--hash=sha256:" + strings.Repeat("b", 64)
	for _, line := range []string{
		"-r other.txt", "--requirement=other.txt", "-c /tmp/example.txt", "-e .",
		"other==1 -r nested.txt", "other>=2\t-c test.txt", "other==1 demo==2", "demo==", "demo=1",
		"--index-url https://example.invalid/", "--extra-index-url ${INDEX}", "--require-hashes",
		"demo @ https://example.invalid/archive.tgz", "git+https://example.invalid/repo",
		"https://example.invalid/archive.whl", "./demo", "demo-1.2.3.tar.gz",
		"${PACKAGE}==3", "demo==${VERSION}", "demo==1 \\\n    " + hash,
		"# comment \\\nother==2", "demo==1 \\  ", "demo==1 --unknown",
		"demo==1 " + hash + " " + hash, "demo==1 " + hash[:len(hash)-1],
		"demo==1 " + hash + "0", "demo==1 --hash=sha512:" + strings.Repeat("a", 128),
		"demo==1 --hash=sha256:" + strings.Repeat("z", 64), "demo==1" + hash,
		"demo==1#fragment", "# coding: latin-1", "demo==1\rhidden==2",
		"# hidden\u2028demo==1", "# hidden\x00", "demo==1\xff", "\ufeffdemo==1",
		"demo==2\nDEMO==2", "Demo_Pkg==2\ndemo-pkg==2", "demo.pkg==2\ndemo_pkg>=2",
		strings.Repeat("x", 257) + "==1",
	} {
		bad := []byte(line + "\nstable==2")
		check(t, Compare("requirements.txt", good, bad), true)
		check(t, Compare("requirements.txt", bad, good), true)
	}
}

func TestPythonPrivateValuesOmitted(t *testing.T) {
	hash := strings.Repeat("abc1", 16)
	source := []byte("# example.invalid private notes\n" +
		"ghp_sample==1\napi-token==2\nSk_demo==3\nnpm-sample==4\n" +
		"secret==5\nexample.invalid==6\nabcdefghijklmnop==7\n" +
		"demo==2 --hash=sha256:" + hash)
	out := Compare("teams/alpha/requirements-hidden.txt", nil, source)
	check(t, out, true, pythonRow("demo", "", "2"))
	wire, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"example.invalid", "teams", "alpha", "hidden", hash, "secret", "sample"} {
		if bytes.Contains(wire, []byte(private)) {
			t.Fatal("private fixture value in summary")
		}
	}
}

func pythonRecords(n int) []byte {
	var data bytes.Buffer
	for i := n - 1; i >= 0; i-- {
		fmt.Fprintf(&data, "example%04d==1.2.3\n", i)
	}
	return data.Bytes()
}

func TestPythonBounds(t *testing.T) {
	const file = "requirements.txt"
	maxLine := []byte("#" + strings.Repeat("x", 8191))
	check(t, Compare(file, nil, maxLine), false)
	check(t, Compare(file, nil, append(maxLine, 'x')), true)
	full := bytes.Repeat([]byte{'\n'}, MaxInputBytes)
	check(t, Compare(file, nil, full), false)
	check(t, Compare(file, nil, append(full, '\n')), true)
	body := pythonRecords(maxRecords)
	copyOfBody := bytes.Clone(body)
	got := Compare(file, nil, body)
	if !got.Partial || got.Total != maxRecords || len(got.Changes) != MaxChanges || !bytes.Equal(body, copyOfBody) {
		t.Fatal("incorrect clipping or modified input")
	}
	for i, d := range got.Changes {
		if d.Package != fmt.Sprintf("example%04d", i) {
			t.Fatalf("unstable order at %d", i)
		}
	}
	check(t, Compare(file, nil, pythonRecords(maxRecords+1)), true)
}

func BenchmarkPythonCompare(b *testing.B) {
	for _, n := range []int{24, 1000, maxRecords} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			before := pythonRecords(n)
			after := bytes.ReplaceAll(before, []byte("1.2.3"), []byte("1.2.4"))
			b.ReportAllocs()
			b.SetBytes(int64(len(before) + len(after)))
			for b.Loop() {
				if got := Compare("requirements/dev.txt", before, after); got.Total != n {
					b.Fatalf("got %d rows, want %d", got.Total, n)
				}
			}
		})
	}
}

func BenchmarkPythonMixed(b *testing.B) {
	const n = 1000
	var before, after bytes.Buffer
	hashA, hashB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	for i := range n {
		fmt.Fprintf(&before, "Example_Tool%04d==2.0 --hash=sha256:%s\naux%04d==1\n", i, hashA, i)
		fmt.Fprintf(&after, "example-tool%04d==2.0 --hash=sha256:%s\naux%04d==2 ; python_version < '4'\n", i, hashB, i)
	}
	b.ReportAllocs()
	b.SetBytes(int64(before.Len() + after.Len()))
	for b.Loop() {
		got := Compare("requirements.txt", before.Bytes(), after.Bytes())
		if got.Total != n || !got.Partial || len(got.Changes) != MaxChanges || !got.Changes[0].ChecksumChanged {
			b.Fatal("expected one checksum change per matched pin and no rows for markers")
		}
	}
}
