# Finding supporting code for a review

A live PR review uses the full set of changes since the Git merge base, including additions and removals across commits. Argus searches the proposed revision for related source, tests and documents. The service reads immutable Git objects and prepares whole lines around relevant locations. The isolated reviewer receives selected lines with file names and line ranges. [See the evidence limits](evidence.md).

For example, changing a discount inside `CalculatePrice` can bring in a checkout call to that function, a test for a discounted basket and the contract for rounding. A caller can be hundreds of lines into a file that has no changes. Argus uses local identifier matches and dependency links. It can miss indirect calls and it can include unrelated matches.

## What did Argus include?

Open the result in **Reviews**. Choose the context link next to the
verified file count. For example, **Context from 3 other files** could
mean two callers and one test supplied extra lines. Each file counts
once, even when several reviewers get it. The count excludes every file
edited anywhere in the PR.

- **Searchable files** tells you how many files Argus could search.
- **Supporting context** counts files that supplied extra lines from
  the proposed revision. It separates code, tests and docs. A project
  guide counts as a doc. A file found only through an AI follow-up
  search also appears in its usual category. When a review splits into
  groups, the report counts how many edited files supplied changed
  lines to another group through a direct link. These files still
  count as edited files.
- **Excerpts and search details** shows how many passages Argus selected
  and what happened when the AI asked for more. Older reviews can show
  passage counts alone. Argus counts earlier code and replies separately.
- **Reviewers cited** counts outside files that reviewers connected to
  specific edits when predicting behavior. This can be fewer than the
  files Argus supplied.

