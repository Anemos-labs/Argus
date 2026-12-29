// Package benchproof exercises the public codemap and memory APIs together
// across a controlled Git history. Nothing in the generated tree is executed.
package benchproof

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type history struct {
	dir                  string
	old, oldPR           string
	current, pr, control string
}

// Ignore the developer's Git configuration, hooks, credentials and templates.
// Dates and authors are fixed so a given fixture size yields identical commits.
func (h history) git(t testing.TB, args ...string) string {
	t.Helper()
	args = append([]string{"-c", "core.hooksPath=" + os.DevNull, "-c", "protocol.allow=never"}, args...)
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = h.dir
	cmd.Env = []string{
		"GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid",
		"GIT_COMMITTER_NAME=Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid",
		"GIT_AUTHOR_DATE=2026-01-01T00:00:00Z", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
		"LC_ALL=C",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (h history) write(t testing.TB, name, body string) {
	t.Helper()
	path := filepath.Join(h.dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (h history) commit(t testing.TB, subject string) string {
	t.Helper()
	h.git(t, "add", "--all")
	h.git(t, "commit", "-qm", subject)
	return h.git(t, "rev-parse", "HEAD")
}

const (
	gate     = "gate/rule.go"
	scale    = "web/scale.ts"
	limits   = "limits.py"
	oldScale = "export const scale = 10;"
)

// The working tree ends at the latest PR. Each reviewer must read the
// requested commits directly, including when comparing the earlier pair.
func newHistory(t testing.TB, unrelatedPerLanguage int) history {
	t.Helper()
	h := history{dir: t.TempDir()}
	h.git(t, "init", "-q", "--template=", "--initial-branch=main")
	h.write(t, "go.mod", "module example.invalid/board\n\ngo 1.24")
	h.write(t, gate, "package gate\n\nconst Width = 10")
	h.write(t, "panel/panel.go", `package panel
import "example.invalid/board/gate"
const Columns = gate.Width`)
	h.write(t, "report/report.go", `package report
import "example.invalid/board/panel"
const Columns = panel.Columns`)
	h.write(t, scale, oldScale)
	// A type-only edge and a value edge form a valid TS dependency cycle.
	h.write(t, "web/form.ts", `import { scale } from "./scale";
import type { Widget } from "./widget";
export const width = (w: Widget) => scale * w.units;`)
	h.write(t, "web/widget.ts", `import { width } from "./form";
export type Widget = { units: number };
export const pixels = width({ units: 2 });`)
	h.write(t, limits, "WIDTH = 10")
	h.write(t, "export.py", "from limits import WIDTH\nCOLUMNS = WIDTH")
	h.write(t, "batch.py", "from export import COLUMNS\nSIZE = COLUMNS")
	for i := range unrelatedPerLanguage {
		h.write(t, fmt.Sprintf("other/g%d/view.go", i), fmt.Sprintf("package g%d\nconst Width = %d", i, i))
		h.write(t, fmt.Sprintf("other/t%d.ts", i), fmt.Sprintf("export const scale = %d; // isolated", i))
		h.write(t, fmt.Sprintf("other/p%d.py", i), fmt.Sprintf("WIDTH = %d  # isolated", i))
	}
	h.old = h.commit(t, "Initialize three independent rendering pipelines")

	h.git(t, "checkout", "-q", "--detach", h.old)
	h.write(t, gate, "package gate\n\nconst Width = 20")
	h.write(t, scale, "export const scale = 20;")
	h.write(t, limits, "WIDTH = 20")
	h.oldPR = h.commit(t, "First proposal")

	// No review event is delivered for any of the three main commits.
	h.git(t, "checkout", "-q", "main")
	h.write(t, "panel/panel.go", "package panel\n\nconst Columns = 8")
	h.write(t, "preview/page.go", `package preview
import "example.invalid/board/gate"
const Columns = gate.Width`)
	h.commit(t, "Switch to a new Go consumer")
	if err := os.Remove(filepath.Join(h.dir, "export.py")); err != nil {
		t.Fatal(err)
	}
	h.write(t, "batch.py", "from limits import WIDTH\nSIZE = WIDTH")
	h.commit(t, "Inline the Python adapter")
	h.write(t, scale, "export const scale = 15;")
	h.write(t, "web/status.ts", `import { scale } from "./scale";
export const label = String(scale);`)
	h.current = h.commit(t, "Change the UI convention and add its status label")

	h.git(t, "checkout", "-q", "--detach", h.current)
	h.write(t, "other/g0/view.go", "package g0\nconst Width = 42")
	h.write(t, "other/t0.ts", "export const scale = -42; // isolated")
	h.write(t, "other/p0.py", "WIDTH = -42  # isolated")
	h.control = h.commit(t, "Change similarly named but isolated definitions")

	h.git(t, "checkout", "-q", "--detach", h.current)
	h.write(t, gate, "package gate\n\nconst Width = 30")
	h.write(t, scale, oldScale) // Restoring old bytes on a PR cannot validate a stale claim.
	h.write(t, limits, "WIDTH = 30")
	h.pr = h.commit(t, "Second proposal")
	return h
}
