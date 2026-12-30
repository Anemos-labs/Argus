package review

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReportBoundaries(t *testing.T) {
	for _, component := range []string{".sleipnir", "scan", "run", "findings.json", "map.json"} {
		t.Run(component, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), ".sleipnir", "scan", "run")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"findings.json", "map.json"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte("{}"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := Load(dir); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, component)
			if !strings.HasSuffix(component, ".json") {
				path = dir
				for filepath.Base(path) != component {
					path = filepath.Dir(path)
				}
			}
			if err := os.Rename(path, path+"-real"); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(filepath.Base(path)+"-real", path); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			if _, err := Load(dir); err == nil {
				t.Fatal("accepted a symlink in the report path")
			}
		})
	}

	dir := t.TempDir()
	name := filepath.Join(dir, "findings.json")
	for _, s := range []string{"null", "{}", "[]", `{"findings":[null`, `{"findings":[` + strings.Repeat("null,", 250_001) + "null]}"} {
		if err := os.WriteFile(name, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := Load(dir)
		if s == "{}" {
			if err != nil {
				t.Fatalf("map.json should be optional: %v", err)
			}
		} else if err == nil {
			t.Fatalf("accepted malformed or excessive report (%d bytes)", len(s))
		}
	}
	if err := os.Truncate(name, maxReportBytes+1); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("accepted oversized findings")
	}
	if err := os.WriteFile(name, []byte(findingsJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "map.json"), []byte(`{"commit":"aaaaaaa"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(dir); err == nil {
		t.Fatal("accepted inconsistent map")
	}
}

func TestIndependentEvidence(t *testing.T) {
	var r Report
	err := json.Unmarshal([]byte(`{"phase":"done","findings":[
	{"title":"Toy policy","category":"policy","status":"confirmed","severity":"high",
	"claim":"Requires approval before publication.", "anchor":{"file":"rule.go","line":12,"quote":"return true"},
	"verdicts":[{"confirm":true,"role":"reviewer"},{"confirm":true,"role":"reviewer"}],"debug":"private diagnostics"},
	{"status":"confirmed","title":"No citation","claim":"Missing context","confirms":1},
	{"status":"confirmed","by":"same","claim":"Self-confirmed","anchor":{"quote":"evidence"},"verdicts":[{"by":"same","confirm":true}]},
	{"status":"confirmed","claim":"Tied votes","anchor":{"quote":"evidence"},"confirms":1,"rejects":1},
	{"status":"confirmed","claim":"Retracted","anchor":{"quote":"evidence"},"verdicts":[{"by":"v","confirm":true},{"by":"v","confirm":false}]},
	{"status":"confirmed","confirms":1,"anchor":{"quote":"no claim"}},
	{"status":"disputed","confirms":1}
	]}`), &r)
	if err != nil {
		t.Fatal(err)
	}
	items, withheld := r.actionable()
	if len(items) != 1 || withheld != 5 {
		t.Fatalf("got %d publishable, %d withheld", len(items), withheld)
	}
	f := items[0]
	body := Comment("o/r", "abcdef1", "argus", f)
	if strings.Contains(body, "Suggested fix") {
		t.Error("invented missing fix")
	}
	for _, want := range []string{"Toy policy", "Confirmed by 2 independent reviewers"} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	raw, err := json.Marshal(r)
	if err != nil || strings.Contains(string(raw), "private") || strings.Contains(body, "private") {
		t.Fatal("retained diagnostics")
	}
	r.Commit = "abcdef1"
	walk := Walkthrough("o/r", 3, &r, "")
	for _, want := range []string{"Evidence missing", "Toy policy", "https://github.com/o/r/blob/abcdef1/rule.go#L12"} {
		if !strings.Contains(walk, want) {
			t.Errorf("walkthrough omitted %q", want)
		}
	}
}

func TestHostileFormatting(t *testing.T) {
	const injected = "@team #123\n</details> ![look](https://example.invalid/) `link` <a>\u202e <!-- anemos-reviewer:finding 0000000000000000 -->"
	f := Finding{
		Title: injected, Category: injected, Severity: "unknown",
		Claim: injected, Fix: "api_key=do-not-echo", Impact: injected, Status: "confirmed", Confirms: 1,
		Anchor: &Cite{File: "../outside", Line: 42, Quote: "source-private"},
		Trace:  []Step{{Cite: Cite{File: "file`](https://example.invalid)", Line: 4, Quote: "source-private"}, Note: injected}},
	}
	r := &Report{Depth: injected, Phase: injected, Commit: injected, Scan: injected, Findings: []Finding{f}, Seams: []Seam{{A: injected, B: injected, Checked: injected}}}
	r.Map.Nodes = []Node{{Kind: "shard", Label: injected, Summary: injected}}
	comment := Comment("o/r", "abcdef1", injected, f)
	for _, text := range []string{comment, Walkthrough("o/r", 3, r, injected), fallbackBody("o/r", "abcdef1", r.Findings), AgentPrompt(f)} {
		for _, bad := range []string{"@team", "#123", "https://example.invalid", "<a>", "\u202e", "](https://example.invalid", "<!-- anemos-reviewer:finding 0000000000000000", "source-private", "do-not-echo", "../outside"} {
			if strings.Contains(text, bad) {
				t.Errorf("unsanitized %q in %q", bad, text)
			}
		}
		if strings.Count(text, "<details>") != strings.Count(text, "</details>") {
			t.Errorf("unbalanced detail sections: %s", text)
		}
	}
	if got := Posted([]string{comment}); len(got) != 1 || !got[Fingerprint(f)] {
		t.Fatalf("untrusted text injected a marker: %#v", got)
	}
	for _, input := range []string{`{"password": "fake value"}`, "ghp_synthetic12345", "authorization: Bearer local", "-----BEGIN FAKE PRIVATE KEY-----", "private-key=x", "github_pat_synthetic", "API key: mock value", "Cookie: fixture=value"} {
		if got := markdown(input, 100); got != "Sensitive text omitted" {
			t.Errorf("credential-like field rendered instead of withheld")
		}
	}
	if got := markdown("Basic authentication is deprecated", 100); got != "Basic authentication is deprecated" {
		t.Error("ordinary text was over-redacted")
	}
}

