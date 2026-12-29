# What the first Argus trials measured

These results cover synthetic pull requests with known behavioral changes. They measure how often a review completed, matched an expected finding and left a clean change alone. They do not establish a ranking against commercial reviewers or a probability of preventing production incidents.

## Protocol

Every live trial here used Sleipnir v1.22.2, `chatgpt/gpt-6.3-astra`, medium effort, eight requested reviewers and one coordinator. A successful review required eight usable responses. The development and core holdout tables show first attempts. A failed trial contributes no findings and cannot pass its pair. The follow-up comparison identifies retries separately.

The [configuration guide](benchmarks.md) describes worker coordination and the [fixtures](../benchmarks/README.md) describe each clean and changed pair. A match needs both an accepted description and the correct changed-line range in the correct file. Unmatched actionable comments count against precision, including additional comments on a changed case. An unresolved concern without the required agreement does not count as a confirmed finding. A clean alarm means at least one actionable comment on the clean twin. A pair passes only when both reviews finish and each matches its labels exactly.

## Development split

The full matrices use the same 16 changes in core corpus `e7834b0e72d2`. Each configuration sees eight expected diagnoses in eight positive cases and eight clean controls. Times are medians across **completed** reviews. Token totals include input and output from all measured attempts, including failures when reported. They include cached input. These counts cannot establish how much the provider charged.

| Assessment and configuration | Completed | Matches / planned labels | Unmatched comments | Clean alarms / completed controls | Perfect / complete pairs | Median time | Reported tokens |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| v1 A–D | 56/64 | 29/32 | 5 | 3/27 | 21/24 | 55.89 s | ≥22,916,829 |
| v2 A–D | 64/64 | 32/32 | 4 | 4/32 | 28/32 | 106.26 s | 23,151,305 |
| v2 E | 16/16 | 8/8 | 0 | 0/8 | 8/8 | 31.76 s | 3,435,790 |

- The eight v1 failures were five unusable worker-answer sets, two insufficient worker counts and one unfinished session. Usage was missing on one attempt. A preceding six-case v1 pilot completed 21/24 trials. Its overlapping cases are excluded from the table.
- The second protocol completed every A–D review in this run and took longer. All four configurations raised an alarm on the same clean refactor. That is one particularly difficult case repeated across configurations. The input assumptions behind a refactor can affect the result. The separate [constraints holdout](../benchmarks/constraints/README.md) spells out the supported inputs. The original labels remain unchanged.
- E uses independent sessions and adds a source briefing. It left one concern uncorroborated. A–D ran up to three reviews in parallel, while the E development matrix ran one at a time. Do not attribute this timing difference to a single design change. With just eight controls, even zero observed alarms is consistent with substantial uncertainty.

The plan digest prefixes are `d72dd80b84bb` for v1 A–D, `a6c87f7495a9` for v2 A–D and `f737aad2d97d` for v2 E.

## Core holdout

The five v2 configurations ran together with at most three reviews in flight. The eight cases in corpus `73248c87755b` have four clean controls and five expected diagnoses. Plan `51ab6e86c251` completed **39 of 40 reviews**. The table keeps planned labels in the denominator so a missing review remains visible.

| Configuration | Completed | Matches / planned labels | Unmatched comments | Clean alarms | Perfect / complete pairs | Median time |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| A · Survey | 8/8 | 5/5 | 3 | 2/4 | 2/4 | 104.23 s |
| B · Standard | 8/8 | 5/5 | 2 | 1/4 | 3/4 | 109.42 s |
| C · Deep | 8/8 | 5/5 | 3 | 2/4 | 2/4 | 107.65 s |
| D · Standard with map | 8/8 | 5/5 | 2 | 1/4 | 3/4 | 104.31 s |
| E · Independent panel with map | 7/8 | 4/5 | 1 | 1/4 | 2/3 | 38.29 s |

E had a failed panel session before any usable votes were recorded. One label was on that PR. Its cause is unknown. An incomplete matrix cannot establish a winning configuration. B and D had equal aggregate scores here. The number of distinct pairs is too small to draw a general conclusion about the impact map.

## Four matched holdouts after retries

The follow-up [cross-corpus comparison](multicorpus.md) used checkout reviews with the same v2 assessment, model, effort, ten-minute timeout and per-review budget on four synthetic suites. Each configuration saw the same 20 families, with a changed PR and a clean twin in each. The 200 completed reviews represent 20 independent units for paired analysis under the assumed family model. The cases are hand-written and related.

| Suite and plan prefix | First pass | Retries | Completed | Strict matches | Unmatched comments | Controls with alarms |
|---|---:|---:|---:|---:|---:|---:|
| Core `51ab6e86c251` | 39/40 | 1 | 40/40 | 25/25 | 11 | 7/20 |
| Challenge `7926f0e0c738` | 56/60 | 4 | 60/60 | 20/30 | 10 | 0/30 |
| Self-review `7090029cf1b9` | 60/60 | 0 | 60/60 | 30/30 | 0 | 0/30 |
| Constraints `2b8aa021db66` | 40/40 | 0 | 40/40 | 20/20 | 0 | 0/20 |

