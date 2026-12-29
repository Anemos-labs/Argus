package console

import (
	"os"
	"path/filepath"

	"github.com/anemos-labs/argus/internal/bench"
)

// Only the configured fixtures path and known, packaged holdouts can
// ever be selected. A custom fixture directory never enables its neighbors.
type evaluationBundle struct {
	id, path string
	dir      os.FileInfo
}

var packagedHoldouts = [...]struct {
	id       string
	cases    int
	fullOnly bool
}{
	{"challenge", 12, false},
	{"selfreview", 12, false},
	{"constraints", 8, false},
	// Every shorter prefix splits at least one opposing-project block.
	{"continuity", 16, true},
	// Each Ledger family is one matched pair, even with two reference sites.
	{"ledger", 16, false},
}

func validCorpusSelection(id, split string, limit int) bool {
	if limit < 0 || limit%2 != 0 {
		return false
	}
	if id == "fixtures" {
		return (split == "dev" || split == "holdout") && limit <= 8
	}
	for _, h := range packagedHoldouts {
		if id == h.id {
			return split == "holdout" && limit <= h.cases && (!h.fullOnly || limit == 0)
		}
	}
	return false
}

// A packaged path must be a real, readable directory beneath its original
// parent. Refuse aliases and directories writable by other accounts.
func bundleDirectory(path string) os.FileInfo {
	real, err := filepath.EvalSymlinks(path)
	if err != nil || real != path {
		return nil
	}
	dir, err := os.Lstat(path)
	if err != nil || !dir.IsDir() {
		return nil
	}
	mode := dir.Mode().Perm()
	if mode&0022 != 0 || mode&0444 == 0 || mode&0111 == 0 {
		return nil
	}
	// Check access as the service account. Permission bits alone might
	// describe a directory readable only by a different owner.
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if opened, err := f.Stat(); err != nil || !os.SameFile(dir, opened) {
		return nil
	}
	return dir
}

func (b evaluationBundle) available() bool {
	dir := bundleDirectory(b.path)
	return dir != nil && os.SameFile(b.dir, dir) && bundleDirectory(filepath.Dir(b.path)) != nil
}

func evaluationBundles(fixtures, root string) []evaluationBundle {
	if fixtures != filepath.Join(root, "fixtures") || bundleDirectory(root) == nil || bundleDirectory(fixtures) == nil {
		return nil
	}
	var found []evaluationBundle
	for _, h := range packagedHoldouts {
		path := filepath.Join(root, h.id)
		dir := bundleDirectory(path)
		if dir == nil {
			continue
		}
		// Validate the actual paired snapshots once at startup without a
		// worker. StartMatrix plans them again before touching stored data.
		opts := bench.Defaults()
		opts.Corpus, opts.Split, opts.Configs = path, "holdout", "A"
		if plan, err := bench.Preview(opts); err == nil && (!h.fullOnly || plan.Planned == h.cases) {
			found = append(found, evaluationBundle{id: h.id, path: path, dir: dir})
		}
	}
	return found
}

// corpusPath runs under the evaluator lock.
func (e *Evaluator) corpusPath(id string) string {
	if id == "fixtures" {
		return e.defaults.Corpus
	}
	for _, b := range e.bundles {
		if b.id == id && b.available() {
			return b.path
		}
	}
	return ""
}

// Corpora returns a fresh list of IDs for the authenticated console. Offline
// deployments can view archives but never advertise runnable selections.
func (e *Evaluator) Corpora() []string {
	return e.snapshot().corpora()
}

func (e evaluationSnapshot) corpora() []string {
	if !e.available {
		return []string{}
	}
	return e.planCorpora()
}

func (e evaluationSnapshot) planCorpora() []string {
	if !e.plannable {
		return []string{}
	}
	ids := []string{"fixtures"}
	for _, b := range e.bundles {
		if b.available() {
			ids = append(ids, b.id)
		}
	}
	return ids
}
