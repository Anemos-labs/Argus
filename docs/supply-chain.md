# Human review of supply-chain changes

Argus flags changes to recognized dependency sources, registries, build automation and imported code for a human decision. The rule applies equally to people and update bots. A passing model review, a companion lockfile or another changed file cannot satisfy it.

Complete the [verification checklist](verification-checklist.md) for the specific revision. Use the **full diff for the current revision**. Each category shows one example path when available. Check every relevant file in that category, including deleted files and the original locations of renamed files.

| Review category | Examples of matched paths | What to verify |
| --- | --- | --- |
| Dependency manifests and locks | `package.json`, `pnpm-lock.yaml`, `requirements/dev.txt`, `uv.lock`, `go.mod`, `go.sum`, `Cargo.lock`, `pom.xml`, `build.gradle.kts`, `*.csproj`, `Gemfile.lock`, `composer.lock`, `Package.resolved`, `Chart.lock` | Check intended versions and transitive changes. Compare the publisher and artifact checksums with an independent upstream record. |
| Package registry configuration | `.npmrc`, `.yarnrc.yml`, `pip.conf`, `.cargo/config.toml`, `NuGet.Config`, `.m2/settings.xml`, `.docker/config.json` | Compare the destination, mirrors and package scopes with the project's approved registry list. |
| Build and release automation | `.github/workflows/`, `.github/actions/`, `action.yml`, `.gitlab-ci.yml`, `Makefile`, `Dockerfile.release`, `compose.yaml`, `*.tf`, `deploy/*.sh` | Confirm the action publisher, tool revision, image digest and release provenance against the intended source. Check the effect on the build and deployment steps. |
| Vendored code and submodules | Any changed Git submodule pointer, `.gitmodules`, `submodules/`, `vendor/`, `third_party/`, `node_modules/`, `.yarn/patches/` | Compare the imported tree or pinned revision with the intended upstream release. Account for any local patches. |

A changed `.github/actions/report/package.json` can trigger both a dependency check and an automation check. A change to `go.sum` still requires review when `go.mod` changes with it.

## Submodules at custom paths

Argus checks Git tree mode `160000` on **both sides** of each change. This mode identifies a gitlink, the parent repository's pointer to an external commit. For example, a new revision at `runtime/engine` requires verification even when `.gitmodules` is unchanged or absent. The check covers additions, updates, removals, both paths of a move and replacements between a pointer and a regular file.

**External code remains unexamined.** The Git reader labels the pointer and records the old and new IDs where present in the bounded diff excerpt. Detection uses the two verified commit trees, without fetching a submodule or interpreting `.gitmodules` as configuration. Pointers supply no source lines, project-rule evidence or mapped external code. A regular file on the other side of a replacement receives the usual text checks.

Compare each changed pointer with an independently trusted upstream revision and review the corresponding upstream changes. A completed review still requires a separate human decision in Argus. Only a manual rerun tied to the same project, pull request, head, base, target branch and review restrictions can use that decision. With the GitHub check enabled, it cannot pass while verification is pending. Argus shows the warning even with the check disabled. An optional [GitHub report](review-trust.md#github-reports-for-restricted-reviews) can show the pending count. Posting a report leaves verification pending. Human verification cannot override incomplete coverage from unsupported file types, binary data or omitted paths.

The Git reader retains changed paths of at most 1,024 bytes each within the metadata budget. When it detects a pointer outside those limits or at an unsafe path, it keeps the manual warning and omits that path. If the raw tree diff exceeds 2 MiB, Argus cannot classify it reliably and blocks the incomplete review.

## Script changes and coverage

A supported `package.json` edit can change a test command without changing any dependencies. Argus compares both Git blobs, validates the script maps and requires every other field to be unchanged. Script-only edits normally require a build automation check. Missing, malformed or ambiguous snapshots keep the dependency warning. Other changed manifests and directory rules still apply independently. A parser returning zero version changes does not settle any of these decisions.

Argus reports a test coverage change when the only edit to a manifest removes references to deleted JavaScript test files from `scripts.test`. Both commands must use `node --test` with the same optional `--test-concurrency=N` flag and explicit filenames. At least one filename must remain, in the original order. Argus checks each removed path relative to the package directory against regular file deletions in the same Git comparison. It does not run either command.

If a named test still exists, a hook is present, a command or flag changes, or the inventory is incomplete, the manual check stays in place. Project rules and checks for other files apply independently. No operator approval is recorded for a coverage note.

A run can finish all model passes and still have partial coverage. The coverage details name omitted paths where available. See [supply-chain evidence](review-trust.md#supply-chain-evidence) for the separate operator checklist.

## Matching and display

[`policy.SupplyChain`](../internal/policy/supply.go) accepts repository-relative file paths. [Review admission](../internal/review/admission.go) uses `policy.SupplyChainWithGitlinks` with the full path list and the subset marked by [the Git reader](../internal/changes/changes.go). The caller supplies additions, edits, removals and **both** names of a move. An incomplete diff needs separate handling by the caller. The classifier cannot infer missing paths.

- Match names and directory components case-insensitively, including nested projects. The classifier uses specific filename conventions and directory contexts. Arbitrary `.json`, `.yaml` and `.lock` files alone do not trigger a check.
- Return one result per category in the order shown. The example is the first original path in bytewise order. Its display preserves case and clips the middle of paths longer than 512 UTF-8 bytes. Results are plain text. Escape them for their rendering context.
- Prepend one additional manual check for invalid input. This includes non-relative paths, empty or dot components, Windows drive prefixes, backslashes, leading or trailing component spaces, invalid UTF-8, nonprinting characters and paths over 4,096 bytes. Invalid input bytes are omitted from the report.
- The classifier reads only path strings. It opens no files, runs no commands and makes no network requests. It keeps at most five results and uses bounded working storage. Processing time scales linearly with the number of paths and their total size.

## Limits

A match is a request for verification. It establishes nothing about the contents, correctness or trustworthiness of a package. An example or fixture using a conventional filename can produce a check. Custom filenames, dependency declarations embedded in ordinary source and build tools referenced indirectly may be outside the recognized conventions.

Callers that have only path strings can recognize conventional locations. They need Git mode metadata for custom submodule pointers. Use [project rules](../internal/policy/README.md) to cover other project-specific inputs.

## Verify locally

The tests use synthetic path lists and temporary Git trees with unavailable external commit IDs.

```sh
go test -race -count=1 ./internal/policy
go test -race -count=1 -run '^TestGitlink' ./internal/changes ./internal/review
go test -run '^$' -bench '^BenchmarkSupplyChain' -benchmem ./internal/policy
```