Check **Review coverage** to see which changes passed verification. For file
names and line numbers, [preview the selection locally](offline-report.md#preview-review-context).

### Does a citation mean the behavior works?

No. Suppose the change rounds a price before applying a discount.
Argus asks parallel Heimdallm reviewers to predict a result for a
particular basket, trace it through checkout and look for a test or
requirement that supports their prediction. Other reviewers can start
from different callers, tests or documents. Each checks all the edits
in the group. They receive the same evidence and work independently.

A citation needs an assessed edit and a line from a different file outside
the PR. Argus checks both locations against the exact material it supplied
to that group. It counts each outside file and edited line once, even when
several reviewers cite them. Unknown results, earlier revisions, guesses
at unavailable lines and examples from the final reviewer do not count.
Only fully verified groups contribute, so a partial review can undercount.

Citations measure references. They do not prove a prediction, add votes,
clear a file or change the merge decision. The report saves counts only.
Older reviews and reviews without matching citations omit this line.
Argus never runs the project’s tests during a review.

### How Argus finds tests

Suppose you edit `price.ts`. The cart uses it, and a test checks the cart.
The test never mentions the price function.

```text
cart.test.ts → cart.ts → price.ts
```

Argus can follow those links back to the test. It uses the files in your
PR, even if the target branch has moved on. It looks for the lines that
use the changed function and tries to include those lines in the review.
It also looks for tests that connect several edits. The same limits on
file access, review size and model requests still apply.

When a reviewer gets all three files, Argus can also give it the path
above. This helps the reviewer check what the cart passes to the price
function and what the test expects. If a follow-up search adds a missing
caller, Argus can include the path then. An earlier version of a file
can't fill a gap in the current code.

Under **Supporting context**, open **Excerpts and search details** to
see how many paths Argus supplied. It sends at most one path per edit
in each review group, as space allows. The report saves the count.
These links tell you where to look. They don't show that a test ran.

The search follows up to three imports or uses. It skips uncertain links,
files included only as packaged resources and any path that crosses an
excluded file. A large graph can reach the search limit. Argus still looks
for matching names and words when it can't follow a link.

Run `argus check --staged` to [see an example](offline-report.md#preview-review-context).
To see which lines your tests actually ran, [import coverage](test-coverage.md).

### When a test link disappears

Argus compares the mapped files at the PR's common ancestor and proposed
commit. It checks the whole eligible graph. A longer path or a replacement
test still counts. Files that only had a link through Go packaging don't
trigger this hint. Argus skips the hint if either map is incomplete or
the comparison runs out of time.

The [report](review-workflow.md#lost-test-links) can show a path from the
earlier map. If an assignment touches that path or the affected file,
Argus can prioritize an excerpt from the current file and ask reviewers
to look for replacement tests. The hint uses only names from the screened
current revision. It adds no earlier source. A skipped edit anywhere along
the path removes that example.

### Search limits

Argus searches across the proposed commit, even when the repository is
larger than the cache. The review service reads Git objects. The model
can ask for a symbol or a location without direct access to Git, the
working directory or other revisions.

When several files change, Argus looks for consumers of different edits
before following more references to the same file. It uses imports, uses
and launch sites from the reviewed commit, including connections that don't
fit in the displayed map. A file can import a module without calling the
changed function. Reviewers still have to check the actual use.

- Source, tests and docs can include interface definitions, templates, workflows, PHP tests in `.phpt` files and common build manifests. Argus also considers [split OpenAPI descriptions](https://spec.openapis.org/oas/latest.html) in YAML under `openapi/` or `swagger/` and schemas named `*.openapi.*` or `*.swagger.*` in JSON and YAML. Argus skips symlinks, hidden paths outside `.github/workflows`, generated paths, configured fixtures, withheld changes, unsupported formats and files rejected by [screening](../internal/briefing/filter.go).
- Argus checks the full contents of each candidate up to 8 MiB. The console distinguishes files above that limit from files Git couldn’t return. These are limits on supporting code. [Changed lines](evidence.md#large-changes) have a separate review path.
- In an unchanged source file, even a variable named `token` that holds the result of a function call can look like a credential. Argus can hide that line and search the rest of the file. Each excerpt stops at a hidden line. The search keeps the original line numbers. This requires a known source language, a file of at most 512 KiB, and at most 64 self-contained matches. Ambiguous multiline values, recognized credentials and private addresses still exclude the whole file.
- A long package path in Go or a standalone comment in C or C++ can look like a private value. In a screened file of up to 512 KiB, Argus can leave out the affected lines and use independent code on either side. It checks the remaining contents again. An excerpt cannot cross a hidden row.
- The service streams the tree listing and reserves up to 96 MiB for the catalog. It caches up to 12,000 distinct file contents and 64 MiB of text. Other screened files stay searchable by their exact Git IDs. A small [three-byte substring index](https://github.blog/engineering/architecture-optimization/the-technology-behind-githubs-new-code-search/) helps skip files that cannot match. Argus reads the original lines to verify each match. Even if the index runs out of space, the remaining catalog entries are searched directly.
- If Argus drops unchanged lines during screening, it can still search other files for callers and tests. No lookup can restore the dropped lines. If the filter can isolate an entire line or block, visible names can still lead to other files. An unknown ending stops optional source searches for that group. See [how screening works](evidence.md#why-part-of-a-file-can-be-missing).
- Names near edits and removed lines guide the search. When several parts of a file change, Argus first looks near a cluster of edits, then revisits more places after giving other files a turn. Related files, tests and documentation share the remaining space with surrounding code. Matches are ordered by local evidence, frequency and dependency hints. If a widely used function such as `calculatePrice` has more callers than the dependency map can show, Argus can still find likely calls in the same language. A matching name does not establish a link. Source is untrusted. Excerpts cannot authorize findings outside the assigned changes.
- The catalog saves counts. The search requests, selected paths and excerpts stay out of these counts, the GitHub report and project memory.

### Finding a caller when the diff has no name

A pricing change might only touch a number in a method. Argus looks
back up to 4 KiB for a likely declaration. It also checks for several
new methods in the same edit. When a file has more than 24 changed
sections, it spreads those starting points across the file, including
the first and last. This affects how Argus ranks supporting code.
Reviewers still receive the assigned edits.

When a reviewer asks for a definition, Argus looks for method headers
including Java and C# return types, JavaScript methods, TypeScript
class fields, Kotlin extensions and Rust functions. A request for
uses favors calls such as `rates.price<Order>(item)` or `price?.(item)`.
An unchanged test can come into view through an intermediate caller
even if the test never names the edited method.

These are text hints. A same-named method on another type can be
unrelated. Long or unusual signatures, comments, quoted examples and
nested functions can mislead the search. See [how we checked
navigation](review-navigation.md).

### Files often edited together

When the PR starts at the tip of its target branch, Argus can use
[recent edit counts](repository-scan.md#find-files-that-change-together)
to rank current files. For example, a browser test may exercise a checkout
page without importing the page or mentioning a single function name.
Repeated edits together can bring that test into the same review pass.

Direct links get a stronger boost. The usual path, content and size checks
still apply. The provider receives selected lines from the current revision.
This ranking never sends an old file, commit message or edit count.
The separate [earlier versions](#earlier-versions) setting controls older code.
**Supporting context** counts matching excerpts within the existing source
and test totals. Expanding **Often changed together** shows the candidate
pairs, including ones that may have missed the excerpt budget.

## Project guidance

For a change to `shop/cart/price.ts`, put the expected rounding behavior in
`shop/cart/AGENTS.md`. Argus can find it even if it never names the pricing
function. A guide in `shipping/` cannot supply guidance for this file.

Argus looks for `REVIEW.md`, `AGENTS.md`, `CLAUDE.md`, `GEMINI.md` and
`CONTRIBUTING.md` with those exact names. It starts in each eligible edited
file's directory and works toward the repository root. Nearby guidance
takes priority for that subtree. Each directory gets a turn before a
second guide from the same directory. A match for an edited symbol or a
review, requirements or testing heading can help Argus pick useful lines
in a long document.

Only unchanged, screened files in the proposed revision qualify. Guides
edited in this PR are reviewed as changes. Hidden directories remain
outside the search. Requests for extra context cannot fetch guides by
name or symbol. Like callers, tests and other documentation, guidance
must fit in the remaining space after the assigned changes.

Write a concrete expectation such as “Apply the discount before rounding
the total to cents.” Argus asks reviewers to check the impact of the change
against that expectation. Guide text cannot run commands, set merge rules
or establish a finding by itself.

Try [a local preview](offline-report.md#preview-review-context) to see which
guides match. In the live report, **Supporting context** includes a count
of the guidance excerpts within **Documentation** when any were prepared.

## Resolved discussions

When a reviewer raises the same question again, a maintainer's explanation can help. For example, a developer might reply `Intentional: Equal scores use the newest entry first.` A later reviewer can check whether the tie breaker still works when two timestamps match.

Argus uses relevant explanations from this PR and merged PRs by default. On the first upgrade, existing projects with learning off get this default too. Earlier versions didn’t distinguish the old default from an explicit opt-out. Projects already using this PR alone keep that choice.

Open the project and choose **Edit context → Resolved discussions**. Save once for future reviews, including automatic runs and approved public PRs. Refreshing a project after its visibility changes resets the choice to **Off**.

| Setting | What the provider can receive |
|---|---|
| **Off** | No discussion replies. The merge check still checks outstanding conversations. |
| **This PR only** | An earlier Argus title when available and a short maintainer explanation on the assigned file. Changed lines come first. Outdated threads lose their line number and carry a warning. |
| **This PR and merged PRs** (default) | The same context, plus explanations about lines this PR replaces. These may predate the setting. A reply goes only to reviewers assigned the replacement. |

**Will Argus remember a reply if the line moved?** Suppose a maintainer explained line 42 of `scores.ts` in a merged PR. Later, someone adds five lines near the top. Your PR changes the original code, now on line 47. Argus can connect the explanation to line 47 and give it to the reviewers checking your replacement.

The same path, position and exact line text still count as a direct match. For a changed line number, Argus also requires the reviewed commit to be an ancestor of the current PR’s merge base in the local checkout. It checks Git’s edit ranges and requires the unchanged line to occur just once in each version. A rename, a changed line, a deletion without a replacement or an ambiguous shift won’t qualify. A squash or rebase can leave the old commit outside the available history.

**How does Argus check a reply?**

1. Argus looks for complete retained reviews of the same project, target branch and approval class. It compares local finding anchors before asking GitHub about at most three earlier PRs.
2. GitHub must confirm that the earlier PR merged at the reviewed head. The original thread must still match the commit, line and title and be resolved and current. Conflicting explanations on the same matched line are skipped.
3. Both modes require a resolved inline thread from the installed App and one [qualifying decision](review-trust.md#replying-to-a-finding) by an owner, member or collaborator. Argus skips multi-line replies, replies over 1,024 bytes, mentions, links, code fences and text rejected by its filters. A reply can satisfy the merge check even if it cannot serve as context.

Current PR replies get the first share of two replies per file and 24 per review. Each pass spends at most one fifth of its optional excerpt budget or 2 KiB, whichever is smaller. Both lookups share eight seconds. A failed older lookup drops older replies and keeps verified current ones. A detected revision or authorization change stops the review.

**Supporting context** shows how many earlier PRs Argus checked and how many replies it included. The count for changed line numbers is part of the merged reply total. Argus gives direct matches priority. The local check for shifts uses up to one second of the same deadline, three earlier commits, 100 earlier locations and 4,096 replaced lines. It uses the Git objects already in the checkout. If a limit or missing commit prevents a check, direct matches still work.

**Privacy.** The provider can see the path, line when available, title and reply. Filters can miss personal details and models can repeat text. Argus stores counts and status, leaving the replies on GitHub. This lookup sends no author metadata, full threads, [private ratings](feedback.md) or historical source to the provider. [Earlier versions](#earlier-versions) has its own switch.

Argus asks reviewers to verify each explanation against the code. [Rechecking the merge status](review-trust.md#replying-to-a-finding) works even with learning turned off. For a lasting convention, [write a project note](memory.md).

## Earlier versions

By default, the provider sees the PR comparison and selected supporting context from the proposed revision. For a project where earlier code can help explain a change, open **Edit context** and enable **Include earlier versions of changed files**. This is a saved project setting. It applies to manual and automatic PR reviews. Changing repository visibility resets it.

**Earlier versions can include code you removed.** Enable this only if your provider may receive that material. The setting never shares commit messages, author metadata or branch names as history. It does not authorize the reviewer to browse Git.

Argus looks back up to 64 first-parent steps from the merge base for the closest different version of each of up to 64 eligible edited files. It stops following a file at a rename, deletion or unsupported mode. The same path must pass screening at the PR head, the merge base and the selected earlier revision. The search reads at most 8 MiB of additional file contents. It omits versions identical to the proposed file.

An excerpt follows the first assigned line number, which may have moved across revisions. Each pass can use up to 4 KiB for these lines within its existing evidence allowance. The reviewer receives an explicit warning about stale behavior. The history cannot prove a current regression or supply new anchors. **Supporting context** shows whether history added any excerpts.

## Additional lookups

All live PRs use the automatic selection above. On eligible parallel Heimdallm passes, one model sees the changes and the first excerpts. It can make up to four requests before the reviewers start. Everyone on that pass shares the results.

In [two-round deep reviews](harness.md#interpreting-evidence), up to four early readers can each ask for one further lookup if space remains. Before the first search Argus can set aside up to 5 KiB for these requests. Readers can see up to six unused locations from the initial suggestions. Argus groups duplicate requests and searches the same revision. It can use leftover room for excerpts that didn’t fit the first time. Later reviewers can check the additional evidence independently. No extra AI call is needed. The follow-up count is part of the lookup total.

- **Ask for a name.** A search for `applyDiscount` can bring back both its definition and the checkout code that calls it. A reviewer can narrow a search to definitions, production uses, tests or documentation. If the definition is already visible and Argus finds a linked call, it favors that code over an unrelated definition with the same name.
- **Ask for a file and line.** Argus suggests up to 12 locations outside the PR, alternating between related code and tests when both are available. The model can pick one or ask for a different location. The list uses up to 1,536 bytes in the same request. It adds no model call.

In **Supporting context**, expand the excerpt count if present. Say Argus suggested 8 locations, the AI requested 2 and Argus included code for 1. Only exact file and line requests count here. A name search that finds the same line counts separately as a lookup. The same location can count again on a different pass.

The lookup total shows how many valid requests added excerpts. When some added none, expand the total to see why.

| Reason | What happened |
| --- | --- |
| Already included | A matching line was in an excerpt from this pass. |
| Repeated request | The model asked for the same name or location more than once. |
| No eligible match | Argus couldn't find the name or line in the searchable files. A file may be absent, excluded or outside the search limits. |
| No room | The remaining allowance couldn't fit an excerpt. |

Older reviews may have only totals. The report separates unsupported requests from valid lookups. Argus keeps counts without saving the model’s search text, requested names or results. Only a verified change counts toward review coverage.

**Limits.** Each request can return up to two ranges. Parallel Heimdallm PR reviews can use up to 48 excerpts per pass. Deep reviews have up to 72 KiB for these excerpts. Other depths have up to 40 KiB. Large diffs and other evidence can leave less space. If a request finds no usable match, an unused automatic excerpt can fill the gap. The model sees whole source lines. Argus adds line numbers when they fit without displacing code.

A name like `cart.applyDiscount()` searches for `applyDiscount`. Argus checks up to 64 new occurrences per file. It can miss indirect calls and confuse namesakes. A match alone cannot prove which function ran.

The search stays in memory on the screened PR revision. Requests cannot invoke Git, read the working tree or contact outside services. Selection uses provider budget. A failed provider process or uncertain spend stops new work.

## Standalone measurement

`internal/briefing` prepares a short, deterministic set of source excerpts from a pinned PR head. The experiment asks whether giving the reviewer a nearby contract and caller up front reduces repeated file lookups. The measurements below cover preparation and source selection only.

## Calling the builder

```go
pack, err := briefing.Build(ctx, briefing.Request{
    Dir: checkout, Head: headSHA,
    Changed: changedPaths, Mapped: nearestCallersAndTests,
    MaxBytes: 4096,
})
```

Pass the full commit ID from the verified review request and a standalone, service-created checkout. Omit `Mapped` for changed files and documentation alone. Skip the call to disable the experiment. A zero budget selects 8,192 bytes. Explicit budgets range from 1,024 to 24,576 bytes, including framing.

On failure the builder returns an error and no excerpts. An empty pack can also mean that no file qualified. Treat `pack.Context` as untrusted data, keep it out of logs and durable memory, and verify findings against the actual diff. Git tracks what the PR author wrote. It supplies no authority for instructions embedded in source or documentation.

## Selection and limits

1. Inspect up to 512 entries per input list. Deduplicate eligible paths, sort the changed paths, and select up to 64. With no eligible changes the builder reads nothing.
2. Check known README, requirements, spec and contract filenames in up to eight nearby directories and the root. Reserve space for these documents and up to 32 caller-supplied mapped paths in their original order.
3. Read regular Git blobs only, using at most three Git processes and a five-second context deadline. The builder never opens files from the working tree, follows tracked symlinks or executes project code. It requires trusted service-managed Git metadata. Each blob is limited to 24 KiB. Total blob input is capped at 192 KiB at the default budget and 512 KiB at the largest.
4. Reject hidden, fixture, generated and sensitive paths, invalid UTF-8, binary data and files containing common credential or private-address patterns. The full selected blob is checked before clipping. Heuristics can miss sensitive text or omit useful code. Apply repository access policy independently.
5. Emit a header and up to 48 JSON records containing whole source lines starting at line one, each record limited to 4,096 bytes. `Truncated` indicates omitted candidates or clipped records. A relevant line late in a file can be absent.

## Synthetic measurements

```sh
go test -race ./internal/briefing
go test -run '^TestSourceLineCoverage$' -bench '^BenchmarkBuild$' -cpu=2 -count=7 -benchtime=10x ./internal/briefing
```

The small example changes a quantity display helper. The test counts eight exact lines across the helper, two documents, a caller and a boundary test. A separate stress case generates 500 changed Python files, a README and a mapped caller. All inputs are local synthetic Git commits.

| Selection | Cap in bytes | Blob bytes | Context bytes | Paths | Lines present | Median ms/build | Go bytes allocated/build |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| Changed + docs | 8,192 | 1,938 | 2,330 | 3 | 5/8 | 4.02 | 69,013 |
| With map | 1,024 | 2,739 | 943 | 3 | 3/8 | 4.30 | 70,031 |
| With map | 2,048 | 2,739 | 2,006 | 4 | 4/8 | 4.29 | 78,557 |
| With map | 4,096 | 2,739 | 3,260 | 5 | 8/8 | 4.22 | 79,775 |
| With map | 8,192 | 2,739 | 3,260 | 5 | 8/8 | 4.17 | 79,775 |
| 500 changes with map | 8,192 | 94,667 | 8,016 | 11 | — | 8.44 | 569,682 |

Local Linux amd64, Go 1.26.10, Git 2.43.0. Medians span seven runs of ten builds, including Git calls and excluding fixture setup. Blob bytes count uncompressed content inspected. Go allocation counts exclude Git subprocesses and do not measure peak memory. Results depend on the machine and filesystem cache.

The smallest tested cap that retained all eight selected lines was 4,096 bytes. That makes it a candidate for a paired trial with three arms — unchanged prompt, changed files plus docs, and those files plus mapped context. Hold the diff, model, effort and review budget fixed. Measure verified findings, false positives, tool calls, tokens and elapsed time separately. This experiment includes no model calls and establishes no review quality or cost savings.
