# Review memory reliability checks

Run from the repository root with Git and the Go version in
[go.mod](../../go.mod). These checks use generated Git histories and temporary
stores. They need no credentials, network, model, Docker engine or source
checkout beyond the test code. No fixture program runs.

```sh
go test -race -count=1 -v ./tests/memoryproof
go test -race -count=1 -cover ./internal/memory
```

## Expected outcomes

The [history generator](history_test.go) creates fixed commits with local
Git. It leaves HEAD on a preview branch and an unrelated working copy edit
in place. Only independently designated commit IDs go to the store.

The [replay](replay_test.go) creates all 63 nonempty combinations of six
evidence paths and one note with eight paths. A shared policy serves as an
additional control. All 65 records fit in review context together. The
first trusted check must pin the expected Git objects and modes. Each
scenario starts from a copy of this saved state.

The table gives the expected project counts for each new trusted tip. A
second check restores the original tree in a later commit and must produce
the same counts. Once the store has observed a mismatch, an operator must
reconfirm the claim.

| Scenario | Recorded changes | Stale | Active |
| --- | --- | ---: | ---: |
| Skipped pushes | Content edit, executable bit set, rename and deletion before an unrelated final commit | 61 | 3 |
| Release branch | Symlink, Git submodule entry and directory replace files, content changes, executable bit cleared | 63 | 1 |
| Eighth file | Only the final path of the largest bundle changes | 1 | 63 |
| Unrelated edit | A similarly named path outside every bundle changes | 0 | 64 |

The expected path sets are specified independently of Git diffs and store
results. Each note is checked for its status, changed paths, successful
proof, first invalidating commit, human confirmation and inclusion in the
prompt. The four cases cover 512 project-note observations across the two
checks. These observations share files and histories. Treat them as
regression tests, with no statistical inference about production reliability.

An edit to `e/shape` is reverted entirely between reviews on the main
branch. That file still matches the original pin at the next check. This
distinguishes a missed intermediate change from an observed stale note.

## Additional controls

- A switch between divergent trusted branches invalidates only notes with
  changed evidence. Switching back preserves the recorded invalidation.
  Failed revision lookups with live project notes return empty context and
  preserve the stored proof for a retry.
- The [scope matrix](scope_test.go) uses ten repository identities with
  identical evidence. It checks owner and installation boundaries, renamed
  and recreated repositories, name-only fixtures, scoped project removal
  and shared policy revocation through a sibling project.
- Reconfirming a changed bundle clears its prior pins. The next trusted
  check must resolve every path. A moved file needs a replacement note
  with the new path. A later revert is checked against the new pins.
- The [virtual clock](clock_test.go) checks the hourly proof refresh,
  seven-day reminders, final-quarter expiry warnings, expiration at the
  exact deadline and human renewal. It advances test time without waiting
  for real days or editing stored timestamps.
- A replacement confirmation invalidates the earlier publication even
  when its timestamp, revision and rendered prompt are identical. The
  [package tests](../../internal/memory/current_test.go) also replay a v1
  record across a clock rollback. A per-note renewal counter stays inside
  the storage document. Existing v1 records need no migration. An older
  binary with a strict decoder cannot read a document containing the new
  optional `renewals` field after its first renewal.

## Limits

The [memory contract](../../docs/memory.md) requires the caller to
authenticate the repository and independently verify the default branch
name and current commit. The store receives only the supplied scope and
commit. These tests cannot establish GitHub provenance or detect a branch
rename that retains the same commit. Publication checks cover the notes
actually included in a live review.

Matching evidence establishes only that the selected paths, contents and
file modes still match at the observed revisions. Changes elsewhere can
invalidate a claim. An organization policy relies on human confirmation
and expiration. Reopening a store checks persisted behavior across fresh
handles. These tests do not simulate a power failure or evaluate a model's
use of the resulting context.
