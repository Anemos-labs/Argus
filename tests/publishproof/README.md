# Offline publication replay

Run these checks from the repository root with Go, Git and a POSIX shell.

```sh
go test -race -shuffle=on -count=2 ./tests/publishproof
go test -race -shuffle=on -count=2 ./internal/review -run '^TestPublicationProof'
```

The suite generates a small Git history, signed deliveries, reviewer ballots and an ephemeral App signing key. Git fetches allow only local files. A recording HTTP transport handles every GitHub request in memory and rejects unknown destinations, permissions and operations. No operator login, network listener, model or Docker daemon is needed.

The tests replay the decisions documented in [review approval and merge checks](../../docs/review-trust.md).

- Ordinary reviews exercise quorum, changed-line comments, disabled checks, severity thresholds, incomplete coverage, project rules, automatic dependency reviews and refused check completion. The same threshold applies to a manual start and an automatic run.
- Freshness cases change GitHub metadata or policy after the workers answer and check that the results are withheld.
- Signed deliveries enter the real queue. Channel barriers let the tests change eligibility before dispatch, replace work with a newer revision or cancel a review when the PR closes.
- Restricted reviews exercise admission, Git object preparation and missing-login failure. They must never request comment permissions. The separate package-local test passes synthetic completed outcomes through the real conclusion selector and GitHub check client. Changing private finding details must leave the public check byte-for-byte identical.

These tests leave the packaged file-only launcher untouched. Successful model execution, console confirmation and GitHub branch protection require separate verification.
