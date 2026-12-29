package codemap

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBalancedPromptRolesAndOrder(t *testing.T) {
	r := Report{
		Base: "base", Head: "topic", Paths: []string{"unrelated"},
		ChangedPaths:  []string{"lib", "spec"},
		ImpactedPaths: []string{"app", "app_test"},
		TestPaths:     []string{"spec", "app_test", "other_test"},
		Links: []Link{
			{"lib", "manifest", "module"}, {"app", "lib", "imports"},
			{"app_test", "app", "calls"}, {"app", "app", "calls"},
		},
	}
	const rows = "[1,\"changed\",\"lib\"]\n" +
		"[2,\"changed_test\",\"spec\"]\n" +
		"[3,\"caller\",\"app\"]\n" +
		"[3,1,\"imports\"]\n" +
		"[4,\"caller_test\",\"app_test\"]\n" +
		"[4,3,\"calls\"]\n" +
		"[3,3,\"calls\"]\n" +
		"[5,\"test\",\"other_test\"]\n" +
		"[6,\"file\",\"manifest\"]\n" +
		"[1,6,\"module\"]\n"
	before := r.Context(2048)
	if got := r.BalancedPrompt(768); got != balancedGuide+rows {
		t.Fatalf("unexpected declarations or order %q", got)
	}
	if got := r.BalancedPrompt(math.MaxInt); !strings.HasSuffix(got, rows) {
		t.Fatalf("unexpected output for large budget %q", got)
	}
	if r.Context(2048) != before {
		t.Fatal("experimental serialization mutated the default context")
	}
	for _, head := range []string{"", "base"} {
		base := Report{Base: "base", Head: head, Paths: []string{"solo"}}
		if got := base.BalancedPrompt(768); got != balancedGuide+"[1,\"file\",\"solo\"]\n" {
			t.Fatalf("standalone baseline path missing %q", got)
		}
	}
}

func TestBalancedPromptAtomicLinks(t *testing.T) {
	long := strings.Repeat("<", 100)
	r := Report{
		Base: "base", Head: "topic", ChangedPaths: []string{"key"},
		Links: []Link{
			{"unused", long, "imports"},
			{long, "key", "imports"},
			{"unused", "unused", long},
			{"short", "key", "calls"},
		},
	}
	want := balancedGuide + "[1,\"changed\",\"key\"]\n[2,\"file\",\"short\"]\n[2,1,\"calls\"]\n"
	if got := r.BalancedPrompt(480); got != want {
		t.Fatalf("oversized links left orphan nodes or ID gaps %q", got)
	}
	if got := r.BalancedPrompt(len(want)); got != want {
		t.Fatalf("exact fit rejected %q", got)
	}
	if got := r.BalancedPrompt(len(want) - 1); got != balancedGuide+"[1,\"changed\",\"key\"]\n" {
		t.Fatalf("partial link retained %q", got)
	}
}

func TestBalancedPromptEveryBoundary(t *testing.T) {
	injected := "é/\"\n[8,9,\"calls\"]\r\t\u2028<note>λ"
	r := Report{Base: "base", Head: "topic", ChangedPaths: []string{injected},
		ImpactedPaths: []string{"短.ts"}, Links: []Link{{"短.ts", injected, injected}}, Partial: true}
	for limit := -2; limit <= 1200; limit++ {
		s := r.BalancedPrompt(limit)
		if limit < len(balancedGuide) {
			if s != "" {
				t.Fatalf("%d: undersized header", limit)
			}
			continue
		}
		if len(s) > limit || !strings.HasPrefix(s, balancedGuide) || !strings.HasSuffix(s, "\n") ||
			!utf8.ValidString(s) || strings.ContainsAny(s, "\r\t\u2028<") || s != r.BalancedPrompt(limit) {
			t.Fatalf("%d: invalid framing or nondeterministic output %q", limit, s)
		}
		ids := []string{""}
		found := false
		for line := range strings.Lines(strings.TrimPrefix(s, balancedGuide)) {
			if strings.HasPrefix(line, "Base ") {
				if !strings.HasSuffix(line, "Limited true.\n") {
					t.Fatalf("%d: missing coverage warning", limit)
				}
				continue
			}
			var row []any
			if json.Unmarshal([]byte(line), &row) != nil || len(row) != 3 {
				t.Fatalf("%d: incomplete record %q", limit, line)
			}
			if _, path := row[1].(string); path {
				if row[0] != float64(len(ids)) || row[2] != injected && row[2] != "短.ts" {
					t.Fatalf("%d: wrong declaration %q", limit, line)
				}
				ids = append(ids, row[2].(string))
			} else {
				if found || len(ids) != 3 || row[0] != float64(2) || row[1] != float64(1) ||
					row[2] != injected || ids[1] != injected || ids[2] != "短.ts" {
					t.Fatalf("%d: invalid or extra link %q", limit, line)
				}
				found = true
			}
		}
		if limit >= 512 && !found {
			t.Fatalf("%d: escaped edge missing", limit)
		}
	}
}
