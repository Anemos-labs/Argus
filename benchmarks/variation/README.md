# Position and path variation

Do reviews still locate the same issue when the code starts farther down
the file, or lives in a differently named project directory?

`generate.py` creates a separate development corpus from the eight matched
pairs in [the core fixtures](../fixtures/). Every generated corpus has
16 PRs and 32 snapshots in Python, Go and JavaScript. Both twins and both
revisions receive the same transformation. The case IDs, split, titles,
categories, scoring patterns and descriptions stay fixed. Only the path and
inclusive line numbers of each reference move.

## Run locally

Use a trusted checkout with Python 3.10+, Node.js 20+ and Go 1.22+ on the
path for the generator. The dry plan also needs Git and the repository's
Go toolchain installed locally. The generator executes the approved synthetic
programs in private temporary directories. Use it on a trusted machine.

The fast tests exercise repeatability, bounds, path handling, reference
locations and failed publication without executing fixture programs.

```sh
python3 -I -B -S benchmarks/variation/test_variation.py
```

Run from the repository root. The commands below generate all six variations
in a private workspace and validate four reviewer configurations offline.
The dry plans start no reviewers and create no benchmark archives.

```sh
work=$(mktemp -d)
for mode in position paths both
do
    for seed in 271828 314159
    do
        corpus="$work/$mode-$seed"
        python3 -I -B -S benchmarks/variation/generate.py "$corpus" \
            --mode "$mode" --seed "$seed" || exit 1
        GOPROXY=off GOSUMDB=off GOTOOLCHAIN=local go run -buildvcs=false \
            ./cmd/argus-bench -corpus "$corpus" -split dev -configs E,F,G,H \
            -work "$work" || exit 1
    done
done
```

Append `-file-only -restricted` to the benchmark command to validate an
evidence-only plan. Keep each mode, seed and runtime separate when recording
results. Compare them to the same configurations on `benchmarks/fixtures`
with `-split dev`.

## What changes

| Mode | Transformation |
| --- | --- |
| `position` | Add only empty lines before source code. Each pair gets a different offset from 4, 8, 12, 16, 24, 32, 48 and 64. Project metadata stays byte-identical. |
| `paths` | Relocate the entire project beneath `components/unit…/src/`. Go source files get ordinary `sheetNN.go` names in their original lexical order. Python and JavaScript keep their importable filenames. |
| `both` | Apply both independent transformations from the same seed. |

The default mode is `both`. The default seed is `271828`. A seed is an
unsigned decimal integer from 0 through 4,294,967,295. SHA-256 of the
versioned seed, pair name and axis sets the directory name and determines
the offset permutation. Neither the labels nor individual case IDs enter
these choices. No synthetic text is inserted in the source.

Each verified output includes `variation.json` outside the snapshots.
It records the settings, project roots, shifts, file digests and aggregate
proof counts. The table gives the first 12 characters of `casesSHA256` for
the two tested seeds. The benchmark CLI separately fingerprints its plan
and runtime.

| Seed | Position | Paths | Both |
| --- | --- | --- | --- |
| 271828 | `42e8378169e6` | `605076e70aaf` | `a3b7dc19baee` |
| 314159 | `f7f1ca4301e6` | `fdf627dcdf1d` | `4aa27d76f9c4` |

## What the checks establish

1. A fixed inventory and digest bind the 129 approved development files,
   including the existing verifier and reference programs. There is no
   option to supply another input directory. Held-out cases are excluded.
   Changes to the pinned files require review before changing the generator.
2. The generator checks that the transformed reference covers the original
   source text and still intersects a changed line. It reads every staged file
   back and verifies every byte after removing only the inert leading lines.
3. The original verifier runs on the source and every transformed pair.
   The proof starts inside each project's module root, with the generated
   filenames intact. Both bases and the clean head must satisfy every input.
   The affected head must reproduce the original mismatch count.
4. A second copy of each proof captures its ordered public results, including
   changes to the caller's map where relevant. The generator compares result
   digests for each original and transformed snapshot. A control agrees with
   both bases, and the affected head must differ from them.

Inputs and outputs are each bounded to 1 MiB of fixture data, with at most
64 KiB per file. The destination must be a new directory outside this
checkout with an existing, trusted parent. Parent traversal, linked paths
and existing destinations are rejected. The generator stages the files
privately and publishes the directory after all checks pass.

Each tested variant reproduced **1,002,118 reference inputs and 7,436
witnesses**. A single arithmetic reference accounts for 1,001,000 inputs.
The independent unit for a comparison is still the original matched pair.
Look for lost detections, changed anchor placement and new false alarms on
the same examples. These variants are sensitivity tests. They add no
independent holdout evidence or reviewer scores.

Use [argus-stability](../../docs/stability.md) on the frozen original and variants to distinguish a score change from a missing observation.
