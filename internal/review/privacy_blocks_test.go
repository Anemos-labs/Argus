package review

import (
	"fmt"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/changes"
)

func TestHiddenBlocksNeverReachReviewersOrAnchors(t *testing.T) {
	t.Parallel()
	const marker = "synthetic-boundary"
	const readable = "KeepMeVisible"
	field := "password"
	fence := strings.Repeat("\x60", 3)
	docs := "Introduction\n" + fence + "go\n// " + marker + "\n" + field + " = makeValue(\n   \"data\")\n" + fence + "\n" + readable + "\n"
	src := "package example\n//line nowhere.go:700\n// " + marker + "\nfunc example(){\n   " + field + " := makeValue(\n    \"data\")\n   use(" + field + ")\n}\nfunc " + readable + "() {}\n"
	d, dir, base, head := changeHistory(t, map[string]string{"examples.go": src, "guide.md": docs})
	passes, c := planPasses(d, batchPathBytes)
	if c.Redacted != 2 || c.Withheld != 0 || c.Verified != 0 || len(passes) == 0 {
		t.Fatal("missing partial input", c)
	}
	ctx := t.Context()
	var live reviewContext
	live.scope(d, passes)
	if err := live.open(ctx, dir, head, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, o := range c.Omissions {
		if o.Cause != "blocks" || o.Line != 2 || live.library.Contains(o.Path) {
			t.Fatal("wrong block or still searchable", o)
		}
		if q, ok := d.Quote(o.Path, 3); !ok || !strings.Contains(q, marker) {
			t.Fatal("changed the original source")
		}
	}
	cfg := Config{FileOnly: true, Panel: true, Restricted: true, live: &live}
	count := 0
	for _, p := range passes {
		prompt, err := cfg.buildEvidence(ctx, dir, base, head, p, &Outcome{Head: head, Base: base, Restricted: true})
		if err != nil || !p.OmitExcerpts || strings.Contains(prompt, marker) || strings.Contains(prompt, "makeValue") ||
			strings.Contains(prompt, "nowhere.go") || !strings.Contains(prompt, readable) || !strings.Contains(prompt, "[hidden]") {
			t.Fatal("incorrect masking", err)
		}
		for _, f := range p.Files {
			end := 8
			if f.Path == "guide.md" {
				end = 6
			}
			if !f.Redacted || !f.IsolatedRows || !f.Evidence {
				t.Fatal("invalid partial flags")
			}
			for i := 2; i <= end; i++ {
				if _, ok := p.Quote(f.Path, i); ok {
					t.Fatal("hidden anchor", i)
				}
			}
			if q, ok := p.Quote(f.Path, end+1); !ok || !strings.Contains(q, readable) {
				t.Fatal("lost visible row")
			}
			count++
		}
	}
	if count != 2 {
		t.Fatal(count)
	}
}

func TestHiddenBlocksRequireIntactAddedFile(t *testing.T) {
	t.Parallel()
	start := "# Example\n"
	fence := strings.Repeat("\x60", 3)
	field := "password"
	assignment := field + " = 'hidden-value'\n"
	sample := fence + "py\n" + assignment + fence + "\n"
	dir, base, head := replayHistory(t,
		replaySnapshot{"edited.md": "Guide\n"}, replaySnapshot{
			"edited.md":         "Guide\n" + sample + start,
			"open.md":           start + fence + "\n" + assignment + "rest\n",
			"indented.md":       start + "  " + sample,
			"mixed.md":          start + "~~~js\n" + sample + "~~~\n",
			"unpaired.md":       start + sample + fence,
			"prose.md":          start + sample + assignment,
			"empty.md":          sample,
			"strong.md":         start + sample + "// gh" + "p_" + "syntheticOnly\n",
			"private/hidden.md": start + sample,
			"syntax.go":         field + " = 'bad'\nfunc other() {}\n",
		})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if p, c := planPasses(d, batchPathBytes); len(p) != 0 || c.Withheld != 10 || c.Redacted != 0 {
		t.Fatal("ambiguous block was made visible", c)
	}
}

func TestFencedExampleCrossesSeveralAssignments(t *testing.T) {
	t.Parallel()
	fence := strings.Repeat("\x60", 3)
	field := "password"
	chunk := strings.Repeat("readHiddenInput(12345)\n", 2400)
	d, _, _, _ := changeHistory(t, map[string]string{"guide.md": "Visible header\n" + fence + "py\n" + chunk + field + " = 'example'\n" + chunk + fence + "\nVisible tail\n"})
	pieces := d.Pieces[0].Segments
	if len(pieces) < 4 {
		t.Fatal(len(pieces))
	}
	p, g := screenPieces(d.Pieces[0])
	if g.Reason != "redacted" || g.Cause != "blocks" || len(p) != 2 {
		t.Fatal(len(p), g)
	}
	var text string
	for _, part := range p {
		text += part.Context
		if !part.Files[0].Redacted || !part.OmitExcerpts {
			t.Fatal("incomplete masking")
		}
	}
	if strings.Contains(text, "readHidden") || strings.Contains(text, field) || !strings.Contains(text, "Visible header") || !strings.Contains(text, "Visible tail") {
		t.Fatal("wrong partial content")
	}
	drift := append([]changes.Diff(nil), pieces...)
	drift[0].Context = strings.Replace(drift[0].Context, "Visible header", "fake header", 1)
	for _, test := range [][]changes.Diff{pieces[:len(pieces)-1], pieces[1:], {pieces[0], pieces[0]}, drift} {
		if keep, _ := redactBlocks(test); len(keep) != 0 {
			t.Fatal("accepted incomplete addition")
		}
	}
}

func TestCSharpDefaultValuesStayPrivateOnBothSides(t *testing.T) {
	t.Parallel()
	field := "password"
	declaration := func(value string) string {
		return fmt.Sprintf("public void Use(string example = \"example://local?%s=%s\", int retries = 1)\n", field, value)
	}
	before := declaration("oldSynthetic") + "{ Show(1); }\n"
	after := declaration("newSynthetic") + "{ Show(2); }\n"
	dir, base, head := replayHistory(t, replaySnapshot{"View.cs": before}, replaySnapshot{"View.cs": after})
	d, err := changes.ReadReview(t.Context(), dir, base, head)
	if err != nil {
		t.Fatal(err)
	}
	passes, c := planPasses(d, batchPathBytes)
	if len(passes) != 1 || c.Withheld != 0 || c.Redacted != 1 || strings.Count(passes[0].Context, "[hidden]") != 2 ||
		strings.Contains(passes[0].Context, "Synthetic") || !strings.Contains(passes[0].Context, "Show(2)") {
		t.Fatal("incomplete default masking", c)
	}
	if _, ok := passes[0].Quote("View.cs", 1); ok {
		t.Fatal("hidden default still citable")
	}
	for _, input := range []string{
		"int F(string s = \"example://" + field + "=synthetic\" + next)",
		"int F(string s = @\"example://" + field + "=synthetic\")",
		"int F(string s = \"example://" + field + "=synthetic\", string " + field + " = input)",
		"int F(string s = \"example://" + field + "=synthetic\",",
	} {
		if privateStringDefault(input) {
			t.Fatal("ambiguous parameter")
		}
	}
	for _, state := range []string{"/*", "\"\"\"", "#if EXAMPLE", "@\"", "$\""} {
		for _, original := range []bool{false, true} {
			a, b := before, after
			if original {
				a += state + "\n"
			} else {
				b += state + "\n"
			}
			dir, base, head := replayHistory(t, replaySnapshot{"View.cs": a}, replaySnapshot{"View.cs": b})
			d, err := changes.ReadReview(t.Context(), dir, base, head)
			if err != nil {
				t.Fatal(err)
			}
			if p, c := planPasses(d, batchPathBytes); len(p) != 0 || c.Withheld != 1 {
				t.Fatal("ambiguous blob", c)
			}
		}
	}
}

func TestSeparateGoDeclarationsAreScreenedTogether(t *testing.T) {
	t.Parallel()
	key := "token"
	const tail = "func Readable() int { return 42 }\n"
	first := "func setup() { " + key + " := makeValue(); use(" + key + ") }\n"
	other := "func other() { send(\"example" + "@example.invalid\") }\n"
	source := "package example\n" + first + other + tail
	d, _, _, _ := changeHistory(t, map[string]string{"api.go": source})
	p, g := screenPieces(d.Pieces[0])
	if len(p) != 1 || g.Cause != "blocks" || g.Line != 2 || !strings.Contains(p[0].Context, tail) ||
		strings.Contains(p[0].Context, "makeValue") || strings.Contains(p[0].Context, "example.invalid") {
		t.Fatal("wrong declaration masking", g)
	}
	for _, n := range []int{2, 3} {
		if _, ok := p[0].Quote("api.go", n); ok {
			t.Fatal("hidden part can be cited")
		}
	}
	// Never resume after a comment crosses a declaration boundary.
	comment := "package example\nfunc setup() {} /* " + key + " = hidden\nstill-hidden */\n" + tail
	d, _, _, _ = changeHistory(t, map[string]string{"api.go": comment})
	if keep, _ := redactBlocks(d.Pieces); len(keep) > 0 {
		t.Fatal("unfinished comment")
	}
}
