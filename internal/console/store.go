// Package console manages installations, project policies and bounded review
// history. Only the authenticated local UI can register a project. A valid
// webhook signature alone cannot enroll a new repository or change policy.
package console

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/anemos-labs/argus/internal/codemap"
	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/harness"
	"github.com/anemos-labs/argus/internal/mapcheck"
	"github.com/anemos-labs/argus/internal/memory"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/reviewlimit"
	"github.com/anemos-labs/argus/internal/watchstate"
)

const (
	maxProjects   = 128
	maxHistory    = 200
	maxStateBytes = 64 << 20
)

type Policy struct {
	EarlierCode       bool          `json:"earlierCode,omitempty"`
	DiscussionContext bool          `json:"discussionContext,omitempty"`
	MergedDiscussions bool          `json:"mergedDiscussions,omitempty"`
	FixturePaths      []string      `json:"fixturePaths,omitempty"`
	GitHubReports     bool          `json:"githubReports,omitempty"`
	Gate              string        `json:"gate"`
	Models            []string      `json:"models"`
	Panel             bool          `json:"panel,omitempty"`
	Rules             []policy.Rule `json:"rules"`

	Enabled        bool    `json:"enabled"`
	Automatic      bool    `json:"automatic"`
	Polling        bool    `json:"polling,omitempty"`
	AllowCommands  bool    `json:"allowCommands,omitempty"`
	DailyLimit     int     `json:"dailyLimit,omitempty"`
	MapRefresh     bool    `json:"mapRefresh,omitempty"`
	Depth          string  `json:"depth"`
	Team           int     `json:"team"`
	Budget         float64 `json:"budget"`
	TimeoutMinutes int     `json:"timeoutMinutes"`
	MemoryDays     int     `json:"memoryDays"`
}

func panelAllowed(depth string, models []string) bool {
	return depth == "standard" && len(models) == 0
}

// Review settings, dispatch and historical comparisons use the same profile
// bounds. Team is the total across the selected Heimdallm roster.
func validReviewProfile(team int, depth string, models []string, panel bool) bool {
	return team >= 8 && team <= harness.MaxTeam(len(models) > 0) &&
		(depth == "survey" || depth == "standard" || depth == "deep") &&
		(!panel || panelAllowed(depth, models)) && harness.ValidateModels(models) == nil
}

func (p Policy) valid() bool {
	if p.MergedDiscussions && !p.DiscussionContext {
		return false
	}
	if p.Polling && !p.Automatic || p.DailyLimit < 0 || p.DailyLimit > reviewlimit.Max {
		return false
	}
	return review.ValidFixturePaths(p.FixturePaths) && validReviewProfile(p.Team, p.Depth, p.Models, p.Panel) && policy.Validate(p.Rules) == nil &&
		review.ValidGate(p.Gate) &&
		p.TimeoutMinutes >= 1 && p.TimeoutMinutes <= 240 && p.MemoryDays >= 1 && p.MemoryDays <= 90 &&
		p.Budget >= 0.1 && p.Budget <= 100 && math.Abs(p.Budget*100-math.Round(p.Budget*100)) < 1e-6
}

type Project struct {
	PolicyRevision string `json:"policyRevision,omitempty"`
	ID             string `json:"id"`
	Installation   int64  `json:"installation"`
	RepositoryID   int64  `json:"repositoryId"`
	Repo           string `json:"repo"`
	Branch         string `json:"branch"`
	Private        bool   `json:"private"`
	Policy
	MapAt *time.Time      `json:"mapAt"`
	Map   *codemap.Report `json:"map"`
}

func (p Project) scope() memory.Scope {
	return memory.Scope{Installation: p.Installation, RepositoryID: p.RepositoryID, Repo: p.Repo}
}

func projectID(installation, id int64) string { return fmt.Sprintf("%d-%d", installation, id) }

type Run struct {
	EarlierCode       bool              `json:"earlierCode,omitempty"`
	DiscussionContext bool              `json:"discussionContext,omitempty"`
	MergedDiscussions bool              `json:"mergedDiscussions,omitempty"`
	Feedback          []FindingFeedback `json:"feedback,omitempty"`
	Models            []string          `json:"models"`
	Panel             bool              `json:"panel,omitempty"`
	ID                string            `json:"id"`
	ProjectID         string            `json:"projectId"`
	Repo              string            `json:"repo"`
	Number            int               `json:"number"`
	Reason            string            `json:"reason"`
	CreatedAt         time.Time         `json:"createdAt"`
	StartedAt         *time.Time        `json:"startedAt"`
	FinishedAt        *time.Time        `json:"finishedAt"`
	StageTimes        []stageTime       `json:"stageTimes,omitempty"`
	Depth             string            `json:"depth"`
	Team              int               `json:"team"`
	review.Outcome

	// Keep historical operator decisions readable. New reviews do not
	// produce or consult these fields, even when rerunning the same PR.
	SupplyInventory bool     `json:"supplyInventory,omitempty"`
	SupplyReviewed  string   `json:"supplyReviewed,omitempty"`
	SupplyChecks    []string `json:"supplyChecks,omitempty"`
}

