# Review an open GitHub pull request

You can start a review from a private console without exposing a webhook port.
To browse PRs, Argus needs outbound access to GitHub, an installed App and
an enabled project. To start a review, you also need an available reviewer.

## Find PRs that need a review

1. Choose **Open PRs** on Overview or Reviews. Argus reads GitHub for the
   selected organization, one enabled project at a time. It starts with up
   to five projects. Load the next batch or select a project to go directly
   to its list. **Stop loading** keeps completed lists.
2. Choose **Needs review** to see PRs with no saved result for the current
   revision. A changed head, base or target branch puts the PR back here.
   **Earlier report** opens the previous result. **No saved review** can
   also mean that an old report expired or was removed.
3. Select **Preview review** to check the current commits, provider and
   publication settings. On public repositories, every revision requires
   approval. Only **Start review** queues work. You stay on the list so you
   can move on to the next PR.

**Needs attention** shows saved issues such as failed checks, incomplete
coverage, unmet rules or open discussions. **In progress** shows
PR jobs, even while Argus is resolving their commits. **Reviewed** means
the saved result has no outstanding queue items. Other GitHub checks and
branch rules may still prevent merging. **Drafts** has its own group.

Search by title, project, PR link, number, commit or target branch. The
filters and counts cover loaded results only. Argus reads up to 100 PRs per
project, most recently updated first. A partial list can also mean PRs moved
between pages. Use **Run review** with the PR number for a missing entry.

The GitHub list is a snapshot. **Refresh list** starts over for the selected
project or the first batch. The dashboard updates saved run progress
separately. Retry a failed project to keep other results. If GitHub asks
Argus to wait, loading stops and the console shows the delay. Browsing and
filtering never call a model or post to GitHub.

