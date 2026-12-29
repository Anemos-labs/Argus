# Restricted evidence replay

The v4 replay found a gap in **selection**. Across 16 synthetic development cases every configuration supplied every changed file and direct caller. All four supporting functions and four supporting types were absent. Even the largest optional section had 6,699 bytes free.

## Reproduce the measurement

Run the [offline test](../internal/review/evidence_replay_test.go) from the repository root with Go and Git installed.

```sh
go test -buildvcs=false -count=1 -v -run '^TestRestrictedEvidenceReplay' ./internal/review
```

The test names eight development pairs explicitly. It checks each case's split and pair before reading either snapshot. Only snapshot files enter the temporary Git history. Fixed commit metadata, an isolated Git configuration and direct object import keep the working tree, Git index, author identity and scoring labels out of the comparison. There are no holdout reads, provider calls or model runs.

Each case goes through the numbered diff, code map and [restricted evidence builder](evidence.md). D checks the exact packet in the delegated coordinator's initial prompt. Forwarding to child agents depends on that coordinator. E and H check all eight independent assignments and the final coordinator prompt using synthetic ballots. H uses the balanced map and calibrated instructions. The counts below measure one packet per case per configuration. They describe available evidence and cannot establish model accuracy or explain a particular abstention.

The [supporting definitions experiment](evidence-supplement.md) measures a second selection rule on the same development cases. That experiment runs only in tests.

## Baseline for `argus-readonly/v4`

The denominator comes from the fixtures' known structure, independently of the graph. Each complete source record must exactly match the immutable file at the claimed revision. A map hint counts only when the map itself names the path. Imports, mentions and clipped prefixes cannot earn credit for a definition.

| Evidence | D | E | H |
| --- | ---: | ---: | ---: |
| Changed paths in complete numbered diff | 16/16 | 16/16 | 16/16 |
| Complete changed HEAD files | 16/16 | 16/16 | 16/16 |
| Complete changed files at both revisions | 0/16 | 16/16 | 16/16 |
| Direct callers | 8/8 | 8/8 | 8/8 |
| Callers one step farther upstream | 2/2 | 2/2 | 2/2 |
| Supporting function definitions | 0/4 | 0/4 | 0/4 |
| Supporting function paths in map | 2/4 | 2/4 | 2/4 |
| Supporting type definitions | 0/4 | 0/4 | 0/4 |
| Supporting type paths in map | 2/4 | 2/4 | 2/4 |
| Complete requirements files | 6/6 | 6/6 | 6/6 |
| Requirements verified identical across revisions | 0/6 | 6/6 | 6/6 |
| Clipped records | 0 | 0 | 0 |
| Optional bytes per case including header | 322–1,104 | 643–1,493 | 643–1,493 |

The 8,192-byte budget applies to the optional record section. The numbered diff and map have separate limits. The replay checks each complete prompt as well as individual records. New versions can increase supporting coverage without changing the test's expected results.

### Mosaic and tiles

Both mosaic cases include the changed `tiles` definition and its direct caller. That caller uses a helper in another module to compute the argument. None of the three configurations supplies the helper definition or a map path to that module. D uses 768–776 optional bytes. E and H provide the full prior version of the changed file within 1,090–1,098 bytes. This leaves room to test a narrowly selected helper before increasing the budget.

The ink cases show another gap. The helper path appears in the map while its implementation stays outside the packet. The kite cases have the same pattern for a supporting type. The postcard cases lack both the supporting type and its map path.

### Budget pressure

A separate synthetic variant expands the mosaic tree with two large changed files and a large handbook. It contributes nothing to the development totals. All three configurations preserve both complete numbered changes and the direct caller. Two changed records and one document are clipped at line boundaries. No shortened text earns a full-file comparison. D uses 7,647 optional bytes and E and H each use 7,708.
