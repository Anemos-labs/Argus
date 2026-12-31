# How Argus reads a pull request

Every PR reviewer receives evidence in a fresh, empty workspace. The same source boundary applies to automatic, command and manual reviews. [Approval and posting](review-trust.md#restricted-reviews) depend on the PR’s origin. Public PRs, forks, bots and unverified authors require the packaged file-only worker and a single manual approval for the revision. An incomplete Git inventory stops model work. Argus never retries with checkout access.

**The selected provider still receives source text.** The organization must permit sending the changed text and selected excerpts to that provider. The credential-pattern filter can miss sensitive material or reject harmless assignments. Filesystem isolation cannot determine whether every source string may be shared.

## What reaches a reviewer

By default, the provider can receive short maintainer explanations and Argus titles from [resolved discussions](briefing.md#resolved-discussions) on this PR. Argus can also include replies from merged PRs about the lines being replaced. In **Edit context**, choose **This PR only** or **Off** to restrict replies. A change in repository visibility resets this setting to **Off**.

The service fetches the selected Git objects without materializing the pull request tree. It checks the repository against the requested HEAD and reads the comparison from immutable Git objects at the merge base and HEAD. It prepares these inputs in memory before starting the reviewer.

PR reviews fetch the history reachable from the default branch, base and
PR head. The disposable checkout skips [reflogs](https://git-scm.com/docs/git-reflog)
for its own temporary references. This avoids looking up a local committer
identity while updating those references. The commit history, the project's
[earlier code setting](briefing.md) and your own Git configuration stay unchanged.

| Input | Limit | Handling |
| --- | --- | --- |
| Numbered change | 24,000 bytes per pass. A complete single-file deletion or a change with an indivisible line can borrow up to 8 KiB from optional context | Full coverage requires every changed line. The formatter normally includes up to two surrounding lines. |
| Dependency map and eligible notes | 3 KiB of map hints, 12 KiB combined | Argus reserves space for verified notes first. Optional path and edge hints come from the typed map for this HEAD. The target tip can be newer than the merge base. |
| Source excerpts | Parallel Heimdallm reviews allow up to 72 KiB at deep depth and 40 KiB at other depths. Other reviews allow up to 24 KiB | Up to 48 records, each at most 4 KiB. The extra room is for the proposed revision. It does not increase the allowance for discussions or [earlier code](briefing.md#earlier-versions). Each record includes a path and inclusive line range. |
| Combined evidence | 80 KiB for deep parallel reviews, 48 KiB otherwise | Includes revision IDs and explanatory text. |
| Each prompt built by Argus | 124 KiB for deep parallel reviews, 96 KiB otherwise | Includes instructions, evidence and any proposed observations sent for independent checking. |

### Why part of a file can be missing

Open **View gaps** in the console. Start with the reason for the gap.
A privacy warning means Git supplied the text. A variable name or a
sample value can trigger the same rule as a real credential.

| What happened | What reviewers can check |
| --- | --- |
| Git couldn’t return a file | Other files. Fetching the missing revision may help. |
| Only nearby, unchanged text triggered the filter | All edits, with the surrounding text removed. The file can still get full coverage. |
| The value fits on a single line in supported source | Other edits in the file. The entire line is hidden, including any comment. |
| Argus found both ends of a larger block | Edits before and after that block. The location points to the start of the hidden block. |
| The value might continue onto another line | Sometimes the beginning of a new file. A modified file may start halfway through a value. |
| The path or file type prevents partial review, another check failed, or no usable additions remain | Other files. Inspect the complete diff locally. Repeating the same review won’t restore that text. |

For example, a new guide can contain a setup command that looks like
it sets a password. Argus can hide the fenced code example and still
review the installation steps below it. The review shows `[hidden]`
where text was removed. Reviewers cannot cite those lines.

Block detection requires a complete new file of at most 16,384 lines
and 512 KiB of numbered source text before redaction. It recognizes
plain triple-backtick examples in Markdown, Go declarations and some
TypeScript functions and tests. In TypeScript, a slash that could start
a regular expression prevents this recovery. Simple C# parameter
defaults can qualify for single-line hiding after checking the syntax
of both file versions. Recognizable provider keys still stop a file.
Test files have the same checks as application code.

For binary files, Argus uses the name to suggest a next step. It doesn’t
send the file contents to reviewers. Retrying skips the same content.

- **Image or PDF.** Open **Files changed**. GitHub can [compare common
  image formats and display PDFs](https://docs.github.com/en/repositories/working-with-files/using-files/working-with-non-code-files).
  Check the crop, colors or page layout. Some files have no preview.
- **Desktop metadata.** Check whether macOS folder settings or Windows
  thumbnail caches belong in the PR.

A name never earns review credit. The report gives general guidance when
the PR also has gaps for other reasons.

When every hidden line or block has a known end, reviewers can use visible names to look for callers and tests in other screened files. Argus leaves out the affected file, dependency hints, earlier code and discussion history for that pass. If Argus can’t tell where a value ends, the whole group skips optional source searches.

A hidden edit always leaves a gap. **Reviewed in part** means every remaining assignment for the file passed. Check [the affected lines](review-trust.md#what-to-do-when-the-privacy-filter-withholds-a-file) locally. Only counts for these gaps go to GitHub.

### How Argus suggests a test

For [compatibility suggestions](local-tests.md#what-to-test), Argus uses
the two versions already in memory for the diff. It compares supported
declarations in modified text files up to 256 KiB per side. It stops
starting comparisons after one second of analysis. This optional step
doesn’t limit which files can be reviewed. Both complete versions must
pass the text filter. A suggestion must point to an admitted edit in
the proposed code. Only a fully verified file can supply a PR suggestion.
The saved suggestion contains the two revision IDs, a category and
counts. A suggested test has no votes and cannot affect the merge rule.

### Which edits go together

Each pass gives reviewers one set of numbered changes to check. Argus starts with application code, then tests and supporting files. Parallel passes also reserve room for reviewers to list the paths they checked.

1. Argus tries to put edits with the same search restrictions together. This can add **at most one initial pass** and the associated provider calls. A group follows the restrictions of its most limited file. A large deletion can also use any remaining space to show callers that still refer to the deleted file.
2. Argus considers up to 512 direct imports, references and embedded resources between edited files in the proposed code map. It can move or swap whole edits when that keeps more links in the same pass. This step adds no passes. It leaves screened groups, split files, deletions and submodule pointers in place.
3. If the original plan already exceeds the Astra pass limit, Argus keeps the original order and assignments. Any new plan must fit the approved limit. All passes share the existing time and spending limits.

These links are static hints. Dynamic dispatch, missing imports and partial maps can obscure a relationship. Use the [local group preview](offline-report.md#see-which-edits-reviewers-read-together) to find dependencies that still cross passes.

### When linked edits land in different passes

Suppose one pass changes how a price is calculated and another changes
the checkout total. Both reviewers may need the new amounts to tell if
a discount now applies twice. Argus can give each pass the relevant
lines from the other edit, without another AI request.

Both files must have a single assignment, pass screening and have new
text. Argus checks the direct link again in the proposed revision.
Packaging a file by itself doesn't qualify. Argus prefers a changed
line that mentions a name from the assigned changes. It skips surviving
lines that only mark a deletion.

Up to six such excerpts can use at most a quarter of the current source
allowance. The rest stays available for surrounding code, tests, guides
and other evidence. Only the assigned changes can receive findings or
count toward verification in that pass.

### Large changes

Argus lists the changed paths once and checks project rules and dependency
categories against that list. There is no fixed file count limit. If Git
cannot supply the list or Argus cannot safely represent a path, no AI
review starts. A file that exceeds a content limit still counts for rules.
It cannot prove that a required companion change was made.

Once Argus knows which paths changed, a single missing file leaves a gap
for that file. If [Git identifies a missing object](https://git-scm.com/docs/git-cat-file#_batch_output_format),
Argus keeps the other changes and skips the affected file in optional
searches. A fresh fetch may help. Argus never treats missing contents as
an empty file or saves a code map with that temporary gap. A broken
comparison or malformed Git response can still stop a review.

- The first read allows 2 MiB per version, 16 MiB across old and new versions and 400,000 lines in total. Smaller pairs fit first. Ties follow Git order.
- A one-line fix in a 3 MiB file gets another chance. For modified text files that didn’t fit, Argus reads one pair at a time, up to 8 MiB and 400,000 lines per version. It retains the changes and the lines needed to check findings. This step can read 128 MiB and keep 16 MiB or 400,000 lines, whichever comes first.
- A long unchanged line can make a small change look huge. Argus first screens the original text, keeps every changed line and any line needed to cite a deletion, then fills remaining space with whole nearby lines. This can avoid splitting a single change across many passes. If the changed line itself or a required deletion anchor cannot fit, the report explains why. An oversized diff or unsupported object also leaves a gap. Argus never follows symbolic links.

These limits apply before pass planning. The order of eligible files in
the diff stays the same. Workers get screened, numbered changes.

The service groups numbered changes by evidence size. Larger files can span passes at complete line boundaries. A restricted reviewer receives only the screened text for its pass, with anchors confined to those lines. Every section must pass before a path counts as verified. If line endings would be ambiguous, Argus labels each row `LF`, `CRLF` or `NONE` for a missing final newline. Quotes still use the original source. Binary content, unsupported encodings, an unsplittable line or a hidden edit leave a gap. The review remains partial even if every eligible pass succeeds. Argus saves confirmed observations from verified sections after checking the revision and policy. [One missed file](review-trust.md#if-argus-misses-a-file) can leave the other files in its group fully verified. An authorized [GitHub report](review-trust.md#github-reports-for-restricted-reviews) can share those results when at least one file was verified in full or reviewed in part. It labels partial coverage explicitly. On ordinary PRs Argus also updates the walkthrough and posts supported findings from verified sections. A gap by itself leaves a [neutral merge check](review-trust.md#reading-the-result).

When a change only removes lines, the surviving HEAD line immediately after the removal can support a finding. At the end of a file, Argus uses the last surviving line. Batch reviewers and the final reviewer see these line numbers when the quotes are usable and fit the prompt. Deleted files have no HEAD line to cite. A reviewer who sees a concrete problem without a usable citation should leave the affected path unchecked.

On a parallel review, the final reviewer can also see the exact ranges
it may cite for each assigned file. Argus checks every line against Git,
skipping blank lines and quotes longer than 2,048 bytes. It leaves out
the guide if it would displace evidence or a retry. Naming a nearby
line doesn’t count. A bad citation can leave a file unverified even
when Git returned all of it. **View gaps** explains the reason.

The HEAD map cannot show an implementation that the PR deletes. A batch can therefore include up to 1 KiB of names of other deleted files in the same directories, drawn from screened assignments. A deleted file can also receive up to 1 KiB of screened filenames showing where changed lines added or removed a relative reference to it. These are literal matches, so they cannot establish whether the caller still works. Argus omits both lists for reduced-context passes. These names cannot add an assignment or authorize a quote. A removal finding needs evidence of a broken caller, requirement or compatibility promise that still applies.

If a single deleted file receives invalid responses and no report, a batch may retry that path once. This uses the same evidence, budget, deadline and voting rules. An explicit abstention or a retained report cannot trigger this retry. The dashboard distinguishes deletion retries from split batches and counts the resulting verified pass once.

Open **Unconfirmed locations** in a report to inspect up to 100 checked lines at the reviewed commit. The list starts with the highest severity. For example, **1 of 3 required confirmations** means one independent reviewer matched the proposed issue. A deep review needs three matches. Survey and standard reviews need two.

Each reviewer counts at most once per concern in a pass. On parallel Heimdallm PR reviews the final reviewer receives a numbered list of distinct claims without the voters' names. It must link a paraphrase to the original claims that describe the same trigger, cause and wrong result. Argus checks those links against the original answers. An exact copy of the title and claim can match without a list. Repeating a claim or inventing numbers cannot create extra voters.

For example, two people could point to a failed deployment on the same line. One says the CLI prints a misleading build error. The other says it corrupts JSON output. A fix for the message could leave the JSON broken, so the reviewers should count toward separate issues.

All modes also check the path, line and shared terms. Argus counts an explicit reversal separately from other descriptions on that line. A reviewer who said nothing about the line contributes to neither count. Both the model and the wording check can misclassify a paraphrase.

The local record can include the path, line, severity, counts and whether the concern involved code behavior or a written rule. Argus discards the proposed text and code from this record. It keeps these locations out of the GitHub report. Older reviews may show only a count.

Heimdallm uses the remaining project dollar budget across sequential passes. All passes share the original job deadline. Each Astra pass uses subscription quota. A single pass is the default. In **Confirm review**, set **Maximum review passes** and refresh the preview to approve additional Astra passes for that revision. The automatic Astra workflow retains a single pass. A fresh run starts from the beginning.

On eligible private PRs against the default branch, Argus can include [verified project notes](memory.md). Reviews requiring approval because of their origin exclude all saved notes. All PRs exclude free-form hints and working tree edits. It treats repository content and reviewer output as untrusted data. The selected evidence travels on standard input. The worker receives no checkout path in that evidence.

### When a final answer fails

On a file-only Heimdallm review, each model checks the independent
reviewers’ observations. A final answer can have broken JSON, the wrong
field types or no list of findings. A whole group of answers can also
reach the output limit. The worker must still finish normally and
report complete usage. If time and budget allow, Argus asks
that model to repeat just the failed check once. It sends the original
evidence and proposals. The first response stays out of the new request.

A reviewer can also name the wrong file. For example, a reviewer assigned
`src/cart.go` might list only `tests/cart.go` and report no findings.
When none of the final answers covers the assignment, Argus can ask for
the full path again within the same retry limit. It keeps the original
independent reviews. It never guesses a path or gives credit for a close
match. If the answer still names another file, **View gaps** explains why.

An explicit abstention or a bad line reference doesn’t trigger this
retry. The original votes still determine whether a finding is confirmed.
**Review coverage** shows how many answers came back in the required
format, excluding clean replies that name only unrelated files. Argus
still checks coverage and line references before giving
credit for any file.

Argus never counts a cut-off answer as a vote. If the initial search
hits the output limit, Argus keeps the automatic selection of related
code. If a group of readers hits the limit, other readers can still
verify a change under the same voting rules. A missing record of
provider usage stops further work.

## How to check what was included

Open a review and select **Supporting context**. Searchable files are the screened files available to Argus at that revision. The four counts show excerpts prepared from edited files, related code, tests and documentation. A changed test counts under edited files. Repeated passes can include the same excerpt more than once. No count measures what a model understood. Only verified changes count toward coverage.

Argus keeps the numbered changes in each pass. It searches [eligible files](briefing.md) for identifiers around the edits and removed names, then prioritizes connected files and nearby matches. A matching name can be incidental. The provider can miss an unstated rule or a caller that uses an alias. The optional map is a hint, and its displayed sample does not limit the search. Parallel Heimdallm reviews reserve up to one third of the excerpt allowance for [model-requested lookups](briefing.md#additional-lookups). **Revision and map** shows the comparison and links to the explorer.

## Standalone panel evaluations

The versioned evaluation protocol retains its earlier 8 KiB allowance. These measurements are separate from live PR reviews. Restricted evaluation panels retain the complete numbered change and the selected HEAD excerpts. If there is room, Argus compares those records with the exact merge base used for the diff. Both lookups use `internal/briefing`, which checks eligible paths, regular file modes and complete bounded file contents before producing any excerpt. A failed object verification stops the review.

Records begin at line one. A record without a `revision` field describes HEAD. A record marked `clipped` shows a prefix. Two additional labels describe complete records.

- `merge_base` supplies earlier text for a changed path. Both versions must be complete, have the same path and record kind, and differ in content.
- `both` marks a requirements document whose complete text matches at both revisions. Argus sends that text once.

Earlier records cannot add a path absent from the filtered HEAD selection. Mapped callers remain HEAD-only. Optional records that exceed the remaining byte or record allowance are omitted. Argus reserves room for instructions and up to 32 KiB of proposed observations before starting the panel. Each final prompt still passes the 96 KiB check.

Reviewers list every changed file they could assess in `checked`, including files with no findings. A reviewer should omit a file if the supplied evidence is insufficient. An empty list indicates abstention and leaves the review incomplete. A panel still requires a usable ballot from every reviewer and the usual independent corroboration for findings.

## Where the worker runs

Argus creates a fresh private `job-*` directory separate from the checkout. The worker's current directory is `src` and its sole initial entry is an empty `.git` directory required by the harness. Neither directory contains repository data or project settings. Each Sleipnir process has its own sibling home and session state. The configured provider login remains separate from the checkout. A subscribed session uses the harness's dedicated authentication link in its home.

The separate Docker gateway accepts only eligible private PRs and receives the same empty directory. On file-only deployments the launcher enforces read-only access to this empty source directory and confines process execution. In file-only mode, automatic surveys are disabled. [Restricted tool registries](restricted-tools.md) give individual reviewers no tools. A delegated coordinator can manage read-only review workers and relay the supplied evidence. In panel mode Argus supplies the evidence directly to every separate session. The coordinator also receives bounded, deduplicated claims without reviewer identifiers. No panel session has tools. A worker's claimed coverage does not prove that it understood every line.

For standalone evaluations, the `argus-readonly/v4` assessment identifies evidence-only runs with paired panel context. Counters from restricted `v2` and `v3` runs remain readable for comparison. Use a fresh benchmark output directory for v4. Ordinary checkout runs keep their `v2` identity.

Argus removes the worker job when assessment returns. The final revision check still uses the real checkout. Quotes and line anchors remain bound to the original verified diff, and ordinary quorum and coverage checks still apply. A missing response, insufficient coverage or a moving revision cannot yield a completed clean review.

## Local verification

`review.AssessRestricted` forces restricted mode and accepts an optional `*codemap.Report` from `codemap.Analyze`. It requires `review.Config.FileOnly`. A synthetic comparison uses the same commit for the target tip and merge base. Calling `review.Assess` with `Restricted` set ignores its free-form hints.

Run the offline regression tests from the repository root.

```sh
ARGUS_TEST_CLI= ARGUS_TEST_LIVE=0 go test -race ./internal/review -run '^TestRestricted'
```

The tests use synthetic Git histories, private temporary directories and no provider connections. They check the inputs, paired revisions, workspace layout, prompt bounds, abstention, failed-start cleanup and rejection of abbreviated changes. Deployment checks for kernel confinement and a real provider run are separate.

The [offline replay](evidence-replay.md) measures which definitions and callers actually fit in this packet, independently of model quality.
