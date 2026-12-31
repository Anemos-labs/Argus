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

If the target branch advances, GitHub can still show the commit where
the PR branched off. Argus checks that commit against the actual branch
and PR history. It accepts a difference only when Git finds that exact
commit as the [single merge base](https://git-scm.com/docs/git-merge-base).
The review covers the [PR changes](https://docs.github.com/en/pull-requests/collaborating-with-pull-requests/proposing-changes-to-your-work-with-pull-requests/about-comparing-branches-in-pull-requests).
Changes made only on the target branch stay out of the diff. If that
branch moves again during this review, Argus withholds stale results.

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
restricted review with at least one file verified in full or reviewed in part. The open PR, repository,
target branch, head and base must still match. If either commit changes,
review the new revision.

| Saved report format | What reaches GitHub |
| --- | --- |
| **Inline discussions** (default when available) | A [summary](review-discussions.md#reading-the-pr-comment) with screened titles when space permits, line links and a separate thread per distinct eligible finding. Argus groups new threads in one `COMMENT` review. |
| **Findings and counts** | One report with screened titles, confirmation counts and file links. Creates no inline threads. |
| **Counts only** | One summary without finding titles or locations. Creates no inline threads. |

Each format can include a local command to identify [skipped files and
related tests](review-discussions.md#reading-the-pr-comment). It uses
the two commit IDs. **What to test** can show a fixed category and
before and after counts with a suggested check. For example, a change
from two to three required interface properties suggests trying an
object with the older shape. The suggestion omits file locations,
declaration names, values and code.

When an unchanged test links to a verified edit, the comment can show
how many edits also have tests in the PR. Only counts go into this tip.
Argus keeps test paths and the links between files out of it.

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
**Argus rechecks automatically.** Allow about a minute on a quiet server.
Argus reads the current threads and updates the existing GitHub check.
It doesn't run another model review or post more comments.

- All Argus threads across revisions must have a valid reason and be resolved.
- To clear a confirmed finding this way, its current thread must match the
  reviewed commit, file, line and title. Argus compares the title as
  formatted for GitHub, so operators like `>` and names with underscores
  still match. A missing or outdated thread can't clear a finding.
  A new revision needs its own review.
- Required rules and strict checks still apply. Partial coverage alone
  leaves a neutral check. Reopening a thread or removing a required reply
  can block the PR again.

Argus checks the latest retained review on an open PR with the same head,
base commit, target branch and check mode. If GitHub can't verify the
threads or check identity, Argus leaves the check alone.

### Checking replies before a rerun

On an open PR with a completed or partial review, open **PR discussion requirements → Check current threads**.
This reads GitHub across all revisions without starting a model or posting to the PR.
Argus lists each thread that still needs a reply or resolution once. A resolved
thread may still need a valid reason. **Outdated** means the line has changed.

Open a thread on GitHub, [reply in that thread](#replying-to-a-finding) and
resolve the conversation as appropriate. Choose **Check again** to verify
the current list. If GitHub returns an incomplete list, inspect the PR directly.
This lookup is read-only. Automatic status updates run separately.
Project rules and finding thresholds still apply.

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
change a check conclusion. Read the [recorded result](#reading-the-result)
for any separate blocker.

## Scope of model review

Restricted manual reviews on file-only workers can exclude [synthetic example directories](review-discussions.md#keeping-test-examples-out-of-product-feedback) from model assignments. This applies only after Argus inventories the full change and evaluates requirements. GitHub reports show total changed paths and distinguish excluded examples from unverified paths. An operator can change the list in project settings and must approve the revised preview.

## Supply-chain evidence

Argus reviews [dependency and build files](supply-chain.md) automatically on
all projects. **Dependencies and builds** shows one example path per category
and supported version changes. These labels never decide whether a PR passes.

An earlier GitHub check can still ask for manual verification. Choose
**Run again** for a new decision on the current revision. Older decisions
remain in the saved report. Argus never records a new human decision.

If coverage is incomplete, expand the omitted paths in **Review coverage**.
Argus shows up to 100 screened file labels and why each was omitted.
GitHub receives counts only.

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
  [Reply to each thread](#replying-to-a-finding), resolve it and let Argus refresh the check.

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

### If GitHub didn’t confirm the check

Open **Review queue → Merge checks** and select the report. Choose
**Checks on GitHub** and look for **Argus / review** on the same commit.
If it finished, follow the result there. You can still read the saved
findings and coverage in Argus.

If the check is missing, confirm the App has **Checks write** access.
If it’s still in progress after the review ended, check GitHub availability
and App access before running the review again. A required check can keep
a PR waiting until GitHub receives the result.

When GitHub loses a reply, Argus uses a random [check reference](https://docs.github.com/en/rest/checks/runs#create-a-check-run)
to look up that attempt. It can resend the same final result once, only
when the matching check is still in progress. This does not start another
review or repeat PR comments. Argus leaves a different result alone.

## Reading the result

**Neutral** means Argus did not finish the review and this check does not
block merging. [GitHub accepts neutral checks](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks)
even when required. This can happen with **zero files verified**. Check the
coverage before relying on the result. You can keep working without a retry.

**Completed** describes the run. Check the GitHub conclusion before merging.
An unconfirmed concern is a location that lacked independent agreement.
It stays in Argus for inspection. Resolving a GitHub thread has no effect
on that evidence.

### If Argus misses a file

**Partial coverage** means some changes still need review. When Argus can name the missed files, the report shows short lists next to the result. Open **View gaps** for longer lists or older reports. Check the full diff if the list is incomplete.

A file can lack independent readers, a final review or a valid line reference. Click a file link to see the reviewed revision. For a deleted file the link opens the version before deletion.

Argus can still review the other files when one exceeds a [size or line
limit](evidence.md#large-changes), is binary or has an unsupported type.
Retries on the same revision generally leave those gaps unchanged.
If Git cannot list every changed path, Argus cannot start a review.

If Argus verifies 11 of 12 files, it keeps the results from those 11 even when reviewers checked all 12 together. On parallel Heimdallm reviews, Argus can retry just the missing file within the original time and budget. Starting a new review from the dashboard starts over.

The usual sharing and blocking rules apply. A confirmed finding in one of the 11 files can still block the check. A restricted review with sharing off keeps findings and counts local.

The GitHub check explains what the result means for merging.
Unrestricted reviews and authorized PR reports can include counts of
files over a limit or with unsupported types. Restricted checks stay
generic. Open Argus for omitted file names and individual reasons.

### If time runs out

Argus stops asking reviewers for more work at the project time limit.
A pass is a group of changes the reviewers check together. Argus can publish
findings from verified sections. A file split across passes counts as
verified once all its sections pass.

After a timeout, Argus can use up to 15 more seconds to recheck the
revision, project access and policy and publish existing results. This
adds no model calls. GitHub discussion checks and delivery of the final
status have separate time limits. A new commit, a changed policy or a
cancellation can still stop publication.

If no other issue blocks merging, you can keep working. **View gaps**
shows which changes still need a look when the file names are available.
Starting another review begins from scratch and can use more credits.

### What to do when the privacy filter withholds a file

1. Open **View gaps** in the local report. **Possible credential hidden**
   means Argus could send some edits. Read the note beside the file.
   It tells you whether Argus hid individual lines, a whole example
   or declaration, or [everything after a certain point](evidence.md#why-part-of-a-file-can-be-missing).
   **Withheld by the privacy filter**
   means the whole file stayed out of the review. The report counts a file
   as reviewed in part once all its visible sections pass.
   When Argus can verify the location, the path links to a line at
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
the supported syntax. For a single JavaScript or TypeScript authorization
header, Argus also recognizes the fixed [Bearer scheme](https://www.rfc-editor.org/rfc/rfc6750#section-2.1)
joined to a common variable name in a `headers` property. Header values
containing a literal credential still trigger screening.
Unrecognized expressions, arbitrary string arguments,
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
severity. Both columns include the saved project rule results
and discussion status. Comparing options leaves the saved
result, GitHub and the project settings unchanged.

After GitHub accepts the result of a completed review, Argus saves the
finding rule and the reason it sent. If the check needs work, the first
shortcut leads to the issue that decided the result. For example, if a confirmed
finding blocked the check and a discussion is open, resolving the
discussion alone cannot clear the finding.

**Used here** marks the saved rule when the example matches the recorded
result. Earlier reports may have only a message or a conclusion. Argus
never guesses the rule from today's settings. It skips the comparison
if the check didn't finish, discussion evidence is missing or the saved
findings were cut short. The examples cannot see later replies or file
changes.

For checks that started, Argus applies these outcomes in order.

| Condition | Conclusion |
| --- | --- |
| Canceled or skipped review | `cancelled` |
| Unmet project rule | `failure` |
| Confirmed finding at the selected threshold | `failure` |
| Strict mode enabled and an unconfirmed concern at that threshold | `action_required` |
| Open Argus thread, missing reason or unverifiable discussion state | `action_required` |
| Partial or failed review with no separate blocker | `neutral` |
| Completed review with no blocker | `success` |

The check targets the PR head. If no review starts,
[a required check can stay pending](#when-github-is-waiting). Argus does
not handle [merge queue](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/configuring-pull-request-merges/managing-a-merge-queue)
`merge_group` commits.

### Upgrading an existing project

The new result applies to future runs in every project, including strict
mode. An earlier check can still require action for missed files. Run a
fresh review of the current PR to update it. Project rules, findings at the
selected threshold and discussion requirements still apply.

The saved `all` and `high` settings treat unconfirmed concerns as advisory.

To block unconfirmed concerns too, enable the strict option before
resuming reviews. It saves `all-strict` or `high-strict`. Older versions
cannot read those values. Clear strict mode and save each affected project
before rolling back to an older version.
