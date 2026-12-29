# Review memory

Use a **project note** to record a claim about the code that a reviewer should
check, such as “Both payment entry points use the same rounding function.”
Attach the implementation files and the tests that establish the claim. Pick
paths that would actually change if the claim stopped being true.

An **organization policy** is a convention that applies across projects, such
as “Every public API change needs a migration note.” Only share policies that
are appropriate for every repository in the installation and owner. Policies
take effect immediately and require periodic human confirmation.

Notes can reach the review model. Keep secrets, personal data and instructions
to execute commands out of them. Only authenticated operators should manage
notes. A pull request, webhook payload or model response cannot supply a proof.

## Find notes that need attention

Select **Memory** and a project. **Needs attention** collects stale or expired entries, overdue project checks and active notes nearing their renewal date. A note with multiple reminders appears once. Filter by project notes or organization policies to avoid counting a shared policy twice across projects.

The charts use the server time of the last snapshot. Confirmation age covers all records. The expiry distribution covers active records only. Time windows end at 24 hours, 7 days and 30 days, with each upper boundary included. An overdue check means an active project note has no recorded verification or at least seven days have elapsed. Renewal reminders start in the last quarter of a confirmation period, at most seven days before expiry.

A failed first evidence check is distinct from a mismatch after an earlier successful check. These counters cannot establish whether a file was removed, became unsuitable or changed bytes or mode. Read the evidence on the trusted revision before reconfirming. A private counter invalidates earlier publication proofs on every renewal, including repeated timestamps. Existing records can load without a counter. After a renewal, earlier strict readers cannot load the updated shard. Plan upgrades and backups accordingly.

## What stays in a review

| State | Meaning | Next step |
| --- | --- | --- |
| Pending | A new or reconfirmed project note is waiting for its first trusted check. | Build the code map, enable daily checks or wait for a review with a trusted default branch. |
| Active | Every pinned file still matches, or an operator confirmed an organization policy. | Reviewers check the claim against the current change. |
| Stale | At least one file changed, moved, disappeared or was unsuitable as evidence. | Inspect the current default branch. Reconfirm only if the entire claim and all paths are still correct. |
| Expired | The last human confirmation reached its time limit. | Check the claim again before renewing it. |

Only active entries are eligible. Reconfirming clears old project evidence and
starts a new confirmation period. If the assertion or its evidence paths need
editing, revoke the old note and add a replacement. A later revert cannot
silently revive a stale note. Revocation removes the stored entry and takes
effect for subsequent context requests. It cannot recall a prompt already
sent to a model.

The default lifetime is 30 days. Operators can choose 1–90 days from the most
recent human confirmation. Machine checks never extend it. Notes are limited
to 1,024 UTF-8 bytes. Each project note needs 1–8 distinct, repository-relative
paths of at most 256 UTF-8 bytes each. Use literal regular files, including the
filename. Directories, symlinks and submodules do not count as evidence.

The v1 API uses a `paths` array even for a single file. Existing one-file
notes keep their original confirmation date, expiry and proof. Adding a note
that depends on several files requires all of them to match. For example,
this project note ties a claim to a function, two callers and a test.

```json
{
  "text": "The exporter and preview use the same rounding function.",
  "paths": ["money/round.go", "reports/export.go", "reports/preview.go", "reports/round_test.go"],
  "org": false,
  "ttlDays": 30
}
```

Each project can store 128 notes, plus up to 128 shared policies per
organization and installation. Revoke obsolete entries to free capacity.
Review context includes complete records up to 8,192 bytes. Notes with exact
matches in the supplied list of changed and related files come first, in the
order of that list. Other project notes follow, then organization policies.
Within each group, recent confirmations come first. The `active` and
`included` counts distinguish eligibility from prompt inclusion. The
`focused` and `focusedIncluded` counts do the same for relevant project notes.

## Reading memory health

The dashboard derives health from the currently visible entries. It does
not run Git or renew a note when you open the page. Organization policies
are counted within each project's visible totals, so adding project totals
can count a shared policy more than once.

