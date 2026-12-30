# Argus

Argus is a self-hosted code reviewer for GitHub. Use it locally to find tests and callers before you push. Connect a GitHub App to have independent AI reviewers check a pull request, compare their evidence and report which files they verified.

[First review](docs/first-review.md) · [Documentation](docs/README.md) · [Local CLI](docs/local-check.md) · [Deployment](docs/isolation.md) · [How reviews work](docs/how-reviews-work.md)

## Try the console

From a trusted Argus checkout with [Go](go.mod) installed, run the following.

```sh
go run ./cmd/argus demo
```

Open the local URL in the terminal. Choose **Try an example** to inspect a failed check, find a relevant test, compare two reviews or watch reviewer progress. The demo uses sample data and needs no account, Docker or model credits. Press Ctrl+C to stop it.

## Before opening a PR

Run `go install ./cmd/argus` from this checkout. Then run any of these commands in the project you're editing.

| Goal | Command |
| --- | --- |
| See affected tests, callers and [nearby guidance](docs/local-check.md#preview-review-context) for tracked edits | `argus check` |
| Check exactly what you staged | `argus check --staged` |
| Choose [which tests to run first](docs/local-check.md#choose-tests-to-run-first) and spot [lost test links](docs/local-check.md#lost-test-links) outside your edits | `argus check --tests` |
| See [which tests reached edited code](docs/test-coverage.md#which-tests-reached-my-edits) and which lines the suite missed | `argus check --coverage coverage.json` |
| Explore tests, callers and [edits reviewers may see together](docs/local-check.md#see-which-edits-reviewers-read-together) offline | `argus check --html review.html` |
| Review committed changes since branching from main | `argus check --base main` |
| [Check a specific PR](docs/local-check.md#check-the-commits-from-a-pr) without changing branches | In **Open PRs**, choose **Check locally** and copy the command |
| [Recheck findings](docs/local-check.md#follow-up-on-review-findings) after a fix | `argus check --plan plan.json` |
| Explore import loops, copies, test paths and [files often edited together](docs/repository-scan.md#find-files-that-change-together) | `argus scan --html scan.html` |
| Decide [where to add tests first](docs/local-check.md#find-where-to-add-tests) across the repository | `argus scan --tests` |
| [Compare scans](docs/local-check.md#compare-scans-across-a-branch) to see which groups changed and which files lost a test link | `argus scan --base main --html branch.html` |

Open the HTML report in a browser. Choose a new filename for each snapshot. Keep it private because it includes paths and Git IDs.

[Local checks](docs/local-check.md) skip untracked files, run no tests and send nothing to a model. A test link tells you where to look. Keep running your test suite.

## Connect GitHub

Use a [live installation](docs/isolation.md#live-review), connect a [provider](docs/provider-setup.md) and [register a GitHub App](docs/github-registration.md). Start in manual mode. Follow the [first review guide](docs/first-review.md#review-a-real-pr) to confirm the exact commits, cost implications and who will see the result.

<a name="review-access-and-approval"></a>
<a name="what-does-a-reviewer-see"></a>

## How a review works

Argus reviews the combined changes across all commits in the PR. It looks for related code, tests and docs in the proposed version of the repository. Each AI reviewer works in isolation with the changes and selected excerpts. Public PRs, forks, bots and unverifiable origins need approval to start each revision.

Open a result under **Reviews** to see [how many other files supplied extra lines](docs/briefing.md#what-did-argus-include). For a local preview with file names and line numbers, run [`argus check --html review.html`](docs/local-check.md#preview-review-context).

<a name="will-argus-remember-a-developers-explanation"></a>

[**Seen before**](docs/finding-history.md#see-earlier-matches) shows earlier ratings and discussions on matching code in a PR. **File history** includes other PRs on that path. Ratings stay in Argus.

Under **Edit context**, let reviewers [check maintainer replies](docs/briefing.md#resolved-discussions) on this PR or include merged PRs that discussed the same code. Argus can follow an unchanged line when its number changes. [Earlier code](docs/briefing.md#earlier-versions) has a separate switch. Both start off.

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

[Review measurements](MEASUREMENTS.md) · [Upgrading from Reviewer](docs/isolation.md#upgrading-from-reviewer) · [Guarded upgrades](docs/guarded-upgrades.md)
