# Human review of supply-chain changes

Argus flags changes to recognized dependency sources, registries, build automation and imported code for a human decision. The rule applies equally to people and update bots. A passing model review, a companion lockfile or another changed file cannot satisfy it.

Use the **full diff for the current revision**. Each category shows one example path. Check every relevant file in that category, including deleted files and the original locations of renamed files.

| Review category | Examples of matched paths | What to verify |
| --- | --- | --- |
| Dependency manifests and locks | `package.json`, `pnpm-lock.yaml`, `requirements/dev.txt`, `uv.lock`, `go.mod`, `go.sum`, `Cargo.lock`, `pom.xml`, `build.gradle.kts`, `*.csproj`, `Gemfile.lock`, `composer.lock`, `Package.resolved`, `Chart.lock` | Check intended versions and transitive changes. Compare the publisher and artifact checksums with an independent upstream record. |
| Package registry configuration | `.npmrc`, `.yarnrc.yml`, `pip.conf`, `.cargo/config.toml`, `NuGet.Config`, `.m2/settings.xml`, `.docker/config.json` | Compare the destination, mirrors and package scopes with the project's approved registry list. |
| Build and release automation | `.github/workflows/`, `.github/actions/`, `action.yml`, `.gitlab-ci.yml`, `Makefile`, `Dockerfile.release`, `compose.yaml`, `*.tf`, `deploy/*.sh` | Confirm the action publisher, tool revision, image digest and release provenance against the intended source. Check the effect on the build and deployment steps. |
| Vendored code and submodules | `.gitmodules`, `submodules/`, `vendor/`, `third_party/`, `node_modules/`, `.yarn/patches/` | Compare the imported tree or pinned revision with the intended upstream release. Account for any local patches. |

A changed `.github/actions/report/package.json` can trigger both a dependency check and an automation check. A change to `go.sum` still requires review when `go.mod` changes with it.

## Matching and display

[`policy.SupplyChain`](../internal/policy/supply.go) accepts a list of repository-relative file paths. The caller supplies additions, edits, removals and **both** names of a move. An incomplete diff needs separate handling by the caller. The classifier cannot infer missing paths.

- Match names and directory components case-insensitively, including nested projects. The classifier uses specific filename conventions and directory contexts. Arbitrary `.json`, `.yaml` and `.lock` files alone do not trigger a check.
- Return one result per category in the order shown. The example is the first original path in bytewise order. Its display preserves case and clips the middle of paths longer than 512 UTF-8 bytes. Results are plain text. Escape them for their rendering context.
- Prepend one additional manual check for invalid input. This includes non-relative paths, empty or dot components, Windows drive prefixes, backslashes, leading or trailing component spaces, invalid UTF-8, nonprinting characters and paths over 4,096 bytes. Invalid input bytes are omitted from the report.
- The classifier reads only path strings. It opens no files, runs no commands and makes no network requests. It keeps at most five results and uses bounded working storage. Processing time scales linearly with the number of paths and their total size.

## Limits

A match is a request for verification. It establishes nothing about the contents, correctness or trustworthiness of a package. An example or fixture using a conventional filename can produce a check. Custom filenames, dependency declarations embedded in ordinary source and build tools referenced indirectly may be outside the recognized conventions.

A path alone does not identify a Git submodule pointer. A revision change at a custom submodule location can fall outside the built-in rules when `.gitmodules` stays unchanged. Use [project rules](../internal/policy/README.md) to require review of those locations and any other project-specific paths.

## Verify locally

The tests and benchmarks use synthetic path lists.

```sh
go test -race -count=1 ./internal/policy
go test -run '^$' -bench '^BenchmarkSupplyChain' -benchmem ./internal/policy
```
