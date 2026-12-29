package review

import (
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/webhook"
)

// These are the metadata values at the worker boundary, after a watch has
// selected a candidate. Rebuild them for every mutation without contacting
// GitHub, checking out a repository or starting a worker.
type pollFixture struct {
	job  webhook.Job
	pr   github.PullRequest
	repo github.Repository
}

func trustedPollFixture() pollFixture {
	repo := github.Repository{Installation: 8, ID: 41, FullName: "Synthetic/Palette", DefaultBranch: "main", Private: true}
	pr := github.PullRequest{
		Number: 7, State: "open", AuthorAssociation: "MEMBER",
		User: github.User{ID: 42, Type: "User", Login: "developer"},
	}
	pr.Base.Ref, pr.Base.SHA = repo.DefaultBranch, strings.Repeat("a", 40)
	pr.Base.Repo.ID, pr.Base.Repo.FullName, pr.Base.Repo.Private = repo.ID, repo.FullName, true
	pr.Head.Ref, pr.Head.SHA, pr.Head.Repo = "feature", strings.Repeat("b", 40), pr.Base.Repo
	job := webhook.Job{
		Installation: repo.Installation, RepositoryID: repo.ID, Repo: repo.FullName,
		Number: pr.Number, Head: pr.Head.SHA, Reason: "poll",
	}
	return pollFixture{job: job, pr: pr, repo: repo}
}

func TestPollAdmissionTrustedHeads(t *testing.T) {
	for _, role := range []string{"MEMBER", "OWNER", "COLLABORATOR"} {
		t.Run(role, func(t *testing.T) {
			f := trustedPollFixture()
			f.pr.AuthorAssociation = role
			f.job.Repo = strings.ToLower(f.repo.FullName)
			f.pr.Head.Repo.FullName = strings.ToUpper(f.repo.FullName)
			if !admitted(f.job, &f.pr, &f.repo, true) {
				t.Fatal("trusted private head was not admitted on the file-only worker")
			}
			if admitted(f.job, &f.pr, &f.repo, false) {
				t.Fatal("poll job reached a worker with a checkout")
			}
		})
	}
	f := trustedPollFixture()
	if admitted(f.job, nil, &f.repo, true) || admitted(f.job, &f.pr, nil, true) {
		t.Fatal("missing live metadata accepted")
	}
}

func TestPollAdmissionRejectsAmbiguousOrStaleMetadata(t *testing.T) {
	for name, mutate := range map[string]func(*pollFixture){
		"missing head pin":  func(f *pollFixture) { f.job.Head = "" },
		"different head":    func(f *pollFixture) { f.job.Head = f.pr.Base.SHA },
		"short head":        func(f *pollFixture) { f.job.Head, f.pr.Head.SHA = "abc", "abc" },
		"invalid base":      func(f *pollFixture) { f.pr.Base.SHA = strings.Repeat("z", 40) },
		"other project":     func(f *pollFixture) { f.job.RepositoryID++ },
		"other owner":       func(f *pollFixture) { f.job.Repo = "Elsewhere/Palette" },
		"other PR":          func(f *pollFixture) { f.job.Number++ },
		"map job":           func(f *pollFixture) { f.job.Number, f.pr.Number = 0, 0 },
		"command comment":   func(f *pollFixture) { f.job.CommentID = 82 },
		"negative comment":  func(f *pollFixture) { f.job.CommentID = -1 },
		"closed":            func(f *pollFixture) { f.pr.State = "closed" },
		"missing state":     func(f *pollFixture) { f.pr.State = "" },
		"draft":             func(f *pollFixture) { f.pr.Draft = true },
		"archived":          func(f *pollFixture) { f.repo.Archived = true },
		"disabled":          func(f *pollFixture) { f.repo.Disabled = true },
		"public":            func(f *pollFixture) { f.repo.Private = false },
		"public base":       func(f *pollFixture) { f.pr.Base.Repo.Private = false },
		"public head":       func(f *pollFixture) { f.pr.Head.Repo.Private = false },
		"wrong base id":     func(f *pollFixture) { f.pr.Base.Repo.ID++ },
		"wrong base name":   func(f *pollFixture) { f.pr.Base.Repo.FullName = "Elsewhere/Palette" },
		"fork id":           func(f *pollFixture) { f.pr.Head.Repo.ID++ },
		"fork name":         func(f *pollFixture) { f.pr.Head.Repo.FullName = "Elsewhere/Palette" },
		"missing head id":   func(f *pollFixture) { f.pr.Head.Repo.ID = 0 },
		"missing head name": func(f *pollFixture) { f.pr.Head.Repo.FullName = "" },
		"missing author id": func(f *pollFixture) { f.pr.User.ID = 0 },
		"missing login":     func(f *pollFixture) { f.pr.User.Login = "" },
		"missing type":      func(f *pollFixture) { f.pr.User.Type = "" },
		"bot type":          func(f *pollFixture) { f.pr.User.Type = "Bot" },
		"bot login":         func(f *pollFixture) { f.pr.User.Login = "automation[bot]" },
		"deleted account":   func(f *pollFixture) { f.pr.User.Login = "GhOsT" },
		"invalid login":     func(f *pollFixture) { f.pr.User.Login = "two words" },
		"unknown trust":     func(f *pollFixture) { f.pr.AuthorAssociation = "" },
		"nonmember":         func(f *pollFixture) { f.pr.AuthorAssociation = "NONE" },
		"outside author":    func(f *pollFixture) { f.pr.AuthorAssociation = "CONTRIBUTOR" },
		"imported author":   func(f *pollFixture) { f.pr.AuthorAssociation = "MANNEQUIN" },
		"ambiguous role":    func(f *pollFixture) { f.pr.AuthorAssociation = "MEMBER " },
		"manual approval": func(f *pollFixture) {
			f.job.Approval = &webhook.Approval{Head: f.pr.Head.SHA, Base: f.pr.Base.SHA, BaseRef: f.pr.Base.Ref}
		},
		"restricted approval": func(f *pollFixture) {
			f.repo.Private = false
			f.job.Approval = &webhook.Approval{Head: f.pr.Head.SHA, Base: f.pr.Base.SHA, BaseRef: f.pr.Base.Ref, Restricted: true}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := trustedPollFixture()
			mutate(&f)
			if admitted(f.job, &f.pr, &f.repo, true) {
				t.Fatal("ineligible poll admitted")
			}
		})
	}
}

