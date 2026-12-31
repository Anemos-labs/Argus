# Working through a pull request in Argus

A contributor should be able to start from a PR notification, understand the limits of the review, and discuss or close one finding without opening the administration console. A maintainer should be able to tell which code was actually checked after the next push.

## Reading the PR comment

Start with the result and the linked commit. **Reviewed changes** opens the
diff Argus saw. Each finding has a severity and a link to the reviewed line.
On private PRs, **Discuss** opens the matching inline thread when GitHub
confirms the same explanation on the exact line and revision. If GitHub
hasn’t returned the comment yet, use **Files changed** to find it.

When the review has a gap, read the warning before relying on the result.
The warning suggests a next step when Argus can identify the cause.
A new review can fetch a missing Git object or retry a failed final check.
If Argus hid a line, inspect it locally. A rerun applies the same filter.

**What to test** suggests one compatibility check when Argus can compare
a changed declaration on both sides of the PR. You may see this even
when the reviewers found no confirmed issue.

> [!TIP]
> **What to test**
>
> Required properties on one TypeScript interface **2 → 3**
>
> Type-check an object built by an existing caller. Try it with and without the newly required properties.

On a complete ordinary private review, the suggestion links to the
edited line. A restricted summary shows the kind of change and the
counts. Use the command under **Find the edit locally** or **Find tests
to run** to see a [local suggestion](local-tests.md#what-to-test).
The review can have different file exclusions from your local check.

When there’s no specific compatibility check, a complete review can
highlight test files outside the PR. For example, changing a price
calculation and updating its unit test might leave an existing checkout
test expecting the old total.

> [!TIP]
> **Run the unchanged tests too**
>
> 1 unchanged test file → 1 edited file
>
> Tests in this PR also link to the same file. Run both sets and compare what they expect.

**Find tests to run** gives you a command for the exact commits. It
suggests up to eight [tests to try first](local-tests.md) and shows which
edits they reach. For the full list or an older CLI, replace `--tests=first`
with `--tests`. **Find skipped files** gives you
the full local check instead, so you can see which changes hit a file
type, size or privacy limit. Both commands need the [Argus CLI](local-check.md#install-once)
and a clone with the branch history. Neither runs tests or uploads code.

The test counts describe a sample of links from test files to verified
edits. Every intermediate file must have a verified edit or have supplied
a current excerpt. Two tests can point to the same file and exercise
different branches. Argus counts the file once. The local command can
find additional links. A missing suggestion doesn't mean there are no
relevant tests.

On an ordinary private review, **Where to test** can show a path like
`checkout.test.ts` → `cart.ts` → `price.ts`. Start with the checkout test
when changing the price calculation. Each link opens the highest-priority
confirmed finding on an edited line in that file. If there’s no such finding,
Argus prefers a line reviewers compared with another file, then the first
edit. Arrows represent static references. Argus doesn’t run the tests.
Expand **View dependency diagram** to see how several changed files connect.
An outside test can appear as an unnamed hint when the review received
excerpts from the test and each intermediate file.

After another push, **Since the last review** compares the exact commits
when Argus can verify a shared starting point and forward history.
The link can disappear after a rebase. The new review still covers the
full PR.

**Finding locations** compares the last two reviews when Argus can
match them reliably. For example, `1 new · 1 flagged again · 2 no longer
flagged` means one current location matches a line in the previous review.
The other current location wasn’t in that review. Two earlier locations
have no match this time. Check the changes before assuming they were fixed.

Argus matches the file, category and exact source text. A different line
number with the same unique text is a **possible move**. A match says
nothing about whether the underlying issue is the same. No discussion
closes automatically because a location disappeared.

The comparison can be absent when either review has gaps, unconfirmed
concerns or ambiguous locations, or when the base or review settings
changed. A restricted review also needs a published earlier report on
this PR. Argus only adds counts and a link to compare the revisions.
The AI reviewers get no earlier findings from this comparison.

[Restricted reports](review-trust.md#github-reports-for-restricted-reviews)
share counts and, when authorized, screened findings. Use **Discuss** to
go straight to a thread. Expand the coverage line for review details.
Supporting filenames, diagrams and suggested fixes stay out of this format.

The discussion workflow below applies to **manually approved restricted reviews** with GitHub reporting enabled on file-only workers. It also applies when an operator previews and publishes a saved restricted run with discussions. Ordinary private reviews post inline findings and a walkthrough. Their comments do not yet have dashboard discussion sync.

## The three GitHub surfaces

| Where | First question | Action |
|---|---|---|
| Conversation | What changed in this review and what still needs attention? | Open the most severe finding first. Expand **More discussions** for additional issues. |
| Files changed | What did the reviewer flag on this line? | Read the finding in context. Reply, disagree, ask a teammate, or resolve this one conversation. |
| Checks | Does the current revision meet the configured review policy? | Check the exact commit and remaining requirements. Run a new review after addressing gaps. |

Argus updates one summary and submits new comments together in a GitHub `COMMENT` review. That lets a developer use GitHub's native conversation navigator and [batching behavior](https://docs.github.com/en/pull-requests/how-tos/review-pull-requests/commenting-on-a-pull-request). A PR author or someone with write access can resolve a conversation. The command to resolve a conversation is GitHub's own button. Argus never submits approval as a side effect.

### A worked example

A PR changes how a list is sorted. Argus posts a finding that equal scores lose their original order. A maintainer replies `Intentional: The product requires newest items first.` and links to the spec. The team can resolve the discussion even if no code changes. An administrator can separately mark the finding incorrect. Neither action should change how other repositories are reviewed.

If the author instead pushes a fix, GitHub may label the old line outdated. A reviewer can read the reply and latest diff before resolving it. With restricted reviews, a maintainer still approves the new head and base. Until that review finishes, the old coverage describes only the old revision.

## When a concern comes up again

Open **File history** next to a confirmed finding to see [earlier reviews of the path](finding-history.md#see-earlier-findings-on-a-file), including ratings and linked discussions. This view is local.

Open **Edit context → [Resolved discussions](briefing.md#resolved-discussions)** to change which explanations the provider sees. Both current and merged PRs are included by default. Choose **This PR only** for later pushes or **This PR and merged PRs** to include matching edits from earlier PRs. Put the decision and reason in a single plain-text reply. Keep links and longer supporting material in separate replies. Argus checks the current revision independently.

## Keeping test examples out of product feedback

[Greptile](https://www.greptile.com/docs/code-review/controlling-nitpickiness) offers file exclusions alongside review settings. Argus has a narrow project setting for teams whose repository contains intentional examples of incorrect code. It defaults to reviewing all paths.

In **Projects → Edit settings → Synthetic fixture directories**, enter one directory pattern per line. For example, a benchmark containing paired source snapshots can use the following two entries.

```text
benchmarks/*/*/base/**
benchmarks/*/*/head/**
```

A single star matches one directory. The final double star matches its descendants. The first directory must be literal. Patterns start at the repository root, are case-sensitive and accept only letters, digits, dots, underscores and hyphens in literal components. Use at most 16 patterns and 256 characters per pattern. Leave the field empty to clear the setting.

Review the preview before starting a restricted review. For the example above the harness, case descriptions and expectations remain in scope. A file under a matched directory will receive no model task, even if somebody adds production code there. Keep these directories separate from application code. The repository cannot change the setting. A settings change invalidates an existing preview.

Project rules and the dependency summary still use the complete inventory. The setting does not redact files from maps or related context. GitHub receives the number of fixture paths outside model scope. Binary and unverified paths remain visible separately. A review containing only fixtures cannot certify any files.

## State and ownership

| Signal | Authority | What it can change |
|---|---|---|
| Posted, missing, or delivery uncertain | GitHub App write and readback | Which links Argus can show and whether a retry is needed |
| Open or resolved | GitHub thread | Whether the conversation is still active |
| Current or outdated | GitHub diff | Whether GitHub still places the thread on the current diff |
| Reply count | GitHub thread | A cue to read the discussion on GitHub |
| Helpful, incorrect, duplicate, or follow-up | Private operator feedback | The local rating for this finding and run |
| Partial, completed, or failed | Review evidence for this base and head | The run result and configured check |

Resolution can be reversed. An outdated discussion can remain open. A reply does not settle a discussion. Missing data cannot establish a fix. A rating has no effect on the GitHub thread. None of these signals automatically becomes project memory.

## Publication and recovery

1. Validate the project, installation, visibility, open PR, base branch and both commits. Check manual consent for the restricted revision. A saved review has a separate expiring approval bound to the preview. It starts no model work.
2. Screen the saved findings once for both surfaces. Keep the original finding index even after severity sorting. A legacy result only retains the title, location, severity and confirmations. Do not invent an explanation or a suggested patch.
3. Read the App's existing summary and review roots. Compare authenticated App authors and coordinates. Ignore replies and copied markers. Reuse a matching root where GitHub still maps it to the relevant line. Preserve replies and human resolution decisions.
4. Submit new roots in one review at the checked head. Read back the accepted comments. Turn confirmed root IDs into discussion links. Maintain one index. If delivery is incomplete, show which links could be confirmed. A retry reconciles existing roots before it writes anything.
5. In the dashboard, sync the metadata when reviewing a discussion. A failed or incomplete sync keeps the last successful snapshot. Status uses the time of that snapshot. A counts-only summary does not delete existing conversations.

## Decisions from other reviewers

| Observed behavior | Decision for Argus |
|---|---|
| [A Copilot user describes explaining the same suggestion repeatedly](https://github.com/orgs/community/discussions/190751). [Qodo](https://docs.qodo.ai/core-concepts/pr-history) considers earlier discussions and outcomes. | Check explanations on the current PR first. Offer a saved option to include a resolved explanation when a new edit replaces the exact line from a merged PR. Keep ratings local. |
| [Bugbot](https://cursor.com/blog/bugbot-learning) learns rules from feedback. [GitHub](https://docs.github.com/en/rest/pulls/comments) exposes the original commit and line on a review comment. | Check the original line before reusing an explanation. A single dismissal never becomes a standing rule. |
| [CodeRabbit walkthroughs](https://docs.coderabbit.ai/pr-reviews/walkthroughs) give an overview separate from inline review. [Review profiles](https://docs.coderabbit.ai/configuration/quickstart) control which findings go inline. | Keep the index compact. Give each selected finding a separate conversation. Never turn a file link into a substitute for a discussion. |
| [CodeRabbit chat](https://docs.coderabbit.ai/guide/chat) distinguishes questions, acknowledgments and conversations directed at someone else. [Learnings](https://docs.coderabbit.ai/knowledge-base/learnings) make team preferences reusable. | Ship native human replies independently of model chat. Public replies cannot trigger a model, change policy or teach another project. |
| [GitHub Copilot](https://docs.github.com/en/copilot/how-tos/copilot-on-github/use-copilot-agents/copilot-code-review) can repeat findings after re-review. [Greptile](https://www.greptile.com/changelog) supports follow-up in context. | Preserve a single thread for a matching observation. A rerun should not create new notifications for the same finding. |
| [GitHub users report difficulty finding unresolved conversations](https://github.com/orgs/community/discussions/7638). [CodeRabbit documents a separate approval recheck for Azure DevOps](https://docs.coderabbit.ai/changelog). | [Check current threads](review-trust.md#checking-replies-before-a-rerun) links directly to the outstanding work across revisions. Argus rechecks blocked discussions automatically on the same revision. |
| [Greptile's MCP workflow](https://www.greptile.com/docs/mcp/auto-fix) tracks later file edits. [Qodo](https://docs.qodo.ai/code-review/track-resolved-findings) distinguishes fixed, dismissed and outdated findings. [CodeRabbit](https://docs.coderabbit.ai/guides/code-review-overview) separates outdated comments from verified fixes. | Keep discussion state, line freshness and code verification independent. Require evidence from the new revision before making any claim of a fix. |

## Acceptance scenarios

| Scenario | Expected outcome |
|---|---|
| Thirty eligible findings on thirty lines | One review, thirty independently addressable roots, one summary with thirty discussion links |
| An operator repeats the exact publication | No second review and no duplicate roots |
| A person replies or closes one thread | Only that thread's metadata changes on sync. Coverage, local ratings and checks stay intact. |
| A resolved thread still lacks a reason | The on-demand lookup links to the thread, even on an earlier revision. This leaves the recorded check and the report's last sync intact. |
| A review finishes, including a clean rerun | Reconcile the App's roots, replies and resolution state across the PR. Require [a reason](review-trust.md#replying-to-a-finding) and resolution for every Argus thread. Keep counts only. |
| A later push moves a line | Reuse the thread only when GitHub still maps it and the finding matches. Outdated or ambiguous coordinates deserve separate attention. |
| A batch is accepted but the response is lost | Reconcile against GitHub before retrying. Do not fan out into single-comment retries. |
| A new revision arrives between preview and publish | Stop the stale publication. Require a fresh review of the changed revision. |
| A user copies an Argus marker into a reply | Ignore the reply when deciding what has already been published. |
| One page of thread state fails to load | Keep the previous timestamp and statuses. Never count missing data as resolved. |

### Beyond this release

Conversational model replies, command-driven resolution and automatic verification of fixes need separate designs. An explanation needs retained, publishable evidence and an authorized requester. A closure based on code needs a specific later commit, relevant test or behavioral evidence, and a way to reopen a mistaken closure. A new review that omitted a path, or simply failed to mention an old finding, provides neither.
