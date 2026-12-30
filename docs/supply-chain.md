# Dependency and build changes

Argus automatically reviews these files when a PR review starts. This
applies to every project, including changes from update bots. No extra
approval is needed. [Permission to start a review](trust-matrix.md) still
depends on the PR and repository.

For example, a PR that only changes a GitHub Actions cache can pass on the
first run. If the change causes an existing test job to skip tests, reviewers
can report that regression. The project's [normal merge rules](review-trust.md#enforcing-a-check-on-github)
decide whether to block.

## What the report shows

Open **Dependencies and builds** on the report. It shows one example file
per category. A file can appear in more than one group.

| Category | Examples |
| --- | --- |
| Dependency manifests and locks | `package.json`, `pnpm-lock.yaml`, `requirements/dev.txt`, `go.mod`, `Cargo.lock` |
| Package registry configuration | `.npmrc`, `pip.conf`, `NuGet.Config` |
| Build and release automation | `.github/workflows/`, `Makefile`, `Dockerfile`, `compose.yaml` |
| Vendored code and submodules | `vendor/`, `third_party/`, Git submodule pointers at any path |

For supported formats, compare [versions](dependency-delta.md), [base images](docker-declarations.md)
and [GitHub Actions references](action-declarations.md). **Partial list**
means some declarations are missing from this table. **Review coverage**
separately shows how much of the change the AI reviewed.

## What the AI checks

Reviewers working on these files compare the old and new behavior. They
trace version changes, build commands and test selection to the code that
uses them. A changed path or version alone is insufficient for a finding.
The AI can miss issues. Argus does not install packages, run the workflow,
verify external publishers or inspect the contents of a submodule.

- **Renames and removals** count on both sides. The [classifier](../internal/policy/supply.go)
  recognizes common names in nested projects. Custom names can go unlabelled.
  A path that cannot be displayed safely stays anonymous.
- **Submodules** are identified from Git mode `160000` on either side.
  Reviewers see the changed pointer. Argus never fetches the external tree.
- **npm scripts** count as build changes when only scripts changed. If
  `scripts.test` only drops references to JavaScript test files deleted in
  the same PR, Argus shows the number of tests removed. It checks both
  versions of the manifest and the files in the diff.
- **Project rules** still apply to the full path list. A review gap on
  its own leaves a neutral check. Confirmed findings at the selected
  threshold and unresolved discussions still block. Strict mode adds
  unconfirmed concerns at that threshold.

## An older check still asks for verification

Choose **Run again** on the current PR. The new review uses the project’s
usual rules. Earlier reports keep their original GitHub results and any
recorded decisions. The upgrade does not spend provider credits rerunning
old PRs automatically.

## Verify locally

The tests use synthetic path lists and temporary Git trees with unavailable external commit IDs.

```sh
go test -race -count=1 ./internal/policy
go test -race -count=1 -run '^TestGitlink' ./internal/changes ./internal/review
go test -run '^$' -bench '^BenchmarkSupplyChain' -benchmem ./internal/policy
```
