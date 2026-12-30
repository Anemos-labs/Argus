package review

import (
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/webhook"
)

func summaryExample() (webhook.Job, Outcome, Finding) {
	j := webhook.Job{Installation: 7, RepositoryID: 45, Repo: "demo/shop", Number: 14}
	out := Outcome{Head: strings.Repeat("a", 40), Base: strings.Repeat("b", 40), BaseRef: "main"}
	f := Finding{
		Category: "behavior", Title: "Unintended spacing", Severity: "medium",
		Claim: "The printed label changes.", Confirms: 2, Status: "confirmed",
		Anchor: &Cite{File: "label.go", Line: 5, Quote: `return "a  b"`},
	}
	return j, out, f
}

func TestSummaryAnchorExactAndIndependentOfPublishing(t *testing.T) {
	j, out, f := summaryExample()
	body := Comment(j.Repo, out.Head, "argus", f)
	out.recordSummaries(j, []Finding{f}, 0)
	key := out.Findings[0].AnchorKey
	if b, err := hex.DecodeString(key); err != nil || len(b) != 16 || !out.SummaryComplete {
		t.Fatal("missing complete private anchor key")
	}
	if strings.Contains(body, key) || Comment(j.Repo, out.Head, "argus", f) != body || !Posted([]string{body})[Fingerprint(f)] {
		t.Fatal("local comparison changed the GitHub marker or body")
	}
	raw, err := json.Marshal(out)
	var copy Outcome
	if err != nil || strings.Contains(string(raw), "a  b") || json.Unmarshal(raw, &copy) != nil || !reflect.DeepEqual(out, copy) {
		t.Fatal("catalog must preserve the key and omit raw source")
	}
	next := f
	next.Anchor = &Cite{File: f.Anchor.File, Line: 20, Quote: f.Anchor.Quote}
	next.Title, next.Claim, next.Severity = "New wording", "Updated explanation", "high"
	out.Head = strings.Repeat("c", 40)
	if summaryAnchor(j, &out, next) != key {
		t.Fatal("line movement, wording, severity or a fresh head changed the anchor")
	}
	next.occurrence = 1
	if summaryAnchor(j, &out, next) != key || Fingerprint(next) == Fingerprint(f) {
		t.Fatal("source-order ordinals must affect only GitHub de-duplication")
	}
	next.occurrence = 0
	next.Anchor.Quote = `return "a b"`
	if summaryAnchor(j, &out, next) == key || Fingerprint(next) != Fingerprint(f) {
		t.Fatal("comparison must retain exact whitespace even within a string literal")
	}
}

func TestSummaryAnchorScopes(t *testing.T) {
	j, out, f := summaryExample()
	key := summaryAnchor(j, &out, f)
	for name, change := range map[string]func(*webhook.Job, *Outcome, *Finding){
		"installation": func(j *webhook.Job, _ *Outcome, _ *Finding) { j.Installation++ },
		"repository":   func(j *webhook.Job, _ *Outcome, _ *Finding) { j.RepositoryID++ },
		"rename":       func(j *webhook.Job, _ *Outcome, _ *Finding) { j.Repo = "demo/store" },
		"pull":         func(j *webhook.Job, _ *Outcome, _ *Finding) { j.Number++ },
		"restricted":   func(_ *webhook.Job, o *Outcome, _ *Finding) { o.Restricted = true },
		"base":         func(_ *webhook.Job, o *Outcome, _ *Finding) { o.Base = strings.Repeat("c", 40) },
		"branch":       func(_ *webhook.Job, o *Outcome, _ *Finding) { o.BaseRef = "Main" },
		"category":     func(_ *webhook.Job, _ *Outcome, f *Finding) { f.Category = "format" },
		"path":         func(_ *webhook.Job, _ *Outcome, f *Finding) { f.Anchor.File = "Label.go" },
		"indent":       func(_ *webhook.Job, _ *Outcome, f *Finding) { f.Anchor.Quote = "\t" + f.Anchor.Quote },
	} {
		t.Run(name, func(t *testing.T) {
			j, out, f := summaryExample()
			change(&j, &out, &f)
			if summaryAnchor(j, &out, f) == key {
				t.Fatal("scope or code change reused a private anchor")
			}
		})
	}
}

