# Pull request change rules

Rules describe which files must change together and which edits need a human
review. An example project might have these rules.

| Rule name | When | Require | Effect |
|---|---|---|---|
| Service tests | `service/**/*.go` | `tests/**/*_test.go` | A Go service change needs a test change in the same PR. |
| Migration notes | `db/migrations/**` | `docs/releases/**` | A migration change needs a release note. |
| Workflow review | `.github/workflows/**` | *(empty)* | Every workflow change needs manual review. |

A match only establishes that a path changed. It cannot show that the test
covers the change or that a reviewer has approved it. Rules never open files or
execute commands.

## Matching

- Patterns match complete, case-sensitive paths from the repository root.
  `*.go` matches `main.go`. Use `**/*.go` to include nested files too.
- `*` matches zero or more characters within a component. `?` matches one
  character. Character classes such as `[abc]`, `[0-9]` and `[^a]` use Go's
  `path.Match` syntax.
- A whole `**` component matches zero or more path components. For example,
  `src/**/name` matches both `src/name` and `src/a/b/name`. Dotfiles count.
- Use forward slashes. Absolute paths, empty components, `.`, `..`, backslashes
  and embedded double stars such as `file**.go` are invalid. The matcher
  performs no shell, variable or brace expansion.
- A policy allows up to 16 rules. Names are unique ignoring case and contain
  1–80 Unicode characters. Each pattern has a 256-byte UTF-8 limit. Names and
  patterns reject control and formatting characters and surrounding whitespace.
  An empty `require` is reserved for manual review.

## Evidence and results

`EvaluateWithEvidence(rules, changed, evidence)` treats every path in `changed`
as a possible trigger. Only paths present in **both** lists can satisfy a
requirement. Supply removed paths and both names of a move in `changed`. For
the reviewer's Git diff, include only paths with actual added or edited text
in `evidence`. A removed test, a permission-only change and moving identical
content cannot establish that a test changed. `Evaluate(rules, changed)` is
the shorthand for a list whose members are all eligible evidence.

One pair of distinct trigger and evidence paths satisfies the rule for the
whole PR. One changed test may cover multiple source files. A single file
matching both globs cannot satisfy its own requirement, even if its path
appears twice. File identity here is the exact repository-relative path.

Rules run independently, in configuration order. Each unsatisfied rule emits
one plain-text failure with `name`, `path` and `reason`. The path is the first
trigger in bytewise lexical order, independent of input ordering. Display paths
replace control characters and are clipped to 512 UTF-8 bytes. Invalid policy
configuration or malformed changed paths, including paths longer than 4096
bytes, produce a review warning instead of a passing result. With no configured
rules the result is an empty list.

## Local verification

```sh
go test -race ./internal/policy
go test -bench=BenchmarkEvaluate -benchmem ./internal/policy
```
