package review

import (
	"strings"
	"testing"
)

func TestTypeScriptKeepsIndependentTestsAfterHiddenBlock(t *testing.T) {
	t.Parallel()
	field := "password"
	tick := "\x60"
	marker := "hidden-example"
	expression := tick + "begin\n});\n// " + marker + "\n${f(" + tick + "}" + tick + ", {word: '/*'})}\n" + tick
	block := "  it('hidden', async () => {\n" +
		"    /* }; }}\nfunction hidden() {} */\n" +
		"    const " + field + " = " + expression + ";\n" +
		"    notify(\"\\\" });\"); // }\n  });\n"
	tail := "  it('visible', () => {\n    expect(total).toBe(42);\n  });\n});\n"
	prefix := "describe.sequential('suite', () => {\n"
	d, _, _, _ := changeHistory(t, map[string]string{"whole.ts": prefix + block + tail})
	passed, c := planPasses(d, batchPathBytes)
	if len(passed) != 1 || c.Redacted != 1 || len(c.Omissions) != 1 || c.Omissions[0].Cause != "blocks" || c.Omissions[0].Line != 2 {
		t.Fatal("missing partial review", c)
	}
	part := passed[0]
	rows := strings.Count(block, "\n")
	if strings.Contains(part.Context, marker) || strings.Contains(part.Context, field) ||
		strings.Contains(part.Context, "notify") || !strings.Contains(part.Context, "toBe(42)") ||
		!part.OmitExcerpts || !part.Files[0].IsolatedRows || strings.Count(part.Context, "[hidden]") != rows {
		t.Fatal("test body escaped the block")
	}
	for i := 1; i <= rows+5; i++ {
		if _, ok := part.Quote("whole.ts", i); ok != (i == 1 || i > rows+1) {
			t.Fatalf("incorrect anchor at %d", i)
		}
	}
}

func TestTypeScriptRecoveryRequiresUnambiguousBoundaries(t *testing.T) {
	t.Parallel()
	field := "password"
	line := " const " + field + " = value()\n"
	tail := "export function keep(){ return true; }\n"
	good := "export async function chosen(){\n" + line + "}\n"
	d, _, _, _ := changeHistory(t, map[string]string{
		"good.ts":    good + tail + tail,
		"prefix.ts":  strings.Repeat("visible();\n", 5) + good + tail,
		"mixed.tsx":  good + tail,
		"slash.ts":   good + "const re = /[}]/;\n" + tail,
		"balance.ts": good + "other(];\n" + tail,
		"string.ts":  good + "const a = 'no;\n" + tail,
		"comment.ts": good + "/*\n" + tail,
		"literal.ts": good + "const a = \x60not closed\n" + tail,
		"stack.ts":   good + strings.Repeat("(", 300) + "input" + strings.Repeat(")", 300) + ";\n" + tail,
		"outside.ts": good + line + tail,
		"end.ts":     good + "/*" + tail,
		"guard.ts":   good + "notify('example" + "@example.invalid');\n" + tail,
		"hard.ts":    good + "// gh" + "p_syntheticOnly\n" + tail,
	})
	kept := map[string]string{}
	for _, p := range d.Pieces {
		vis, why := screenPieces(p)
		var body string
		for _, v := range vis {
			body += v.Context
		}
		name := p.Files[0].Path
		if strings.Contains(body, field) {
			t.Fatal(name, "field leaked")
		}
		if strings.Contains(body, "function keep") {
			kept[name] = why.Cause
		}
		if name == "prefix.ts" && why.Cause != "tail" {
			t.Fatal("lost longer prefix")
		}
	}
	if len(kept) != 1 || kept["good.ts"] != "blocks" {
		t.Fatal("wrong set of readable edits", kept)
	}
}

func TestScreeningCausesUseOnlyLocalCodes(t *testing.T) {
	t.Parallel()
	name := "password"
	set := "const " + name + " = 'synthetic';\n"
	d, _, _, _ := changeHistory(t, map[string]string{
		"private/views.ts": set + "other();\n",
		"schema.sql":       set + "other();\n",
		"guide.md":         "Before\n" + set + "after\n",
		"extra.ts":         set + "notify('example" + "@example.invalid');\n",
		"ambiguous.ts":     "let " + name + " =\n",
		"open.go":          name + " :=\n",
	})
	passes, c := planPasses(d, batchPathBytes)
	want := map[string]string{
		"private/views.ts": "private_path", "schema.sql": "file_type", "extra.ts": "additional_match", "guide.md": "example",
		"ambiguous.ts": "boundary", "open.go": "boundary",
	}
	if len(passes) != 0 || c.Withheld != len(want) || len(c.Omissions) != len(want) {
		t.Fatal("unexpected coverage", c)
	}
	for _, m := range c.Omissions {
		if m.Cause != want[m.Path] || m.Line < 1 || m.Reason != "withheld" {
			t.Fatal("reason", m)
		}
	}
}
