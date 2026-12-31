# Project data and removal

**Disable a project** to pause reviews while keeping its history, settings,
map and notes. **Remove a project** to delete those local records permanently.
Use the authenticated console. Removal is available even when GitHub access
is unavailable.

## Removing a project

1. Check the installation and repository in the project settings. If jobs are
   queued or running, disable the project first and wait for workers to exit.
   A canceled worker can still be cleaning up after the history shows it
   stopped.
2. Choose **Remove project** and type the exact `owner/repository` shown in
   the console, including its capitalization. Confirm the removal.
3. Refresh the project list. The local registration and its review history
   should be gone. Webhooks cannot re-enroll it. A later explicit registration
   starts with new project settings and can still use the shared policies of
   the same installation and organization.

Removal deletes the registration, project policy, run summaries, saved map,
project notes, daily start records, polling receipts and map check schedule.
It also drops project-specific cached credentials in this process. The
service uses the stored installation and immutable repository ID to identify
the project. The typed name is a confirmation only.

**Shared organization policies remain**, including after removal of the last
registered project in that organization. To delete one, revoke it through any
registered project of the same installation and owner. Revocation affects
all projects that shared it. See [Review memory](memory.md) for evidence and
expiry rules.

The GitHub App installation, shared credentials, GitHub comments and checks,
other projects and evaluation results remain in place. Remove App access in
GitHub separately if needed. Local removal cannot recall prompts already sent
to a provider, remove copies in external backups or logs, or guarantee secure
erasure of previously allocated disk blocks.

## Retention

| Data | Lifetime |
| --- | --- |
| Project registration and settings | Until removed, including while disabled. |
| [Open PR lists](github-inbox.md#what-the-list-reads) | Titles and search text stay in the current browser view, including a direct trip to a saved report and back. Changing organizations or signing out clears the view. Argus saves no list in the catalog. |
| [GitHub status and titles on saved reports](github-inbox.md#current-work-and-history) | The server reuses results in memory for up to 30 seconds for open PRs, two minutes for closed PRs and 15 minutes for merged PRs. These titles stay out of the catalog. Searches run in the current tab and clear on reload. |
| [Local reports and checklists](offline-report.md#open-an-offline-report) | Files remain on your device until you delete them. The console cannot remove them. Unsaved viewed marks reset when you reload the report. |
| [Resolved discussion context](briefing.md#resolved-discussions) | Selected explanations are transient inputs to the configured provider when enabled. The run keeps counts and availability flags. Provider retention is separate. [File history](finding-history.md#see-earlier-findings-on-a-file) uses existing reviews and disappears with them. |
| Review and map history | Up to 200 finished runs across all projects, newest admissions first. [Stage names, durations and round counts](operations.md#compare-review-stages) share the run’s lifetime. Unfinished jobs stay until completion or cancellation. Removing a project deletes all its runs. |
| [Daily review starts](review-trust.md#daily-review-starts) | One UTC date per project and up to 100 PR numbers paired with head commits or comment IDs. The allowance resets at 00:00 UTC. The first start on a later day replaces the saved record. |
| [Outbound polling](outbound-reviews.md) | Up to 1,024 PR number and head pairs per project, including baseline entries. A pause clears baseline readiness and preserves these receipts. Check timing and retry counters live in process memory. |
| Daily map checks | One saved schedule per opted-in project with the latest check, last success, next due time, result and failure count. Turning off **Check the code map daily** or changing the default branch clears it. Disabling the project pauses checks while retaining the schedule. |
| [Webhook delivery receipts](webhooks.md#receipts) | A shared store keeps up to 8,192 delivery digests for 24 hours by default. Project removal leaves these receipts to expire normally. |
| Default-branch map | One reusable snapshot per installation and repository ID, replaced when reindexed. Removal deletes the cache and stored summary. |
| [Repository scan](repository-scan.md) | The service derives the report from the saved map on demand. Selections and [local test results](repository-scan.md#use-local-test-results) stay in the open page. Reload to clear them. Downloaded JSON files remain on your device after project removal. |
| Project notes | Eligible for 1–90 days after human confirmation, with 30 days as the default. Stale and expired notes stay available for operator inspection until revoked or removed with the project. |
| Organization policies | The same confirmation period applies. They stay stored until explicitly revoked. |
| Review checkout | Each worker uses a temporary directory and requests cleanup on return. A host crash can interrupt cleanup. |

Pruning review history leaves the daily start record, polling receipts and
map check schedule intact. Those records survive an ordinary service restart.
Removing the project clears all three.

## Failure and retry

The service checks the catalog and live queue before deleting anything. It
serializes removal with admission, policy changes and memory writes. It first
saves the project as disabled, then clears local cache and memory, and finally
removes the project and history from the catalog. A failed initial save
leaves project data untouched.

A later failure can leave a disabled project with only some records removed.
Keep it disabled, correct the reported storage problem and retry the same
removal. Missing scoped cache and memory files are safe to retry. The service
refuses to follow indirect cache entries or remove a memory document with a
different embedded identity. Avoid deleting shared storage directories.

## Console API

The authenticated admin listener accepts
`POST /api/projects/{id}/remove` with a JSON body. The endpoint is absent
from the webhook listener. The browser sends the same-origin request marker
and session cookie used by other console writes.

```json
{"repo":"example/ledger","confirm":true}
```

| Status | Meaning |
| --- | --- |
| 200 | Removal completed. |
| 400 | The request or exact confirmation was invalid. |
| 401 / 403 | Sign-in or same-origin validation failed. |
| 404 | The registration is absent, including after a successful removal. |
| 405 | The endpoint requires a POST request. |
| 408 | The request ended before removal started. |
| 409 | A job is waiting, running or still exiting. Wait for it to stop. |
| 415 | The request needs a JSON content type. |
| 500 | Identity or storage verification failed. Read the response before retrying. |

Run the synthetic lifecycle tests from the repository root.

```sh
go test -race -run 'TestConsole(Remove|HistoryRetention)|TestRemoveProject' ./internal/console ./internal/memory
```

For the backup allowlist and an offline restore drill, see [recovery](recovery.md).
