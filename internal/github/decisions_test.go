package github

import (
	"encoding/json"
	"strings"
	"testing"
)

func decisionRoot(i int64) map[string]any {
	r := resolutionRoot(i)
	r["path"], r["line"], r["side"] = "src/pricing.ts", 24, "RIGHT"
	r["body"] = "<!-- argus:discussion:v1:" + strings.Repeat("d", 64) + " -->\n**Low · Incorrect rounding**\n\nOther text that must stay on GitHub"
	return r
}

func TestReviewDecisionsBindOnlyOneResolvedMaintainerReply(t *testing.T) {
	c, f := resolutionClient(t)
	const explanation = "Intentional: Prices always round toward the buyer."
	var rows []any
	var nodes []string
	for i := int64(1); i <= 9; i++ {
		root, reply := decisionRoot(i), resolutionReply(i+10, i, explanation)
		replies := 1
		switch i {
		case 1:
			root["original_commit_id"], root["original_line"] = strings.Repeat("a", 40), 22
			reply["original_commit_id"], reply["original_line"] = strings.Repeat("b", 40), 31
		case 2:
			root["body"] = "High · **Behavior**\n\n**Old amount**\n\nold claim"
		case 4:
			root["performed_via_github_app"] = map[string]int64{"id": 43}
		case 5:
			reply["author_association"] = "CONTRIBUTOR"
		case 6:
			reply["performed_via_github_app"] = map[string]int64{"id": 42}
		case 7:
			reply["body"] = "Fixed: This new input\ncontains multiple lines"
		case 8:
			rows = append(rows, resolutionReply(77, i, "False positive: The discount is explicit."))
			replies++
		case 9:
			reply["body"] = "Intentional: reviewed today"
		}
		rows = append(rows, reply, root)
		nodes = append(nodes, resolutionNode(i, replies, i != 3, i == 2))
	}
	f.load(resolutionListing(t, rows...), nodes...)
	got, err := c.ReviewDecisions(t.Context(), "team/project", 7)
	if err != nil || len(got) != 2 || got[0] != (ReviewDecision{Root: 1, Path: "src/pricing.ts", Line: 24, OriginalCommit: strings.Repeat("a", 40), OriginalLine: 22, Title: "Incorrect rounding", Reply: explanation}) ||
		got[1] != (ReviewDecision{Root: 2, Path: "src/pricing.ts", Outdated: true, Title: "Old amount", Reply: explanation}) {
		t.Fatal(got, err)
	}
	wire, _ := json.Marshal(got)
	if string(wire) != "[{},{}]" {
		t.Fatal("serialized transient input")
	}
	f.load(resolutionListing(t, rows...), nodes...)
	check, err := c.ReviewChecklist(t.Context(), "team/project", 7)
	meta, _ := json.Marshal(check)
	if err != nil || check.Total != 8 || check.Open != 1 || check.MissingReasons != 3 ||
		strings.Contains(string(meta), "pricing") || strings.Contains(string(meta), "Prices") {
		t.Fatal("optional input changed the checklist", check, err)
	}
}

func TestReviewDecisionsOmitIncompleteAndAmbiguousText(t *testing.T) {
	c, f := resolutionClient(t)
	list := resolutionListing(t, decisionRoot(1), resolutionReply(3, 1, "Fixed: added minimum payment validation"), decisionRoot(2))
	f.load(list, resolutionNode(1, 1, true, false), resolutionNode(2, 1, true, false))
	if d, err := c.ReviewDecisions(t.Context(), "team/project", 7); err == nil || len(d) > 0 {
		t.Fatal("retained partial discussions")
	}
	if d, err := c.ReviewDecisions(t.Context(), "team/another", 7); err == nil || len(d) > 0 {
		t.Fatal("read another repository")
	}
	for _, suffix := range []string{" @example", " https://example.invalid", " <tag>", " [link]", " `code`", " \u202e", " \nmore", strings.Repeat("a", 1025)} {
		if decisionReply("Fixed: tests cover empty orders"+suffix) != "" {
			t.Error("accepted non-prose or oversized reply")
		}
	}
}
