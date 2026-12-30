# Review private pull requests with the dashboard closed

Open the project in **Projects** and choose **Edit settings**. Select **Check
GitHub automatically** and set the **Daily start limit**. Save only if the provider
may process this project's code and Argus may publish eligible reviews.
For console-only reviews, choose **Manual** and leave signed commands off.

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

For a specific PR, open [**Open PRs**](github-inbox.md#why-hasnt-a-review-started).
You can see why it needs a manual start or when Argus expects to check
again. Checking the list never requests a review.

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

A project policy change, a pause or a credentials change requires another
silent baseline. An ordinary service restart preserves the saved baseline
and recorded revisions. Polling will skip a recorded head even if its review
was canceled before starting. Check **Reviews** and use a fresh manual
preview to retry.

## When the daily limit is reached

The [daily allowance](review-trust.md#daily-review-starts) defaults to
**4 starts per project** and includes signed commands. **Fully reserved**
means pending jobs hold the remaining slots. **Limit reached** means the
project has used its allowance. Polling stops until **00:00 UTC** or until
you raise the limit above the number of starts.

The first complete check after that stop records a new baseline without
queuing reviews. Use **Run review** for PRs that arrived or changed during
the pause. A routine midnight reset with slots left keeps the existing
baseline.

## Frequency and limits

- A successful check schedules the next one at least three minutes later.
  One reader serves all projects, with at least three seconds between
  starts. Contention, active work and GitHub limits can add delay.
  On a temporary GitHub API failure, Argus retries after 5, 10, 20,
  then 40 minutes, repeating the 40-minute delay. The saved baseline
  stays intact. Still-open changes can qualify when checks recover.
- Each check has 30 seconds and reads up to four pages of 25 open PRs.
  A failed read or an incomplete list uses no review slot. A GitHub error
  after a review starts still counts. With more than 100 open PRs, use
  manual selection or signed events.
- At most one new revision is queued per successful check. The lowest
  eligible PR number goes first. Later checks read GitHub again, so
  intermediate commits and PRs that close quickly can be missed.
- Up to 1,024 revisions are retained per project, including the baseline.
  If the remaining space cannot hold all new eligible revisions, the
  check stops. Use manual reviews. These records prevent repeated work,
  including after a restart. They do not count successful reviews.

**Signed webhooks** is an alternative to polling for automatic PR events.
Optional [signed commands](webhooks.md) and default-branch push events
require a webhook endpoint. **Check the code map daily** works independently
without a webhook or model calls. Use [Emergency pause](model-control.md)
to stop model work across all organizations.

When registration records a change to public visibility, Argus clears automatic
review consent, command access and daily map checks. Re-enable the intended
options explicitly if the repository later becomes private again.
