# Synthetic recovery drill

Run from the repository root on Linux with the Go toolchain in [go.mod](../../go.mod) already available.

```sh
GOPROXY=off go test -buildvcs=false -count=1 -v ./tests/recoveryproof
GOPROXY=off go test -buildvcs=false -race -count=3 ./tests/recoveryproof
```

The drill uses private temporary directories and in-memory HTTP recorders. It takes no service path or credentials. It opens no listener, runs no Git commands and makes no GitHub, Docker or model calls. The Go test runner cleans up its own directories.

## Recovery point

Live registration needs GitHub. The [fixture](fixture_test.go) seeds a version 1 catalog with three synthetic projects under two installations and one completed review. Authenticated requests to the real offline console pause one project, record finding feedback, revoke a note, renew another and add a shared policy. The fixture signs a synthetic push with a disposable test key. The production webhook handler accepts it in memory and the callback only counts admissions.

The [drill](recovery_test.go) makes one cold copy, then restores each scenario from that copy into a separate directory. The four selected files are the catalog, a project memory document, a shared policy document and the receipt store. The test checks exact paths, private modes, ownership, single links, separate file identities and SHA-256 digests before opening each restore.

Harmless markers occupy excluded paths for App settings, logins, tokens, scratch work, temporary writes, checkpoints and deployment metadata. The test rejects additional files or directories, the revoked note, the markers, the raw delivery, its signature or test key in any copied record.

## Expected results

| Scenario | Required observation |
| --- | --- |
| Independent restore and replay | Authenticated state matches the original, including feedback, pause status, confirmation dates and scoped notes. Discovery and PR browsing stay unavailable. The same signed delivery returns 204 with one admission in total. |
| Missing catalog | A fresh empty console can report healthy. An operator must check the expected registrations and history. |
| Interrupted work | Queued and running jobs become canceled on restart. Their completion times survive another restart. |
| Truncated catalog | The service refuses startup and preserves the damaged file. |
| Misplaced memory | The health endpoint returns 200 while the authenticated state request rejects the incorrect scope without returning note contents. |
| Damaged receipts | The production replay store rejects the invalid snapshot. |

The copy helper exists only inside this test. It exercises the minimum state set in the [recovery guide](../../docs/recovery.md). Test optional maps, evaluation history, encrypted storage, release compatibility and local backup tooling separately before relying on a deployment recovery plan.