For an unreviewed PR, **Check locally** gives you a command to
[inspect the listed commits](local-check.md#check-the-commits-from-a-pr)
without switching branches. It works even when the provider is offline.
Use **Refresh list** first if you want the latest commits.

## Why hasn’t a review started?

Find the PR in **Open PRs**. If you need a review now, choose **Preview
review**. The preview checks GitHub again. It can show a different commit
or a different reason if the PR changed.

| What you see | What to do |
| --- | --- |
| **Draft** | On GitHub choose **Ready for review**. For an eligible draft, no extra push is needed. If Argus is still setting up scheduled checks, let the first check finish first. |
| **Watching** | Look for the next check time in your time zone. Argus can start one PR per check, so other PRs may go first. |
| **Manual start** | Preview this PR. The first check records existing PRs without reviewing them. Later checks skip a head commit they already saw for that PR, even after a canceled job or a base change. A PR whose origin Argus couldn’t confirm also needs a manual start. |
| **Started earlier** | An automatic review started for this commit. Look in **Reviews** for the result. The base may have changed or the report may have expired. |
| **Daily limit reached** | You can start a manual review now. Automatic starts reset at midnight UTC. [Scheduled checks](outbound-reviews.md#when-the-daily-limit-is-reached) skip the backlog after a pause. |
| **Approval required** | Preview the current revision and approve it if you want a review. Public PRs always need approval. |

For projects using GitHub events, opening, reopening, pushing or marking
ready can start a review. Argus can show which events qualify even when
it cannot tell whether GitHub delivered a particular event. After making
a change on GitHub, use **Refresh list** to update the snapshot.

## Connect projects across organizations

Argus uses one GitHub App ID across its registered projects. **Register App**
prefills a private App that only its owning organization can install. For
multiple organizations, start with an App that permits installation in each
organization. Use **Connect GitHub** once, install that same App on selected
repositories in each organization, then choose **Projects** and **Add project**
for each repository. Replacing credentials keeps the same App ID while
projects are registered.

## Current work and history

**Overview → Review queue** and **Reviews → Current** start from saved runs.
A read-only request checks every distinct PR in the enabled project's
[retained reviews](data-lifecycle.md#retention). Argus asks GitHub for up to
25 PRs at a time. The same request reads each PR's title, state, head,
base and target branch. Argus verifies the repository identity and access.
Open results are valid for 30 seconds, closed results for two minutes
and merged results for 15 minutes. A new review refreshes its own PR.

The title is the latest one Argus could read for that PR. Renaming a PR
can change the title on an old report. Its reviewed commits and findings
stay the same. A missing title leaves the PR number and verified status
available. These lookups skip descriptions, comments and author names.

**Checking GitHub** means the first lookup is still running. If GitHub
cannot confirm some PRs, the queue shows one notice. Saved issues stay
visible with a **PR status unknown** label. A missing status alone adds
no task. See **All history** for every saved result. These lookups never
start a review or change a check.

The queue drops merged and closed PRs and results for superseded commits.
A current review without findings can still link to earlier open discussions.
Choose **Search all reviews** under a queue search to include past reports.
In Reviews, **All history** keeps the original run and its feedback.
**Closed & merged** narrows the list to those PRs. Historical activity totals
still include retained runs.

To remove a finished run, use the trash button in its row or **Delete run** on its report. Check the project, commit and time in the confirmation. Deletion permanently removes the local record, findings and feedback. It preserves project memory, saved project maps, usage limits and GitHub checks, reviews and comments. Wait for any active review or publication to finish first. Deleting the latest run can make an earlier run for the same open revision current again.

## Choose a pull request

For automatic reviews on eligible private projects, choose **Check GitHub
automatically** to use [outbound checks](outbound-reviews.md) with a live
file-only worker. This works without a public URL. Choose **Signed webhooks**
if GitHub can [deliver events](webhooks.md) to your webhook endpoint.

1. Choose **Run review**. Open pull requests load automatically for the
   selected project. Switching projects loads the new repository’s list.
2. Filter by number, title, target branch or head commit. Choose a row. You can also enter a PR number directly.
3. Choose **Preview revision**, then check the full head, base and target
   branch. For each manual review, confirm those exact commits and select
   **Start review**. A new revision requires fresh confirmation.

Argus reviews [dependency and build changes](supply-chain.md) automatically
when a review starts. There is no second approval.

A public repository, fork, bot or unverifiable contribution requires
[restricted review](evidence.md). The console blocks these reviews on
deployments without the file-only worker. Check the publication notice
before approving. Restricted findings stay local by default. If the project
enables [GitHub reports](review-trust.md#github-reports-for-restricted-reviews),
the preview shows whether approval covers a summary and individual inline
discussions. Each screened finding can have its own GitHub thread.

Browsing alone never starts a review, calls a model or writes to a repository.
Choose **Refresh list** to fetch current entries. Filtering uses only the rows already
loaded.

## Check the work before approving

The confirmation screen shows who can see the findings, the exact commits
and the provider. When GitHub supplies them, it also shows changed files,
commits and lines added and removed. These counts come from the same GitHub
response as the commits. Previewing does not fetch the checkout or call a model.

Even with a team limit of 128, Argus assigns at most eight independent
reviewers to one file at once. A file-only Heimdallm pass can also make
one shared context lookup plus a final check for each configured model. Large
edits, retries and additional passes can add work. Check the provider budget
or pass limit before starting.

- **Same commits** links to the most recent finished report for this PR,
  head, base and target branch. Look at its active time, provider turns and
  reported charges before deciding whether to spend credits again.
- **Similar PRs** appears when other fully verified reviews in this project
  have the same file count, reviewer profile and sharing settings. Expand it
  to see past measurements and the PR numbers behind them. Each other PR
  contributes its newest qualifying review. A single match shows that one
  observation. With multiple matches, each metric shows the median of its
  available measurements.

File size and changed lines can differ. GitHub and Argus can count a
rename differently. Historical figures cannot predict a charge, guarantee
coverage or include the current queue wait. See [PR usage](operations.md#compare-pr-usage)
to compare attempts after they finish.

## Refresh project metadata

After a change to a repository’s default branch or visibility, open the project
in **Projects**. Under **GitHub installation**, choose **Refresh from GitHub**.
You can refresh a paused project. Wait for its queued and running jobs to
finish first.

1. Argus checks the installation inventory and compares the saved repository
   identity with GitHub. If the branch and visibility already match, nothing
   is saved.
2. Check the saved and current values. A visibility change requires a separate
   confirmation checkbox. Choose **Apply changes** to update Argus. This
   leaves the repository on GitHub unchanged.
3. A default branch change clears the saved code map. Build a new map to
   recheck project memory evidence. Enabled outbound checks establish a fresh
   baseline, so review existing open PRs manually if needed.

A visibility change turns off restricted GitHub reports. Moving to public
visibility also turns off automatic reviews, signed review commands and daily
map checks. Moving back to private visibility requires opting in again.
Review history, project memories and unrelated settings stay in place.

If the installation is unavailable, check that the same App still has access
to the original repository and that the repository is still active under its
saved name. Do not remove the project to refresh its metadata. Removal deletes
its local history and project memories.

The console reads the inventory with `POST /api/discover`. After confirmation,
it sends the displayed `policyRevision` and the verified `branch` and `private`
values to `POST /api/projects/{id}/refresh`. A conflict requires a fresh
dashboard snapshot and another check before saving.

## What the list reads

Argus requests a [GitHub installation token](https://docs.github.com/en/rest/apps/apps#create-an-installation-access-token-for-an-app)
for the selected repository with only `metadata:read` and `pull_requests:read`.
Argus authenticates the token request with a signed App JWT. The inbox client then
[reads repository metadata](https://docs.github.com/en/rest/repos/repos?apiVersion=2022-11-28#get-a-repository)
and [lists open pull requests](https://docs.github.com/en/rest/pulls/pulls?apiVersion=2022-11-28#list-pull-requests)
by most recent update. The review worker uses separate credentials.

The authenticated admin endpoint `GET /api/projects/{id}/pulls` returns a
transient response with `Cache-Control: no-store`. It verifies the saved
repository ID and full name before listing, even for an empty project, and
checks the base repository on each PR. The webhook listener has no inbox route.
When GitHub requests a cooldown, Argus returns HTTP 429 with the remaining
delay in whole seconds in `Retry-After`. GitHub's response body stays private.

```json
{
  "pulls": [
    {
      "number": 42,
      "title": "Update the import guide",
      "draft": false,
      "head": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
      "base": "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
      "baseRef": "main",
      "updatedAt": "2026-01-02T12:34:56Z"
    }
  ],
  "partial": false
}
```

For automatic projects, an entry or a fresh preview can include an optional
`reviewStart` hint. `recorded` means scheduled checks know this PR and head,
`started` means Argus counted an automatic start for the head today, and
`preview` means Argus could not confirm automatic eligibility. None proves
completion or grants permission to queue a review.

Argus skips descriptions and URLs. It checks author membership and branch
origins in memory without returning author details or the history of other
commits. Argus keeps the list out of the project
catalog and review history. Treat titles and branch names as untrusted text.
The list limits titles to 1,024 bytes and normalizes whitespace and control
characters for display.

The confirmation dialog sends the number (for example `{"number":42}`) to
`POST /api/projects/{id}/preview`. A second read-only request to GitHub
verifies the full revision, current project identity and origin. An optional
`size` object contains `files`, an optional `commits` count and, when both
are available for changed files, `additions` and `deletions`. Omitted values
are unknown. These numbers belong only to the preview. Do not include
them in the request to start the run. A permitted
response includes the saved `policyRevision` and a one-use permit. If the
revision differs from the project settings shown in the picker, close it
and refresh the dashboard before approving. Argus keeps the permit in memory
for five minutes and consumes it on submission, even if the queue refuses
the job.
On restricted previews, `githubReports` indicates publication. When
`githubThreads` is also true, the approval covers individual diff discussions.
A settings change requires a fresh preview.
`POST /api/projects/{id}/run` takes only `number` and `permit` for a PR.
The retired `supplyRun` and `supplyChecks` fields are rejected.
Never log these requests.
For Astra, the preview also accepts an optional integer `passes` from 1 to 1,000.
Changing the limit requires a fresh preview. Only the server can attach the
approved limit to the job. Never submit it to the run endpoint. Heimdallm
uses the remaining dollar budget across passes. See [large changes](evidence.md#large-changes).

A default-branch map still uses `{"number":0}` without a permit.

The worker verifies current permissions before starting. It rechecks the
project, both commits and policy before publishing. Start again from the
preview when a revision moves or access changes.

## Limits and recovery

Argus requests up to four pages of 25 rows, with an 8 MiB limit per response.
It reads [pagination relations](https://docs.github.com/en/rest/using-the-rest-api/using-pagination-in-the-rest-api)
and builds each request locally. The token request has an eight-second
deadline. Repository lookup and listing share a 20-second deadline.

| Result | Meaning |
| --- | --- |
| `200`, empty list | GitHub returned no open PRs for the verified project. |
| `200`, `partial: true` | More results may exist at the limit, or the list changed across pages. Duplicate PR numbers appear once. Enter a missing number directly. |
| `404` | Refresh the project list. The project ID is unknown. |
| `409` | Check the connection and project status. Access may have changed during loading. |
| `502` | Check GitHub App access and refresh project metadata before retrying. Invalid or unavailable pages discard all rows. |

Pagination is a live view. A change that leaves no duplicate or ordering
discrepancy can go undetected.

Run the local synthetic client and console tests without GitHub credentials
or a model provider.

```sh
go test -race -run 'TestInbox|TestConsoleGitHubInbox' ./internal/github ./internal/console
```

Measure decoding time and allocations for 25 synthetic rows with 256-byte
and 64 KiB descriptions. The benchmark excludes GitHub latency and model work.

```sh
go test -run '^$' -bench '^BenchmarkInboxDecodePage$' -benchmem ./internal/github
```