type catalog struct {
	DiscussionDefaults bool                         `json:"discussionDefaults,omitempty"`
	AutomaticUsage     map[string]reviewlimit.Usage `json:"automaticUsage,omitempty"`
	MapChecks          map[string]mapcheck.State    `json:"mapChecks,omitempty"`
	Watches            map[string]watchstate.State  `json:"watchReceipts,omitempty"`
	Version            int                          `json:"version"`
	// An empty revision admits work under the normal project policy.
	ModelPause string    `json:"modelPause,omitempty"`
	Projects   []Project `json:"projects"`
	Runs       []Run     `json:"runs"`
}

func (db *catalog) project(id string) *Project {
	for i := range db.Projects {
		if db.Projects[i].ID == id {
			return &db.Projects[i]
		}
	}
	return nil
}
func (db *catalog) run(id string) *Run {
	for i := range db.Runs {
		if db.Runs[i].ID == id {
			return &db.Runs[i]
		}
	}
	return nil
}
func (db *catalog) finish(id, status, message string) {
	if r := db.run(id); r != nil && r.FinishedAt == nil {
		now := time.Now().UTC()
		r.Status, r.Message, r.FinishedAt = status, message, &now
		if status != "completed" {
			r.SupplyInventory, r.SupplyReviewed, r.SupplyChecks = false, "", nil
		}
	}
}

func (db *catalog) prune() {
	finished := 0
	db.Runs = slices.DeleteFunc(db.Runs, func(r Run) bool {
		if r.FinishedAt == nil {
			return false
		}
		finished++
		return finished > maxHistory
	})
	retainReviewUpdates(db.Runs)
}

// Transactions are serialized by Service.mu. Reports are immutable after
// publication. Copies of slices allow a failed disk commit to roll back.
func (db catalog) clone() catalog {
	db.Projects = slices.Clone(db.Projects)
	db.Runs = slices.Clone(db.Runs)
	// Ledger operations replace their receipt slices instead of modifying them.
	db.Watches = maps.Clone(db.Watches)
	db.AutomaticUsage = maps.Clone(db.AutomaticUsage)
	db.MapChecks = maps.Clone(db.MapChecks)
	return db
}

func load(dir string) (catalog, error) {
	db := catalog{Version: 1, Projects: []Project{}, Runs: []Run{}}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return db, err
	}
	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm()&0022 != 0 {
		return db, errors.New("state directory must be private and service-owned")
	}
	path := filepath.Join(dir, "catalog.json")
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return db, nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || st.Size() > maxStateBytes {
		return db, errors.New("invalid project catalog file")
	}
	f, err := os.Open(path)
	if err != nil {
		return db, err
	}
	defer f.Close()
	d := json.NewDecoder(io.LimitReader(f, maxStateBytes+1))
	d.DisallowUnknownFields()
	var disk *catalog
	if d.Decode(&disk) != nil || d.Decode(new(any)) != io.EOF || disk == nil || disk.Version != 1 || len(disk.Projects) > maxProjects {
		return db, errors.New("invalid project catalog")
	}
	db = *disk
	ids := make(map[string]bool)
	for _, p := range db.Projects {
		if !p.valid() || (p.Polling || p.AllowCommands || p.MapRefresh) && !p.Private || !github.ValidRepo(p.Repo) || strings.TrimSpace(p.Branch) == "" || p.Installation <= 0 || p.RepositoryID <= 0 || p.ID != projectID(p.Installation, p.RepositoryID) || ids[p.ID] {
			return catalog{}, errors.New("invalid stored project")
		}
		ids[p.ID] = true
	}
	for id, usage := range db.AutomaticUsage {
		if !ids[id] || usage.Validate() != nil {
			return catalog{}, errors.New("invalid automatic start history")
		}
	}
	for id, check := range db.MapChecks {
		if p := db.project(id); p == nil || !p.MapRefresh || check.Validate() != nil {
			return catalog{}, errors.New("invalid branch check schedule")
		}
	}
	for id, ledger := range db.Watches {
		p := db.project(id)
		if p == nil || ledger.Validate() != nil || ledger.Ready && (!p.Enabled || !p.Polling || db.ModelPause != "") {
			return catalog{}, errors.New("invalid automatic review record")
		}
	}
	for i := range db.Runs {
		r := &db.Runs[i]
		if !ids[r.ProjectID] || r.ID == "" || ids[r.ID] || !validFeedback(*r) ||
			r.Panel && (r.Number <= 0 || !panelAllowed(r.Depth, r.Models)) {
			return catalog{}, errors.New("invalid review history")
		}
		ids[r.ID] = true
		// Older catalogs have no timings. An inconsistent breakdown
		// must never hide the verdict or affect dispatch.
		if !validStageTimes(r.StageTimes, r.StartedAt, r.FinishedAt) {
			r.StageTimes = nil
		}
		if r.FinishedAt == nil {
			now := time.Now().UTC()
			r.FinishedAt = &now
			r.Status, r.Message = "canceled", "Service restarted before completion. Run again to review the current revision."
			r.SupplyInventory, r.SupplyReviewed, r.SupplyChecks = false, "", nil
		}
	}
	db.prune()
	return db, nil
}

func (db catalog) save(dir string) error {
	data, err := json.Marshal(db)
	if err != nil || len(data) > maxStateBytes {
		return errors.New("project catalog exceeds its storage limit")
	}
	f, err := os.CreateTemp(dir, ".catalog-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(dir, "catalog.json")); err != nil {
		return err
	}
	if parent, err := os.Open(dir); err == nil {
		_ = parent.Sync()
		_ = parent.Close()
	}
	return nil
}
