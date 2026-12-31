package review

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
	"github.com/anemos-labs/argus/internal/codemap"
)

func changeHistory(t *testing.T, sources map[string]string) (changes.Diff, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	run := supplyGit(t, "git", dir)
	run("init", "-q", "--template=")
	run("commit", "-q", "--allow-empty", "-m", "Start")
	base := run("rev-parse", "HEAD")
	for file, body := range sources {
		if err := os.MkdirAll(filepath.Join(dir, filepath.Dir(file)), 0700); err != nil {
			t.Fatal(err)
		}
		pipelineWrite(t, filepath.Join(dir, file), body, 0600)
		run("add", "--", file)
	}
	run("commit", "-qm", "Add source")
	head := run("rev-parse", "HEAD")
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil || !d.InventoryComplete || len(d.Pieces) != len(sources) {
		t.Fatal("missing Git evidence", err)
	}
	return d, dir, base, head
}

func TestSourceScreenClassifiesAStatementNotAFile(t *testing.T) {
	for _, key := range []string{"cookie", "apiKey", "password", "token", "secret", "accessKey"} {
		for _, tc := range []struct {
			file, statement string
			want            bool
		}{
			{"view.ts", "let %s: string;", true},
			{"view.tsx", "var %s : unknown;", true},
			{"view.mts", "let %s: boolean;", true},
			{"view.js", "let %s: string;", false},
			{"view.json", "%s: string;", false},
			{"view.go", "opts.%s = nil", true},
			{"view.go", "opts.%[1]s = response.%[1]s", true},
			{"view.ts", "const %[1]s = response.%[1]s;", true},
			{"view.ts", "%[1]s = (await session(server.id, (await make(account(), { role: 'member' })).id)).%[1]s;", true},
			{"view.ts", "%[1]s = read().%[1]s;", true},
			{"view.ts", "%s = null;", true},
			{"view.ts", "%s = undefined;", true},
			{"view.ts", "let %s: string = 'synthetic';", false},
			{"view.ts", "let %s: string; doMore();", false},
			{"view.ts", "%s = arbitrary;", false},
			{"view.ts", "%s = response.other;", false},
			{"view.ts", "%[1]s = 'data'.%[1]s;", false},
			{"view.ts", "%[1]s = helper('value').%[1]s;", false},
			{"view.ts", "%[1]s = helper({role:'custom'}).%[1]s;", false},
			{"view.ts", "%[1]s = helper({role:'guest', extra:'sample'}).%[1]s;", false},
			{"view.ts", "%[1]s = helper(/* sample */).%[1]s;", false},
			{"view.ts", "%[1]s = read(value=extra).%[1]s;", false},
			{"view.ts", "%[1]s = read(`sample`).%[1]s;", false},
			{"view.ts", "%[1]s = read(().%[1]s;", false},
			{"view.ts", "%[1]s = load().%[1]s; // annotation", false},
			{"view.ts", "%s = 012345;", false},
			{"view.js", "%s = 'abc';", false},
			{"view.go", "opts.%s = \"abc\"", false},
			{"sample.test.ts", "%s = \"example\";", false},
			{"doc.md", "let %s: string;", false},
		} {
			source := fmt.Sprintf(tc.statement, key)
			if got := referenceStatement(tc.file, source); got != tc.want || !sensitive.MatchString(source) {
				t.Errorf("unexpected classification for %q in %s", source, tc.file)
			}
		}
	}
}