func TestSummaryAnchorDeletionSurvivor(t *testing.T) {
	// Different deletions can cite exactly the same surviving line. The
	// comparison may label only the source anchor as identical.
	j, old, f := summaryExample()
	f.Anchor.Quote = "return labels"
	f.Claim = "The deletion removed sorting."
	old.recordSummaries(j, []Finding{f}, 0)
	_, now, _ := summaryExample()
	now.Head = strings.Repeat("c", 40)
	f.Claim = "The deletion removed trimming."
	now.recordSummaries(j, []Finding{f}, 0)
	if !old.SummaryComplete || !now.SummaryComplete || old.Findings[0].AnchorKey != now.Findings[0].AnchorKey {
		t.Fatal("claim wording affected the identity of a surviving code anchor")
	}
}

func TestSummaryBoundsAndOptOut(t *testing.T) {
	for _, n := range []int{0, MaxFindingSummaries, MaxFindingSummaries + 1} {
		j, out, f := summaryExample()
		items := make([]Finding, n)
		for i := range items {
			at := *f.Anchor
			at.Line += i
			items[i] = f
			items[i].Anchor = &at
		}
		out.recordSummaries(j, items, 0)
		if out.UnsavedFindings != max(0, n-MaxFindingSummaries) || out.Findings == nil || len(out.Findings) != min(n, MaxFindingSummaries) || out.SummaryComplete != (n <= MaxFindingSummaries) {
			t.Fatalf("incorrect completeness or limit for %d findings", n)
		}
		for i, s := range out.Findings {
			if (s.AnchorKey != "") != out.SummaryComplete || s.Line != i+5 {
				t.Fatal("incorrect anchor retention or reordered findings")
			}
		}
	}
	for _, reason := range []string{"withheld", "unresolved", "high", "redacted", "clipped", "missing", "category", "location"} {
		t.Run(reason, func(t *testing.T) {
			j, out, f := summaryExample()
			_, _, ok := summaryExample()
			withheld := 0
			switch reason {
			case "withheld":
				withheld = 1
			case "unresolved":
				out.Unresolved = 1
			case "high":
				out.UnresolvedHigh = 1
			case "redacted":
				f.Anchor.Quote = "token = example"
			case "clipped":
				f.Anchor.File = strings.Repeat("p", 321)
			case "missing":
				f.Anchor.Quote = ""
			case "category":
				f.Category = ""
			case "location":
				f.Anchor.Line = 0
			}
			out.recordSummaries(j, []Finding{ok, f}, withheld)
			if out.SummaryComplete || len(out.Findings) != 2 || out.Findings[0].AnchorKey != "" ||
				out.Findings[1].AnchorKey != "" || len(out.Findings[1].Path) > 320 {
				t.Fatal("incomplete comparison evidence should preserve bounded display summaries only")
			}
		})
	}
}

func TestConcernLocationIsBoundToGitAndLocalOnly(t *testing.T) {
	d, _, _, _ := optionalContextDiff(t, "old();\n", "newCall();\n")
	o := savedReportExample()
	before, _, _, err := GitHubReportBody("o/r", 3, o, "summary")
	if err != nil {
		t.Fatal(err)
	}
	f := Finding{Status: "unproven", Severity: "medium", Confirms: 1, Title: "private idea", Claim: "private claim", Anchor: &Cite{File: "widget.js", Line: 1, Quote: "newCall();"}}
	o.recordConcern(d, f)
	f.Anchor.Quote = "unverified();"
	o.recordConcern(d, f)
	f.Anchor.Quote = "newCall();"
	f.Status = "confirmed"
	o.recordConcern(d, f)
	if len(o.Unconfirmed) != 1 || o.Unconfirmed[0] != (ConcernLocation{Path: "widget.js", Line: 1, Severity: "medium", Confirms: 1}) {
		t.Fatal("unverified location stored or lost")
	}
	o.Unconfirmed[0].Evidence = &ConcernEvidence{Required: 3, Opposite: 1, Kind: "policy"}
	o.CheckDecision = &CheckDecision{Mode: "high", Reason: "passed"}
	after, _, _, err := GitHubReportBody("o/r", 3, o, "summary")
	if err != nil || before != after {
		t.Fatal("local concern metadata changed public output")
	}
}

