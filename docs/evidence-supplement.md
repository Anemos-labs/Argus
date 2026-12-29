# Supporting definitions in restricted review

An [offline experiment](../internal/review/evidence_supplement_test.go) recovered **four of four supporting functions and two of four supporting types** in both E and H. It preserved each original v4 packet byte for byte and appended only complete records. The experiment lives entirely in test code. It sends no new context to deployed reviewers.

## Development results

The experiment uses the [same 16 synthetic development cases](evidence-replay.md), eight pairs with fixed inventories. It builds each unchanged packet first. A second map requests `SupportingInputs` explicitly. The test checks that this request leaves the ordinary impact paths and both map renderings unchanged. It then measures source coverage against the independent inventory. Each case counts once per arm.

| Evidence | E v4 | E with supplement | H v4 | H with supplement |
| --- | ---: | ---: | ---: | ---: |
| Complete changed files at both revisions | 16/16 | 16/16 | 16/16 | 16/16 |
| Complete direct callers | 8/8 | 8/8 | 8/8 | 8/8 |
| Complete upstream callers | 2/2 | 2/2 | 2/2 | 2/2 |
| Supporting function definitions | 0/4 | 4/4 | 0/4 | 4/4 |
| Supporting type definitions | 0/4 | 2/4 | 0/4 | 2/4 |
| Complete requirements files | 6/6 | 6/6 | 6/6 | 6/6 |
| Clipped records | 0 | 0 | 0 | 0 |
| Optional bytes per packet | 643–1,493 | 731–1,514 | 643–1,493 | 731–1,514 |

Each arm gained six records totaling **1,254 bytes** across the 16 cases. The two kite cases gained a directly referenced type at 193 bytes each. The two ink cases gained a directly imported helper at 235 bytes each. In each mosaic case an unchanged caller computes the argument to `tiles` with another imported function. Including that function cost 199 bytes. The remaining ten packets were identical.

Both postcard cases still lack their supporting type. The graph supplies no eligible dependency connecting that type to the changed file. The experiment leaves those files out. No project-wide search or fixture-specific selection fills that gap.

## Admission rules

- The map supplies unchanged direct dependencies of changed targets. A complete, previously filtered caller may also identify one imported helper that computes an argument. The selector inspects at most eight callers and checks at most eight distinct candidate files. It never follows a newly added record to another file.
- An advanced target tip, incomplete comparison, partial map or stale revision disables supplementation. A separate three-revision test checks exact equality across the trusted tip, merge base and HEAD, even when only one differs.
- Every candidate and caller goes through the same immutable Git reads and path, mode, size and full-content filters as the ordinary briefing. Clipped prefixes, duplicate paths, implicit documents, changed files and differing text are excluded. Candidate files must contain Go function or type declarations, or simple top-level Python functions or classes. The Python recognizer handles a narrow set of declaration forms. Other syntax and languages can be missed.
- Each accepted addition is a complete mapped record marked `both`. Existing records always retain their order and bytes. The serialized row including its newline must fit 4,096 bytes. The optional section including its header stays within 8,192 bytes and 48 records. The full source stays within 48 KiB. The replay applies the normal prompt preflight and checks all eight worker prompts and the coordinator prompt against the 96 KiB cap.

## Reproduce

```sh
go test -buildvcs=false -count=1 -v -run '^TestEvidenceSupplement' ./internal/review
```

The tests use isolated temporary Git histories. They also exercise exact fits and overflow, duplicate candidates, synthetic filtered text, missing files, clipped callers and helpers, and a target branch that advances independently. No holdout cases, model calls, credentials or network access are required. This measures evidence availability only. Effects on abstentions, accuracy, latency and tokens remain unmeasured.
