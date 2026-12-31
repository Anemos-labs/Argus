# Comparing Argus review settings

For real pull requests, use [Replay public PRs](reviewbench.md). It measures how many known issues Argus catches with and without repository context. The synthetic suites below let you vary one behavior at a time and check clean controls.

Run `go run ./cmd/argus-bench -split dev -limit 2 -configs A,B,C` to plan six reviews offline. These two development cases pair a seeded regression with a clean refactor. The [authenticated batch API](batch-limits.md) defaults to one new attempt per launch. Add D to measure the impact map against B. Select E to test independent sessions and a short source briefing against D. Select E, F, G and H together to separate prompt wording from map presentation. Check completion and failed attempts before looking at the quality numbers.

Each trial uses the same production read-only assessment path with [Sleipnir v1.22.2](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/docs/CLI.md), with a coordinator and eight review workers on `chatgpt/gpt-6.3-astra` at medium effort. Each trial builds a synthetic change in a fresh Git repository. Docker and ordinary file-only workers receive its checkout. Restricted workers receive a bounded evidence package in an empty workspace. No GitHub token, actual pull request, labels, behavioral checks or review history enter the trial. The harness never posts the results.

| Configuration | Scope | Required agreement | Impact hints |
| --- | --- | ---: | --- |
| A · Survey | Changed lines and immediately relevant requirements | 2 workers | Off |
| B · Standard | Intended behavior, callers, boundary conditions and tests | 2 workers | Off |
| C · Deep | Consumers, negative controls and evidence against a suspected regression | 3 workers | Off |
| D · Standard with map | Same as B, with up to 12,288 bytes of dependency context | 2 workers | On |
| E · Independent panel | Same standard depth and map as D, eight separate reviewers and up to 4 KiB of HEAD source excerpts | 2 workers | On |
| F · Calibrated wording | E with extra instructions about supported inputs, observable results and precise citations | 2 workers | On |
| G · Balanced map | E with a compact map that interleaves edits, tests and callers | 2 workers | Balanced |
| H · Both changes | E with F's wording and G's map presentation | 2 workers | Balanced |

B and D isolate the effect of giving a standard review the map. Their checkout and model are identical. D builds a fresh index for each trial, so its elapsed time includes the map build. For cache reuse and skipped commits, see [map and memory validation](validation.md). C changes both instructions and the agreement threshold.

E through H are opt-in panels. Eight independent, single-agent Sleipnir sessions review the same synthetic PR. A ninth session coordinates their answers after all eight workers finish. All nine use Astra 6.3 at medium effort with the same sandbox policy. One panel counts as one review. Its latency and token totals include the coordinator. Each session receives one ninth of the configured budget, rounded down to six decimal places. A zero share is invalid. Review trials still need eight usable worker assessments.

D and E build the same impact map and receive the same dependency hints. For workers with a checkout, E through H add a source briefing of at most 4 KiB from HEAD, which may include callers identified by the map. The D/E comparison combines a change in orchestration with a change in evidence. In [evidence-only v4](evidence.md) the independent panels may receive corresponding merge-base excerpts within the same 8 KiB allowance.

### Compare panel wording and map presentation

E is the baseline for a two-by-two experiment. F and H give all eight reviewers and their coordinator additional wording about comparing the same supported case on base and HEAD. G and H change how the existing dependency graph is presented within the same 12 KiB limit. The balanced format assigns local IDs to paths, labels their roles and sends typed links. It can fit a different selection of paths within that budget. The underlying graph, excerpt selection, agreement rules, model and scoring stay fixed.

| Question | Matched comparisons |
| --- | --- |
| Does calibrated wording help? | Compare F with E under the original map, then H with G under the balanced map. |
| Does balanced map presentation help? | Compare G with E under the original wording, then H with F under the calibrated wording. |
| Does one change depend on the other? | Compare the two wording differences on the same families. E against H alone combines both changes. |

Use a common set of completed cases for all four arms when examining interactions. Comparison rows in `report.md` use pairwise completion, so differing exclusions can change the case mix. Their intervals are descriptive. For independent corpora with matched settings, the [cross-corpus comparison](multicorpus.md) groups twins and repeats into families and adjusts pooled significance tests for multiple comparisons.

## Validate offline

