# Compare review settings across synthetic corpora

Use `argus-compare` to ask whether the same review settings behave consistently across independent synthetic corpora. Each input directory must contain one frozen [benchmark](benchmarks.md) run with all selected settings. The command reads `results.json` from each directory and writes a report to standard output. It runs offline, starts no reviewers and changes no files. A `summary.json` file lacks the joint family outcomes and elapsed time for retries needed for this comparison.

```sh
go run ./cmd/argus-compare argus-benchmark/core-holdout argus-benchmark/policy-holdout

go run ./cmd/argus-compare -json argus-benchmark/core-holdout argus-benchmark/policy-holdout
```

The paths above are examples. Use two to eight directories, each with at least two co-run configurations. Fix the comparison plan before looking at results. Choose a common split, configuration order, round count, budget, timeout and worker runtime. Keep concurrency, host load and provider conditions comparable. The checkpoint cannot establish those last three controls.

## Check the inputs

- Each family must contain one regression with at least one expected label and a matched clean control. The existing benchmark reader checks the saved plan digest inputs, trial membership, score counts, worker evidence and twin metadata. The comparison also checks for missing and duplicate JSON keys. Older successes can lack optional diagnostic counts.
- The scoring protocol must be supported. The model and effort must match the pinned Astra 6.3 medium route. Every study needs the same assessment and Sleipnir versions, including when reading compatible historical versions. Docker images must agree for each language. Docker, file-only and evidence-only runs stay separate.
- Every study must contain only development cases or only holdout cases, with the same choice across studies. Overlapping case IDs, family IDs or fixture digests cause rejection. A fixture digest covers labels and both source snapshots with the original metadata. A renamed or modified derivative can evade overlap detection. Exclude variants of the same underlying family and confirm independence yourself.
- The reader locks one directory at a time while reading it. An active writer, missing file, link in place of `results.json`, malformed checkpoint, unsupported protocol or mismatched controls stops the comparison with a nonzero status and no report. Keep each original run frozen. Counter validation cannot authenticate the measurements.

Reports identify inputs by position and computed hashes. Markdown shortens hashes to twelve characters. JSON preserves full fixture and plan hashes, uses fractions for rates and represents unavailable estimates as `null`. The fixture hash ignores image choice and ordering. The plan hash includes both. Reports exclude paths, case IDs, family names, image references, prompts and answers.

## Read the comparison

Start with the per-study rows. The pooled pass rate gives each **family** equal weight, so a larger corpus contributes more families. A family passes only when both twins complete in every round with zero false positives and zero missed labels. One failed round of review quality prevents a pass. A successful retry can restore completion. Retries, rounds and multiple labels never create extra observations for the family comparison.

Precision and recall retain the original label-level scoring over completed reviews. Every expected label in a completed review contributes to recall. The recall floor includes all planned labels, even when a review is missing. An alarm is a completed clean control with at least one actionable comment. Repeats contribute to these descriptive totals.

For each pair of settings the report counts families where only the left passes, only the right passes, both pass or both fail. With complete observations the pass-rate difference is `(left only − right only) / families`. A positive value favors the left on this measure. A negative time difference favors the left on speed. There is no automatic choice of setting.

### Incomplete data

Pending reviews, terminal failures, unknown attempt usage or a zero duration on any attempt produce a **descriptive report and nonzero exit status**. JSON sets `inference_eligible` to false and lists the reasons in `withheld_for`. The command withholds significance tests, reliability limits, timing estimates and token averages throughout. A prior failed attempt can trigger this rule even after a retry succeeds.

The paired table keeps incomplete families visible. An observed false positive or missed label already prevents a family pass. An incomplete family with no observed error remains undecided. The pass-rate difference spans the worst and best possible assignments of every undecided family, keeping the full denominator. Those bounds describe missing outcomes. They carry no sampling confidence level.

### Reliability and time

First-attempt reliability counts families where all reviews finished successfully on their first try, regardless of review quality. For `n` independent families with observed first-attempt fraction `r`, a one-sided 95% Hoeffding lower limit on average reliability is `max(0, r − sqrt(log(20) / (2n)))`. Families may have different success probabilities. Shared outages can violate independence.

Timing includes each recorded attempt, including failed attempts before a successful retry. Each family's time is the sum of its attempt durations divided by twice the number of rounds. The paired estimate is the median of the within-family differences. Concurrent review times can overlap, so these estimates do not measure total wall time. Tokens per completed review include all attempts. Limited-map counts record flagged attempts, independently of scores.

For sorted family times or paired differences `x[0] … x[n−1]`, the illustrative 95% median interval uses endpoints `x[k]` and `x[n−1−k]`. Choose the largest nonnegative `k` for which `2 P(Binomial(n, 0.5) ≤ k) ≤ 0.05`. Fewer than six families yield no finite interval by this method. Coverage assumes independent observations with a common median. Check per-corpus differences before applying that assumption to pooled data.

### Paired evidence

Only pooled pairs receive significance tests. Suppose `L` families pass only on the left and `R` only on the right. The exact two-sided sign test uses `min(1, 2 P(Binomial(L + R, 0.5) ≤ min(L, R)))`. Under the null, discordant families must have independent and equally probable directions. Concordant families contribute to the observed rate difference and drop out of this conditional test. All ties leave the test undefined.

Holm adjustment covers all planned pooled arm pairs in this report, including pairs with no discordant families. Five settings yield ten comparisons. It controls family-wise error across those tests under their assumptions. Intervals remain pointwise. Repeated looks, choosing favorable corpora after the fact, and changing labels or settings using the holdout require separate controls. Synthetic outcomes alone cannot establish production behavior or superiority to another product.

## Verify offline

```sh
go test -race ./internal/bench ./internal/benchmeta ./cmd/argus-compare
```

Tests build artificial counter archives, enumerate every assignment of sign directions through twelve discordant families, check the 1,024-family limit, exercise retries and overlapping identities, and verify that Markdown and JSON omit raw input identifiers.