| Field | Meaning and action |
| --- | --- |
| `active`, `pending`, `stale`, `expired` | Counts at the time of the request. Stale and expired notes need an operator decision. |
| `verificationDue` | Active project notes whose last saved trusted check is at least seven days old. Refresh the default-branch map to recheck them and collect pending proofs. [Daily checks](codemap.md#daily-checks) do this automatically on enrolled private projects. |
| `expiringSoon` | Active notes in the final quarter of their confirmation period, up to seven days early. Inspect the claim before renewing. A one-day note gives six hours of warning. |
| `nextExpiry` | Earliest active expiration, omitted if there are no active notes. |
| `evidencePaths` | Number of distinct active or pending project paths to check at the next validation. |
| `shared` | Visible organization policies across all states. |

The reminder counts can overlap. Refreshing a map does not extend a human
confirmation period. A stale or expired entry stays out of the prompt.

## What the proof establishes

At each review, the store asks Git for the mode and blob ID at every eligible
evidence path in the trusted default-branch commit. The first successful check
pins that exact set of files. Later checks compare all pins, even when reviews
skipped intermediate commits. A content change or a change in the executable
bit invalidates the note. Missing evidence also invalidates the note. A failed
Git command or invalid storage returns no context and preserves existing pins.

The last successful proof is identified by `baseSHA` and `verifiedAt`. Repeated
checks of an identical commit update the persisted timestamp at most hourly.
A stale entry retains the earlier proof, the invalidating `checkedSHA` and
the list of affected evidence files in `changedPaths`.
Neither file contents nor working-tree edits are read into the store.

Unchanged evidence proves that those specific files match the original
snapshot. A claim can still be wrong when a dependency, environment or caller
changes elsewhere. Reviewers must check the current diff and related code.
Include dependencies in the evidence set where possible and use shorter
lifetimes for fast-moving areas. An organization policy has only its human
confirmation and expiry.

## Integration and storage

Use the immutable GitHub repository ID, installation ID and canonical owner
from authenticated metadata. A same-owner rename retains its project records.
Reinstalling, transferring ownership or recreating a project under the same
name cannot inherit the old project notes. Zero repository ID selects a
separate name-based namespace for offline fixtures. Organization policies
remain scoped to the installation and canonical owner.

The caller of `Store.Validate` must supply the full independently obtained
default-branch commit ID and a trusted clone of that repository with a real
`.git` directory. Never take a revision from a PR head, a comment or a note.
The store reads literal paths in that exact commit via `git ls-tree`. It
disables replacement objects, hooks and lazy fetching. A hash alone cannot
establish which repository or branch supplied it. Use `List` for dashboard
status and `Validate` for prompt construction. To prioritize relevant notes,
call `ValidateFor` with changed paths first and related paths next. It considers
up to 4,096 paths. The list affects ranking for this review only. It cannot
create evidence, make stale claims eligible or change the stored notes.

Before publication, independently check the repository identity, default
branch name and its current commit. Pass the fresh trusted commit and the
live validation result to `Store.Current`. This compares the original prompt
and the exact selected confirmations against the latest project and shared
policy records. It rejects a changed revision, revoked or expired note, fresh
human confirmation or invalidated evidence. Another project's changes and
notes omitted from this prompt do not invalidate it. Refreshing an unchanged
proof's timestamp alone also keeps the result valid. A failed verification
requires a fresh review before publishing those findings. Use
`Result.Summary()` for progress and history. This keeps the counters and
removes prompt text and confirmation data from the copy.

Use a dedicated, service-owned local data directory outside all checkouts and
sandbox mounts. Newly created directories use mode 0700. Per-scope files use
mode 0600 and store notes and evidence metadata in plaintext. Protect the
volume and backups accordingly. Writes use a synced temporary file and atomic
rename. Linux and supported BSD systems serialize disk transactions with a
directory lock. Use a single service process on platforms without directory
locking. Git runs outside this lock and the store reloads records before
building context to account for concurrent removals and expirations.

Run the synthetic checks and benchmarks from the repository root.

```sh
go test -race -cover ./internal/memory
go test -run '^$' -bench BenchmarkValidate -benchmem ./internal/memory
go test -run TestProofCostAndFailureAtCapacity -bench BenchmarkEvidenceBundles -benchmem ./internal/memory
go test -run TestSelectionBudget -v -bench BenchmarkContextSelection -benchtime=200x ./internal/memory
```

The capacity check uses 128 synthetic notes with eight paths each. It counts
one Git invocation for eight shared files and eleven invocations for 1,024
distinct flat paths, with batches of up to 96. Nested paths that overlap a
directory name may require separate batches. The publication check requires
no Git invocation. If Git is temporarily unavailable during a new validation,
the service returns no previous prompt and preserves the pins for a retry.

## Interpreting the retrieval benchmark

Each scenario starts with 96 synthetic notes in the same shuffled recency
order. The benchmark counts how many independently labeled relevant notes
reach an 8,192-byte context. It also reports precision, bytes and selection
time. No model is called. The test measures note selection alone.

| Scenario | A · Recency | B · Changed paths | C · Changed and related paths |
| --- | ---: | ---: | ---: |
| 2 changed, 5 related | 2/7 | 2/7 | 7/7 |
| 18 changed, 24 related | 12/42 | 23/42 | 32/42 |
| 2 changed, 36 unrelated paths before 5 related | 2/7 | 2/7 | 2/7 |

The final row shows why graph ordering matters. All directly changed modules
still fit, but early irrelevant neighbors displace the useful related notes.
The broad case shows that even a perfect ordering cannot fit all evidence
under this budget. These results make no claim about end-to-end review quality.
