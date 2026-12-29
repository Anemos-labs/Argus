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

Public projects, fork contributions, bots and uncertain authorship or
source repository identity require manual approval and a file-only worker.
Argus verifies Git objects without checking out PR files. The worker starts
without repository files, project memory or organization memory.

**The model provider still receives changed text**, potentially with source
excerpts and dependency context. Check the provider before confirming.
Incomplete or oversized evidence can stop the review. Restricted findings
stay in Argus by default. An enabled GitHub check can report a generic result.

## GitHub reports for restricted reviews

Argus can maintain one comment in the PR conversation. **Anyone can read a
report on a public PR.** Choose how to authorize publication.

- **Future runs.** In **Projects → Edit settings**, enable
  **Publish restricted review reports on GitHub** and save. The revision
  preview shows that approving the review also authorizes a report with
  findings and counts. Each restricted revision still needs manual approval.
  This setting leaves existing runs and ordinary private reviews unchanged.
- **One saved run.** Open the run in **Reviews** and choose **Preview GitHub
  report**. Check the repository, PR, commits and exact comment. Select
  **Findings and counts** or **Counts only**, confirm the text and choose
  **Post to GitHub**. Changing the contents requires fresh confirmation.
  This works with the project option off and leaves it off. Posting a saved
  result starts no model work.

Both paths require an enabled project, the same repository and current PR
revision, and a completed or partial manual restricted review with at least
one verified path. If the head or base changes, review the new revision.
A later publication replaces the App's previous report on that PR. Turning
the setting off leaves the existing GitHub comment in place.

Both formats include commit links, path coverage, severity counts and the
number of pending dependency or build checks, if any. **Findings and counts**
adds screened titles, links to specific lines at the reviewed head, and
confirmation counts. Argus withholds rows
that fail screening or exceed the comment limit. The report excludes source
excerpts and raw model answers. Screening can miss private information.
Leave the setting off and inspect each preview if disclosure needs human
review. **Counts only** omits finding titles and locations.

**Report posted** confirms delivery. A partial report describes only the
checks that finished. If the merge check is enabled, an incomplete review
still produces `action_required`.
Publishing cannot clear a safeguard, record supply-chain verification or
change a check conclusion. If delivery is unconfirmed, check the PR for an
existing comment before retrying.

## Supply-chain evidence

**Review safeguards** shows up to one path per flagged category. Inspect the
full diff, including removals and renames, for manifests, lockfiles,
registry settings, build or release automation, vendored code and submodules.
Matching known paths can miss other inputs.

Independently check publishers, sources, checksums, image digests and
upstream revisions as applicable. Only then confirm every item on the
[verification checklist](verification-checklist.md) in a fresh preview.
Leave all items empty to review again without recording verification.
Completing the checklist links the new run to a completed review awaiting
verification for the same project, PR, head, base, target branch and
restriction level. The service validates the checklist again at dispatch
and compares it with the categories found in the fresh diff. Only a completed review with matching checks retains
**the operator’s attestation**. Argus does
not verify artifact signatures or validate the operator's evidence. Other
[project rules](../internal/policy/README.md) and review thresholds still apply.

## Enforcing a check on GitHub

1. Grant the App [Metadata read](https://docs.github.com/en/rest/repos/repos#get-a-repository)
   and [Contents read](https://docs.github.com/en/apps/creating-github-apps/registering-a-github-app/choosing-permissions-for-a-github-app),
   [Pull requests write](https://docs.github.com/en/rest/pulls/reviews#create-a-review-for-a-pull-request)
   for ordinary reviews and [PR conversation reports](https://docs.github.com/en/rest/issues/comments#create-an-issue-comment),
   and [Checks write](https://docs.github.com/en/rest/checks/runs#create-a-check-run)
   for merge checks. [Issues write](https://docs.github.com/en/rest/reactions/reactions#create-reaction-for-an-issue-comment)
   enables optional command reactions. Revision previews request only Metadata and
   [Pull requests read](https://docs.github.com/en/rest/pulls/pulls#get-a-pull-request) for one repository.
2. In project settings, change **GitHub merge check** from **Off** to
   **Critical and high findings** or **Any confirmed finding**. Off sends
   no check. Run a trial PR so the repository has a
   [successful check within the past seven days](https://docs.github.com/en/pull-requests/how-tos/merge-and-close-pull-requests/troubleshooting-required-status-checks).
3. In GitHub **Settings → Branches**, [edit or add a classic protection rule](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/managing-a-branch-protection-rule)
   targeting each intended base branch. Require pull requests, enable
   **Require status checks to pass before merging**, add **Argus / review**
   and select the installed Argus App as the [expected source](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#require-status-checks-before-merging).
   For strict coverage, require up-to-date branches and disallow bypasses,
   including administrators. Save and verify the rule on a new PR.
4. If using an [active branch ruleset](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/creating-rulesets-for-a-repository)
   instead, apply the same target and checks. GitHub documents extra
   [App source selection conditions](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-rulesets/available-rules-for-rulesets#require-status-checks-to-pass-before-merging),
   including `statuses:write`, a recent check run and an existing required
   check. Argus itself writes check runs using `checks:write`.

## Reading the result

**Completed** describes the run. Check the GitHub conclusion before merging.
For checks that started, Argus applies these outcomes in order.

| Condition | Conclusion |
| --- | --- |
| Canceled or skipped review | `cancelled` |
| Incomplete or failed review | `action_required` |
| Unmet project rule | `failure` |
| Pending supply-chain verification | `action_required` |
| Confirmed finding at the selected threshold | `failure` |
| Unresolved concern at that threshold | `action_required` |
| No condition above applies | `success` |

The check targets the PR head. If no review starts, a required check can
stay pending. Preview and run the current revision manually. Argus does
not handle [merge queue](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/configuring-pull-request-merges/managing-a-merge-queue)
`merge_group` commits.
