package console

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/anemos-labs/argus/internal/github"
	"github.com/anemos-labs/argus/internal/policy"
	"github.com/anemos-labs/argus/internal/review"
	"github.com/anemos-labs/argus/internal/webhook"
)

// Expected restrictions are explicit. Neither the GitHub client's decision
// nor the webhook parser supplies the expected answer.
type trustCase struct {
	name                     string
	association              string
	public, bot, fork, draft bool
	restricted               bool
}

var trustCases = []trustCase{
	{name: "private_member"},
	{name: "private_owner", association: "OWNER"},
	{name: "private_collaborator", association: "COLLABORATOR"},
	{name: "private_draft", draft: true},
	{name: "public_member", public: true, restricted: true},
	{name: "private_bot", bot: true, restricted: true},
	{name: "private_fork", fork: true, restricted: true},
	{name: "private_contributor", association: "CONTRIBUTOR", restricted: true},
	{name: "draft_bot", bot: true, draft: true, restricted: true},
}

func (c trustCase) edit(pr *github.PullRequest) {
	pr.Draft = c.draft
	if c.bot {
		pr.User = github.User{ID: 23, Type: "Bot", Login: "updates[bot]"}
	}
	if c.association != "" {
		pr.AuthorAssociation = c.association
	}
	if c.fork {
		pr.Head.Repo.ID, pr.Head.Repo.FullName = 802, "Contributor/Beacon"
	}
}

// Apply visibility to GitHub's live response after project registration.
func (c trustCase) live(f *githubConsole) {
	f.remote.mu.Lock()
	defer f.remote.mu.Unlock()
	f.remote.repos[0].Private = !c.public
	f.remote.editPR = c.edit
}

func (c trustCase) opened(number int) map[string]any {
	payload := consoleDelivery("opened", number, strings.Repeat("d", 40))
	payload["repository"].(map[string]any)["private"] = !c.public
	pr := payload["pull_request"].(map[string]any)
	pr["draft"] = c.draft
	if c.bot {
		pr["user"] = github.User{ID: 23, Type: "Bot", Login: "updates[bot]"}
	}
	if c.association != "" {
		pr["author_association"] = c.association
	}
	if c.fork {
		pr["head"].(map[string]any)["repo"] = map[string]any{
			"id": 802, "full_name": "Contributor/Beacon", "private": true, "fork": true,
		}
	}
	return payload
}

func trustConsole(t *testing.T, fileOnly, automatic bool) *githubConsole {
	t.Helper()
	f := newGitHubConsole(t)
	f.s.mu.Lock()
	f.s.cfg.Review.FileOnly = fileOnly // Fixture configuration before the first project or job.
	f.s.mu.Unlock()
	f.register(71, "Atlas/Beacon", 200)
	if automatic {
		cfg := f.state().project(t, "71-701").Policy
		cfg.Automatic = true
		cfg.AllowCommands = true
		cfg.DailyLimit = 100
		f.call(atlasAPI+"settings", cfg, 200)
	}
	return f
}

func TestTrustMatrixManualConsent(t *testing.T) {
	for _, runtime := range []struct {
		name     string
		fileOnly bool
	}{{"docker", false}, {"file_only", true}} {
		t.Run(runtime.name, func(t *testing.T) {
			t.Parallel()
			f := trustConsole(t, runtime.fileOnly, false)
			// Exercise stale visibility with discussion sharing explicitly off.
			cfg := f.state().project(t, "71-701").Policy
			cfg.DiscussionContext, cfg.MergedDiscussions = false, false
			f.call(atlasSettings, cfg, 200)
			count := 0
			for i, c := range trustCases {
				c.live(f)
				number := i + 1
				v := f.preview(atlasAPI, number)
				allowed := !c.restricted || runtime.fileOnly
				if v.Private != !c.public || v.Draft != c.draft || v.Restricted != c.restricted ||
					v.Allowed != allowed || (v.Permit != "") != allowed ||
					v.Head != strings.Repeat("d", 40) || v.Base != strings.Repeat("c", 40) || v.BaseRef != "main" {
					t.Fatalf("%s: incorrect preview or permission", c.name)
				}
				f.call(atlasAPI+"run", map[string]int{"number": number}, 400)
				if len(f.state().Runs) != count {
					t.Fatalf("%s: a preview or unconfirmed submission started work", c.name)
				}
				if !allowed {
					continue
				}
				f.call(atlasAPI+"run", approvedRun(v), 200)
				work := f.next()
				a := work.job.Approval
				if work.job.Reason != "manual" || work.job.Number != number || work.job.Head != v.Head ||
					work.cfg.FileOnly != runtime.fileOnly || a == nil || a.Restricted != c.restricted ||
					a.Head != v.Head || a.Base != v.Base || a.BaseRef != v.BaseRef {
					t.Fatalf("%s: worker did not receive the operator's exact decision", c.name)
				}
				work.result <- review.Outcome{Status: "completed", Head: a.Head, Base: a.Base, BaseRef: a.BaseRef, Restricted: a.Restricted}
				f.call(atlasAPI+"run", approvedRun(v), 409)
				count++
				if len(f.idle().Runs) != count {
					t.Fatalf("%s: expected one run per confirmation", c.name)
				}
			}
		})
	}
}

