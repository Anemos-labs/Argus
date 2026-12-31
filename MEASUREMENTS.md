# How well does Argus review code?

Start with [32 public pull requests from GitHub ReviewBench](docs/reviewbench.md). Compare the same changes with the diff alone and with repository context. See which known issues Argus found, how much code it verified and how long the reviews took.

## Controlled experiments

The [evaluation guide](docs/benchmarks.md) explains eight configurations at fixed model and effort. The default comparison uses A–C. D adds a code map. The optional E–H experiments vary the briefing, map and reviewer instructions. Track missed findings, clean controls, extra comments, citation accuracy, completion, latency and token use together.

- The [fixture guide](benchmarks/README.md) covers executable reference checks and a context stress generator.
- The [policy challenge](benchmarks/challenge/README.md) adds twelve held-out multi-file changes. [Self-review](benchmarks/selfreview/README.md) adds twelve cases for review services.
- [Constraints](benchmarks/constraints/README.md) adds eight cases with explicit input domains. [Continuity](benchmarks/continuity/README.md) checks 16 transfers of identical changes across different project rules.
- [Ledger](benchmarks/ledger/README.md) adds eight pairs of project administration changes, including three with two independent effects.

Developers can import and compare aggregate reports through the authenticated [evaluation archive API](docs/evaluation-history.md). The [multi-corpus comparison](docs/multicorpus.md) pairs matching runs across suites. [Local validation](docs/validation.md), [map retrieval tests](docs/map-proof.md), [memory replay](tests/memoryproof/README.md) and [publication checks](tests/publishproof/README.md) measure skipped-commit recovery and scope isolation.

The [first measured results](docs/experiments.md) include failed reviews, clean-control alarms and observed latency. A synthetic score cannot establish a ranking against other services. The [product comparison](docs/competitive-research.md) cites public descriptions and lists testable differences.

```sh
go vet ./...
go test -race ./...
go run ./cmd/argus-bench -split all -configs A,B,C,D,E,F,G,H
python3 benchmarks/fixtures/verify.py
```

This plans the evaluation without calling a model. With packaged fixtures, the authenticated [batch API](docs/batch-limits.md) can preview a plan even while model work is paused. API launches default to **one new trial** per submission. An explicit CLI `-live` run needs `-max-new-trials` to apply a batch limit. Each trial can use eight workers plus a coordinator. Neither a batch limit nor a dollar setting caps plan tokens. Never include model event streams or private fixtures when sharing benchmark results.

For browser tests on a trusted machine with Node.js 20+, install the lockfile dependencies and a Playwright browser.

```sh
cd tests/ui
npm ci --ignore-scripts
npx playwright install chromium
npm test
npm run test:embedded
```