The [fixture guide](../benchmarks/README.md) describes 12 matched pairs in Go, JavaScript and Python. Policy, cross-file context and ordinary correctness each have a dedicated suite. Development contains 16 cases with eight expected findings. Holdout contains eight cases with five expected findings.

A separate [policy challenge](../benchmarks/challenge/README.md) adds 12 holdout cases across access, consent and retention. Run `go run ./cmd/argus-bench -corpus benchmarks/challenge -split holdout -configs A,B,C,D` for offline validation. Use a separate output directory for measured runs. The evaluator accepts these six suite names and the three languages above. To introduce another suite, include its public label in the evaluator's metadata allowlist.

Additional packaged holdouts include [Self-review](../benchmarks/selfreview/README.md), [Constraints](../benchmarks/constraints/README.md), [Continuity](../benchmarks/continuity/README.md) and [Ledger](../benchmarks/ledger/README.md). Use `-corpus benchmarks/ledger -split holdout` for Ledger. Its eight clean and changed pairs include 11 expected effects. Every even prefix preserves complete pairs. Continuity requires the full 16 cases to preserve opposing policies. Running the reference checks verifies expected behavior in the synthetic fixtures. It provides no reviewer score.

Run these commands at the repository root with Go and Git available.

```sh
go run ./cmd/argus-bench -split all -configs A,B,C,D
go run ./cmd/argus-bench -split dev -configs E,F,G,H -limit 2
go test -race -count=1 ./internal/bench ./cmd/argus-bench
```

Without `-live`, the CLI validates labels, snapshot bounds, twin identities and changed lines against temporary Git histories. It calls no model and writes no scores. The first command plans 96 reviews. The second plans eight reviews on one development pair. Across the full core corpus, selecting `-configs A,B,C,D,E` plans 120 reviews and ten pairwise comparisons. Selecting `-configs A,B,C,D,E,F,G,H` plans 192 reviews and 28 comparisons. The maximum remains 4,096 reviews per matrix. Earlier A–E selections retain their matrix identity under the same runtime and inputs.

The tests exercise synthetic event streams through the production assessment path, including the map and wording received by each panel session. They also check missing workers, checkpoint recovery, false-alarm controls and all 512 possible three-by-three matching graphs. A separate test compares scores with an independent calculation for all 256 ways two comments and two labels can agree on location and text, in all four input orders. None measures live model quality.

To measure the evaluator itself, run the in-memory benchmarks. They exclude the model, checkout, fixture loading, file writes and network time. The scoring benchmark compares two labels against 2, 24 and 128 synthetic comments. The summary benchmark computes all six pairwise intervals over 96 or 480 synthetic trials. The import benchmark checks the schema, counters and ratios in a 96-trial summary.

```sh
go test ./internal/bench -run '^$' -bench 'Benchmark(Evaluate|Summarize|DecodeSummary)$' \
  -benchmem -benchtime 50x -cpu 1 -count 3
```

On Linux amd64 with Go 1.26.10, median times across three batches of 50 iterations on 2026-12-29 were 12 µs, 114 µs and 729 µs for scoring 2, 24 and 128 comments including diagnostic counts. Summarizing 96 trials took 0.94 ms and 480 trials took 1.16 ms. The 480-trial summary allocated about 287 KB per iteration. Validating one 96-trial summary took 2.38 ms and allocated 779 KB. Treat these as local overhead measurements only.

## Run a live experiment

Prepare a [dedicated Sleipnir login](harness.md) and an [isolated worker deployment](isolation.md). Set `REVIEWER_CHATGPT_FILE` to the absolute path of the dedicated profile's login file. Set `REVIEWER_WORK` to a writable job directory. Keep credentials, the corpus and the output directory outside the checkout mount.

### Docker workers

The CLI defaults to Docker. Make the job directory visible to Docker at the same absolute path.

Use a preloaded image allowed by the deployment. Pass `-image` with a tag or digest to force the same image for every language. The CLI defaults to `golang:1.26.10-bookworm`, `node:22-bookworm` or `python:3.13-bookworm` by language. Pin a digest for comparisons across machines. Do not enable network access for the sandbox.

```sh
go run ./cmd/argus-bench -live -configs A,B,C,D -limit 2 \
  -out argus-benchmark/pilot

go run ./cmd/argus-bench -live -configs B,D -suite context -repeat 3 \
  -parallel 1 -timeout 20m -wall-timeout 2h -out argus-benchmark/context

go run ./cmd/argus-bench -live -configs D,E -limit 2 \
  -parallel 1 -timeout 20m -wall-timeout 2h -out argus-benchmark/panel
```

