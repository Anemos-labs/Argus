# Restricted review tools

All PR reviews on the [file-only worker](file-only.md) use an empty checkout and a bounded evidence packet on stdin. The trusted Argus harness prepends `--evidence-only` to the launcher command. The launcher validates the request, removes that prefix and supplies `ARGUS_RESTRICTED=1` in the new child environment. An ordinary panel can also use `--no-agents --no-recon`, so those flags alone never select restricted mode.

| Session | Tools offered to the model |
| --- | --- |
| Restricted E panel reviewer or coordinator | None |
| Restricted delegated reviewer | None |
| Restricted delegated coordinator | Only `agent` with `spawn`, `send`, `wait`, `status`, `cancel` and `close` |
| Standalone checkout evaluation | Existing Sleipnir registry, subject to the selected worker’s execution restrictions |

The delegated coordinator can start independent reviewers, collect answers and request corrections. Every spawn uses review work, fresh context, read-only isolation and the single internal model selected by the harness. The coordinator must give each child the supplied evidence. The adapter rejects external questions, model and agent-definition overrides, worktree operations, merges and destructive close options. A missing detail in the packet stays unknown. Require manual assessment when the evidence is insufficient.

## Implementation

The [compatibility helper](../deploy/fileonly/compat/restricted.go) operates on the checksum-verified Sleipnir v1.22.2 staging tree. It reads the marker once at session creation. An unexpected marker or incompatible options stop startup. Restricted agents receive fresh registries for dispatch and the matching tool schemas. Reattaching a child or refreshing the session’s [tool list](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/session/session.go#L1555-L1599) cannot give children the coordinator’s tools. Different coordinator and child schemas can reduce shared prompt-cache reuse. Login, provider transport, accounting and the [kernel restrictions](file-only.md#deployment-boundary) remain in place.

## Offline checks

Run `go test -race ./deploy/fileonly/compat/...` for the helper and source checks. In the isolated build stage, after preparing and compiling the [pinned source tree](file-only.md#build-and-provenance), use the same module cache with networking disabled and no provider credentials.

```sh
GOPROXY=off go test -C /tmp/argus-sleipnir -mod=readonly -trimpath \
  -buildvcs=false -run '^TestArgus' -count=1 -timeout=90s ./internal/session
```

The generated tests run ordinary and restricted sessions with an in-memory fixture. They check dispatch, read-only delegation, status and confirmation turns, later tool synchronization, and serialized Responses and Chat requests. No provider request is sent. The launcher's independent `check` command verifies the kernel boundary and executable identity. It does not run these registry tests.
