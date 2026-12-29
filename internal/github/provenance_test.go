package github

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func TestNeedsApproval(t *testing.T) {
	repo := Repository{ID: 11, FullName: inboxRepo, Private: true}
	pr := PullRequest{User: User{ID: 21, Login: "test-user", Type: "User"}}
	pr.Base.Repo.ID, pr.Base.Repo.FullName = repo.ID, repo.FullName
	pr.Head.Repo.ID, pr.Head.Repo.FullName = repo.ID, "Team/Project"
	for _, role := range []string{"MEMBER", "OWNER", "COLLABORATOR"} {
		pr.AuthorAssociation = role
		if pr.NeedsApproval(&repo) {
			t.Errorf("trusted same-repository %s requires approval", role)
		}
	}
	if !(*PullRequest)(nil).NeedsApproval(&repo) || !pr.NeedsApproval(nil) {
		t.Error("absent PR or repository accepted")
	}
	for name, change := range map[string]func(*PullRequest, *Repository){
		"public":     func(_ *PullRequest, r *Repository) { r.Private = false },
		"archived":   func(_ *PullRequest, r *Repository) { r.Archived = true },
		"disabled":   func(_ *PullRequest, r *Repository) { r.Disabled = true },
		"missing-id": func(p *PullRequest, r *Repository) { p.Base.Repo.ID, p.Head.Repo.ID, r.ID = 0, 0, 0 },
		"base-id":    func(p *PullRequest, _ *Repository) { p.Base.Repo.ID++ },
		"base-name":  func(p *PullRequest, _ *Repository) { p.Base.Repo.FullName = "other/project" },
		"head-id":    func(p *PullRequest, _ *Repository) { p.Head.Repo.ID++ },
		"head-name":  func(p *PullRequest, _ *Repository) { p.Head.Repo.FullName = "other/project" },
		"no-head":    func(p *PullRequest, _ *Repository) { p.Head = Ref{} },
		"user-id":    func(p *PullRequest, _ *Repository) { p.User.ID = 0 },
		"user-login": func(p *PullRequest, _ *Repository) { p.User.Login = "" },
		"deleted":    func(p *PullRequest, _ *Repository) { p.User.Login = "ghost" },
		"bot-login":  func(p *PullRequest, _ *Repository) { p.User.Login = "tool[bot]" },
		"bot-type":   func(p *PullRequest, _ *Repository) { p.User.Type = "Bot" },
		"user-type":  func(p *PullRequest, _ *Repository) { p.User.Type = "" },
		"role":       func(p *PullRequest, _ *Repository) { p.AuthorAssociation = "CONTRIBUTOR" },
		"no-role":    func(p *PullRequest, _ *Repository) { p.AuthorAssociation = "" },
		"ambiguous":  func(p *PullRequest, _ *Repository) { p.AuthorAssociation = "MEMBER " },
	} {
		p, r := pr, repo
		change(&p, &r)
		if !p.NeedsApproval(&r) {
			t.Errorf("%s admitted without approval", name)
		}
	}
}

func TestReadPRUsesInboxScope(t *testing.T) {
	repo := Repository{ID: 11, FullName: inboxRepo, DefaultBranch: "main", Private: true}
	c := inboxReadFixture(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/team/project":
			_ = json.NewEncoder(w).Encode(repo)
		case "/repos/team/project/pulls/8", "/repos/team/project/pulls/9", "/repos/team/project/pulls/10":
			row := inboxRow(8)
			row["author_association"] = "MEMBER"
			row["user"] = User{ID: 21, Type: "User", Login: "test-user"}
			row["base"].(map[string]any)["repo"] = repo
			row["head"].(map[string]any)["repo"] = repo
			if r.URL.Path == "/repos/team/project/pulls/10" {
				row["number"] = 10
				row["head"].(map[string]any)["repo"] = nil
			}
			_ = json.NewEncoder(w).Encode(row)
		default:
			t.Error("unexpected GitHub resource")
			w.WriteHeader(404)
		}
	})
	ctx := t.Context()
	meta, err := c.Repository(ctx, inboxRepo)
	if err != nil {
		t.Fatal(err)
	}
	pr, err := c.ReadPR(ctx, inboxRepo, 8)
	if err != nil || pr.NeedsApproval(meta) || pr.AuthorAssociation != "MEMBER" {
		t.Fatalf("valid PR provenance lost: %v", err)
	}
	if _, err := c.ReadPR(ctx, inboxRepo, 9); !errors.Is(err, errResponse) {
		t.Error("mismatched PR number accepted")
	}
	if deleted, err := c.ReadPR(ctx, inboxRepo, 10); err != nil || deleted == nil || !deleted.NeedsApproval(meta) {
		t.Error("a missing head repository must be readable and require approval")
	}
	if _, err := c.ReadPR(ctx, "other/project", 8); !errors.Is(err, errScope) {
		t.Error("read client crossed repositories")
	}
	if _, err := c.PR(ctx, inboxRepo, 8); !errors.Is(err, errScope) {
		t.Error("read client acquired publish scope")
	}
}