func TestSourceScreenPreservesOriginalEvidenceAcrossPasses(t *testing.T) {
	files := map[string]string{}
	for i, key := range []string{"cookie", "token", "apiKey"} {
		files[fmt.Sprintf("view%d.test.ts", i)] = fmt.Sprintf(
			"let %[1]s: string;\nasync function read() {\n  %[1]s = (await get(session(), (await create(user(), {role: \"guest\"})).id)).%[1]s;\n}\n", key)
	}
	files["other.ts"] = "export const value = 42;\n"
	d, dir, base, head := changeHistory(t, files)
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 1 || c.Paths != 4 || c.Excluded != 0 || c.ContextTrimmed != 0 {
		t.Fatal("legitimate sources omitted", c)
	}
	joined := passes[0]
	if !sensitive.MatchString(joined.Context) {
		t.Fatal("prose filter must remain strict")
	}
	cfg := Config{Restricted: true, FileOnly: true}
	text, err := cfg.buildEvidence(t.Context(), dir, base, head, joined, &Outcome{Base: base, Head: head, Restricted: true})
	if err != nil || !strings.Contains(text, joined.Context) {
		t.Fatal("prompt did not preserve the complete change", err)
	}
	for _, part := range joined.Pieces {
		if blocked, _ := screenChange(part); blocked || !strings.Contains(joined.Context, part.Context) {
			t.Fatal("regrouped file lost admission")
		}
	}
	for _, mutate := range []func(*changes.Diff){
		func(d *changes.Diff) { d.InventoryComplete = false },
		func(d *changes.Diff) { d.Context = strings.Replace(d.Context, "+1|let", "+7|let", 1) },
		func(d *changes.Diff) { d.Context = strings.Replace(d.Context, "+1|let", "-1|let", 1) },
		func(d *changes.Diff) { d.Context = strings.Replace(d.Context, "+1|let", "+1|var", 1) },
		func(d *changes.Diff) { d.Context = strings.Replace(d.Context, "+++ b/view0", "+++ b/moved", 1) },
		func(d *changes.Diff) { d.Context += fmt.Sprintf("+1|%s = 'synthetic';\n", "cookie") },
	} {
		test := joined
		mutate(&test)
		if blocked, _ := screenChange(test); !blocked {
			t.Fatal("accepted unbound change")
		}
	}
}

func TestSourceScreenKeepsAmbiguousChangesPrivate(t *testing.T) {
	key := "password"
	declaration := fmt.Sprintf("let %s: string;\n", key)
	literal := fmt.Sprintf("%s = 'synthetic-input';\n", key)
	extra := fmt.Sprintf("%[1]s = helper().%[1]s; %[1]s = 'synthetic-input';\n", key)
	d, _, _, _ := changeHistory(t, map[string]string{
		"ok.ts":           declaration,
		"literal.test.ts": declaration + literal,
		"extra.ts":        declaration + extra,
		"notes.md":        declaration,
		"split.ts":        declaration + strings.Repeat("export const singleton = 1;\n", 950) + literal,
		"prefix.ts":       declaration + "// gh" + "p_" + "syntheticOnly\n",
	})
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 3 || len(passes[0].Files) != 1 || passes[0].Files[0].Path != "ok.ts" || c.Paths != 6 || c.Excluded != 5 || c.Redacted != 1 || c.Withheld != 4 || len(c.Omissions) != 5 {
		t.Fatal("wrong change scope", c)
	}
	for _, p := range passes[1:] {
		if len(p.Files) != 1 || p.Files[0].Path != "split.ts" || !p.OmitExcerpts || !p.Files[0].Redacted ||
			strings.Contains(p.Context, key) || strings.Contains(p.Context, "synthetic") {
			t.Fatal("the private row leaked in the partial review")
		}
	}
	want := map[string]int{"literal.test.ts": 2, "extra.ts": 2, "notes.md": 1, "split.ts": 952, "prefix.ts": 2}
	for _, item := range c.Omissions {
		reason := "withheld"
		if item.Path == "split.ts" {
			reason = "redacted"
		}
		cause := "assignment"
		switch item.Path {
		case "prefix.ts":
			cause = "format"
		case "notes.md":
			cause = "example"
		case "split.ts":
			cause = "rows"
		}
		if line, ok := want[item.Path]; !ok || item.Line != line || item.Reason != reason || item.Cause != cause {
			t.Fatal("wrong local position", item)
		}
	}
	data, err := json.Marshal(c)
	if err != nil || strings.Contains(string(data), key) || strings.Contains(string(data), "synthetic") {
		t.Fatal("coverage should carry only a location")
	}
}