Every configuration missed the same two Challenge labels under the strict scorer. In a separate repeat of just those two changes, five unmatched comments satisfied the wording check alone on one case. Five satisfied the location check alone on the other. Those diagnostic counts cannot establish whether the comments were substantively correct. The original scores and labels stand. The repeat contributes no new families.

| Configuration | Perfect pairs | Strict matches | Unmatched comments | Controls with alarms | Precision | Recall |
|---|---:|---:|---:|---:|---:|---:|
| A | 16/20 | 19/21 | 5 | 2/20 | 79.2% | 90.5% |
| B | 17/20 | 19/21 | 4 | 1/20 | 82.6% | 90.5% |
| C | 16/20 | 19/21 | 5 | 2/20 | 79.2% | 90.5% |
| D | 17/20 | 19/21 | 4 | 1/20 | 82.6% | 90.5% |
| E | 17/20 | 19/21 | 3 | 1/20 | 86.4% | 90.5% |

**There is no established winner.** Five initial attempts lacked usage or duration evidence. The comparison therefore withholds pooled resource estimates and statistical conclusions. The self-review and constraints suites alone had full measurements. Across their 20 reviews per configuration, E had a median of 36.614 seconds and 227,602 reported tokens per review. A had a median of 109.945 seconds and 413,326 tokens per review. Service load, cache reuse, timing and the different worker protocols can affect both measurements. These two suites alone cannot establish a general speedup.

## File-only pilots

The first development pair ran separately under the kernel-confined worker. A–D completed 8/8 reviews with four matches and no unmatched comments. E completed 2/2 with one match and no unmatched comments. The v2 evidence-only E pilot with the same changes completed 2/2 with one match and no unmatched comments. The repeated cases test the runtime and add no independent examples to the development scores. Workers received a checkout only in the ordinary file-only pilots.

## Restricted evidence follow-up

The older v2 evidence-only protocol completed all 40 core holdout reviews across A–E with 25/25 matches, 14 unmatched comments, eight alarms among 20 controls and 12/20 perfect pairs. This experiment predates the current tool restrictions. Do not pool it with checkout reviews or apply its scores to the current runtime.

The v3 E development matrix finished 14/16 reviews. A separate v3 E–H matrix completed 54/64, with seven failures and three unstarted reviews. It matched 23 of 32 planned labels and missed three labels on completed reviews. Valid answers from every worker are required. A focused repeat with E and H on three selected development cases completed 3/6 under v3 and 4/6 with the paired evidence in v4. Two v4 reviews still lacked a usable panel. This is too few observations to decide whether pairing improved review quality. The [offline replay](evidence-replay.md) measures the delivery of source material independently of a reviewer's answers.

## Stopped checkout experiments

The following runs stopped early to conserve provider capacity. Failed counts include interruptions. Pending cells have no observation. Keep these studies out of complete-matrix quality and resource comparisons.

| Experiment | Arms | Completed | Failed | Pending |
|---|---|---:|---:|---:|
| Panel changes on development fixtures | E–H | 54/64 | 3 | 7 |
| Continuity | A–H | 33/128 | 3 | 92 |
| Development line-position variation | E–H | 17/64 | 2 | 45 |
| Generated context stress | B, D, E, G | 10/24 | 2 | 12 |
| Two selected Challenge changes | E–H | 0/8 | 1 | 7 |

The [stability comparison](../cmd/argus-stability) found only two fully matched development families per arm in the original and line-position runs. The remaining six families have no complete observation. A clean result in the two measured families cannot establish robustness to position changes.

## Reproducing a comparison

Start with the [offline reference checks](../benchmarks/README.md#check-the-ground-truth). Run these plans from a trusted checkout. Each command below only validates its matrix. A live run requires an isolated worker, a dedicated login, an unused output directory and explicit `-live`. It consumes provider capacity. Models and shared service conditions vary, so matching plan IDs does not imply identical results.

```sh
go run ./cmd/argus-bench -split dev -configs A,B,C,D -parallel 3 -timeout 10m
go run ./cmd/argus-bench -split dev -configs E -parallel 1 -timeout 10m
go run ./cmd/argus-bench -split holdout -configs A,B,C,D,E -parallel 3 -timeout 10m
```

Evaluate new ideas on the development set. Once the results of a holdout informed a change, label future runs there as repeat checks. Use new blind pairs to assess generalization. Keep first attempts and subsequent retries separate. Developers can compare aggregate reports through the authenticated [history API](evaluation-history.md#admin-api) without sharing prompts, responses, login material or repository snapshots.
