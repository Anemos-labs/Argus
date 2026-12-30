# Review approval and merge checks

**Review approval covers the displayed revision and publication policy.**
GitHub enforces merge rules separately. Argus never approves or merges a
pull request.

## Starting a review

The [admission matrix](trust-matrix.md) shows how visibility, origin, author and draft status affect each entry point.

- **Automatic PR reviews** are off by default. On file-only workers,
  [Check GitHub automatically](outbound-reviews.md) records current PRs
  at setup, then checks for new eligible revisions without inbound delivery.
  Signed [webhooks](webhooks.md) can instead trigger a review when a PR
  opens, reopens, gets a new head commit or becomes ready for review.
  Both branches must belong to the same private repository.
  The author needs a valid GitHub `User` identity
  and `OWNER`, `MEMBER` or `COLLABORATOR` association.
- **Signed commands** are off by default. In **Review settings**, select
  **Allow @argus review commands** to let users with one of those
  associations request reviews on eligible private PRs, including drafts.
  The label uses your configured bot name. This requires signed comment
  delivery and works independently of the PR review mode. For console-only
  reviews, choose **Manual** and leave commands off.
- For a manual review, choose **Run review**, select the project and PR,
  then **Preview revision**. Check both commit IDs, target branch, visibility
  and draft status. Confirm and select **Start review** within five minutes.
  The confirmation is single-use. Preview again after a failed submission,
  changed commits or changed settings.

Argus checks GitHub metadata before fetching and again before releasing
findings. A closed PR or unverifiable base repository stops the review.

## Daily review starts

In **Edit settings**, enable an automatic mode or signed commands to set
**Daily start limit** to **1–100** per project. The default is **4**.
Signed PR events, outbound checks that start reviews and signed commands
share one allowance. It resets at **00:00 UTC** using the service clock.
Manual console approvals, map updates and evaluations use no slots.

**Daily review starts** shows started and pending counts. Pending jobs
reserve slots. Canceling or replacing a waiting job releases its reservation.
Argus checks the limit again and saves the start before the worker checks
repository access. If the save fails, Argus cancels the job before provider
work. A job queued before midnight counts on the UTC day it starts. A later
skip, failure or cancellation still counts, even if the worker never
reaches the provider.

Lowering the limit leaves past starts and running reviews intact. If two
reviews have started and you lower the limit to one, the display shows
**2 of 1**. Excess queued requests are skipped at dispatch. Raising the
limit makes any remaining slots available. Changing modes or providers,
pausing, restarting and pruning history all preserve the day's starts.
If **Starts blocked** appears with slots remaining, check the service clock.
Argus blocks new automatic and command starts when the service date falls
behind the last recorded UTC day.