func TestTrustMatrixSignedEvents(t *testing.T) {
	f := trustConsole(t, true, true)
	count := 0
	for i, c := range trustCases {
		number := i + 1
		if c.restricted || c.draft {
			f.deliver("pull_request", c.opened(number), 204)
			if len(f.state().Runs) != count {
				t.Fatalf("%s: an ignored event added a run", c.name)
			}
			continue
		}
		f.deliver("pull_request", c.opened(number), 202)
		work := f.next()
		if work.job.Number != number || work.job.Reason != "opened" || work.job.Approval != nil {
			t.Fatalf("%s: expected an ordinary automatic request", c.name)
		}
		work.result <- review.Outcome{Status: "completed"}
		count++
		f.idle()
	}
	public := consoleDelivery("created", 21, "")
	public["repository"].(map[string]any)["private"] = false
	f.deliver("issue_comment", public, 204)
	bot := consoleDelivery("created", 22, "")
	bot["comment"].(map[string]any)["user"] = map[string]string{"type": "Bot"}
	f.deliver("issue_comment", bot, 204)
	contributor := consoleDelivery("created", 24, "")
	contributor["comment"].(map[string]any)["author_association"] = "CONTRIBUTOR"
	f.deliver("issue_comment", contributor, 204)
	cfg := f.state().project(t, "71-701").Policy
	cfg.Automatic = false
	f.call(atlasAPI+"settings", cfg, 200)
	f.deliver("pull_request", consoleDelivery("opened", 23, strings.Repeat("d", 40)), 202)
	if len(f.state().Runs) != count {
		t.Fatal("an ineligible comment or disabled automation queued work")
	}
	f.deliver("issue_comment", consoleDelivery("created", 23, ""), 202)
	command := f.next()
	if command.job.Reason != "command" || command.job.Number != 23 || command.job.CommentID != 31 || command.job.Approval != nil {
		t.Fatal("a trusted command must request a fresh check without an approval")
	}
	f.deliver("pull_request", consoleDelivery("converted_to_draft", 23, strings.Repeat("d", 40)), 202)
	if latest := f.idle().Runs[0]; command.ctx.Err() == nil || latest.ID != command.job.ID || latest.Status != "canceled" {
		t.Fatal("draft conversion did not cancel the active review")
	}
}

// The loopback fixture serves metadata, but has no branch or checkout.
// Restore the production entry point for cases that must stop at admission.
func trustRunner(t *testing.T) *githubConsole {
	t.Helper()
	f := trustConsole(t, true, true)
	f.s.execute = func(ctx context.Context, r *review.Runner, job webhook.Job) review.Outcome {
		return r.Run(ctx, job)
	}
	return f
}

func expectTrustSkip(t *testing.T, f *githubConsole, name, reason string, number int, restricted bool) Run {
	t.Helper()
	view := f.idle()
	if len(view.Runs) == 0 {
		t.Fatalf("%s: missing %s request", name, reason)
	}
	run := view.Runs[0]
	if run.ProjectID != "71-701" || run.Repo != "Atlas/Beacon" || run.Number != number || run.Reason != reason ||
		run.Restricted != restricted || run.Status != "skipped" || run.StartedAt == nil ||
		run.FinishedAt == nil || !strings.Contains(run.Message, "Preview") ||
		run.Workers != 0 || run.Posted != 0 || len(run.Findings) != 0 || run.Map != nil ||
		run.GateConclusion != "" || run.SupplyReviewed != "" || len(run.SupplyChecks) != 0 {
		t.Fatalf("%s: expected %s to stop before review with a preview prompt, got %q", name, reason, run.Status)
	}
	return run
}

func TestTrustMatrixFreshMetadata(t *testing.T) {
	f := trustRunner(t)
	// A newer first-party head also requires a new automatic request.
	f.deliver("pull_request", consoleDelivery("opened", 33, strings.Repeat("e", 40)), 202)
	moved := expectTrustSkip(t, f, "private_member", "opened", 33, false)
	if moved.Head != strings.Repeat("d", 40) || moved.Base != strings.Repeat("c", 40) || moved.BaseRef != "main" {
		t.Fatal("the run omitted the revision read from GitHub")
	}
	for i, c := range trustCases {
		if !c.restricted && !c.draft {
			continue
		}
		// A queued private event reports an eligible author. GitHub now
		// reports the actual PR origin or a change in readiness.
		number := i + 1
		c.live(f)
		f.deliver("pull_request", consoleDelivery("opened", number, strings.Repeat("d", 40)), 202)
		expectTrustSkip(t, f, c.name, "opened", number, c.restricted)
		if c.restricted {
			// A signed command establishes only the commenter's identity.
			f.deliver("issue_comment", consoleDelivery("created", number, ""), 202)
			expectTrustSkip(t, f, c.name, "command", number, true)
		}
	}
}

