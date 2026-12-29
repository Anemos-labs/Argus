# Policy challenge

This holdout adds 12 original pull requests in six matched pairs. Each pair shares a base, a written product policy and a multi-file change. Both versions update a caller and at least two other files. The two heads differ on one executable line. One preserves the documented policy and the other breaks it.

Each change also contains plausible distractions. A comment may describe just one intake channel, a display label may use historical data, or a staff preview may intentionally show a wider list. A reviewer needs to follow the changed decision through its callers and account for the documented audience.

| Suite | Cases | Language | Product decision |
| --- | --- | --- | --- |
| Consent | `alder-13`, `alder-46` | Python | Clear a collaborative plate for a specific edition and destination |
| Consent | `loam-27`, `loam-82` | JavaScript | Select shared notice boxes for a workshop invitation |
| Access | `dunelet-35`, `dunelet-91` | Go | Assign scoring entries to a festival reader |
| Access | `marl-48`, `marl-74` | JavaScript | Apply anthology conflicts across historical bylines |
| Retention | `slate-41`, `slate-96` | Go | Keep workshop packets while multiple desks have active holds |
| Retention | `walnut-17`, `walnut-63` | Python | Schedule returns by calendar anniversary and deferral date |

## Verify the corpus

Run from the repository root. The Go checks build temporary Git histories, check the evidence locations and exercise the code mapper without running the example programs. The benchmark invocation validates all 48 planned reviews offline.

```sh
go test -race -count=1 ./benchmarks/challenge
go run ./cmd/argus-bench -corpus benchmarks/challenge -split holdout -configs A,B,C,D
```

For a behavioral check, use a trusted checkout with Python 3.10+, Node.js 20+ and Go 1.22+. This command runs the example programs locally in temporary directories using standard libraries.

```sh
python3 benchmarks/challenge/verify.py
```

The [reference tables](.truth/) contain 54 hand-authored product scenarios. Each records a request and its exact expected output in order. For the 21 inputs that expose a seeded regression, the table also records its incorrect output. The remaining 33 must still work on the affected head. The adapters receive just the requests. They call the public API and check that it leaves its inputs unchanged.

The verifier also reverses batch order and rearranges independent supporting records. Across 24 snapshots it checks 560 requests. It requires the original and control versions to satisfy every scenario. A seeded head must disagree on exactly the specified examples and return exactly the predicted IDs. A crash, an unrelated error or a changed answer on an unaffected input fails the check.

## Run a comparison

Freeze the review settings and scoring rules before using the holdout. Follow [the benchmark guide](../../docs/benchmarks.md) for live runs with a dedicated output directory. Keep pairs together and use the same cases across configurations. The synthetic reviews see only the source snapshots, including their product policy. Labels, reference tables and adapters stay outside the review.

Report results separately from the [development corpus](../README.md). Count six distinct regressions and six control PRs. The repeated behavioral checks help validate these fixtures. A claim about reviewer quality requires actual completed reviews.