One review can use several model sessions. Check the provider's billing
records to reconcile [reported usage](operations.md#checks-and-provider-usage)
and charges. The [global pause](model-control.md) also blocks manual reviews
and live evaluations.

## Restricted reviews

Every PR uses the [same isolated source access](evidence.md). The term “restricted” describes which revisions require approval, which notes can be shared and where findings can be posted.

Public projects, fork contributions, bots and uncertain authorship or
source repository identity require manual approval and a file-only worker.
Argus verifies Git objects without checking out PR files. The worker starts
without repository files, project memory or organization memory.

**The model provider receives the changes and may receive selected source, tests and documentation** from the PR revision. See [what reaches a reviewer](evidence.md). Check the provider before confirming.
If the project enables [earlier versions](briefing.md#earlier-versions), the provider can also receive code removed before the PR. The preview shows this saved setting. Incomplete or oversized evidence can stop the review. Restricted findings
stay in Argus by default. An enabled GitHub check can report a generic result.

The preview also shows whether the provider can see [short explanations
from resolved Argus discussions](briefing.md#resolved-discussions) on this PR alone
or also from merged PRs where the new change replaces the same line.
This setting is independent of source history and permission to post results.

## GitHub reports for restricted reviews

The summary in **Conversation** shows the reviewed commits, coverage, severity
counts and pending safeguards. Individual findings can have their own threads
under **Files changed**. **Anyone can read both on a public PR.**

- **Future runs.** Open a project and choose **Edit GitHub settings**. Enable
  **Post a summary and inline comments on GitHub** or, on deployments without
  inline discussions, **Post a summary on GitHub**. Check the publication
  notice before approving each revision. The setting leaves past runs
  and ordinary private reviews unchanged.
- **One saved run.** Open the run under **Reviews → Preview GitHub report**.
  Choose a format and inspect the repository, commits, summary and any inline
  comments. Confirm the preview and choose **Post to GitHub**. Changing the
  format requires fresh confirmation. Posting a saved run leaves the project
  setting unchanged and starts no model work.

Both paths require an enabled project and a completed or partial manual
restricted review with at least one verified path. The open PR, repository,
target branch, head and base must still match. If either commit changes,
review the new revision.

| Saved report format | What reaches GitHub |
| --- | --- |
| **Inline discussions** (default when available) | One summary with a file index and a separate diff thread per distinct screened finding. Argus groups new threads in one `COMMENT` review. |
| **Findings and counts** | One report with screened titles, confirmation counts and file links. Creates no inline threads. |
| **Counts only** | One summary without finding titles or locations. Creates no inline threads. |

All three formats update the same summary comment. An earlier report with
file links alone has no individual discussions. To add them, preview the saved
run with **Inline discussions** and approve that publication. Argus reuses
its matching threads on the same PR by path, line and title. It leaves resolved
threads closed. Switching formats or disabling reports leaves existing
discussions on GitHub.

Argus excludes source excerpts and raw model answers from its comments.
Some findings may be withheld by screening or size limits. Screening can miss
private information. Leave publication off and inspect each saved preview if
disclosure needs human review.

### Replying to a finding

Choose **Open discussion** on a linked finding or open **Files changed** on
GitHub. With the merge check enabled, every inline thread started by the
installed Argus App requires an explanation from a GitHub user classified
as an owner, member or collaborator. Start a reply **in that thread** with
one of these decisions and give evidence in your own words.

- `Fixed: Added a regression test and guarded the redirect in the linked commit.`
- `False positive: The caller validates the branch before dispatch.`
- `Intentional: The product spec requires newest items first.`
- `Not applicable: This release no longer includes that adapter.`

Use at least three distinct explanatory words. A link, an acknowledgement
or a code excerpt alone is insufficient. Argus checks the reply format and
author association. Maintainers still need to verify the explanation.

After checking the evidence, the PR author or a user with write access can
choose [**Resolve conversation**](https://docs.github.com/en/pull-requests/how-tos/review-pull-requests/commenting-on-a-pull-request#resolving-conversations).
Then **run the review again**. Argus checks all revisions, including outdated
threads, even if the new review has no findings. A reply cannot override
a required rule, a severity threshold or a missing supply-chain check.
The check reflects the discussion state when the review finished. Rerun
after editing or deleting an explanation. Argus never resolves discussions
automatically or sends model replies.

### Checking replies before a rerun

If an open PR has a blocked discussion check, open **PR discussion requirements → Check current threads**.
This reads GitHub across all revisions without starting a model or posting to the PR.
Argus lists each thread that still needs a reply or resolution once. A resolved
thread may still need a valid reason. **Outdated** means the line has changed.

Open a thread on GitHub, [reply in that thread](#replying-to-a-finding) and
resolve the conversation as appropriate. Choose **Check again** to verify
the current list. If GitHub returns an incomplete list, inspect the PR directly.
The saved result stays unchanged until a new review publishes a new check.
Project rules, findings and supply verification still apply.

The console's `POST /api/runs/{id}/discussions/check` uses the saved project's
read-only installation access. It returns counts and the original comment IDs
and status flags for outstanding Argus threads. This check discards reply text and
author details during reconciliation. The console drops the list on close.

Use **Sync discussions** to refresh reply counts, resolution and outdated
status. When **Open discussion** takes you to another tab, Argus also
checks once when you return to the same review. Status is unknown before the first successful sync. The console's
`POST /api/runs/{id}/report/sync` reads GitHub and stores thread metadata
without reply text or author identities. Sync leaves [local ratings](feedback.md)
unchanged. A resolved or outdated thread does not establish that the code
was fixed.

Summary delivery and inline delivery can succeed separately. If either is
unconfirmed, inspect the PR before retrying. Publishing and syncing cannot
record supply-chain verification or change a check conclusion. A partial
review still produces `action_required` when the merge check is enabled.

## Scope of model review

Restricted manual reviews on file-only workers can exclude [synthetic example directories](review-discussions.md#keeping-test-examples-out-of-product-feedback) from model assignments. This applies only after Argus inventories the full change and evaluates requirements. GitHub reports show total changed paths and distinguish excluded examples from unverified paths. An operator can change the list in project settings and must approve the revised preview.

## Supply-chain evidence

**Review safeguards** shows up to one path per flagged category. Inspect the
full diff, including removals and renames, for manifests, lockfiles,
registry settings, build or release automation, vendored code and submodules.
Matching known paths can miss other inputs.

Independently check publishers, sources, checksums, image digests and
upstream revisions as applicable. Only then confirm every item on the
[verification checklist](verification-checklist.md) in a fresh preview.
Leave all items empty to review again without recording verification.
Use **Run again** to preview a checklist for the same project, PR, head, base, target branch and restriction level. A completed review qualifies. A partial review qualifies only when Argus inventoried the entire change, verified at least one path and reconfirmed the revision and project at the end. Earlier partial reviews without that inventory record need a new review.

Argus rechecks the selected evidence at dispatch and compares answers with the categories in the fresh diff. A verified inventory can retain the operator’s decision even when the model could not inspect a binary or a withheld file. Coverage remains partial and the merge check remains `action_required`. A failed or canceled run cannot record the decision.

For new reviews, expand the omitted paths in the coverage section to inspect up to 100 screened filenames and the reason each was omitted. GitHub receives only the counts. Argus does
not verify artifact signatures or validate the operator's evidence. Other
[project rules](../internal/policy/README.md) and review thresholds still apply.

## Enforcing a check on GitHub

1. Grant the App [Metadata read](https://docs.github.com/en/rest/repos/repos#get-a-repository)
   and [Contents read](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/choosing-permissions-for-a-github-app),
   [Pull requests write](https://docs.github.com/en/rest/pulls/reviews#create-a-review-for-a-pull-request)
   for inline reviews and [PR conversation reports](https://docs.github.com/en/rest/issues/comments#create-an-issue-comment),
   and [Checks write](https://docs.github.com/en/rest/checks/runs#create-a-check-run)
   for merge checks. [Issues write](https://docs.github.com/en/rest/reactions/reactions#create-reaction-for-an-issue-comment)
   enables optional command reactions. Revision previews request only Metadata and
   [Pull requests read](https://docs.github.com/en/rest/pulls/pulls#get-a-pull-request) for one repository.
2. In project settings, change **GitHub merge check** from **Off** to
   **Critical and high findings** or **Any confirmed finding**. Both use
   confirmed findings. Choose **Also block on unconfirmed concerns** for
   strict mode at the same severity. Off sends no check.
   Run a trial PR so the repository has a
   [successful check within the past seven days](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks).
3. In GitHub **Settings → Branches**, [edit or add a classic protection rule](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/managing-a-branch-protection-rule)
   targeting each intended base branch. Require pull requests, enable
   **Require conversation resolution before merging** for live open threads,
   enable
   **Require status checks to pass before merging**, add **Argus / review**
   and select the installed Argus App as the [expected source](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#require-status-checks-before-merging).
   For strict coverage, require up-to-date branches and disallow bypasses,
   including administrators. Save and verify the rule on a new PR.
4. If using an [active branch ruleset](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/creating-rulesets-for-a-repository)
   instead, apply the same target and checks. GitHub documents extra
   [App source selection conditions](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets#require-status-checks-to-pass-before-merging),
   including `statuses:write`, a recent check run and an existing required
   check. Argus itself writes check runs using `checks:write`.

## When GitHub is waiting

Open **Argus / review** on the PR’s [latest commit](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks).

- **Expected** with no check run yet. In Argus, look for that revision in
  **Live activity**. A queued review still needs a slot. If no review is
  queued or running, check the App permissions, project settings and whether
  the revision needs [manual approval](first-review.md#review-a-real-pr).
- **In progress**. The check starts after Argus verifies the revision.
  Its title shows the last reported step. Open
  [Stage times](operations.md#why-is-my-review-taking-so-long) in Argus for
  the current step and outstanding replies.
- **Completed**. Read the title and summary for the decision. For example,
  a request to explain and resolve discussions can refer to earlier commits.
  [Reply to each thread](#replying-to-a-finding), resolve it, then rerun.

Progress updates use the original check, even if comments are off. They
contain fixed labels and guidance. File paths, reviewer counts, timings,
model responses and errors stay out of these updates. Argus sends up to
four changes, at least five seconds apart. Preparation steps have to last
six seconds to appear and can use at most two updates. Review and response
checks can appear after two seconds in that step.

Brief steps can pass between updates. A long review with multiple rounds
can reach the update limit before it finishes. Argus stops optional updates
on the first error and during the last 15 seconds of the job's time limit.
The final decision uses a separate request. Turning the check off disables both.

## Reading the result

**Completed** describes the run. Check the GitHub conclusion before merging.
An unconfirmed concern is a location that lacked independent agreement.
It stays in Argus for inspection. Resolving a GitHub thread has no effect
on that evidence.

**Partial coverage** means some changes still need review. Use **View gaps**
in the result when Argus has retained path labels. Check the full diff if
the list is incomplete. A file can be binary, withheld from the model, missing
part of the change evidence or awaiting a verified result. Repeating the same
revision can leave the same gaps and use more quota. Inspect the changes
privately before deciding whether to retry. A manual inspection or a completed
supply checklist cannot turn a partial review into a passing check.

The GitHub check gives general guidance for an incomplete review. Path labels
and omission reasons stay in the console. If a review failed, check the run
error in Argus before retrying.

### What to do when the privacy filter withholds a file

1. Open **View gaps** in the local report. Look for **Withheld by the privacy
   filter**. When Argus can verify the location, the path links to a line at
   the reviewed commit. Older reports or matches in removed text can show a
   path alone.
2. Check the complete diff locally. An assignment that resembles a credential
   can be an ordinary variable or test example. Keep the matched text out of
   comments. A credential that is actually in the repository needs separate
   handling under your project's incident process.
3. Review any other gaps before requesting another review. An unchanged
   revision will encounter the same filter on the same Argus version.

For complete added lines tied to Git, Argus recognizes simple TypeScript
declarations, selected null assignments and references to the same field
on another object in JavaScript, TypeScript and Go. The statement must fit
the supported syntax. Unrecognized expressions, arbitrary string arguments,
and credential-shaped values still receive the conservative check. Test
files have the same protection as application code. The filter can miss
sensitive text. Apply repository access policy independently.

### How unconfirmed concerns affect the result

For example, a completed review with zero confirmed findings and ten
unconfirmed concerns can pass **Any confirmed finding** if all other
requirements pass. With strict mode selected, the same review needs action.
Inspect the cited lines in the reviewed commit and run another review
after addressing any issues.

Open **Compare merge rules** in the report to see how the current check
logic would treat the evidence recorded for that review. Each row shows a
severity threshold. **Confirmed only** treats unconfirmed concerns as
advisory. **Strict** also requires action for unconfirmed concerns at that
severity. Both columns include the saved project rule results, supply
verification and discussion status. Comparing options leaves the saved
result, GitHub and the project settings unchanged.

New completed checks name the policy used in the local run message. Older
messages may omit it. Argus skips the comparison when the check did not
finish, discussion evidence is missing or the saved findings were cut short.
The comparison cannot see later replies, file changes or rule edits.

For checks that started, Argus applies these outcomes in order.

| Condition | Conclusion |
| --- | --- |
| Canceled or skipped review | `cancelled` |
| Incomplete or failed review | `action_required` |
| Unmet project rule | `failure` |
| Pending supply-chain verification | `action_required` |
| Confirmed finding at the selected threshold | `failure` |
| Strict mode enabled and an unconfirmed concern at that threshold | `action_required` |
| Open Argus thread, missing reason or unverifiable discussion state | `action_required` |
| No condition above applies | `success` |

The check targets the PR head. If no review starts,
[a required check can stay pending](#when-github-is-waiting). Argus does
not handle [merge queue](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/configuring-pull-request-merges/managing-a-merge-queue)
`merge_group` commits.

### Upgrading an existing project

The saved `all` and `high` settings now treat unconfirmed concerns as
advisory. The change applies to future runs. Earlier GitHub conclusions stay
on their original checks. Run a fresh review of the current revision to
apply the new behavior. Coverage, project rules, supply verification and
discussion requirements still apply in both modes.

To retain the previous blocking behavior, enable the strict option before
resuming reviews. It saves `all-strict` or `high-strict`. Older versions
cannot read those values. Clear strict mode and save each affected project
before rolling back to an older version.
