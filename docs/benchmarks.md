# Comparing Argus review settings

Start with **Evaluations → Start evaluation** in the operator console. A two-case development run pairs a seeded regression with a clean refactor. The default A/B/C selection runs six reviews. Add D to measure the impact map against B. Check completion and failed attempts before looking at the quality numbers.

Each trial uses the same production read-only assessment path, with a coordinator and eight review workers on `chatgpt/gpt-6.3-astra` at medium effort. The workers receive a synthetic change in a fresh Git repository. No GitHub token, actual pull request, labels, behavioral checks or review history enter the trial. The harness never posts the results.

| Configuration | Scope | Required agreement | Impact hints |
| --- | --- | ---: | --- |
| A · Survey | Changed lines and immediately relevant requirements | 2 workers | Off |
| B · Standard | Intended behavior, callers, boundary conditions and tests | 2 workers | Off |
| C · Deep | Consumers, negative controls and evidence against a suspected regression | 3 workers | Off |
| D · Standard with map | Same as B, with up to 12,288 bytes of dependency context | 2 workers | On |

B and D isolate the effect of giving a standard review the map. Their checkout and model are identical. D builds a fresh index for each trial, so its elapsed time includes the map build. For cache reuse and skipped commits, see [map and memory validation](validation.md). C changes both instructions and the agreement threshold.

## Validate offline

The [fixture guide](../benchmarks/README.md) describes 12 matched pairs in Go, JavaScript and Python. Policy, cross-file context and ordinary correctness each have a dedicated suite. Development contains 16 cases with eight expected findings. Holdout contains eight cases with five expected findings.

Run these commands at the repository root with Go and Git available.

```sh
go run ./cmd/argus-bench -split all -configs A,B,C,D
go test -race -count=1 ./internal/bench ./cmd/argus-bench
```

Without `-live`, the first command validates the labels, snapshot bounds, twin identities and changed lines against temporary Git histories. It plans 96 reviews, calls no model and writes no scores. The tests include synthetic event streams through the production assessment path, all 512 possible three-by-three matching graphs, attempts with missing workers, checkpoint recovery and false-alarm controls. None measures live model quality.

## Run a live experiment

Prepare a [dedicated Sleipnir login](harness.md) and [isolated Docker environment](isolation.md). Set `REVIEWER_CHATGPT_FILE` to the absolute path of the dedicated profile's login file. Set `REVIEWER_WORK` to a writable directory that Docker sees at the same absolute path. Keep credentials, the corpus and the output directory outside the sandbox's checkout mount.

Use a preloaded image allowed by the deployment. Pass `-image` with a tag or digest to force the same image for every language. The CLI defaults to `golang:1.26.10-bookworm`, `node:22-bookworm` or `python:3.13-bookworm` by language. Pin a digest for comparisons across machines. Do not enable network access for the sandbox.

```sh
go run ./cmd/argus-bench -live -configs A,B,C,D -limit 2 \
  -out argus-benchmark/pilot

go run ./cmd/argus-bench -live -configs B,D -suite context -repeat 3 \
  -parallel 1 -timeout 20m -wall-timeout 2h -out argus-benchmark/context
```

The CLI orders complete case pairs together, rotating the first configuration across cases and rounds. Use an even `-limit` to keep twins together, or omit it for all matching cases. `-cases amber-23,amber-61` selects an explicit pair. `-split dev` is the default. Freeze prompts, labels and thresholds before trying `-split holdout`. Keep a new holdout if those observations inform further tuning.

The console runs one trial at a time. The CLI allows up to three parallel trials. Keep concurrency fixed for latency comparisons. Each review defaults to 20 minutes and each invocation to two hours, with a short shutdown grace period. The command stops launching trials after three consecutive failures by default. Use `-stop-after-failures` to adjust this. **The Sleipnir dollar budget does not cap ChatGPT plan usage.** Limit the number of cases, repeats, concurrent jobs and elapsed time.

## Resume and inspect results

Repeat a CLI command with the same output directory to run pending trials. Each reservation is recorded before launch. An interrupted reservation counts as a failure after restart. Add `-retry-failed` to retry failed cells once per invocation, up to three attempts per cell. All previous attempt counters remain in the checkpoint. Completed cells are never rerun in place. To measure a new sample, choose a fresh output directory or set the original repeat count before starting.

A changed fixture, label set, protocol, configuration, image reference, budget or per-trial timeout requires a different directory. The wall timeout and parallelism can change when resuming. The UI manages its own output and keeps one previous evaluation.

