# What the first Argus trials measured

These results cover synthetic pull requests with known behavioral changes. They measure how often a review completed, matched an expected finding and left a clean change alone. They do not establish a ranking against commercial reviewers or a probability of preventing production incidents.

## Protocol

Every live trial here used Sleipnir v1.22.2, `chatgpt/gpt-6.3-astra`, medium effort, eight requested reviewers and one coordinator. No failed trial was retried in the tables below. A successful review required eight usable responses. Every case was reviewed exactly once per selected configuration in each matrix. A failed trial contributes no findings and cannot pass its pair.

The [configuration guide](benchmarks.md) describes worker coordination and the [fixtures](../benchmarks/README.md) describe each clean and changed pair. A match needs both an accepted description and the correct changed-line range in the correct file. Unmatched actionable comments count against precision, including additional comments on a changed case. An unresolved concern without the required agreement does not count as a confirmed finding. A clean alarm means at least one actionable comment on the clean twin. A pair passes only when both reviews finish and each matches its labels exactly.

## Development split

The full matrices use the same 16 changes in core corpus `e7834b0e72d2`. Each configuration sees eight expected diagnoses in eight positive cases and eight clean controls. Times are medians across **completed** reviews. Token totals include input and output from all measured attempts, including failures when reported. They include cached input. These counts measure usage, not money charged.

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

## File-only pilots

The first development pair ran separately under the kernel-confined worker. A–D completed 8/8 reviews with four matches and no unmatched comments. E completed 2/2 with one match and no unmatched comments. The v2 evidence-only E pilot with the same changes completed 2/2 with one match and no unmatched comments. The repeated cases test the runtime and add no independent examples to the development scores. Workers received a checkout only in the ordinary file-only pilots.

## Reproducing a comparison

Start with the [offline reference checks](../benchmarks/README.md#check-the-ground-truth). Run these plans from a trusted checkout. Each command below only validates its matrix. A live run requires an isolated worker, a dedicated login, an unused output directory and explicit `-live`. It consumes provider capacity. Models and shared service conditions vary, so matching plan IDs does not imply identical results.

```sh
go run ./cmd/argus-bench -split dev -configs A,B,C,D -parallel 3 -timeout 10m
go run ./cmd/argus-bench -split dev -configs E -parallel 1 -timeout 10m
go run ./cmd/argus-bench -split holdout -configs A,B,C,D,E -parallel 3 -timeout 10m
```

Evaluate new ideas on the development set. Once the results of a holdout informed a change, label future runs there as repeat checks. Use new blind pairs to assess generalization. Keep first attempts and subsequent retries separate. The operator can compare aggregate reports in **Evaluations → History** without sharing prompts, responses, login material or repository snapshots.
