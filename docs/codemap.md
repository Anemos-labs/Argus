# Repository maps

A map helps a reviewer follow a changed file into the rest of the project. Each arrow points **from a consumer to its dependency**. For example, if a handler imports a service that calls a changed library, both the handler and service are possible callers. The reviewer still needs to check the source and confirm how the PR changes behavior.

For a project-wide view, open [Repository scan](repository-scan.md). Select files to find tests and callers before editing, or explore circular imports and identical files.

## How a review uses a map

1. The service supplies a standalone Git clone, an installation and repository identity, and the full commit ID of the trusted base. A baseline scan omits the PR head.
2. On the first scan, the indexer reads the base tree and parses supported blobs in batches. It records paths, blob IDs, imports, Go embed patterns, symbols and limits encountered. It stores resolved links as compact path indices. The snapshot omits source bodies and comment text.
3. The indexer reuses the snapshot for the same base. If the base moved, it reuses matching blobs parsed with the same reader, drops removed paths and resolves references against the new tree. After a parser update, the previous map stays searchable until the next verified build refreshes it. Automatic maintenance can request this refresh even if the branch has not moved.
4. For a PR, the indexer overlays changed records in memory. With a supplied merge base, it computes the PR path set from the fork point to the head, then applies those changes to the current target branch. This retains current consumers without treating unrelated target-branch changes as PR edits. Without a fork point it compares the base and head directly.
5. The report combines links from the trusted baseline and the candidate overlay. This keeps evidence for deleted files, moved paths and newly resolved imports. PR metadata never replaces the saved baseline. Later baseline scans can index merged changes from their trusted commit.

The overlay is a path-level approximation. It does not attempt a three-way content merge or predict how a conflict will be resolved.

## Daily checks

In **Projects → Edit settings**, turn on **Check the code map daily** for
an enabled private project with live GitHub access. The service uses its
read-only installation grant. You can leave PR review on Manual and close
the dashboard. An emergency model pause also leaves these checks available.

The first check is due immediately. The service confirms the repository ID,
private non-fork status, default branch and current commit. If the saved
index matches that commit and project evidence is current, it records a
successful check without cloning the repository or adding a run. The
integrity check covers the saved checksum, scope, paths and links. A
known partial index remains labeled as partial even on an unchanged branch.

A new commit, missing or damaged index, pending claim or [overdue
proof](memory.md) can start a map job. It pins the observed head and
rechecks project access before fetching, after checkout and before
validating memory. The job never calls a model. The **Last success**
time includes checks that required no work. **Updated** on the map refers
to the last saved scan. Neither time extends a note's human confirmation.

| Event | Earliest follow-up |
| --- | --- |
| Successful check or user-canceled scan | 24 hours |
| New or reconfirmed project note | Usually five minutes, subject to ongoing work and error delays |
| Project busy | Five minutes |
| GitHub, validation or storage failure | 15 minutes, doubling up to six hours |
| Interrupted queued job | Its saved one-hour recovery deadline |

One maintenance operation runs at a time, with at least 30 seconds between
probe starts. Busy workers and pending PRs can delay a check. A change to
the default branch name or visibility requires rechecking the registration
in Projects. Automatic checks cannot prove the meaning of a note, recover
intermediate branch states or certify complete map coverage.

## Reading the results

