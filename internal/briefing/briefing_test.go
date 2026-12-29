package briefing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// Tests generate an isolated repository. There is no fixture manifest.
type checkout string

func (d checkout) git(t testing.TB, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "core.hooksPath=" + os.DevNull}, args...)...)
	cmd.Dir = string(d)
	cmd.Env = []string{"GIT_ALLOW_PROTOCOL=file", "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=test@example.invalid", "GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=test@example.invalid"}
	b, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("synthetic git %q: %v: %s", args, err, b)
	}
	return strings.TrimSpace(string(b))
}

func (d checkout) put(t testing.TB, name, body string) {
	t.Helper()
	p := filepath.Join(string(d), name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func (d checkout) commit(t testing.TB) string {
	t.Helper()
	d.git(t, "add", "-A")
	d.git(t, "commit", "-qm", "Synthetic snapshot")
	return d.git(t, "rev-parse", "HEAD")
}

func newCheckout(t testing.TB, files map[string]string) checkout {
	t.Helper()
	d := checkout(t.TempDir())
	d.git(t, "init", "--template=", "-q")
	for p, b := range files {
		d.put(t, p, b)
	}
	return d
}

func build(t testing.TB, r Request) Pack {
	t.Helper()
	p, err := Build(t.Context(), r)
	if err != nil {
		t.Fatal(err)
	}
	cap := r.MaxBytes
	if cap == 0 {
		cap = DefaultBytes
	}
	if p.Bytes != len(p.Context) || p.Bytes > cap || !utf8.ValidString(p.Context) ||
		p.Candidates != len(p.Paths)+p.Skipped || p.ReadBytes > maxRead || len(p.Paths) > maxOutputFiles {
		t.Fatalf("invalid context counts: bytes=%d read=%d paths=%d candidates=%d skipped=%d", p.Bytes, p.ReadBytes, len(p.Paths), p.Candidates, p.Skipped)
	}
	if p.Bytes == 0 {
		if len(p.Paths) != 0 {
			t.Fatal("empty context with paths")
		}
		return p
	}
	lines := strings.Split(strings.TrimSuffix(p.Context, "\n"), "\n")
	if len(lines) != len(p.Paths)+1 || !strings.Contains(lines[0], r.Head) {
		t.Fatal("invalid header or record count")
	}
	for i, line := range lines[1:] {
		var item struct {
			Kind, Path, Text string
			Clipped          bool
		}
		if json.Unmarshal([]byte(line), &item) != nil || item.Path != p.Paths[i] || item.Text == "" || item.Kind == "" ||
			item.Clipped && (!p.Truncated || !strings.HasSuffix(item.Text, "\n")) {
			t.Fatalf("invalid record %d", i)
		}
	}
	return p
}

func TestPinnedHeadAndPriority(t *testing.T) {
	d := newCheckout(t, map[string]string{
		"README.md": "Root handbook\n", "src/REQUIREMENTS.md": "Minimum is inclusive.\n",
		"src/README.md": "Local component guide\n", "src/size.py": "MINIMUM = 2\n",
		"src/scale.ts": "export const scale = 3;\n", "tools/README.md": "unrelated guide",
		"test_size.py": "assert minimum(2)\n", "app.go": "package app\n",
	})
	r := Request{Dir: string(d), Head: d.commit(t), Changed: []string{"src/size.py", "src/scale.ts", "src/size.py"}, Mapped: []string{"test_size.py", "app.go", "src/size.py", "app.go"}}
	d.put(t, "src/size.py", "UNCOMMITTED")
	d.put(t, "src/README.md", "UNCOMMITTED")
	t.Setenv("GIT_DIR", t.TempDir())
	t.Setenv("GIT_WORK_TREE", t.TempDir())
	p := build(t, r)
	want := []string{"src/scale.ts", "src/size.py", "src/REQUIREMENTS.md", "src/README.md", "README.md", "test_size.py", "app.go"}
	if !slices.Equal(p.Paths, want) || p.Truncated || !strings.Contains(p.Context, "MINIMUM = 2") ||
		strings.Contains(p.Context, "UNCOMMITTED") || strings.Contains(p.Context, "unrelated guide") {
		t.Fatalf("incorrect selection or ordering: %v", p.Paths)
	}
	r.Changed = []string{"src/scale.ts", "src/size.py"}
	if next := build(t, r); !reflect.DeepEqual(p, next) {
		t.Fatal("ordering or duplicate paths changed context")
	}
	r.Mapped = nil
	if q := build(t, r); !slices.Equal(q.Paths, want[:5]) {
		t.Fatal("inferred extra dependencies without a map")
	}
	encoded, err := json.Marshal(p)
	if err != nil || strings.Contains(string(encoded), "MINIMUM") || strings.Contains(string(encoded), "size.py") {
		t.Fatal("source or paths were serialized into metadata")
	}
	if strings.Contains(fmt.Sprintf("%v %#v", p, p), "MINIMUM") {
		t.Fatal("source was exposed in a formatted log")
	}
}

func TestPinnedCommitSurvivesMovedHeadAndReplacement(t *testing.T) {
	d := newCheckout(t, map[string]string{"amount.py": "MINIMUM = 1\n"})
	r := Request{Dir: string(d), Head: d.commit(t), Changed: []string{"amount.py"}}
	original := build(t, r)
	d.put(t, "amount.py", "MINIMUM = 2\n")
	d.put(t, "README.md", "Changed in later commit.\n")
	next := d.commit(t)
	d.git(t, "replace", r.Head, next)
	if got := build(t, r); !reflect.DeepEqual(got, original) {
		t.Fatal("different checkout HEAD or local Git replacement changed the pinned pack")
	}
	r.Head = next
	if got := build(t, r); !strings.Contains(got.Context, "MINIMUM = 2") || !slices.Contains(got.Paths, "README.md") {
		t.Fatal("explicitly requesting a newer commit did not include its changes")
	}
}

func TestBoundedPlan(t *testing.T) {
	r := Request{}
	for i := range maxInput + 100 {
		r.Changed = append(r.Changed, fmt.Sprintf("lib/%03d/component.py", i))
		r.Mapped = append(r.Mapped, fmt.Sprintf("tests/%03d/caller.py", i))
	}
	files, skipped := plan(r)
	if skipped != len(r.Changed)+len(r.Mapped)-maxChanged-maxMapped {
		t.Fatalf("incorrect number of omitted inputs: %d", skipped)
	}
	if len(files) != maxChanged+maxMapped+(maxDirectories+1)*len(docNames) {
		t.Fatalf("unexpected plan length %d", len(files))
	}
	if files[maxChanged-1].name != r.Changed[maxChanged-1] || files[len(files)-1].name != r.Mapped[maxMapped-1] {
		t.Fatal("unexpected retained paths at the selection limits")
	}
}

func TestSensitiveFilesAreOmitted(t *testing.T) {
	valid := "print('ok')\n"
	bodies := map[string]string{
		"good.py":   valid,
		"case.json": "excluded fixture marker", "labels.py": "excluded fixture marker",
		"fixtures/answer.go": "excluded fixture marker", "private/README.md": "excluded path",
		".config.py": "excluded path", "node_modules/a.ts": "excluded path",
		"hidden.go": "package demo\nvar value = \"github_pat_0123456789\"\n",
		"README.md": strings.Repeat("ordinary text\n", 400) + "api_key: withheld\n",
		"login.py":  "password := 'withheld'\n", "bad.py": "binary\x00data",
		"invalid.py": "invalid \xff", "weird.py": "unstable\u202e",
		"wide.py": strings.Repeat("x", maxBlob+1),
	}
	d := newCheckout(t, bodies)
	if err := os.Symlink("good.py", filepath.Join(string(d), "link.py")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("private", filepath.Join(string(d), "linked")); err != nil {
		t.Fatal(err)
	}
	r := Request{Dir: string(d), Head: d.commit(t), Changed: []string{"link.py", "linked/README.md", "../../outside.go", "*.py", "--option.go", "absent.go"}}
	for name := range bodies {
		r.Changed = append(r.Changed, name)
	}
	p := build(t, r)
	if !p.Truncated || !slices.Equal(p.Paths, []string{"good.py"}) || strings.Contains(p.Context, "withheld") {
		t.Fatalf("unexpected usable paths %v", p.Paths)
	}
	// Denied paths, oversized files and symlink targets must not contribute
	// even to the count of blob bytes inspected.
	var expected int
	for _, name := range []string{"good.py", "hidden.go", "README.md", "login.py", "bad.py", "invalid.py", "weird.py"} {
		expected += len(bodies[name])
	}
	if p.ReadBytes != expected {
		t.Fatalf("read %d bytes, expected %d", p.ReadBytes, expected)
	}
	r.Changed = []string{"fixtures/answer.go", "labels.py", "case.json", ".git/config"}
	r.Mapped = []string{"good.py"}
	if denied := build(t, r); denied.ReadBytes != 0 || denied.Context != "" {
		t.Fatal("denied input triggered a wider read")
	}
}

func TestFilterExamples(t *testing.T) {
	for _, example := range []string{
		"clientSecret = 'dummy'", "authorization: Basic dummy", "document.cookie = 'dummy'",
		"---\n-----BEGIN OPENSSH PRIVATE KEY-----", "a@example.invalid",
		"postgres://name:pass@host/db", "https://192.168.2.1/", "ssh://example.invalid/home/user/test",
		"Bearer 0123456789ABCDEFGH", strings.Repeat("opaque33", 5), "name\rvalue",
	} {
		if safeText([]byte(example)) {
			t.Error("missed a synthetic sensitive pattern")
		}
	}
	for _, example := range []string{"limit = 42\n", "Test\r\n", "def require_consent():\n\treturn True", "κόσμος"} {
		if !safeText([]byte(example)) {
			t.Error("rejected ordinary source text")
		}
	}
}

func TestWholeUTF8LinesAndBudget(t *testing.T) {
	d := newCheckout(t, map[string]string{
		"price.py":  strings.Repeat("# מחיר, café, λ, <remark> and \"quotes\"\n", 350),
		"README.md": "Preserve the minimum.\n",
		"app.py":    "from price import minimum\n",
	})
	r := Request{Dir: string(d), Head: d.commit(t), Changed: []string{"price.py"}, Mapped: []string{"app.py"}}
	for _, n := range []int{MinBytes, MinBytes + 1, 2048, 4095, DefaultBytes, MaxBytes} {
		r.MaxBytes = n
		p := build(t, r)
		if !p.Truncated || !slices.Equal(p.Paths, []string{"price.py", "README.md", "app.py"}) || !strings.Contains(p.Context, "café") {
			t.Fatalf("lost source or context at budget %d: %v", n, p.Paths)
		}
	}
}

func TestInvalidRequestAndCancellation(t *testing.T) {
	d := newCheckout(t, map[string]string{"foo.go": "package foo\n"})
	r := Request{Dir: string(d), Head: d.commit(t), Changed: []string{"foo.go"}}
	for _, head := range []string{"HEAD", "--help", r.Head[:8], strings.Repeat("0", 40), d.git(t, "rev-parse", "HEAD:foo.go")} {
		bad := r
		bad.Head = head
		if p, err := Build(t.Context(), bad); err == nil || p.Context != "" {
			t.Fatal("accepted invalid revision")
		}
	}
	for _, max := range []int{-1, MinBytes - 1, MaxBytes + 1} {
		bad := r
		bad.MaxBytes = max
		if _, err := Build(t.Context(), bad); err == nil {
			t.Fatal("accepted invalid budget")
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Build(ctx, r); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(string(d), link); err != nil {
		t.Fatal(err)
	}
	r.Dir = link
	if _, err := Build(t.Context(), r); err == nil {
		t.Fatal("accepted symlink checkout")
	}
}

func largeRequest(t testing.TB) Request {
	t.Helper()
	d := newCheckout(t, map[string]string{"README.md": "Honor the exact lower bound.\n", "caller.py": "assert minimum(2)\n"})
	r := Request{Dir: string(d), Mapped: []string{"caller.py"}}
	for i := range 500 {
		p := fmt.Sprintf("pkg/unit%03d.py", i)
		r.Changed = append(r.Changed, p)
		d.put(t, p, fmt.Sprintf("MINIMUM = %d\n", i)+strings.Repeat("# A deterministic example.\n", 350))
	}
	r.Head = d.commit(t)
	return r
}

func TestFiveHundredFiles(t *testing.T) {
	p := build(t, largeRequest(t))
	if p.Candidates != 502 || p.Skipped < 500-maxChanged || !p.Truncated ||
		len(p.Paths) < 8 || p.ReadBytes > 100<<10 || !slices.Contains(p.Paths, "README.md") || !slices.Contains(p.Paths, "caller.py") {
		t.Fatalf("large input: %d candidates, %d skipped, %d included", p.Candidates, p.Skipped, len(p.Paths))
	}
}

func TestEscapedRecordsAndLongLines(t *testing.T) {
	d := newCheckout(t, map[string]string{
		"an-example.js":  strings.Repeat("const x = \"<>&<>&<>&<>&\";\n", 75),
		"single-line.ts": strings.Repeat("z", maxBlob),
		"README.md":      "Read the rules here.\n",
	})
	p := build(t, Request{Dir: string(d), Head: d.commit(t), Changed: []string{"an-example.js", "single-line.ts"}, MaxBytes: MinBytes})
	if !slices.Equal(p.Paths, []string{"an-example.js", "README.md"}) || !p.Truncated || p.Skipped != 1 {
		t.Fatalf("lost fitting prefixes or kept an incomplete line: %v", p.Paths)
	}
}