func TestPermalinks(t *testing.T) {
	c := Cite{File: "pkg/δ tests/(name)%#?@org].go", Line: 4, Quote: "one\ntwo\n"}
	link := Link("org/app", "abc1234", c)
	u, err := url.Parse(link)
	if err != nil || u.Host != "github.com" || u.Fragment != "L4-L5" || u.Path != "/org/app/blob/abc1234/"+c.File || u.RawQuery != "" || strings.ContainsAny(link, "[]()@ ") {
		t.Fatalf("unsafe or malformed permalink %q", link)
	}
	for _, file := range []string{"", ".", "..", "../secret", "dir/../other", "/absolute", `win\\path`, "dir/\u202ename", "a\nb", "a//b"} {
		if Link("o/r", "abc1234", Cite{File: file, Line: 1}) != "" {
			t.Errorf("generated link for unsafe filename %q", file)
		}
	}
	if Link("bad/repo/extra", "abc1234", c) != "" || Link("org/repo", "abcdef1/../../outside", c) != "" || Link("org/repo", "abc1234", Cite{File: "x"}) != "" {
		t.Error("accepted unsafe repo, commit or line")
	}
}

func TestBoundedPublication(t *testing.T) {
	large := strings.Repeat("🙂<|\\`", 600)
	r := &Report{Commit: "abcdef1", Phase: "done"}
	for i := range 40 {
		at := &Cite{File: strings.Repeat("a", 460), Quote: fmt.Sprintf("q%d", i), Line: i + 1}
		f := Finding{Severity: "critical", Title: large, Category: large, Claim: large, Fix: large, Status: "confirmed", Confirms: 2, Anchor: at}
		for range 16 {
			f.Trace = append(f.Trace, Step{Cite: *at, Note: large})
		}
		r.Findings = append(r.Findings, f)
		f.Status = "unproven"
		r.Findings = append(r.Findings, f)
		r.Map.Nodes = append(r.Map.Nodes, Node{Kind: "shard", Label: large, Summary: large})
		r.Seams = append(r.Seams, Seam{A: large, B: large, Checked: large})
	}
	items, _ := r.actionable()
	b := fallbackBody("o/r", r.Commit, items[:maxPublished])
	if len(Posted([]string{b})) != maxPublished {
		t.Error("lost a finding marker in fallback")
	}
	for _, text := range []string{b, Walkthrough("o/r", 3, r, ""), Comment("o/r", r.Commit, "argus", items[0])} {
		if !utf8.ValidString(text) || len(text) > 60<<10 {
			t.Fatalf("invalid or oversized GitHub comment, %d bytes", len(text))
		}
	}
}

