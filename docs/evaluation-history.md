# Evaluation history

Open **Evaluations → History** in the authenticated Argus console. History works on offline and live deployments. Choose **Import report** to store a [benchmark summary](benchmarks.md) from another run. Select a report to see its full configuration metrics, cohort breakdown and paired comparisons.

Import only an aggregate `summary.json` that you intend to share with the console administrators. History is deployment-wide. Keep repository data, credentials, prompts, model responses, fixture snapshots and trial checkpoints out of the upload.

## Reading a comparison

Check the number of completed trials before comparing scores. A complete report has every planned trial completed and zero failed trials. A missing metric has no usable denominator. A clean control with no expected findings can still reveal false alarms.

For a direct comparison, use the same corpus, split, review protocol, assessment, model, effort and configuration. Check the plan IDs and Sleipnir versions. Different plan IDs can reflect a change in the selected arms, trial limits, sandbox images or other settings. The [benchmark CLI](benchmarks.md) can perform paired analyses when both counter archives are available.

An **Operator import** has passed schema and arithmetic checks. Its origin and execution remain unverified. A report ID identifies aggregate content. It provides no proof of who ran the review. Imported reports stay separate from the current evaluation and cannot resume a model run.

## Storage and retention

All paths below are relative to the Argus state directory.

| Source | Location | Behavior |
|---|---|---|
| Console | `bench/console/summary.json` | Changes as the live run progresses. Refresh history if a selected snapshot has changed. |
| Pilot | `bench/summary.json` | Existing CLI report. The console reads this file without replacing it. |
| Previous | `bench/console-previous.json` | Previous console report, retained for compatibility. |
| Archive | `bench/history/` | The console saves the current aggregate before replacing or resuming it. It also preserves the previous valid report before rollover. |
| Operator import | `bench/history/` | A manually supplied, validated aggregate. |

The archive holds **24 summaries** shared across automatic saves and imports. At capacity a new distinct summary replaces the oldest saved entry by server recording time. A timestamp embedded in a report affects display order only. The three current and legacy files remain separate. Identical reports appear once. A retained copy keeps its ID when the original file changes.

The archive uses a private directory with mode `0700`, fixed slots with mode `0600`, and one temporary file for atomic replacement. Each accepted summary is at most 4 MiB. An interrupted write leaves the prior slot intact until the new file is synced and renamed. Keep the state volume private. As with other service state, filesystem permissions protect these plaintext aggregates.

Unreadable, oversize, altered or unsupported entries are excluded from the list and counted in `skipped`. A failed archive write stops rollover before the current report is replaced. Check storage permissions, free space and the service's access to the state volume before retrying.

## Admin API

Use the local authenticated session. Writes require the exact console origin, the `X-Argus: 1` header and the `application/json` content type. The same endpoints work without GitHub or model connectivity.

| Method | Path | Result |
|---|---|---|
| GET | `/api/evaluations/history` | Returns `items` newest first, the archive `limit`, upload `maxBytes` and `skipped` count. |
| GET | `/api/evaluations/history/{id}` | Returns the full aggregate in the same format as `summary.json`. Missing or expired IDs return 404. |
| POST | `/api/evaluations/history` | Accepts one uncompressed summary object and returns its `id`. Reimporting the same content is idempotent. |

Each list item includes `id`, `source`, `retained`, `splits`, version and model information, `generated_at`, `corpus`, `plan_id`, trial totals and `configs`. Fetch the full report for `breakdown` and `comparisons`. The ID is the lowercase SHA-256 digest of the normalized aggregate JSON including its generation time. A repeated plan can have many report IDs.

Both read endpoints support conditional requests using `ETag` and `If-None-Match`. Invalid uploads return 400, oversize uploads return 413, unsupported encodings and media types return 415, and inaccessible storage returns 503. Importing leaves `/api/state` and the live evaluation queue unchanged.