// Runner.Run calls both predicates again before publishing findings.
// A base move can leave the polled head unchanged. A trust change can leave
// every revision unchanged. Each predicate must be effective on its own.
func TestPollAdmissionPublicationRecheck(t *testing.T) {
	first := trustedPollFixture()
	if !sameRevision(&first.pr, &first.pr) || !admitted(first.job, &first.pr, &first.repo, true) {
		t.Fatal("bad initial candidate")
	}
	for name, change := range map[string]func(*github.PullRequest){
		"head moved": func(p *github.PullRequest) { p.Head.SHA = strings.Repeat("c", 40) },
		"base moved": func(p *github.PullRequest) { p.Base.SHA = strings.Repeat("d", 40) },
		"retargeted": func(p *github.PullRequest) { p.Base.Ref = "release" },
		"closed":     func(p *github.PullRequest) { p.State = "closed" },
		"draft":      func(p *github.PullRequest) { p.Draft = true },
		"other PR":   func(p *github.PullRequest) { p.Number++ },
	} {
		t.Run(name, func(t *testing.T) {
			fresh := first.pr
			change(&fresh)
			if sameRevision(&first.pr, &fresh) {
				t.Fatal("superseded poll result eligible for publication")
			}
		})
	}
	for name, change := range map[string]func(*pollFixture){
		"visibility changed": func(f *pollFixture) { f.repo.Private = false },
		"origin changed":     func(f *pollFixture) { f.pr.Head.Repo.ID++ },
		"author lost trust":  func(f *pollFixture) { f.pr.AuthorAssociation = "NONE" },
		"bot":                func(f *pollFixture) { f.pr.User.Type = "Bot" },
	} {
		t.Run(name, func(t *testing.T) {
			fresh := first
			change(&fresh)
			if admitted(first.job, &fresh.pr, &fresh.repo, true) {
				t.Fatal("same head retained authorization after provenance changed")
			}
		})
	}

	// A report with no findings needs no API client. Even then, post must
	// distinguish an obsolete result from a current result with nothing to do.
	runner := Runner{Cfg: Config{FileOnly: true}}
	rep := &Report{Commit: first.job.Head}
	if n, err := runner.post(t.Context(), nil, &first.pr, rep); err != nil || n != 0 {
		t.Fatal("current empty report did not return cleanly")
	}
	moved := first.pr
	moved.Head.SHA = strings.Repeat("e", 40)
	if n, err := runner.post(t.Context(), nil, &moved, rep); err == nil || n != 0 {
		t.Fatal("stale report passed the publication guard")
	}
	for _, mode := range []string{"high", "all"} {
		if conclusion, _ := gateResult(mode, Outcome{Status: "skipped"}); conclusion != "cancelled" {
			t.Fatal("skipped poll succeeded at the merge gate")
		}
	}
}

func TestPollAdmissionCannotCarrySupplyVerification(t *testing.T) {
	job, result := supplyEvidenceExample(false)
	result.applySupplyApproval(job)
	if result.supplyPending() {
		t.Fatal("manual verification control failed")
	}
	job.Reason = "poll"
	result.applySupplyApproval(job)
	if !result.supplyPending() || result.SupplyReviewed != "" || result.SupplyChecks != nil {
		t.Fatal("poll reused manual supply verification")
	}
	for _, mode := range []string{"high", "all"} {
		if conclusion, _ := gateResult(mode, result); conclusion != "action_required" {
			t.Fatal("poll incorrectly cleared independent verification")
		}
	}
}