| Field | Meaning |
| --- | --- |
| `files`, `edges`, `languages` | Counts on the trusted base, including supported module and compiler configuration files |
| `parsed`, `reused` | Newly parsed and reused records on the base |
| `head_parsed` | Additional records parsed for the temporary overlay |
| `changed` | Changed paths in the PR diff, including unsupported files and both sides of a rename |
| `impacted` | Distinct other files reachable within three reverse hops of any changed path |
| `changed_paths`, `impacted_paths` | Samples of the two sets, with nearby callers prioritized |
| `paths`, `links` | A baseline sample or a PR-focused neighborhood with dependencies and callers |
| `test_paths` | Up to 24 suggested test sources, with changed tests first and nearest callers next |
| `patterns` | When available, [recent edits](repository-scan.md#find-files-that-change-together) on the target branch. Counts stay separate from dependency routes. |
| `skipped`, `partial` | Inputs omitted for safety or resource limits, or incomplete parsing or resolution |
| `truncated` | Coverage, traversal or display limits omitted information |

For review context, the indexer follows narrow chains beyond the counted neighborhood. It keeps the direction fixed to avoid collecting unrelated dependencies of a caller. It stops at more than two choices, limits branching chains to 12 hops and allows a single-successor chain to use the remaining budget of 40 extra links. These hints do not change the three-hop impact count. The prompt contains bounded, JSON-escaped records and explicitly labels repository paths as untrusted data.

Test selection runs on the full three-hop caller set before display limits are applied. Candidates include C# test name patterns, Java test annotations and conventional test names, Rust test attributes and Cargo integration tests, Go test files, Python test modules and JavaScript or TypeScript spec files. Deleted paths and declaration-only files are excluded. The resulting `candidate_test` records in the review context are suggestions. Mapping never runs tests.

A baseline path search accepts an exact path or a case-insensitive substring. The exact path wins, then results are alphabetical. Select a matching path to see its direct consumers and dependencies. Search requires the expected base ID and matching project scope. It validates the saved snapshot and reads the compact search index without decoding file-level symbols or resolving imports again. Search returns an unavailable result if the map is missing, corrupt or stale. A missing search result can also mean the file falls outside parser coverage.

## Trace a path in the current baseline

In **Code map**, select a project, search the full index for a file and open **Multi-hop explorer**. Choose **Callers** to see consumers or **Dependencies** to follow imports. Set a limit from one to six hops and select **Trace paths**. Leave the target blank to browse by distance. An exact, case-sensitive target path asks for one shortest recorded route. Each link retains its source-to-dependency direction, even when reading a chain of callers in reverse.

The authenticated API looks up an existing map by installation, repository and the displayed base commit. It reads no working files and sends no model requests. Refresh if that revision is no longer current. The explorer samples up to 80 paths and 160 links while preserving the selected route. Total counts refer to the requested depth before sampling. A partial index, a depth limit or dynamic loading can hide real relationships. An absent route does not prove that two components are independent.

Use [the map retrieval experiment](map-proof.md) for cache performance and [the fixed-budget comparison](map-budget.md) for the optional compact map in benchmark configurations G and H.

## Coverage and limits

| Source | Local relationships |
| --- | --- |
| Go | Package names, imports, aliases, initializers, method calls, fields, function results and [embedded files](https://pkg.go.dev/embed) |
| TypeScript and JavaScript | Relative imports, re-exports, literal dynamic imports, CommonJS requires, [Node.js script launches](#nodejs-script-launches), index files, nested package entry points, and local `baseUrl` and `paths` rules in the nearest compiler configuration |
| HTML | Local scripts, linked stylesheets, relative imports in inline modules and stylesheet imports in style blocks |
| CSS | Local [`@import` rules](https://developer.mozilla.org/en-US/docs/Web/CSS/Reference/At-rules/@import) before style declarations, including quoted and `url()` forms |
| [Vue](https://vuejs.org/api/sfc-spec.html) and [Svelte](https://svelte.dev/docs/svelte/svelte-files) | Script imports and CSS imports in single-file components, plus explicit relative Vue `src` paths for script, style and template blocks |
| Python | Absolute and relative imports, package initializers, multiline members and common `src` layouts |
| [C#](codemap-dotnet.md) | Local project ownership, literal project references, type resolution and conventional test names |
| Java | Top-level classes, records, enums and interfaces, same-package types, qualified references, nested and static imports, and referenced names in wildcard imports |
| Rust | Conventional module files, `mod` declarations, grouped and aliased `use` trees, qualified calls, `crate`, `self`, `super` and explicit local Cargo dependencies |

**How Argus finds a Go test.** Say you edit `Save` in `save.go`.
A test calls `store := openStore()` and then `store.Save()`. Argus can
read the return type in `openStore` and link the test directly to
`save.go`. It checks the type that owns the method. Another type with
a method named `Save` does not get that link.

Argus follows local variables, pointers, typed parameters, closures,
assertions, fields and results. It can follow an item in a slice, array
or map and members of a single embedded type. It uses the [Go scope
rules](https://go.dev/ref/spec#Declarations_and_scope) to tell when a
new variable hides an older one. It follows up to eight steps and
records the first eight result positions. Interface calls, multiple
embedded types and generic type arguments can leave gaps.

Go imports use the caller's nearest module first. If a package is
missing from that module, Argus leaves the link unresolved. A field or
return type uses the imports in the file that declares it. Argus only
follows these qualified types within that module.

**Possible Go links** appear when several packages match an import or
several files define the same name, as with separate Linux and Windows
implementations. Argus maps the repository without choosing a target
machine. The code map labels each possible link `candidate`. A reviewer
can explore those files. The [local test plan](local-tests.md#choose-tests-to-run-first)
and repository scan leave those links out of test routes.

An `embeds` link follows a `//go:embed` pattern from a package variable to a supported file in the same module. Directories, wildcards, quoted names and `all:` are supported. Embedding can connect a test to a web page. It does not count as an import loop or show which assets a test actually opens.

The scan marks a file `testViaEmbed` when removing all embedding links
would disconnect it from every mapped test. Even a longer path without
embedding prevents this label. The nearest distance still uses all links.
The [local test plan](local-tests.md#choose-tests-to-run-first) lists
matching targets in `testPlan.viaEmbed`.

JavaScript and TypeScript readers recognize regular expression literals at common expression boundaries. A quote, comment marker or import-like text inside a pattern does not create a dependency. Duplicate workspace names limit coverage only when a bare import actually needs the ambiguous name.

Use explicit extensions for `.vue`, `.svelte`, `.css` and HTML files. Browser links require matching local paths. The reader drops query strings and fragments, skips remote and site-root URLs, and leaves out HTML pages’ links when a [base URL](https://developer.mozilla.org/en-US/docs/Web/HTML/Reference/Elements/base) could change their target. It does not evaluate templates, preprocessors, import maps or bundler configuration.

Java resolution prefers the consumer’s own source project. Production sources cannot resolve to test classes. An explicit import can cross projects when its qualified target is unique. Ambiguous definitions are withheld and flagged. The Java reader does not evaluate Maven or Gradle build settings.

Rust resolution follows conventional `src/lib.rs`, `src/main.rs` and module paths. A cross-package import needs a local Cargo path, including aliases and workspace-inherited path dependencies. Development dependencies are available to test sources. The reader supports common literal TOML forms. It skips custom module paths, macro expansion, feature evaluation, conditional package selection and generated bindings. A matching crate name elsewhere in the repository alone cannot establish a dependency.

These are static navigation hints. They can miss generated code, build-tag choices, interface dispatch, shadowed names, computed imports, unusual source roots, package-manager aliases, inherited compiler configuration and runtime wiring. The indexer never installs dependencies or executes project code. Unsupported file types can still appear as changed paths.

| Resource | Bound |
| --- | --- |
| Base tree | Argus streams the full listing with [`git ls-tree`](https://git-scm.com/docs/git-ls-tree), retaining a limited selection of source files for the map |
| Changed paths for the dependency map | 150,000 entries or 32 MiB of Git metadata |
| Individual source | 384 KiB, UTF-8 text with no NUL bytes |
| Base or overlay | 12,000 records, 64 MiB of source and 500,000 parsed facts |
| Dependency graph | 100,000 links, at most 192 dependencies per file |
| Go embed resolution | 100,000 candidate path checks per graph, narrowed by each pattern’s literal prefix |
| Language resolution | 65,536 lexical tokens per script, C#, Java or Rust source, 1,536 facts per file, 32 nested Rust path or import levels |
| Report | 80 entries per path sample, 160 links |
| Search | 320-byte query, 24 matching paths, 64 incoming and 64 outgoing links |

Symlinks and submodules are never traversed. The indexer skips source under `.git`, `.sleipnir`, `.venv`, `__pycache__`, `node_modules` and `vendor`. Unsafe or overlong names are omitted. A hard Git metadata limit returns an error instead of using a stale tree. Other coverage limits set the report flags.

### Node.js script launches

Some tests start a program in a separate process. In the [code map](#trace-a-path-in-the-current-baseline), **launches** means Argus found a call to start that exact local script. You can follow it to the modules the script imports. A launch can suggest a test without creating an import loop or a missing-import warning.

```js
const { spawnSync } = require('node:child_process')
const result = spawnSync(process.execPath, ['suites.mjs', '--list'], { cwd: __dirname })
```

Here `suites.mjs` is next to the calling file. Without `cwd`, [Node uses the process working directory](https://nodejs.org/api/child_process.html#child_processspawncommand-args-options). Argus skips that relative path because the directory can change between runs.

- Argus recognizes direct imports from `child_process` and `worker_threads`, including `node:` names, simple aliases and CommonJS bindings. It follows `spawn`, `spawnSync`, `execFile` and `execFileSync` with `process.execPath`, plus `fork` and [`new Worker`](https://nodejs.org/api/worker_threads.html#new-workerfilename-options).
- A script needs a known location. Examples include a literal with `cwd: __dirname` or `cwd: import.meta.dirname`, a path joined to either directory, or `new URL('./worker.mjs', import.meta.url)` for a worker or fork. The file and extension must match exactly. Argus skips shell commands, flags before the script, computed arguments and ambiguous bindings.
- During a review, an existing test link can help center a short excerpt on the launch. The saved map keeps a relative filename and byte position for that call. It does not save the argument list or environment. Argus never starts the script.

## Storage and isolation

Keep the cache on service-owned storage outside checkouts and agent mounts. The service must supply an authorized installation and immutable GitHub repository ID. When a repository ID is unavailable the fallback key uses the installation and lowercased owner and repository name. A rename retains the map only when the stable identity is available.

Each scope has a single versioned snapshot containing both the lookup index and the validated base metadata. The first scan after a format upgrade rebuilds the old snapshot. A project removal unlinks only the selected scope’s regular file. It rejects symlinks and waits for active writers in the same process. The service must keep new project work paused during removal. Updates use a private temporary file and atomic replacement. A checksum detects damaged data, and the next analysis rebuilds missing or incompatible snapshots. Concurrent requests can finish in either order. Each request verifies its own base and rechecks any reused records against the current tree when the ID differs. A forced rebuild bypasses reuse. Snapshots contain private source metadata, so keep them out of logs and public artifacts.

### What survives a map refresh

[Compare scans](repository-scan.md#compare-scans) uses both graphs while
Argus replaces the trusted base. It retains one optional summary with
the earlier commit, totals and differences keyed to current file numbers.
It keeps neither the earlier graph nor former names for this feature.
Both graphs use the same path filters. A settings tag binds them to one
default branch, visibility and fixture configuration. A separate check
binds the file numbers to the current list of eligible paths.

An earlier map without a tag needs a verified build before it can serve
as a starting point. A forced rebuild starts over. Argus skips the comparison
near a review deadline, limits the extra graph work to half a second and
drops the optional summary first if storage is tight. This feature adds no
checkout, provider request or merge rule.

## Reproduce the tests

Run these commands from the repository root with Go and Git installed.

```sh
go test -race ./internal/codemap
go test ./internal/codemap -run '^TestMixedLanguageRetrieval$' -v
go test ./internal/codemap -run '^$' -bench '^Benchmark(Analyze|MixedMap)$' -benchmem -benchtime=1s -count=3
```

`BenchmarkAnalyze` creates a 1,501-file synthetic Go, TypeScript and Python project and changes one Go file on a topic branch. It compares full rebuilding, reading a matching disk snapshot and alternating two target tips that differ by one unrelated file. Each iteration checks the same impacted caller count and the expected number of parsed and reused files. Timing covers local Git reads, metadata processing, snapshot writes when required and impact analysis. It excludes network transfer, model inference and GitHub posting.

`TestMixedLanguageRetrieval` generates eight Java and Rust project pairs with identical filenames and distinct package identities. Each case changes one Java type and one Rust function, asserts the exact set of eight callers and four test files, excludes unrelated modules and compares rebuilt and warm prompts byte for byte.

`BenchmarkMixedMap` scales that layout to 128 pairs and 1,792 files. It measures a full rebuild, a warm review of two changed files, and a single path lookup. The checks use synthetic relationships with known expectations. Real repositories may use unsupported build conventions and runtime wiring, so these measurements describe the fixtures only.