func TestBearerReferencesUseTheSameScreenInPreviewAndReview(t *testing.T) {
	property := func(name, expression string) string {
		return fmt.Sprintf("  headers: { %s: %s },\n", name, expression)
	}
	read := property("Authorization", "'Bearer ' + accessToken")
	inline := fmt.Sprintf("headers:{%s:\"Bearer \"+auth,}\n", "authorization")
	d, dir, base, head := changeHistory(t, map[string]string{
		"api.ts":        "const request = {\n" + read + "};\n",
		"spec.test.mjs": inline,
		"config.txt":    read,
		"request.go":    inline,
		"demo.ts":       property("Authorization", "'Bearer sample'"),
		"extra.js":      read + property("Authorization", "'Bearer ' + 'synthetic'"),
		"long.ts":       read + "// Bearer " + strings.Repeat("x", 20) + "\n",
	})
	if !sensitive.MatchString(read) || !sensitive.MatchString(inline) {
		t.Fatal("the plain text filter must stay strict")
	}
	cfg := Config{Restricted: true, FileOnly: true}
	for _, budget := range []int{0, batchPathBytes} {
		passes, c := planPasses(d, budget)
		if c.Excluded != 5 || c.Paths != 7 || len(c.Omissions) != 5 || c.ContextTrimmed != 0 || len(passes) == 0 {
			t.Fatal("wrong admission", c)
		}
		var accepted string
		for _, pass := range passes {
			evidence, err := cfg.buildEvidence(t.Context(), dir, base, head, pass, &Outcome{Base: base, Head: head, Restricted: true})
			if err != nil || !strings.Contains(evidence, pass.Context) || strings.Contains(evidence, "synthetic") {
				t.Fatal("invalid evidence", err)
			}
			accepted += pass.Context
		}
		if strings.Count(accepted, read) != 1 || strings.Count(accepted, inline) != 1 {
			t.Fatal("expected both Git-bound expressions exactly once")
		}
	}
	preview := PreviewChange(t.Context(), dir, base, head, PreviewEdits{Diff: d}, codemap.Revisions{}, false)
	if preview.Paths != 7 || preview.Excluded != 5 || len(preview.Omissions) != 5 {
		t.Fatal("local preview disagrees with live admission")
	}
	for _, piece := range d.Pieces {
		if piece.Files[0].Path != "api.ts" {
			continue
		}
		for _, replace := range [][2]string{{"+2|", "-2|"}, {"+2|", " 2|"}, {"accessToken", "token"}, {"+++ b/api.ts", "+++ b/other.ts"}} {
			bad := piece
			bad.Context = strings.Replace(piece.Context, replace[0], replace[1], 1)
			if blocked, _ := screenChange(bad); !blocked {
				t.Fatal("an unbound or removed header must stay private", replace[0])
			}
		}
	}
}

func TestBearerReferenceRequiresAClosedExpression(t *testing.T) {
	for _, expression := range []string{
		"'Bearer key'", "'Bearer ' + 'token'", "'Bearer ' + custom", "'Bearer ' + token123",
		"'Bearer ' + session()", "'Bearer ' + (token)", "'Bearer ' + token + value",
		"'Bearer ' + auth, Other: token", "'Bearer ' + key /* extra */", "'Bearer ' + jwt //",
		"'Bearer ' + key }}, extra: {nested: {key", "'Bearer ' + token\n", "'Basic ' + token",
		"'Bearer\\x20' + key", "'Bearer ' + token; more()", "'Bearer ' + session.id",
		"`Bearer ${token}`", "'Bearer ' + token" + strings.Repeat(" ", 512),
	} {
		source := fmt.Sprintf("headers: { %s: %s },", "Authorization", expression)
		if referenceStatement("module.test.ts", source) || !sensitive.MatchString(source) {
			t.Errorf("unexpected header classification for %q", expression)
		}
	}
}
