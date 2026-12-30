package console

import (
	"encoding/json"
	"os"
	"testing"
)

func TestBatchDiagnosticHistory(t *testing.T) {
	p := feedbackProject(1, 2, "example/fixture")
	db := catalog{Version: 1, Projects: []Project{p}}
	for _, status := range []string{"failed", "completed", "legacy"} {
		r := Run{ID: status, ProjectID: p.ID, Number: 1, Repo: p.Repo}
		r.OutputTokens = 120
		if status != "legacy" {
			r.ProviderTurns = 5
			r.Cutoffs = 2
			r.ReasoningTokens = 80
		}
		db.Runs = append(db.Runs, r)
		result := status
		if status == "legacy" {
			result = "completed"
		}
		db.finish(status, result, "")
	}
	dir := t.TempDir()
	// Match the service's state directory even under a group-writable umask.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := db.save(dir); err != nil {
		t.Fatal(err)
	}
	restored, err := load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"failed", "completed", "legacy"} {
		r := restored.run(id)
		if r == nil {
			t.Fatal("run not restored")
		}
		wire, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var rows map[string]any
		if err = json.Unmarshal(wire, &rows); err != nil {
			t.Fatal(err)
		}
		if rows["outputTokens"] != 120.0 {
			t.Fatal("reasoning added to output")
		}
		for k, v := range map[string]float64{"providerTurns": 5, "cutoffs": 2, "reasoningTokens": 80} {
			if id == "legacy" {
				if _, ok := rows[k]; ok {
					t.Fatal("legacy run gained invented measurements")
				}
			} else if rows[k] != v {
				t.Fatalf("lost %s for %s", k, id)
			}
		}
	}
}
