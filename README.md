# Argus

Argus is a self-hosted code reviewer for GitHub. Use it locally to find tests and callers before you push. Connect a GitHub App to have independent AI reviewers check the change, compare their evidence and [show you what to fix or test](docs/review-discussions.md#reading-the-pr-comment).

[First review](docs/first-review.md) · [Documentation](docs/README.md) · [Local CLI](docs/local-check.md) · [Deployment](docs/isolation.md) · [How reviews work](docs/how-reviews-work.md)

## Try the console

From a trusted Argus checkout with [Go](go.mod) installed, run the following.

```sh
go run ./cmd/argus demo
```

Open the local URL in the terminal. Choose **Try an example** to inspect a failed check, find a relevant test, compare two reviews or watch reviewer progress. The demo uses sample data and needs no account, Docker or model credits. Press Ctrl+C to stop it.

Try **Repository scan → Compare scans**. See [how an unchanged file lost its test link](docs/repository-scan.md#compare-scans) when someone edited a test.

## Before opening a PR

Install the CLI with `go install ./cmd/argus` from this checkout. Run `argus` for a quick start. Try these commands in the project you're editing.

| I want to… | Run |
| --- | --- |
| [Find tests for my edits](docs/local-tests.md) | `argus check --tests=first` |
| Check the next commit | `argus check --staged` |
| [Prepare a review for my coding agent](docs/local-check.md#prepare-a-review-for-your-coding-agent) | `argus check --staged --task` |
| Review the last commit | `argus check --base HEAD~1` |
| Preview my branch, including work in progress | `argus check --base main --worktree --html review.html` |
| Find missing test links, copies and import loops across the project | `argus scan --worktree --html scan.html` |

Open the [HTML report](docs/offline-report.md) in a browser. **Staging details** flags files edited again after staging. [Compare the versions](docs/local-check.md#preview-a-branch-before-committing) before you commit. Use a new filename each time and keep reports private.

When a function signature or data format changes, look for [**What to test**](docs/local-tests.md#what-to-test). It can point to the new argument or property and suggest how to check an older caller.

Local checks skip untracked files and run without a model. They suggest tests to run. You can also [import coverage](docs/test-coverage.md), [check an existing PR](docs/local-check.md#check-the-commits-from-a-pr) or [follow up on findings](docs/local-check.md#follow-up-on-review-findings).

## Connect GitHub

Use a [live installation](docs/isolation.md#live-review), connect a [provider](docs/provider-setup.md) and [register a GitHub App](docs/github-registration.md). Start in manual mode. Follow the [first review guide](docs/first-review.md#review-a-real-pr) to confirm the exact commits, cost implications and who will see the result.

<a name="review-access-and-approval"></a>
<a name="what-does-a-reviewer-see"></a>

## How a review works

Argus reviews the combined changes across all commits in the PR. A change to `return 42` can affect checkout even if the diff never mentions the pricing method. Argus looks for the surrounding method, then [searches the reviewed commit](docs/briefing.md#search-limits) for callers, tests and docs. That includes eligible files outside the cache. Each isolated reviewer gets the assigned edits and selected supporting lines.

On parallel Heimdallm reviews, Argus asks reviewers to follow changes through the code and predict what happens for specific inputs. Open **Supporting context** to see [how many outside files they cited](docs/briefing.md#what-did-argus-include). Argus checks that the lines exist. Run your tests to verify the behavior.

- [Preview the evidence locally](docs/offline-report.md#preview-review-context) to see files and line numbers.
- [Understand a gap](docs/review-trust.md#if-argus-misses-a-file) when Argus could only review part of the PR.
- [Compare review settings](docs/reviewbench.md) on 107 public pull requests from 87 projects.

Public PRs, forks, bots and unverifiable origins need [approval for each revision](docs/how-reviews-work.md#review-access-and-approval).

<a name="will-argus-remember-a-developers-explanation"></a>

[**Seen before**](docs/finding-history.md#see-earlier-matches) shows earlier ratings and discussions on matching code in a PR. **File history** includes other PRs on that path. Ratings stay in Argus.

Reviewers can [check maintainer replies](docs/briefing.md#resolved-discussions) from resolved discussions on this PR and relevant merged PRs by default. Argus can follow an unchanged line when its number changes. Under **Edit context**, you can limit replies to the current PR or turn them off. [Earlier code](docs/briefing.md#earlier-versions) stays off unless you enable it for the project.

<a name="why-eight-reviewers-on-a-project-with-128-slots"></a>

## Follow a review

- [**Open PRs**](docs/github-inbox.md#find-prs-that-need-a-review) shows what still needs a review and [why a review hasn’t started](docs/github-inbox.md#why-hasnt-a-review-started).
- [**Review queue**](docs/review-workflow.md#finding-a-pull-request) shows what needs attention. Search by title, PR link or file. Choose **Search all reviews** to include older reports.
- **Ctrl+K** or **⌘ K** opens search from anywhere. Open a report to [inspect the evidence](docs/review-workflow.md#reading-a-report) or [compare stage times](docs/operations.md#compare-review-stages).
- After a push, open [**Since the previous review**](docs/review-workflow.md#after-another-push) to see the latest edits and find tests for just that update. Argus still reviews the full PR.
- [**Reviews → Findings**](docs/finding-history.md#find-a-saved-finding) brings together confirmed findings, open discussions and private follow-ups.

<a name="try-a-policy-before-saving"></a>

## Decide what blocks a merge

Open a report to see what Argus checked and what blocks a merge. [Filter to blocking findings](docs/review-workflow.md#plan-fixes) to plan the fixes.

Choose the severity of confirmed findings that should block. Unconfirmed concerns are advisory by default. Unmet path rules and unresolved discussions can also block.

If Argus verifies 11 of 12 files, it keeps the results from those 11. [Open the report](docs/review-trust.md#if-argus-misses-a-file) to see what it missed and why. Missed files and reviewer errors alone give a **neutral** result. GitHub accepts it for merging, even if Argus verified no files.

Argus automatically reviews [dependency and build changes](docs/supply-chain.md) under the same rules. [Try a policy](docs/review-workflow.md#trying-project-settings) before [requiring the check](docs/review-trust.md#enforcing-a-check-on-github).

<a name="measure-the-tradeoffs"></a>
<a name="upgrading-from-reviewer"></a>

[What we caught and missed on real PRs](docs/review-results.md) · [Review measurements](MEASUREMENTS.md) · [Upgrading from Reviewer](docs/isolation.md#upgrading-from-reviewer) · [Guarded upgrades](docs/guarded-upgrades.md)