### Trial selection and limits

The CLI orders complete case pairs together, rotating the first configuration across cases and rounds. Use an even `-limit` to keep twins together, or omit it for all matching cases. `-cases amber-23,amber-61` selects an explicit pair. `-split dev` is the default. Freeze prompts, labels and thresholds before trying `-split holdout`. Keep a new holdout if those observations inform further tuning.

The service runs one API trial at a time. The CLI allows up to three parallel trials. For the D/E pilot, use `-parallel 1` initially because one panel already starts eight worker sessions. Keep concurrency fixed for latency comparisons. Each review defaults to 20 minutes and each invocation to two hours, with a short shutdown grace period. The command stops launching trials after three consecutive failures by default. Use `-stop-after-failures` to adjust this. **The Sleipnir dollar budget does not cap ChatGPT plan usage.** Limit the number of cases, repeats, concurrent jobs and elapsed time.

### File-only workers

The `-file-only` flag selects the packaged file-only launcher for every chosen configuration, including all four panel settings. The CLI uses Docker unless explicitly given this flag. A file-only run requires the packaged Linux amd64 worker with `/usr/local/bin/argus-fileonly` and `/usr/local/bin/sleipnir`. The default binary name resolves to that fixed path in this mode. Other binary overrides and `-image` conflict with the selected runtime.

Validate the matrix offline from the repository root. This step does not run the launcher, test kernel support or start a model.

```sh
go run ./cmd/argus-bench -file-only -configs D,E -limit 2
```

