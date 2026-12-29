# Reviewing literal action references

The dependency summary can compare a narrow subset of literal `uses` fields
in steps under `jobs.<id>.steps`. It examines complete files directly under
`.github/workflows/` with a lowercase `.yml` or `.yaml` extension. A row uses
the generic filename `workflow.yml` or `workflow.yaml` and the section `uses`.
Different workflows can therefore share the same display label.

## Reading changes

For example, consider this synthetic step in a workflow.

```yaml
jobs:
  build:
    runs-on: ubuntu-latest
    steps:
      - name: Prepare source
        uses: actions/checkout@v4
```

Changing the reference to `actions/checkout@v4.1.0` produces a row for
`actions/checkout` moving from `v4` to `v4.1.0`. Version strings are compared
literally. A reference of exactly 40 hexadecimal digits appears as `commit`.
This describes its shape. Argus cannot confirm the object exists or that a
particular publisher produced it.

| Change at a matching declaration | Before | After | Checksum changed |
| --- | --- | --- | --- |
| Numeric tag to a full commit reference | `v4` | `commit` | Yes |
| One full commit reference to another | `commit` | `commit` | Yes |
| Full commit reference to a numeric tag | `commit` | `v4` | Yes |

The flag compares the declared commit identifiers privately, ignoring hex
case. No commit identifier is printed. The registry flag stays off. A new
or removed declaration has one empty version and neither flag.

Argus matches by job ID, optional step ID and lowercase owner/repository.
Reordering steps preserves the match. Changing the action package produces a
removal and an addition, even with an unchanged step ID. Renaming a job,
adding an ID or changing an ID can also change the match. Repeated identical
transitions share one row with a count. The comparison omits workflow names,
job and step IDs, comments, inputs and command text.

## Coverage and omissions

The reader accepts a small two-space indentation grammar. It requires a jobs
map, a nonempty steps list for each job and one literal `uses` or `run` per
step. It recognizes simple single-line scalar fields, unescaped matching
quotes, comments, simple event keys and flat settings such as `with` or
`env`. It does not evaluate YAML, expressions, scripts, triggers or conditions.

Only simple ASCII `owner/repository@reference` forms qualify. Numeric tags
may have a lowercase `v` prefix and one to three numeric components.
The [dependency display filters](dependency-delta.md) also apply. A plausible
name cannot establish public visibility. Keep the summary inside the
repository's access boundary.

Unsupported syntax anywhere on either side makes the entire file comparison
**partial** and suppresses its rows. Examples include block or folded
scalars, flow collections, aliases, expressions, mixed indentation, unknown
fields, duplicate keys or IDs, two anonymous uses of one package in a job,
local actions, reusable workflow calls, subpaths, hosts and branch names.
Many valid workflows fall outside this subset.

Each side is limited to 1 MiB of printable ASCII text with LF or CRLF line
endings, 8,192 bytes per line and 8,192 nonempty fields. Up to 64 distinct
rows are shown per comparison. Truncation also marks the result partial.

Use the source diff to verify each reference and its intended provenance.
Argus never resolves a tag, downloads an action or runs a workflow to build
this inventory. [Supply-chain review](supply-chain.md) applies independently
of the row count and coverage.