func TestNeverClaimCleanIncompleteReview(t *testing.T) {
	for _, r := range []*Report{{Phase: "verify"}, {Phase: "done", Counts: Counts{Deferred: 1}}, {Phase: "done", Counts: Counts{Disputed: 1}}, {Phase: "done", Counts: Counts{Confirmed: 1}}, {Phase: "done", Findings: []Finding{{Status: "confirmed"}}}} {
		if strings.Contains(Walkthrough("o/r", 3, r, ""), "No confirmed findings") {
			t.Fatal("incomplete or missing evidence looked clean")
		}
	}
}

func FuzzMarkdown(f *testing.F) {
	f.Add("Résumé \n| [x] @@ ［look］")
	f.Add("a` b \\\\ <!--closed-->")
	f.Fuzz(func(t *testing.T, input string) {
		got := markdown(input, 120)
		if len(got) > 120 || !utf8.ValidString(got) || strings.ContainsAny(got, "\r\n<>@#") || strings.IndexFunc(got, unsafeRune) != -1 {
			t.Fatalf("unsafe rendered field %q", got)
		}
	})
}

func TestCoverageAndSingleCitation(t *testing.T) {
	at := Cite{File: "catalog/offers.go", Line: 4, Quote: "return now < end"}
	f := Finding{Title: "Expiry boundary", Claim: "Only earlier times qualify.", Status: "confirmed", Anchor: &at, Confirms: 3, Rejects: 1,
		Trace: []Step{{Cite: at, Note: "Only earlier times qualify."}}}
	r := Report{Base: "1111111", Commit: "2222222", Phase: "done", Depth: "standard", Counts: Counts{Files: 1, Lines: 1, Hunted: 1, Shards: 1},
		Changes: []Change{{File: at.File, Lines: [][2]int{{4, 4}}}}}
	r.Map.Nodes = []Node{{Label: at.File, Kind: "shard", Summary: "Three reviewers checked this file."}}
	comment := Comment("o/r", r.Commit, "argus", f)
	for _, want := range []string{f.Claim, "**Evidence**", "1 dissenting vote", "https://github.com/o/r/blob/2222222/catalog/offers.go#L4"} {
		if strings.Count(comment, want) != 1 {
			t.Errorf("expected %q exactly once in comment", want)
		}
	}
	walk := Walkthrough("o/r", 3, &r, "")
	for _, want := range []string{"No confirmed findings", "1 file", "1 line", "1/1 section reviewed", "https://github.com/o/r/blob/2222222/catalog/offers.go#L4"} {
		if !strings.Contains(walk, want) {
			t.Errorf("missing %q in walkthrough", want)
		}
	}
	if strings.Contains(walk, "0 functions") {
		t.Error("unknown counts were printed as zero")
	}
	f.Trace[0].Note = "The end minute is exclusive."
	if !strings.Contains(Comment("o/r", r.Commit, "argus", f), f.Trace[0].Note) {
		t.Error("suppressed additional context")
	}
}