For a live pilot, use the [batch API](batch-limits.md#administrator-api) on a deployment configured for file-only workers. If your worker includes the benchmark CLI, run it from a writable directory and supply the fixture path explicitly.

```sh
argus-bench -live -file-only -corpus /usr/share/argus/fixtures \
  -configs D,E -limit 2 -parallel 1 -out argus-benchmark/panel-file-only
```

Before starting pending live reviews the benchmark checks the launcher and executable, including the launcher's kernel capability probe. Failure stops the run without changing runtime or model. Offline validation, report regeneration and history comparison need no launcher.

### Evidence-only workers

Use `-file-only -restricted` to benchmark the production path for untrusted changes. Both flags are required. The benchmark still uses synthetic PRs. It verifies the changes in the trusted process and gives each worker an empty workspace with a bounded evidence package. The worker receives no checkout, free-form hints or remembered project text. Missing prerequisites stop the review without falling back to ordinary workers.

```sh
go run ./cmd/argus-bench -file-only -restricted -split all -configs A,B,C,D,E,F,G,H
```

This validates 192 planned reviews offline. For a live paired experiment, use the same fixture selection, round count, budget, timeout and concurrency as the ordinary file-only run. Give it a fresh output directory.

```sh
argus-bench -live -file-only -restricted -corpus /usr/share/argus/fixtures \
  -configs D,E -limit 2 -parallel 1 -out argus-benchmark/panel-evidence
```

The mandatory change text must be complete and safe to supply. A partial, clipped, rejected or oversized change fails the trial before any score is assigned. A–C receive the change and optional HEAD excerpts. D through H also receive bounded context from a map built for the verified base and head. G and H use the balanced presentation in this runtime too. In each two-commit fixture, the base commit is also the merge base. An invalid map identity fails the trial.

The **Evidence-only coverage** table separates rejected change evidence from limits on optional context. `evidence_diff` groups incomplete, clipped, unsafe or oversized required changes. It cannot identify which of those conditions occurred. The optional `limited_maps` counter covers attempts in D through H whose dependency map flagged partial coverage or truncation. It includes retries and does not change the score. It does not measure every omission from bounded map text or source excerpts.

The failure codes distinguish workspace and evidence preparation from worker failures. A trial with no usage event still contributes to the missing-usage count. Failed reviews never enter the clean-control or completed-review denominator. Their labels remain in the recall floor.

## Resume and inspect results

Repeat a CLI command with the same output directory to run pending trials. Each reservation is recorded before launch. An interrupted reservation counts as a failure after restart. Add `-retry-failed` to retry failed cells once per invocation, up to three attempts per cell. All previous attempt counters remain in the checkpoint. Completed cells are never rerun in place. To measure a new sample, choose a fresh output directory or set the original repeat count before starting.

A changed fixture, label set, protocol, configuration, runtime, image reference, budget or per-trial timeout requires a different directory. The wall timeout, batch limit and parallelism can change when resuming. The [evaluation history](evaluation-history.md) stores up to 24 archived summaries plus current and legacy reports.

| File | Contents |
| --- | --- |
| `results.json` | Matrix identity and redacted counters per configuration, case and round, including failed attempts |
| `summary.json` | Aggregate metrics, comparisons and breakdown by split, suite and language |
| `report.md` | Human-readable scorecard with quality, unmatched comments and labels, family-level uncertainty, usage, failures and paired differences |

Output files use private permissions and atomic replacement. The temporary checkout, isolated runtime state and raw worker answers are discarded. The archive stores no generated claims, source, prompts or provider messages. It supports recomputing aggregates with the original scoring rules. A new label or matcher requires a fresh run. Protect local output from modification because a checksum of the plan cannot authenticate a result.

Both file-only variants record `plan.file_only=true` with an empty image for every sample. Ordinary file-only reports carry `runtime="file-only"`. Restricted checkpoints also record `plan.restricted=true`, and reports and comparison identities carry `runtime="evidence-only"`. Docker reports omit the runtime field, preserving earlier plan and summary identities. Regenerated reports always reflect the runtime saved in the checkpoint.

The history API checks every field of a summary before import. It rejects unexpected, missing and duplicate keys, unrecognized labels, invalid timings and inconsistent totals across cohorts. An imported summary can describe an earlier numeric assessment, protocol or Sleipnir release. It must still identify the pinned model and effort. The offline `-report` command can rebuild a missing summary from compatible older checkpoints. Resuming live reviews requires the exact original runtime and matrix.

Import a completed CLI summary through the [history API](evaluation-history.md#admin-api). Reserve `bench/console` in the state directory for service-managed trials. The CLI and service use separate queues. Avoid running both at once on the same deployment.

Rebuild the reports and enforce example quality thresholds entirely offline.

```sh
go run ./cmd/argus-bench -report -out argus-benchmark/pilot \
  -min-precision 0.90 -min-recall 0.80 -min-f1 0.84 -max-control-fpr 0.10 \
  -min-twin-pass 0.75 -max-p95-seconds 180 -max-tokens-per-completion 150000 \
  -max-retries 0
```

Tune thresholds on development data before using them as a release criterion. Every selected configuration must pass every enabled threshold. A missing denominator, failed trial or pending cell fails the check. The reports remain available on failure. The default gate checks completion only. Resource thresholds apply to each configuration except `-max-retries`, which applies to the whole matrix. The token limit includes retries and fails closed when any attempt lacks usage. Thresholds evaluate existing measurements and never alter the plan identity.

## Compare a prompt revision against a baseline

Keep the original and candidate checkpoints in separate directories. After both runs stop, compare their saved counters. These commands read only `results.json` in each directory. They require neither model access nor a checkout of the original fixtures.

```sh
go run ./cmd/argus-bench -compare argus-benchmark/before -out argus-benchmark/after
go run ./cmd/argus-bench -compare argus-benchmark/before -out argus-benchmark/after -json
```

The report goes to standard output. Neither directory is modified. The comparison verifies fixture and label identity independently of image names and ordering. Different fixtures, selected configurations or repeat counts yield no deltas and a nonzero exit status. An active directory lock or invalid checkpoint also stops the comparison.

A changed assessment version is the intended experiment. Older protocol versions are accepted when their saved counter schema is compatible. Changes in scoring protocol, model, effort, Sleipnir version, budget, per-trial timeout, runtime, image or order trigger a warning. Cross-runtime comparisons retain matched estimates and mark the controls as changed. They cannot isolate a prompt effect. Confirm that the score means the same thing across versions. Keep concurrency, host load and provider conditions as similar as possible because the checkpoint cannot establish those controls.

All changes are candidate minus baseline. Higher completion, precision and recall favor the candidate. Negative changes in seconds or tokens mean savings. The report includes both perspectives.

- **Whole run** includes every planned cell in the completion denominator. Precision and recall describe each run's completed reviews, so look for differences in completion and recall floor. Tokens per completed review and per true positive include failed attempts. These two rates are unavailable if usage is missing.
- **Matched reviews** use only case IDs and rounds completed on both sides. Precision and recall pool those matches. Mean F1, time and token differences pair the final successful attempts. Failures and retries still count in the whole-run table.

A successful comparison command validates the inputs. It does not certify a quality gain. Look for stable improvements across suites and held-out families before changing defaults.

## Read the scores

- A true positive needs one actionable comment on the expected head file and inclusive line range whose title, claim, proposed fix or explanation matches the fixture's Go regular expression. Quoted source is excluded. Maximum bipartite matching assigns at most one diagnosis to each label. Extra actionable matches count as both duplicates and false positives. The production publisher removes identical fingerprints first.
- Micro-precision is matched comments divided by actionable comments. Micro-recall is matched labels divided by expected labels on completed trials. F1 uses `2TP / (2TP + FP + FN)`. Uncorroborated suggestions are counted separately. A ratio without a denominator appears as a dash.
- The recall floor divides matches by every planned label, including missing trials. Failed and pending reviews never become clean controls. Location accuracy divides strict matches by one-to-one matches on the same file and diagnosis without the line condition.
- The control false-alarm rate counts clean refactors with any actionable comment. A twin passes only when the regression case and its matching control both complete without false positives or misses.
- Paired comparisons use the same case and round completed in both arms. They average per-case F1 differences, scoring a silent control as 1 and a control with any false alarm as 0. Positive quality differences and wins favor the left arm. A negative latency difference favors the left arm. Excluded cases stay visible.
- The descriptive 95% interval uses 2,000 deterministic percentile bootstrap samples over whole fixture families. Both twins and all repeats stay in one cluster. The interval is omitted for one family. A few families can give misleadingly narrow intervals, especially when every observed difference is zero.
- Latencies include checkout, optional mapping, review and cleanup for completed trials. The median uses the midpoint for even samples. The 95th percentile uses nearest rank. Token and price totals include all attempts with reported usage. The Markdown report divides all reported tokens by completed reviews and by true positives. Both efficiency rates are omitted when usage is missing. Compare them on the same workload while checking recall and false alarms. API list estimates and billed charges are separate. Missing usage can understate totals.

A diagnosis pattern is a proxy for semantic agreement. A genuine paraphrase can miss, and a weak explanation can match. Investigate anomalous cases with a fresh blinded assessment before revising labels. Synthetic functional and policy reviews cannot establish real-world security coverage or a ranking against another product.

### Understand unmatched comments and labels

The **Unmatched comments and labels** table in `report.md` groups completed trials by split, suite and configuration. A score of one false positive (FP) and one false negative (FN) can mean a comment overlapped the expected lines but missed the diagnosis pattern. It can also mean the review missed a label and raised an unrelated concern. The table separates these possibilities using the existing checks, with no partial credit.

For each actionable comment and label in the same file, the scorer checks line overlap and diagnosis text. Either signal creates a candidate pair. A pair is isolated only when **each side has exactly one candidate**, including any candidates already used for a strict match.

| Count | Interpretation |
| --- | --- |
| Location only | An isolated pair shares the line range and misses the text pattern. |
| Text only | An isolated pair matches the text pattern and misses the line range. |
| Duplicates | Extra comments satisfy both checks for a label already matched. Each counts as one FP. |
| Neither FP / FN | A comment or label has no candidate. This includes alarms on clean controls, silent misses and comments in unrelated files. |
| Ambiguous FP / FN | Other unmatched comments or labels have competing or already claimed candidates. The scorer avoids choosing an explanation between them. |

Location-only and text-only counts each contribute one FP and one FN per pair. Add duplicates, neither FP and ambiguous FP to those pairs to recover total FP. Add neither FN and ambiguous FN to the pairs to recover total FN. The text-match denominator for location accuracy can also include ambiguous candidates. A shared line cannot establish semantic agreement.

Every new successful trial stores six classification counts under `diagnostics` in private `results.json`. The existing `duplicates` field supplies the seventh count. A separate `diagnostics.anchors` object supplies seven integers for **Citation distances**.

- The six distance columns partition isolated text-only pairs. Earlier and later describe where the citation falls relative to the expected range. The distance is the difference between their nearest line numbers, grouped as 1, 2–3 or 4+. A citation spanning lines 7–9 is one line earlier than an expected range of 10–12. Overlapping ranges have no distance bucket.
- **Different file** counts a comment whose wording matches exactly one label on another file, when that label matches only this comment and neither side has any same-file candidate. Each pair remains in both Neither FP and Neither FN. A pattern match alone cannot establish that the comment identified the issue. Neither check awards partial credit.

Each table's **Measured / completed** column shows its own coverage. Older successes can lack one or both measurements because raw review text was discarded. Failed attempts supply no counts. Offline `-report` omits a table when every trial lacks its counts and shows dashes for unmeasured groups in a mixed run. The counters retain no text, paths, identifiers or exact line numbers. The scorer tests at most 128 actionable comments against 16 labels once per pair. The plan identity, quality gates, aggregate summary and `-compare` calculations stay unchanged.

## Interpret small samples

The Markdown report counts each underlying fixture pair once per configuration, even with multiple labels, repeated rounds and retries. It reports three overlapping outcomes. An error anywhere in the selected pair affects the first row. A missed regression label affects the second. A comment on the clean control affects the third. Each row requires every selected review relevant to that outcome to finish. For example, an incomplete regression leaves the completed control eligible for the control row only. A missing denominator appears as a dash.

The one-sided 95% Clopper–Pearson upper limit estimates how much uncertainty remains under an illustrative binomial model with independent families and a common probability of at least one error over the selected rounds. For zero affected families among `n` complete families the endpoint is `1 − 0.05^(1/n)`. After eight clean families the endpoint is 31.2%. Even 20 rounds of those same eight families still give eight observations, and the event now covers all 20 rounds. A family with five errors counts once in its affected row.

The cases were chosen by hand. Related examples, incomplete families and selection after tuning can all bias an estimate. Compare equal workloads. Use the limits to decide whether to add new independent examples. They do not measure production risk, adjust for testing multiple configurations or change any quality gate.

## Resolve failed trials

| Code | Meaning |
| --- | --- |
| `workers` | Fewer than eight distinct workers returned usable response events |
| `worker_answers` | Workers responded but too few returned valid structured assessments. Check `usable_workers` in the attempt |
| `coordinator_answer` | The final coordinator answer did not meet the structured response contract |
| `panel_session` | An independent worker or coordinator process or event stream did not finish correctly. See the private session breakdown below |
| `panel_evidence` | A panel session lacked valid evidence of the requested route, response or distinct session identity |
| `panel_workers` | The independent workers’ proposed observations could not be validated for the coordinator |
| `evidence_mode` | Required file-only confinement was unavailable for a restricted assessment |
| `evidence_diff` | Required change evidence was incomplete, clipped, rejected or over budget |
| `evidence_data` | The selected revision, map or accompanying evidence could not be verified |
| `evidence_job` | The empty private worker workspace could not be prepared |
| `missing_result`, `unfinished`, `stream`, `cli` | The process or its event stream was incomplete. Check runtime readiness, image availability and plan access |
| `credentials`, `subscription`, `model_drift` | The dedicated profile or the requested route could not be verified. Check the profile and pinned CLI version |
| `workspace`, `checkout`, `diff`, `map`, `cleanup` | The temporary checkout, Git evidence, dependency map or cleanup failed |
| `report_identity`, `invalid_anchor`, `incomplete_report`, `inconsistent_report` | Revision, changed-line evidence, coverage or counts failed validation |
| `timeout`, `interrupted` | The review reached a time limit or stopped early |
| `run` | An older checkpoint or unclassified failure. External error text is never persisted |

Recheck the [harness prerequisites](harness.md), then retry only the failed cells. A high error rate is an operational result even when surviving trials score well.

## Panel session failures

New `panel_session` failures can record a `panel_stop` object in private `results.json` with three fixed labels. They identify the worker or coordinator role, the stage (setup, process, stream or result) and a reason such as `no_output` or `missing_result`. The labels describe an observation. They cannot establish why a process stopped. A failure may cancel peers before any accepted votes arrive.

The **Panel session failures** table in `report.md` counts the first observed failure in each failed attempt, including attempts followed by a successful retry. Older failures without detail appear as unclassified. No process output, session ID or provider message is stored in these annotations. Imported summaries keep the aggregate `panel_session` count.
