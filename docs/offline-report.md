# Explore a local review in your browser

[Install Argus](local-check.md#install-once) and choose the changes to check.
You can browse the report without a server, a GitHub account or a model.

- [Open a report and save a checklist](offline-report.md#open-an-offline-report)
- [Compare scans across a branch](offline-report.md#compare-scans-across-a-branch)
- [Check a renamed file](offline-report.md#try-a-file-rename)
- [Preview supporting code](offline-report.md#preview-review-context)
- [See which edits stay together](offline-report.md#see-which-edits-reviewers-read-together)
- [Read the results](offline-report.md#read-the-report)

## Open an offline report

Run one of these commands in your project. Choose a new output filename.

```sh
argus check --html review.html
argus check --staged --html staged.html
argus scan --html scan.html
argus check --plan /path/to/plan.json --html follow-up.html
```

Open the file in a browser. If there are no changes, check which edits
you selected. **Copy command** copies a suggested follow-up, such as
`argus check --base HEAD~1` for the last commit. Run it in the project
you checked. A new commit can change the result.

In the console, expand **Scan a local checkout** under **Repository scan**.
Choose **Version to scan** to include staged or working changes.
Choose **Compare branch**, then **Copy comparison** to compare with `main`. Substitute your
local base branch if it has another name. A [change check](local-check.md)
or a [fix plan](local-check.md#follow-up-on-review-findings) also has a
command you can copy.

1. Start with **To check**. It can include related files outside your edits.
   For example, deleting a module can leave an unchanged caller importing it.
   Choose **All paths** to search across the whole change report.
2. Select a path. Follow the links to tests, callers and dependencies.
   In a repository scan, **Nearest test path** shows how an indirect
   test reaches the file. A direct test appears under **Direct tests**.
   Argus labels routes found in the previous revision. Use **Back** to
   return to your file and filters. In a long list, filter callers or tests
   by a piece of the path.
3. In the file list, move with the arrow keys. Press **V** to toggle
   **Viewed**. **Hide viewed** narrows the list. These marks reset on
   reload and never update GitHub or confirm a fix.
4. **Save checklist** downloads the paths in the current filter across all
   pages, including their marks and checks. Clear filters first to include
   everything.

The report is a snapshot. Run the command again after editing. The CLI
creates a new file with owner-only permissions on Unix and refuses to
overwrite existing files. Use `--html -` for standard output. Pick one
output format per command. All respect `check --fail-on-gaps`.

**Keep exports private.** HTML, JSON and checklists can contain paths,
relationships, Git IDs and review locations. They omit source text. Save
them outside the checkout or remove them before staging unrelated files.
Open only HTML you generated or trust. The interactive report runs embedded
JavaScript. Without scripts you can still read the text summary.

## Prepare an agent task

1. Filter the paths you want a coding agent to review. For example,
   choose **Hide viewed** to leave out work you've already checked.
2. Choose **Prepare agent task**. Check the file list and preview the
   text. A change report offers eligible edits, a fix plan offers
   selected locations and a scan offers indexed files. Argus groups
   files with nearby tests where possible. An unedited caller or test
   can appear beside a change for context.
3. Choose **Copy task** and paste it into your agent in this checkout.
   If copying fails, copy the selected text manually. Choose **Next task**
   for the next group of up to 16 files.

Argus sends nothing. Tasks include paths and Git IDs. Check
[what the agent needs](local-check.md#prepare-a-review-for-your-coding-agent)
before sharing a task. If the current filter leaves no eligible files,
try **All paths** or clear the filter.

## Compare scans across a branch

Suppose you moved the checkout tests. Did an unchanged pricing module lose
its only test link? Run this on the branch with your committed changes.
Replace `main` with a local branch, remote-tracking ref or commit.

```sh
argus scan --base main --html branch.html
```

Argus scans every eligible file twice, once at the branch point (the Git
merge base) and once at the selected commit (HEAD by default). Later changes on main stay out of the
comparison. To include edits on your branch, add `--staged` for the next
commit or `--worktree` for all tracked edits.

1. Open **Lost test links**. Follow the earlier route from the test to
   the affected file. For example, `cart.test.ts → cart.ts → price.ts`
   suggests where to look for the missing scenario. Check whether a
   replacement test covers it. **Gained test links** shows the reverse.
   Both filters require a matching source file in both scans.
2. Expand **Maintenance checks**. Every [loop, copy group or shared
   file](repository-scan.md#find-maintenance-work) counts once. A group
   with no earlier members of that type is **newly seen**. A group that
   overlaps an earlier group has the **same** or **changed** members.
   A different example loop through the same files leaves membership unchanged.
3. Use **Affected files** for files with these differences, or **Indexed
   files** for the full current scan. **Earlier only** lists groups with
   no matching members at the selected commit, even when every file disappeared.

Paths match exactly. Argus also pairs one removed file with one added
file when their contents, parser and test role match uniquely among
unpaired indexed files. Edits during a move, ambiguous copies and incomplete
maps can look like new or missing groups. Verify any apparent fix.
Test links are static. Imported coverage applies only to the selected commit.

For a short terminal summary, omit `--html branch.html`. Use
`argus check --base main` for a preview focused on the PR diff.

## Try a file rename

Suppose `src/total.ts` imports `./round.js` from a TypeScript source file.
You rename `src/round.ts` to `src/money.ts` and stage the move.
Run `argus check --staged`. Part of the output might look like this.

```text
What to check (2)
  src/total.ts → src/round.ts
    A relative import still names a removed module. Check its new path or replacement.
  src/money.ts
    No static path from a test. Check behavior in a targeted test.

Tests to consider (1)
  tests/total.test.ts → src/total.ts → src/round.ts  ·  previous revision
```

1. Update the import in `src/total.ts`. Run `argus check` to check the working files.
2. Run `tests/total.test.ts` with your project's own test runner.
3. Stage the corrected import. Repeat `argus check --staged` to verify the next commit includes it.

The previous route explains why a surviving test may still matter after a
deletion. Each route belongs to one revision. Argus prefers a route in the
proposed files and searches up to three links away. Static links suggest
where to test. They cannot establish which behavior a test exercises.

## Preview review context

Run `argus check --staged` after staging a change. In this example, one
price edit brought in the checkout caller, a test, a nearby guide and a
pricing document. The numbers after each path are inclusive line ranges
in the selected revision.

```text
Context preview  ·  Parallel passes 1/1  ·  6 searchable files
  4 files outside your edits  ·  Code 1  ·  Tests 1  ·  Docs and guides 2
  Edited code    shop/price.ts:1
  Related code   shop/checkout.ts:1-2  ·  Linked to an edit
  Test           tests/cart.test.ts:1-2 → shop/checkout.ts → shop/price.ts
  Guidance       shop/AGENTS.md:1-2
  Documentation  docs/pricing.md:1-2  ·  Matching names or words
```

The arrows show [how the test connects to the edit](briefing.md#how-argus-finds-tests).
Here, the test uses the checkout code, which uses the price. The preview
can also include files that share names or words with the change, or that
people often edit together. A file link alone can't confirm test coverage.

To see the full sample, run `argus check --staged --html review.html`.
Open **Context preview** or **Review groups** and choose **Show other
files**. The list excludes every edited path, even one assigned to a
different group. Each file appears once.

Open an edited file and expand the excerpts under **Review input preview**
to see the other files that could accompany it. Select a file to see its
line ranges, or follow a test link. **Back** restores your filters.
**Save checklist** includes the ranges and links for visible files.
The report contains no source text.

**More places to inspect** suggests related code and tests beyond the
sample for each pass. Choose **Show more locations** in the HTML report
to browse them. These suggestions don't count as excerpts or coverage.
They can include unrelated code with a similar name.

Choose **Copy location** on a suggestion or excerpt to copy a reference
such as `shop/checkout.ts:86`. For a range, this uses its first line.
If the browser blocks copying, the report shows the reference to copy by hand.

Check the listed ranges if a requirement seems easy to miss. Keep
[project guidance](briefing.md#project-guidance) near the code it describes
and use the names of affected functions in relevant docs. A newly edited
guide goes into the change itself.

The preview samples the first three parallel passes with the local map and
the automatic selector. It shows candidates before a provider can ask for
more context. A live review can have different pass boundaries, project
exclusions, map hints or space reserved for history and discussions.
Missing optional context leaves the review gap exit code unchanged.

## See which edits reviewers read together

Run `argus check --staged --html review.html`. Open **Review groups** when
the report predicts multiple parallel passes or a pass that must skip
optional excerpts. A pass is the set of edits assigned to reviewers together.

Suppose a PR changes `price.ts` and the checkout code that imports it.
If the edits fit together, Argus tries to keep them in the same pass.
If they split, choose **Show across passes**. Open the checkout file and
follow **Depends on** to `price.ts`. If the preview includes the edited
price, it shows the line number beside that link. Under **Review input
preview**, **Copy location** copies the changed line, even if the excerpt
starts earlier. **Back** restores your previous list and filters.

Saving the checklist includes estimated pass numbers and shared line
numbers for the visible files. A preview shows possible supporting
context. The live review may use different lines.

The link count uses up to 512 direct relationships between changed files
in the local map. Both files must have one pass each. A file split into
sections appears in each of its groups. Only the first three passes get
an excerpt preview. **No excerpt preview** means no sample is available.
**Excerpts from other files only** means Argus kept the edits but removed
surrounding lines. Check the callers and tests available in other files.
**No optional excerpts** means the group can use only the screened changes
for source evidence. A large deletion can still leave room for current
callers. Live grouping can differ with
project settings, a different target branch or retries. See
[how Argus assigns edits](evidence.md#which-edits-go-together).

## Read the report

- **Review gaps** point to binary files, unsupported types, size limits
  and changes withheld by the review filter. If you see a line number, inspect
  that line locally before sharing anything. The report shows how many
  changed files Argus can review in full or in part. A hidden edit still
  counts as a gap for `--fail-on-gaps`. A [file over a limit](evidence.md#large-changes)
  leaves the other files eligible. An unreadable file list stops a live
  review. Some invalid paths cannot be displayed.
- **Review estimate** uses the [PR pass planner](evidence.md).
  Parallel passes account for the file list in the model response budget.
  The standard count uses the shared change size limit. Project exclusions,
  approval limits, regrouping, provider availability and budget can change
  the actual run. The preview cannot approve a merge.
- **What to check** flags a relative import or [web reference](codemap.md#coverage-and-limits)
  when the caller keeps the same path and the target was deleted with no
  remaining match. It also checks literal filenames in `//go:embed`.
  Removing one match from a directory or wildcard is insufficient evidence.
  Other checks include changed import groups, exact copies of at least 256
  bytes, removed tests and changes to test reach.
  A surviving subset of an old cycle or copy group stays out of this list.
  Review dynamic loading, aliases and moves manually.
- **Change history** suggests [files often edited together](repository-scan.md#find-files-that-change-together).
  For example, `tests/ui/purchase.cjs` may change alongside `src/checkout.ts`
  even if neither imports the other. Local edits use history up to HEAD.
  `check --base` stops at the merge base. A fix plan uses the reviewed
  commit. Change checks suggest paths present in both snapshots. Both
  scan modes show recent history for the files at the selected commit.
- **Repository scan** reports existing loops, copies and shared files with
  at least three direct callers outside tests and no test within three
  links. See [map coverage](codemap.md#coverage-and-limits). Use
  [Repository scan in the console](repository-scan.md) for an interactive
  plan on the saved default branch.