func TestConcernEvidenceCountsOneResponsePerWorker(t *testing.T) {
	h, d, _ := evidenceHistory(t)
	a := observation{Path: "quota.py", Line: 2, Severity: "high", Category: "private-kind",
		Title: "Quota boundary", Claim: "The quota check rejects equal orders.", Fix: "Private advice."}
	reversed, other, differentFile, differentLine := a, a, a, a
	reversed.Claim = "The quota check accepts equal orders."
	other.Title, other.Claim = "Empty account", "A new account starts empty."
	differentFile.Path, differentLine.Line = "dates.go", 3
	answers := map[string]string{
		"main": testNominations(t, a),
		"r1":   testNominations(t, other, reversed, a, a),
		"r2":   testNominations(t, other, reversed, reversed),
		"r3":   testNominations(t, other, other),
		"r4":   testNominations(t, differentLine, differentFile),
		"r5":   testNominations(t),
	}
	for _, depth := range []string{"standard", "deep"} {
		report, err := assemble(Config{Team: 5, Depth: depth}, h.fork, h.head, d, answers)
		if err != nil {
			t.Fatal(err)
		}
		var combined Report
		combined.appendPass(report)
		var out Outcome
		for _, f := range combined.Unproven() {
			out.recordConcern(d, f)
		}
		required := 2
		if depth == "deep" {
			required = 3
		}
		if len(out.Unconfirmed) != 1 || out.Unconfirmed[0].Confirms != 1 || out.Unconfirmed[0].Evidence == nil ||
			*out.Unconfirmed[0].Evidence != (ConcernEvidence{Required: required, Opposite: 1, Different: 1}) {
			t.Fatalf("wrong %s evidence: %+v", depth, out.Unconfirmed)
		}
		body, err := json.Marshal(out.Unconfirmed)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{a.Category, a.Title, a.Claim, a.Fix, reversed.Claim, other.Title, other.Claim, "return items", "r1"} {
			if strings.Contains(string(body), text) {
				t.Fatal("saved an unconfirmed suggestion, code or reviewer ID")
			}
		}
	}
}

func TestConcernCapDoesNotHideLateStrictBlocker(t *testing.T) {
	d, _, _, _ := optionalContextDiff(t, "old();\n", "newCall();\n")
	low := Finding{Status: "unproven", Severity: "low", Confirms: 1,
		Anchor: &Cite{File: "widget.js", Line: 1, Quote: "newCall();"}}
	var report Report
	for range MaxFindingSummaries {
		report.Findings = append(report.Findings, low)
	}
	high, withheld, critical := low, low, low
	high.Severity, withheld.Severity, critical.Severity = "high", "high", "critical"
	withheld.Anchor = &Cite{File: "widget.js", Line: 1, Quote: "unverified();"}
	report.Findings = append(report.Findings, high, withheld, critical)
	report.Counts.Unproven = len(report.Findings)
	out := Outcome{Status: "completed"}
	out.recordConcerns(d, &report)
	if len(out.Unconfirmed) != MaxFindingSummaries || out.Unconfirmed[0].Severity != "critical" ||
		out.Unconfirmed[1].Severity != "high" || out.Unconfirmed[2].Severity != "low" ||
		report.Findings[0].Severity != "low" || out.UnresolvedHigh != 3 || out.Unresolved != len(report.Findings) {
		t.Fatal("lost a blocker, retained a bad quote or changed the original report or counts")
	}
}
