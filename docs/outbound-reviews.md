# Review private pull requests with the dashboard closed

Use **Projects** to open an authorized repository, edit it and select
**Check GitHub automatically**. Save only if the selected provider may
process that project's code and publish eligible reviews. Leave **Manual**
selected until then. You can inspect the last check, next due time,
baseline and retry status on the project page.

## Prerequisites

- Use a live file-only worker, an installed [GitHub App](github-registration.md)
  and a configured [review provider](provider-setup.md).
- Choose an enabled private repository that is not a fork. No public URL
  or inbound GitHub delivery is needed. Closing the dashboard or the
  private admin tunnel leaves the service running.
- Confirm the provider, model team and [merge check](review-trust.md)
  policy. Automatic reviews consume provider capacity. A merge check
  only blocks merging when GitHub's branch rules require it.

## Which changes start work?

The first complete read records eligible open PRs without starting any
reviews. Use **Run review** to approve one of those revisions explicitly.
Later reads queue a new eligible PR, a new head commit on an existing PR,
or a draft becoming ready on a head that was never recorded. A PR number
plus head commit identifies a revision within its project. Editing the
title or base alone cannot request a second automatic review.

The [admission rules](trust-matrix.md) apply before queueing and again
when the worker reads GitHub. Both branches must belong to the same
private, non-fork repository. Missing provenance, bots, public PRs,
outside contributors and drafts do not qualify. A changed or closed PR
can be skipped before review or publication. Use the manual preview
for restricted reviews. Never treat an absent review as a passing check.

A project edit affecting review policy, a pause or a credentials change
requires another silent baseline. An ordinary service restart preserves
the committed baseline. A canceled or failed run may already have used
the provider. Its saved revision is not automatically retried. Inspect
**Reviews** and use a new manual preview if you want to run it again.

## Frequency and limits

- A successful check schedules the next one at least three minutes later.
  One reader serves all projects, with at least three seconds between
  starts. Contention, active work and GitHub limits can add delay.
  Failed checks wait 5, 10, 20, then 40 minutes between attempts.
- Each check has 30 seconds and reads up to four pages of 25 open PRs.
  Partial, inconsistent or unsupported results start no work. More than
  100 open PRs require manual selection or signed events.
- At most one new revision is queued per successful check. The lowest
  eligible PR number goes first. Later checks read GitHub again, so
  intermediate commits and PRs that close quickly can be missed.
- Up to 1,024 revisions are retained per project, including the baseline.
  If the remaining space cannot hold all new eligible revisions, the
  check stops. Use manual reviews. These records prevent repeated work,
  including after a restart. They do not count successful reviews.

**Signed webhooks** provides a separate event-driven mode for an
installation with a configured [webhook endpoint](webhooks.md). Enabling
outbound checks replaces automatic PR events on that project. Signed
comment commands and default-branch map updates still require webhook
delivery. **Settings → Emergency pause** stops new model work across
every organization.
