# Review approval and merge checks

**Approving a review authorizes Argus to process a revision.** GitHub enforces
merge rules separately. Argus never approves or merges a pull request.

## Starting a review

The [admission matrix](trust-matrix.md) shows how visibility, origin, author and draft status affect each entry point.

- **Automatic PR reviews** are off by default. On file-only workers,
  [Check GitHub automatically](outbound-reviews.md) records current PRs
  at setup, then checks for new eligible revisions without inbound delivery.
  As an alternative, signed
  [webhooks](webhooks.md) can trigger reviews for non-draft PRs on open,
  push, reopen or readiness for review. Both branches must belong to the
  same private repository. The author needs a valid GitHub `User` identity
  and `OWNER`, `MEMBER` or `COLLABORATOR` association.
- A user with one of those associations can comment `@argus review` on a
  private PR, including a draft, even with automation off. The project
  must be enabled. The command cannot waive the PR author or origin checks.
- For a manual review, choose **Run review**, select the project and PR,
  then **Preview revision**. Check both commit IDs, target branch, visibility
  and draft status. Confirm and select **Start review** within five minutes.
  The confirmation is single-use. Preview again after a failed submission,
  changed commits or changed settings.

Argus checks GitHub metadata before fetching and again before releasing
findings. A closed PR or unverifiable base repository stops the review.

## Restricted reviews

Public projects, fork contributions, bots and uncertain authorship or
source repository identity require manual approval and a file-only worker.
Argus verifies Git objects without checking out PR files. The worker starts
without repository files, project memory or organization memory.

**The model provider still receives changed text**, potentially with source
excerpts and dependency context. Check the provider before confirming.
Incomplete or oversized evidence can stop the review. Findings stay in
Argus. An enabled GitHub check can report a generic result.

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
   for ordinary publishing, and [Checks write](https://docs.github.com/en/rest/checks/runs#create-a-check-run)
   for merge checks. [Issues write](https://docs.github.com/en/rest/reactions/reactions#create-reaction-for-an-issue-comment)
   enables optional command reactions. Previews request only Metadata and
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
