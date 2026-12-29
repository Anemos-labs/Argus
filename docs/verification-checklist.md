# Verify a supply-chain change

Use this checklist for a human decision on **one pull request revision**.
Start with the [supply-chain review](supply-chain.md) for the intended
installation, project and pull request. Confirm the head commit, base
commit, target branch and review restrictions match the revision you are
checking. If any of them changes, review the new diff and make a fresh
decision.

Open the complete diff. A category may show just one example path even
when many files changed. Cover all relevant additions, edits, removals
and both sides of moves. Leave a check incomplete if the evidence is
unavailable or a discrepancy remains unresolved.

## Operator checks

Complete the applicable checks in the order below. Multiple files can
require the same check. A single file can require checks in several
categories.

| Check ID | When required | What you confirm |
| --- | --- | --- |
| `full_diff` | Every checklist | I reviewed the complete diff for this exact base and head, including deletions and renames. |
| `publishers` | Dependency manifests and locks | I confirmed the identity and publisher of each changed dependency against an independent upstream record. |
| `versions_integrity` | Dependency manifests and locks | I accounted for direct and transitive version changes and checked the relevant artifact integrity records against independent sources. |
| `registries` | Package registry configuration | I checked registry destinations, mirrors and package scope routing against the project's approved sources. |
| `build_sources` | Build and release automation | I reviewed the build and release effects and independently confirmed the relevant action publishers, tool revisions, image digests and release provenance. |
| `imported_code` | Vendored code and submodules | I compared the imported files or submodule revisions with the intended upstream source and accounted for local patches. |
| `path_list` | Invalid changed path | I obtained and reviewed the complete original path list, including names the report could not display, deletions and both sides of renames. |

For example, a change to `.github/actions/report/package.json` requires
`full_diff`, `publishers`, `versions_integrity` and `build_sources`.
A changed submodule pointer requires `imported_code` even when the pointer
has no displayable example path. Argus does not fetch the external code.

## What verification records

The [policy helpers](../internal/policy/supply_attestation.go) use the
exact category names emitted by
[`SupplyChainWithGitlinks`](../internal/policy/supply.go). The service
must use its own rows for the same review. Project rules, model text and
client-supplied category lists cannot establish which checks apply.

- `SupplyChecklist` returns the required IDs in the order above. Input row
  order and display text have no effect. The interface should start with
  every answer unchecked.
- `VerifiedSupply` compares the operator's answers to that exact nonempty
  list. It rejects missing, extra, duplicated, reordered or altered IDs.
  Empty rows, duplicate categories and unrecognized names cannot produce a
  verified decision. The named category **Invalid changed path** is a
  recognized warning that requires `path_list`.
- The caller must authenticate the operator and bind the decision to the
  original review and its revision details. Two unrelated changes can need
  identical IDs. Never copy the answer list from an earlier review or fill
  it from the checklist itself.

These helpers make no external checks. They cannot establish which files a
person read, verify an upstream artifact, or grant approval by themselves.
An operator decision cannot recover omitted diff coverage or override
separate review restrictions.

## Local checks

From the repository root, run the synthetic policy tests with Go.

```sh
go test -buildvcs=false -race -count=1 -run '^TestSupplyChecklist' ./internal/policy
```

The tests exercise all 31 nonempty combinations of the five categories
and 325 input orders. For each combination they check all 13,700 sequences
of distinct known answer IDs, including the empty sequence. Only one
sequence per combination can pass. Separate checks cover repeated IDs,
malformed inputs, overlapping categories and custom submodule paths.
