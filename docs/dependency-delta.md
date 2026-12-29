# Reading dependency changes

Argus compares selected declarations in two file versions. Use the rows to
locate changes for human review. A result with zero rows says nothing about
publisher identity, provenance, policy, or the safety of an update. The
[manual review requirement](supply-chain.md) applies independently.

## What a row means

The example below shows two changes a reviewer might see in the same PR.

| File | Section | Package | Before | After | Checksum changed | Registry changed | Count |
| --- | --- | --- | --- | --- | --- | --- | --- |
| `package.json` | `dependencies` | `@sample/tool` | `^1.2.0` | `^1.3.0` | No | No | 1 |
| `package-lock.json` | `packages` | `@sample/tool` | `1.3.1` | `1.3.1` | Yes | No | 2 |

The manifest changed its requested version. At two existing installation
locations the lockfile kept the version and changed the declared integrity
value. Compare the original files and check the intended source and checksum
independently. Argus does not download or hash a package.

An empty **Before** means an addition. An empty **After** means a removal.
Moving a dependency between sections produces two rows. Identical transitions
at multiple installation locations share a row with their occurrence count.
The displayed filename omits its directory, so different files can share the
same label.

**Checksum changed** compares declared integrity metadata at a matching
record. **Registry changed** compares the HTTP scheme and case-folded host,
including any explicit port, in the npm lockfile's `resolved` field. Adding
or dropping either kind of metadata on an existing record counts as a change.
Changing only a URL path does not set the registry flag. For new or removed
records there is no pair of metadata values to compare. Both flags are then
false. Neither flag identifies an actual download or verifies a publisher.

## Coverage

| Input | Compared | Important limits |
| --- | --- | --- |
| `package.json` | `dependencies`, `devDependencies`, `peerDependencies` and `optionalDependencies` | Compares literal numeric versions with an optional single range operator. Skips tags, aliases, local paths, URLs, wildcards and compound ranges. |
| `package-lock.json` | Version 2 or 3 `packages` records under `node_modules`, including nested installations | Matches full installation locations privately. Skips project metadata, workspace links, aliases and the legacy dependency tree. Supports individual SHA-1, SHA-256, SHA-384 and SHA-512 integrity strings. |
| `go.mod` | Single and grouped `require` declarations | Requires a module declaration. Allows ordinary `go` and `toolchain` directives. Comments, including `// indirect`, do not affect rows. Unhandled directives such as `replace` suppress the comparison. |
| `go.sum` | `h1` records for archives and `go.mod` files separately | Matches module, version and record type. A new checksum record can coexist with old versions. Additions and removals stay separate because checksum history does not select a version. |
| [Python requirements and constraints](#python-requirements-and-constraints) | Exact pins and optional inline SHA-256 | Skips markers and ranges. Includes, URLs and global options suppress the comparison. |
| [GitHub Actions](action-declarations.md) | Literal step-level `uses` declarations in simple workflows | Supported tags and commit changes only. The comparison omits raw commit IDs. |
| [Dockerfile and Containerfile](docker-declarations.md) | Literal `FROM` image labels, tag or digest changes and registry changes | Omits the registry and digest values. Image arguments and ambiguous syntax suppress the comparison. |

Identifiers use a restricted ASCII grammar and conservative length, character
diversity and token filters. Scoped npm names are supported. Dotted npm names
are omitted. Go module paths must use a recognized public namespace or a
reserved example domain. Dotted module components require a suffix like `.v3`.
These display restrictions can omit legitimate packages. Version labels are
limited to numeric components, selected prerelease labels, common Go
pseudo-versions and Go's `+incompatible` suffix.

Names remain repository-supplied labels. Treat them as untrusted plain text in
the admin view. Render without Markdown, links or command interpretation and
keep the summary within the repository's access boundary. Syntax filters
cannot establish that a plausible identifier is public. Argus omits raw
source addresses, checksums, installation paths, scripts and parse errors.

### Python requirements and constraints

Argus compares simple exact pins such as `demo_pkg==1.2.3`. It recognizes
`.txt`, `.in` and `.pip` files named for requirements or constraints, variants
such as `requirements-dev.txt` and `constraints.ci.in`, names ending in
`-requirements` or `_requirements` before the extension, and files under a
`requirements` or `constraints` directory. The row uses a generic label, so
`requirements/dev.txt` appears as `requirements.txt`. A constraint records a
version limit and does not imply the package will be installed.

Names match without case differences and with runs of `-`, `_` or `.` treated
as one hyphen. The display filters omit dotted names and repeated separators.
Argus compares literal versions with one to four numeric components and an
optional numbered `a`, `b`, `rc`, `.dev` or `.post` suffix. Each number uses at
most seven digits without extra leading zeros. A pin may include one inline
`--hash=sha256:` followed by 64 hexadecimal digits. Hexadecimal case is
ignored. Only the checksum change flag appears in the summary.

Unpinned names, ranges, extras, markers and unsupported versions can hide an
individual declaration. Argus suppresses its matching row on both sides.
Includes, source options, direct URLs, environment substitutions, line
continuations, encoding declarations, multiple hashes and duplicate normalized
names suppress the whole comparison. Either kind of omission marks the
summary partial.
Physical lines are limited to 8,192 bytes and input names to 256 bytes.
Argus never follows references, evaluates markers or invokes Python or pip.

## Partial summaries and limits

A **partial** summary can contain useful rows. An opaque entry suppresses
its matching declaration on both sides so a hidden value cannot appear as a
removal. Invalid input syntax, duplicate JSON keys at any depth, duplicate Go
records, or exceeded parsing limits suppress the entire file comparison.
Unsupported data outside the fields listed above can go unexamined.

The parser accepts at most 1 MiB of UTF-8 and 8,192 declaration records per
side. JSON has a depth limit of 32 levels below the root, 100,000 values,
2,048 bytes per object key and 65,536 bytes per string value. Go text has
a limit of 8,192 bytes per line. At most 64 distinct rows per comparison
are returned in deterministic order. `total` counts displayable rows before
truncation. Omitted identities do not contribute to `total`.

## Calling the parser

Use `supply.Supported(path)` before reading a repository-relative path.
Pass complete file contents to `supply.Compare(path, before, after)`. Reserve
`nil` for a side confirmed absent. A read failure, unavailable revision or
truncated blob must be marked partial by the caller and skipped. A syntactically
complete prefix can look like a complete file. The parser cannot recover the
expected blob length.

The package operates only on its input bytes with the Go standard library.
It does not consult the filesystem, contact a registry or run package tools.
The synthetic tests and benchmarks run locally.

```sh
go test -race -cover ./internal/supply
go test -run '^$' -bench . -benchmem ./internal/supply
```
