# Limiting benchmark batches

Developers can use the [benchmark CLI](#command-line) or the authenticated [administrator API](#administrator-api). The API defaults to **one new trial** per launch. The CLI requires an explicit `-max-new-trials` value to impose a batch limit.

## Confirm the next batch

The API preview reads synthetic fixture metadata and saved counters locally. It shows planned reviews, eligible retries, worker counts and time limits without starting a worker, writing a checkpoint or contacting a provider. A configured fixture directory or the live image supports previews even when model work is paused or unavailable. The minimal offline image supports [history imports](evaluation-history.md) but has no bundled fixtures.

The service runs trials serially. Use [Emergency pause](model-control.md) to suspend reviews and service-managed evaluations across this instance.

| Preview | What launching does |
|---|---|
| New plan | Start with a fresh checkpoint. |
| Resume plan | Skip completed trials and select eligible retries and unattempted trials in plan order. A failed trial stays eligible until it has three attempts. |
| Repeat plan | Every trial in the previous plan completed or exhausted its retries. Starting over requires explicit confirmation. The previous counters describe the old plan. |
| Replace plan | Archive a different plan or a report without its matching checkpoint. Confirm that the old plan will no longer be resumable through the API. |

The service preserves aggregate reports under the [history retention limits](evaluation-history.md#storage-and-retention). It keeps the most recently replaced counters separately. Imports are for comparison only. If interrupted work lacks a current summary, the preview uses the saved counters and the launch rebuilds the missing report.

### Administrator API

Send requests with an authenticated console session, the exact origin, `X-Argus: 1` and `Content-Type: application/json`. Read `system.planCorpora` for available preview choices. `system.corpora` lists choices eligible for live work.

1. POST the selection to `/api/evaluations/preview`. For example, `{"configs":"A,B,C","split":"dev","limit":2,"maxNewTrials":1}`. A zero case limit selects the entire split. The optional `corpus` defaults to `fixtures`. The optional `restricted` flag selects evidence-only file workers. `maxNewTrials` accepts 1–128 and defaults to one.
2. Inspect `mode`, `planned`, `completed`, `retryable`, `exhausted`, `unattempted`, `eligible`, `selected` and `selectedRetries`. The requested worker count is eight times `selected`, plus one coordinator per selected trial. If `launchable` is false, the response contains no usable launch ID.
3. After operator approval, POST the same selection and the one-use `previewId` to `/api/evaluations/run`. For `replace` and `repeat` include `confirmTransition: true`. The API treats a larger submitted batch as authorization for that many attempts. The stable `planId` identifies the comparison and cannot authorize a launch.

To check progress, read `evaluations` in `GET /api/state`. To request cancellation, POST `{}` to `/api/evaluations/cancel`. The service returns HTTP 409 when no evaluation is active.

The preview expires after five minutes. A runtime refresh, pause, restart or another launch invalidates it. Argus retains up to 32 active previews in memory. A changed checkpoint or plan requires a fresh preview. HTTP 409 signals an outdated or unavailable selection, while 503 can indicate unreadable counters or invalid fixtures. If a launch response is lost, check status before requesting another preview.

## Command line

`argus-bench -max-new-trials N` caps the number of review attempts a single invocation can start. The default is zero, which leaves the existing limits in effect. Negative values are rejected. The flag does not enable live execution. Validation and offline reporting start no jobs.

An attempt covers one synthetic PR, one configuration and one round. A retry also takes one slot. For an independent panel, all eight workers and the coordinator belong to one attempt. Session counts, token use, elapsed time and cost can vary within an attempt. The batch limit provides no token or spending guarantee.

## Scheduling and resuming

The runner loads the checkpoint and lists eligible jobs in the original plan order. Completed jobs are skipped. Failed or interrupted jobs are eligible only with `-retry-failed` and fewer than three recorded attempts. A job receives at most one attempt in an invocation, even if that attempt fails.

A positive limit selects the first N eligible jobs before any parallel dispatch. Each admission reserves a slot in `results.json` before work begins. An abrupt shutdown can leave an interrupted reservation. Progress reports count only settled attempts during an orderly run. Already admitted jobs finish when the batch limit is reached. Cancellation, storage errors and the consecutive failure threshold retain their normal priority.

For example, a matrix with two PRs and four configurations has eight planned reviews in one round. With a cap of three and two parallel jobs, a clean first batch finishes three reviews. Two more invocations against the same output directory can finish the next three and the final two. If the first review fails, an eligible retry of that review consumes one of the next batch's three slots.

The cap is independent of `-limit`, which selects cases for the matrix. Changing the batch size or parallelism leaves the plan digest intact. To resume, reuse the same matrix and output directory. Resume is manual. A batch can end between configurations or between matched controls, so a partial report can have uneven coverage.

## Exit status and reports

The CLI exits nonzero when the cap defers eligible jobs. The Go API returns the current summary with an error matching `errors.Is(err, bench.ErrBatchLimit)`. The checkpoint, JSON summary and Markdown report retain the full plan and cumulative counters. Errors that interrupt scheduling take precedence over this routine batch stop.

If every eligible job fits, the normal completion and quality gates apply, including when the cap is exactly the number of remaining jobs. A failed or exhausted job can still prevent a complete result. Offline `-report` recomputes the same gates from saved counters without starting reviews.

Run the limiter checks with synthetic in-memory jobs and temporary checkpoints.

```sh
GOPROXY=off go test -buildvcs=false -race ./internal/bench ./cmd/argus-bench -run '^TestBatch'
```