func TestTrustMatrixChangedAfterPreview(t *testing.T) {
	f := trustRunner(t)
	bot := trustCase{bot: true, restricted: true}
	for i, c := range []struct {
		name          string
		before, after trustCase
		edit          func(*github.PullRequest)
	}{
		{"head", bot, bot, func(pr *github.PullRequest) { pr.Head.SHA = strings.Repeat("a", 40) }},
		{"base", bot, bot, func(pr *github.PullRequest) { pr.Base.SHA = strings.Repeat("b", 40) }},
		{"target", bot, bot, func(pr *github.PullRequest) { pr.Base.Ref = "release" }},
		{"restricted_to_ordinary", bot, trustCase{}, nil},
		{"ordinary_to_restricted", trustCase{}, bot, nil},
	} {
		c.before.live(f)
		v := f.preview(atlasAPI, i+1)
		if !v.Allowed || v.Permit == "" || v.Restricted != c.before.restricted {
			t.Fatalf("%s: missing initial consent", c.name)
		}
		var current github.PullRequest
		current.Head.SHA, current.Base.SHA, current.Base.Ref = v.Head, v.Base, v.BaseRef
		c.after.live(f)
		if c.edit != nil {
			c.edit(&current)
			f.remote.mu.Lock()
			f.remote.editPR = func(pr *github.PullRequest) {
				c.after.edit(pr)
				c.edit(pr)
			}
			f.remote.mu.Unlock()
		}
		// The permit identifies the original revision. The worker reads
		// the PR again after the submission endpoint accepts the request.
		f.call(atlasAPI+"run", approvedRun(v), 200)
		run := expectTrustSkip(t, f, c.name, "manual", v.Number, c.after.restricted)
		if run.Head != current.Head.SHA || run.Base != current.Base.SHA || run.BaseRef != current.Base.Ref {
			t.Fatalf("%s: operator did not see the changed revision", c.name)
		}
		f.call(atlasAPI+"run", approvedRun(v), 409)
	}
}

func TestTrustMatrixBotDependencyReviews(t *testing.T) {
	f := trustConsole(t, true, false)
	bot := trustCase{bot: true, restricted: true}
	bot.live(f)
	// Even two bot PRs with identical dependency changes require distinct
	// permission to run the review. Neither needs a second approval.
	alerts := policy.SupplyChainWithGitlinks([]string{"package-lock.json", ".npmrc"}, nil)
	a, b := f.preview(atlasAPI, 51), f.preview(atlasAPI, 52)
	if a.Head != b.Head || a.Base != b.Base || a.BaseRef != b.BaseRef || !a.Restricted || !b.Restricted ||
		!a.Allowed || !b.Allowed || a.Permit == b.Permit {
		t.Fatal("bot PRs must each have their own revision permit")
	}
	wrongPR := a
	wrongPR.Number = b.Number
	f.call(atlasAPI+"run", approvedRun(wrongPR), 409)
	f.call(atlasAPI+"run", approvedRun(a), 409)
	if len(f.state().Runs) != 0 {
		t.Fatal("permission for a different PR started a review")
	}
	f.call(atlasAPI+"run", approvedRun(b), 200)
	work := f.next()
	if grant := work.job.Approval; work.job.Number != 52 || grant == nil || !grant.Restricted || grant.Head != b.Head {
		t.Fatal("missing restricted approval")
	}
	work.result <- review.Outcome{Status: "completed", Restricted: true, Head: b.Head, Base: b.Base, BaseRef: b.BaseRef, SupplyChain: alerts}
	if runs := f.idle().Runs; len(runs) != 1 || !slices.Equal(runs[0].SupplyChain, alerts) || runs[0].SupplyReviewed != "" {
		t.Fatal("expected only dependency categories")
	}
	f.remote.mu.Lock()
	f.remote.editPR = func(pr *github.PullRequest) {
		bot.edit(pr)
		pr.Head.SHA = strings.Repeat("a", 40)
	}
	f.remote.mu.Unlock()
	changed := f.preview(atlasAPI, 52)
	if !changed.Allowed || !changed.Restricted || changed.Head == b.Head || changed.Permit == b.Permit {
		t.Fatal("changed bot revision must have its own permit")
	}
	f.call(atlasAPI+"run", approvedRun(b), 409)
	f.call(atlasAPI+"run", approvedRun(changed), 200)
	work = f.next()
	if grant := work.job.Approval; grant == nil || !grant.Restricted || grant.Head != changed.Head {
		t.Fatal("wrong bot revision")
	}
	work.result <- review.Outcome{Status: "completed", Restricted: true, Head: changed.Head, SupplyChain: alerts}
	f.idle()
}