| File | Contents |
| --- | --- |
| `results.json` | Matrix identity and redacted counters per configuration, case and round, including failed attempts |
| `summary.json` | Dashboard metrics, comparisons and breakdown by split, suite and language |
| `report.md` | Human-readable scorecard with quality, usage, failures and paired differences |

Output files use private permissions and atomic replacement. The temporary checkout, isolated runtime state and raw worker answers are discarded. The archive stores no generated claims, source, prompts or provider messages. It supports recomputing aggregates with the original scoring rules. A new label or matcher requires a fresh run. Protect local output from modification because a checksum of the plan cannot authenticate a result.

A completed CLI report can be read in the console by using the service's `bench` directory underneath its state directory as `-out`. Reserve its `console` subdirectory for UI runs. The two interfaces do not share a live queue. Avoid running both at once on the same deployment.

Rebuild the reports and enforce example quality thresholds entirely offline.

```sh
go run ./cmd/argus-bench -report -out argus-benchmark/pilot \
  -min-precision 0.90 -min-recall 0.80 -min-f1 0.84 -max-control-fpr 0.10
```

Tune thresholds on development data before using them as a release criterion. Every selected configuration must pass every enabled threshold. A missing denominator, failed trial or pending cell fails the check. The reports remain available on failure. The default gate checks completion only.

## Read the scores

- A true positive needs one actionable comment on the expected head file and inclusive line range whose title, claim, proposed fix or explanation matches the fixture's Go regular expression. Quoted source is excluded. Maximum bipartite matching assigns at most one diagnosis to each label. Extra actionable matches count as both duplicates and false positives. The production publisher removes identical fingerprints first.
- Micro-precision is matched comments divided by actionable comments. Micro-recall is matched labels divided by expected labels on completed trials. F1 uses `2TP / (2TP + FP + FN)`. Uncorroborated suggestions are counted separately. A ratio without a denominator appears as a dash.
- The recall floor divides matches by every planned label, including missing trials. Failed and pending reviews never become clean controls. Location accuracy divides strict matches by one-to-one matches on the same file and diagnosis without the line condition.
- The control false-alarm rate counts clean refactors with any actionable comment. A twin passes only when the regression case and its matching control both complete without false positives or misses.
- Paired comparisons use the same case and round completed in both arms. They average per-case F1 differences, scoring a silent control as 1 and a control with any false alarm as 0. Positive quality differences and wins favor the left arm. A negative latency difference favors the left arm. Excluded cases stay visible.
- The descriptive 95% interval uses 2,000 deterministic percentile bootstrap samples over whole fixture families. Both twins and all repeats stay in one cluster. The interval is omitted for one family. A few families can give misleadingly narrow intervals, especially when every observed difference is zero.
- Latencies include checkout, optional mapping, review and cleanup for completed trials. The median uses the midpoint for even samples. The 95th percentile uses nearest rank. Token and price totals include all attempts with reported usage. The Markdown report divides all reported tokens by completed reviews and by true positives. Both efficiency rates are omitted when usage is missing. Compare them on the same workload while checking recall and false alarms. API list estimates and billed charges are separate. Missing usage can understate totals.

A diagnosis pattern is a proxy for semantic agreement. A genuine paraphrase can miss, and a weak explanation can match. Investigate anomalous cases with a fresh blinded assessment before revising labels. Synthetic functional and policy reviews cannot establish real-world security coverage or a ranking against another product.

## Resolve failed trials

| Code | Meaning |
| --- | --- |
| `workers` | Fewer than eight distinct workers returned usable response events |
| `worker_answers` | Workers responded but too few returned valid structured assessments. Check `usable_workers` in the attempt |
| `coordinator_answer` | The final coordinator answer did not meet the structured response contract |
| `missing_result`, `unfinished`, `stream`, `cli` | The process or its event stream was incomplete. Check runtime readiness, image availability and plan access |
| `credentials`, `subscription`, `model_drift` | The dedicated profile or the requested route could not be verified. Check the profile and pinned CLI version |
| `workspace`, `checkout`, `diff`, `map`, `cleanup` | The temporary checkout, Git evidence, dependency map or cleanup failed |
| `report_identity`, `invalid_anchor`, `incomplete_report`, `inconsistent_report` | Revision, changed-line evidence, coverage or counts failed validation |
| `timeout`, `interrupted` | The review reached a time limit or stopped early |
| `run` | An older checkpoint or unclassified failure. External error text is never persisted |

Recheck the [harness prerequisites](harness.md), then retry only the failed cells. A high error rate is an operational result even when surviving trials score well.
