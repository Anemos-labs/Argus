# Review stability under line and path changes

Use `argus-stability` to compare the same development examples before and after a [position or path variation](../benchmarks/variation/README.md). A change in review counts can reveal sensitivity to the layout, normal run-to-run variation or both. The analysis makes no statistical independence or semantic equivalence claims.

## Run offline

Supply [benchmark output directories](benchmarks.md) in order. Put the original first, followed by one to seven variations. These examples assume completed runs with the same panel selection, such as `-split dev -configs E,F,G,H`.

```sh
go run ./cmd/argus-stability runs/original runs/position-271828
go run ./cmd/argus-stability -json runs/original runs/position-271828 runs/paths-271828 runs/both-271828
```

The command reads a locked snapshot of each directory's `results.json`. It starts no reviewers, reads no fixture or answer text and writes only to standard output. Freeze all inputs before starting. A `summary.json` file lacks the joint case-round outcomes, family assignments and retry costs this comparison needs.

Input 0 identifies the original. Variant 1 is the first directory after the original, and so on. Check the fixture and plan digest prefixes against the intended order. JSON includes full computed digests. The report excludes input paths, individual case and family names, image references and raw reviewer text.

## Check compatibility

- Each study must contain the same ordered selection of one or more panels from E, F, G and H. All cases must be development examples with both members of each regression and control pair present.
- The comparison requires identical case IDs, order, family membership, suite, language, expected label counts, image choices, repeats, budgets, timeouts, worker runtime, model, effort, assessment, protocol and Sleipnir version. Only the per-case digests and the resulting corpus digest may differ.
- Every selected case in a variation must differ from its original digest. The tool rejects repeated fixture sets, duplicate fixture digests within a study and digests reassigned to another case. Different seeds may produce the same transformation for an individual family. The family still counts once in the combined view.
- A changed digest cannot establish that only paths or line numbers changed. Keep the generator's verification records with the corresponding experiment. The command cannot infer the mode or seed from a directory name, validate the original source or authenticate a checkpoint.

An incompatible, malformed or busy input produces no report and a nonzero exit status. Missing reviews or resource measurements produce a partial report and a nonzero status. JSON exposes `observations_complete` and `resources_complete` independently.

## Read the outcomes

Each row compares one arm to itself. Each case-round joins the exact same case ID and round across checkpoints. A completed review is perfect when its actionable false-positive and missed-label counts are both zero. A family is perfect only when both twins pass every round. Unproven suggestions remain a separate count. A successful retry can restore completion.

With two or more variations, the **All** row compares the original with every supplied variation together. In JSON this row uses `variant: 0`. It counts each original case-round or family once. Individual variation rows always compare just that variation with the original.

| Outcome | Requirement |
| --- | --- |
| Stable perfect | Perfect in the original and every compared variation |
| Stable non-perfect | Non-perfect in the original and every compared variation |
| Gained | Non-perfect in the original and perfect in every compared variation |
| Lost | Perfect in the original and non-perfect in every compared variation |
| Mixed | The variations disagree on whether the unit is perfect |
| No observation | Any required review is pending or failed, including in the original |

Missing observations take precedence. A single variation cannot produce a mixed outcome. A stable non-perfect family can still change substantially. For example, a previously missed regression might be caught while the control gains a new false alarm. **Opposing flips** counts complete families where a gain and loss occur on different members or rounds in the same variation.

## Inspect drift and cost

**Matched count drift** uses only case-rounds completed in every checkpoint in that row. Each field counts case-rounds where at least one compared variation differs from the original. The six score counters are true positives, false positives, false negatives, text matches, duplicates and unproven suggestions. **Any score count** takes their union. **Families changed** counts complete families with any such change.

The optional **Diagnostic** and **Citation** columns compare the six unmatched-category counts and seven citation counts separately. Each reports changed / measured case-rounds and requires measurements from every compared checkpoint. Older missing annotations remain unavailable. Counts can agree even if two comments refer to different issues. Diagnostic changes never affect perfection or the score.

Mean elapsed seconds and input plus output tokens include all recorded attempts, including retries. A resource estimate requires every planned case-round on both sides and valid measurements for every attempt in that row. A zero duration withholds the time estimate. Unknown token usage withholds the token estimate. Other fully covered rows remain available. A dash or JSON `null` indicates an unavailable estimate. Differences are variation minus original. The combined estimate averages the variations equally. Concurrent review time may overlap.

## Verify with synthetic checkpoints

```sh
go test -race -run '^TestStability' ./internal/bench ./cmd/argus-stability
```

The tests construct artificial snapshots, enumerate all 9,837 outcome sequences across two to eight checkpoints and exercise missing observations, cost coverage, control mismatches and redaction. They need no live model or holdout data.