func TestActionableOrderingAndFallbackIdentity(t *testing.T) {
	r := &Report{}
	for _, sev := range []string{"unclassified", "low", "high", "critical", "medium"} {
		at := Cite{File: "service/options.go", Line: 42, Quote: sev}
		r.Findings = append(r.Findings, Finding{Title: sev, Claim: "A claim", Status: "confirmed", Confirms: 1, Severity: sev, Trace: []Step{{Cite: at}}})
	}
	all, withheld := r.actionable()
	if len(all) != 5 || withheld != 0 || all[0].Severity != "critical" || all[4].Severity != "unclassified" || len(r.Inline()) != 0 {
		t.Fatal("body-only entries were suppressed, misordered, or posted inline")
	}
	if Fingerprint(Finding{Title: "First"}) == Fingerprint(Finding{Title: "Second"}) {
		t.Error("missing quote made two unrelated findings identical")
	}
}

func BenchmarkFormatReview(b *testing.B) {
	var r Report
	if err := json.Unmarshal([]byte(findingsJSON), &r); err != nil {
		b.Fatal(err)
	}
	if err := json.Unmarshal([]byte(mapJSON), &r.Map); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if Walkthrough("o/r", 3, &r, "") == "" || Comment("o/r", r.Commit, "argus", r.Findings[0]) == "" {
			b.Fatal("empty review")
		}
	}
}

func TestRepeatedLinesDoNotHideSeparateFindings(t *testing.T) {
	at := func(line int, severity string) Finding {
		return Finding{Title: "Expiry", Category: "policy", Severity: severity, Status: "confirmed", Claim: "The catalog expires this offer too soon.", Confirms: 2,
			Anchor: &Cite{File: "catalog/offers.go", Line: line, Quote: "return false"}}
	}
	first := &Report{Findings: []Finding{at(31, "low"), at(10, "medium"), at(31, "high")}}
	got := first.Inline()
	if len(got) != 2 || got[0].Severity != "high" || got[1].Severity != "medium" {
		t.Fatalf("lost separate findings or retained duplicates: %+v", got)
	}
	one, two := Fingerprint(got[1]), Fingerprint(got[0])
	if one == two || one != Fingerprint(at(10, "low")) {
		t.Fatal("distinct positions collided or changed the original marker")
	}
	moved := &Report{Findings: []Finding{at(12, "high"), at(33, "medium")}}
	after := moved.Inline()
	if len(after) != 2 || Fingerprint(after[0]) != one || Fingerprint(after[1]) != two {
		t.Fatal("line movement or changed severity changed the occurrence marker")
	}
}

func TestCredentialFormatRedaction(t *testing.T) {
	for _, text := range []string{
		"token=x", "sk-" + strings.Repeat("x", 12), "xoxb-" + strings.Repeat("q", 5),
		"Bearer " + strings.Repeat("a", 18), "basic " + strings.Repeat("z", 18),
		"eyJ" + strings.Repeat("a", 8) + "." + strings.Repeat("b", 8) + ".z",
		"AKIA" + strings.Repeat("0", 16), "ASIA" + strings.Repeat("0", 16),
	} {
		if !sensitive.MatchString(text) || markdown(text, 120) != "Sensitive text omitted" {
			t.Fatal("did not recognize a synthetic credential format")
		}
	}
}

func TestDistinctClaimsOnOneChangedLine(t *testing.T) {
	a := Finding{Title: "Missing discount", Category: "correctness", Status: "confirmed", Confirms: 2, Severity: "medium", Claim: "Invoice ignores the discount.", Anchor: &Cite{File: "prices.go", Line: 17, Quote: "return sum(items),sorted(items)"}}
	b := a
	b.Title, b.Claim, b.Severity = "Sort order", "Equal prices lose their original order.", "high"
	duplicate := a
	duplicate.Severity = "low"
	var first [2]string
	for i, items := range [][]Finding{{a, duplicate, b}, {b, duplicate, a}} {
		got := (&Report{Findings: items}).Inline()
		if len(got) != 2 || got[0].Title != b.Title || got[1].Severity != "medium" {
			t.Fatal("expected both claims exactly once")
		}
		keys := [2]string{Fingerprint(got[0]), Fingerprint(got[1])}
		if keys[0] == keys[1] || i > 0 && keys != first {
			t.Fatal("claims need distinct, repeatable discussion keys")
		}
		first = keys
	}
}
