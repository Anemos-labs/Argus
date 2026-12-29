# Limiting benchmark batches

In **Evaluations → Start evaluation**, set **Maximum new trials**. The default is **one** even when the full comparison contains many reviews. A larger batch requires separate confirmation in the dialog. The console runs trials serially. Use [Emergency pause](model-control.md) to suspend reviews and evaluations across this instance.

The authenticated `POST /api/evaluations/run` endpoint accepts `maxNewTrials` from 1 to 128. Omitting it requests one attempt. A larger value in the API request authorizes that many attempts without a further prompt.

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
