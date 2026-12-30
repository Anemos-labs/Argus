# Review performance

Open **Performance** to compare retained pull request reviews across projects and organizations. Check the number of observations beside each measurement. A project with few completed jobs can show a short completion time while most attempts fail or stop early.

On **Overview**, choose a date range before opening a metric. The reviews
page preserves the selected time window and filter. **Findings** opens
reports with any finding, including lower severities. A report can have
several findings. **Live jobs** includes running and waiting map updates
across all dates. Use **Clear filters** to return to the full history.

To act on an individual PR, open the **Review queue** on Overview. Within the selected organization it shows only the newest retained request per project and PR number. A new request supersedes the earlier one even while queued. A single PR can need both supply verification and a check review, so filter counts overlap. Select its report to inspect the exact revision. Confirm current branch rules and live status on GitHub. A missing queue entry does not establish that a PR has been reviewed.

## Why is my review taking so long?

Open **Overview → Live activity** and select the run. If GitHub is still
[waiting for a check](review-trust.md#when-github-is-waiting), first make
sure the review covers the latest commit.

| What you see | What to check |
| --- | --- |
| Waiting | A review or a map update occupies one job slot. Increasing the reviewer limit on a project cannot add slots. |
| Elapsed | Time since the job started, including preparation and GitHub publication. The deadline shows time left on the job. |
| Stage or This round | Time since the current step started. This clock resets when the same step starts again. |
| Stage times | Expand the longest stage to compare time spent mapping, finding context, reviewing and checking the replies. Each bar shows a share of elapsed time. |
| Finalizing the check | Argus is finishing the GitHub check. A completed review also checks discussions across the PR. |

For example, two review rounds of 14 and 31 seconds add up to 45 seconds
in **Stage times**. Eight reviewers working together for 31 seconds still
take 31 seconds. Time in the queue stays separate. Older reports can show
**Time in queue** and **Review time** without individual stage times.

For a parallel review, look at the label above the progress bar. **Search replies**, **Reviewer replies** and **Verification replies** each count answers for the current step. The bar starts over for a new step or group of assignments. Argus shows it only when it has consistent counts for all groups.

For example, **6 of 8** reviewer replies with **2 active** means two requests are still in progress. A single changed file can remain unverified while Argus checks the answers. Open **Usage and assignments** for model details, requests sent, token counts and file coverage. **Last event** shows when Argus last heard from a model process. A quiet interval alone cannot tell you whether a request is stuck.

After the review, open the verification count to see any recorded gaps. A review can fall short if too few answers cover the assigned changes or cite valid lines. Some earlier runs required a usable answer from every assigned reviewer. Their reports show the saved totals when available. A failed or partial review with zero findings leaves changes to check.

## Compare PR usage

Open **Performance → PR usage**. Choose **Multiple attempts** to find PRs
reviewed after several pushes. Choose **Same commits** to find repeat runs
without a change to the head, base or target branch. Select a PR to see
each finished attempt and open its report. You can also open **PR usage**
from **Sleipnir usage** on a report with at least two finished attempts.

For example, a PR has three attempts. A reviewer starts a second review
on the same commits, then starts a third after the base branch advances.
The history shows three attempts, two known revisions and one rerun.
Missing revision data stays unknown.

The table uses the current console history for the selected organization
and project. It excludes code maps, active jobs and deleted runs. The
aggregate scorecard is fetched separately and can refresh a little sooner
or later. Active time adds up dispatch-to-finish time across attempts,
including failures. Each row's bar compares that total with the longest
total in the filtered list. The dialog shows the queue wait separately.

Token totals add input and output once, including reported reasoning in
the output. Provider turns can include retries within an attempt. A dash
means no measurement. **Partial** means some attempts lack a value.
Open the row to see the sample counts. Dollar amounts use provider
reports before rounding. Argus does not assign a price to subscription
usage. Check the provider's bill for the final charge.

## Which reviews count

Each finished attempt counts once. The service keeps up to 200 finished jobs across all projects in newest admission order. Default branch scans share that storage limit. The scorecards exclude scans, queued and running jobs, removed projects, and records whose repository no longer matches the registration. Removing a project or pruning history can change every affected total. The result describes a rolling sample with no fixed time window.

The service groups reviews by registered project and by the owner in its configured repository name. It calculates organization and overall timings directly from the matching attempts. A busy project therefore contributes more observations than a quiet one.

- **Completed** means the review reached completion. A completed review can still report a failing check.
- **Partial** means the review ended with incomplete coverage or publication.
- **Failed**, **canceled** and **skipped** remain separate. Cancellation can occur while a job is waiting for a worker.
- **Unavailable** covers an unrecognized or missing final status.

**Repeat attempts** count additional reviews of the same project, PR number, head commit, base commit and target branch. Three retained attempts on one revision contribute three revision samples and two repeats. The denominator excludes attempts with missing or invalid revision information. Changing a branch or either commit starts another group. The history cannot distinguish an operator rerun from an automatic retry or show retries inside a provider request.

## Timings

| Measurement | Service timestamps | Included attempts |
|---|---|---|
| Queue wait | Admission to worker dispatch | Finished attempts with a recorded dispatch |
| Execution | Worker dispatch to finish | Completed reviews |
| Completion | Admission to finish, including queue wait | Completed reviews |

Execution includes repository access, analysis and publication. Each interval uses service timestamps and excludes missing, reversed or unrepresentable measurements. A missing dispatch still allows a valid end-to-end completion measurement. Completion and execution omit incomplete attempts, so read them alongside the outcome counts.

The median is the average of the middle two durations for an even sample. The 95th percentile uses the nearest rank, rounding 95% of the sample size up to the next integer. With fewer than 20 observations, this is the slowest recorded duration. Adding the median queue wait and median execution time generally gives a different value from median completion.

## Checks and provider usage

**Checks** counts recorded GitHub conclusions. Failure and action required signal work that may prevent a merge. Branch protection and repository rules determine whether a merge is actually blocked. The service cannot infer an absent conclusion from a review status, a finding or a policy setting.

**Provider usage** follows the route selected for each attempt at dispatch. Astra includes independent panels. Heimdallm includes validated model rosters. A worker may stop before contacting a provider. The started count can therefore exceed the number of usage samples.

Token totals use recorded positive input and output pairs, including observations from incomplete runs. Input includes cache reads and writes. Each review contributes its top-level counters once, even if multiple teams report the same work. Charges use positive reported USD amounts. A zero charge counts only for a completed run with a recorded token pair because an interrupted run can leave an unset charge at zero. Usage and charge totals may have different sample sizes. They can be incomplete and exclude subscription fees. Consult provider billing records for reconciliation.

Differences in project size, review depth, policy, traffic and availability can affect these measurements. They cannot establish model accuracy, savings or why a review succeeded. Use [matched benchmarks](benchmarks.md) to compare review configurations on labeled cases.

## Admin API

Authenticated `GET /api/operations` returns `all`, `organizations` keyed by configured owner, `projects` keyed by project ID and `sampleAt`. The timestamp is the latest recorded valid finish across included attempts in UTC, or `null` if none exists. Repeated reads do not advance it. Empty registered scopes still have a scorecard.

The response includes an `ETag` and `Cache-Control: no-store`. A signed-in client can hold the current snapshot in memory and send its tag in `If-None-Match`. An unchanged snapshot returns HTTP 304 with no body. Discard the snapshot on sign-out.

| Fields on each scorecard | Meaning |
|---|---|
| `attempts`, `completed`, `partial`, `failed`, `canceled`, `skipped`, `unavailable` | Finished attempts and their mutually exclusive outcomes |
| `revisionSamples`, `repeatAttempts` | Attempts with a known revision and additional attempts within those groups |
| `queue`, `execution`, `completion` | Each has `samples`, `medianMs` and `p95Ms` in milliseconds, including fractional values |
| `checks` | `reported` is the sum of `success`, `failure`, `actionRequired` and `canceled` |
| `providers.astra`, `providers.heimdallm` | Each has `started`, `usageSamples`, `inputTokens`, `outputTokens`, `costSamples` and `costUsd` |

Counts are always integers. Duration and usage values are `null` when their own sample count is zero. A measured zero stays numeric. The service omits invalid and oversized usage observations to keep totals representable in the browser. Cards contain aggregate numbers only. They omit PR numbers, commit IDs, paths, messages and model names.
