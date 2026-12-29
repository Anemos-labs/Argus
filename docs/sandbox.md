# Argus shell isolation

Argus runs Sleipnir on the reviewer side. Shell commands run in separate, short-lived containers. The reviewer image exposes a small compatibility client at `/usr/local/bin/docker`. It speaks a typed protocol over a Unix socket. A broker beside a dedicated, disposable rootless Docker Engine decides which operations can run.

**Never mount a host Docker socket in the reviewer.** Access to the broker grants the ability to request isolated execution on review checkouts. Restrict the socket and the work directory to the reviewer service. The dashboard can run without this execution layer.

## Deployment boundary

| Component | Access |
|---|---|
| Reviewer | Its own app credentials, job directories, model and GitHub connectivity under the deployment's egress policy, and the broker socket |
| Broker | Read-only checkout export, its private staging area, client socket, and an independent rootless engine socket |
| Rootless engine | Preloaded toolchain image and the broker's private snapshots. Run it in a disposable environment with no network interfaces beyond loopback |
| Shell | One read-only snapshot and a private temporary filesystem. No host environment, app credentials, other jobs, or engine socket |

Use a dedicated Linux worker environment. The broker, reviewer container and engine need Unix sockets on the **same kernel**. The broker must be able to see the engine process in its PID namespace. A suitable arrangement uses a disposable Linux VM with the reviewer container and independent broker and rootless daemon services. Put both services in private loopback-only network namespaces. Isolate their filesystems from sensitive material, including the regular Docker Engine, the reviewer configuration and its secret mounts. The broker and engine need a shared view of the staging directory. Keep network access for the trusted reviewer behind a separate egress policy. Mounting a socket file across a VM filesystem share does not transport Unix connections.

The broker verifies the engine socket peer's UID and reads only that peer's network device table. A host network, a bridge, an external socket proxy, a rootful daemon, missing delegated controllers, or an unreadable peer table should prevent startup. Use a direct, private socket created by the dedicated daemon. Arrange for the networkless daemon to start without creating a bridge. The [Docker rootless resource guide](https://docs.docker.com/engine/security/rootless/tips/#limiting-resources) explains why systemd, cgroup v2, and delegated CPU, memory and PID controllers are necessary. Apply an aggregate worker quota outside the broker as well.

The isolation boundary covers shell execution. Sleipnir's model interactions, filesystem tools, and Git operations still run in the reviewer container. Protect that container independently. Keep its GitHub and model credentials out of every checkout. Repository data sent to a model remains subject to the configured provider's data policy.

## Provisioning

1. Build a static Linux binary from this repository.

   ```sh
   CGO_ENABLED=0 go build -trimpath -o argus-sandbox ./deploy/sandbox
   ```

2. Install that binary as `argus-sandbox` in the broker environment alongside a trusted `/usr/bin/docker` CLI. The reviewer image installs the compatibility client from the same source under the name `docker`. The client ignores `DOCKER_HOST`, TCP endpoints, proxy settings and Docker contexts.

3. Preload a vetted, Linux toolchain image into the independent engine before disconnecting it. Set `REVIEWER_SANDBOX_IMAGE` to the exact `repository@sha256:<64 hex digits>` reference, or the immutable local image ID `sha256:<64 hex digits>`. Use the same reference for the client and the broker. Images declaring volumes are refused. The image needs `/bin/sleep`, `/bin/sh`, Bash, `cat`, `id`, `grep`, and any offline dependencies needed for checks. Image pulls are disabled. [Docker's pull policy](https://docs.docker.com/reference/cli/docker/container/run/#pull) describes the behavior of `--pull=never`.

4. Prepare four **separate** directories owned by the same dedicated nonroot UID and GID as the reviewer. Use mode `0700`, canonical absolute paths without symlinks, and a private filesystem with a bounded quota. The broker rejects overlapping directories. Keep staging outside every reviewer mount and make it disposable. Expose only the work directory and the broker's client socket directory to the reviewer.

   | Directory | Purpose |
   |---|---|
   | `$ARGUS_HOME/work` | Reviewer jobs, exported to the broker at the identical absolute path |
   | `$ARGUS_HOME/engine` | Client socket directory, mounted read-only at `/run/argus-engine` in the reviewer |
   | `$ARGUS_STAGE` | Empty broker-private staging directory, also visible to the isolated engine at the same path |
   | `$ARGUS_DAEMON_DIR` | Independent rootless engine's private socket directory, never mounted into the reviewer |

5. Run the following from inside the offline broker environment. Its service UID must match the client and independent engine UID.

   ```sh
   argus-sandbox serve \
     --work "$ARGUS_HOME/work" \
     --stage "$ARGUS_STAGE" \
     --socket "$ARGUS_HOME/engine/review.sock" \
     --daemon "$ARGUS_DAEMON_DIR/docker.sock" \
     --image "$REVIEWER_SANDBOX_IMAGE"
   ```

6. Inside the reviewer container, check the compatibility client and verify that it resolves the pinned image.

   ```sh
   /usr/local/bin/docker version --format '{{.Server.Version}}'
   /usr/local/bin/docker image inspect --format '{{.Id}}' "$REVIEWER_SANDBOX_IMAGE"
   ```

   The first response should be `argus-sandbox/1`, the second a full local image ID. Then run a synthetic review through the actual reviewer. Before the first shell invocation in **each** lease the broker inspects the container configuration and checks the effective cgroups, loopback-only interfaces, nonroot UID, zero effective capabilities, seccomp, no-new-privileges, writable temporary storage and read-only checkout inside the running container. A readiness response alone does not establish that a container passed those checks.

## Runtime policy

The interface tracks the pinned [Sleipnir v1.22.2 sandbox lifecycle](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/sandbox/sandbox.go), [session mounts](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/session/sandbox.go), and [command wrapper](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/sandbox/exec.go). It accepts the version and pinned image checks, a narrowly formatted offline launch, execution inside an owned lease, and forced removal of that lease. Sleipnir's stale-container listing returns no entries. Cleanup belongs to the broker. Changing the upstream release requires checking its arguments against the allowlist and rerunning the integration tests. Always specify an explicit image because auto-detection can request a networked dependency fetch.

Each plan-only process needs a private `SLEIPNIR_HOME=$REVIEWER_WORK/job-*/argus-home-*/state`. The active checkout is `$REVIEWER_WORK/job-*/src`. The client records a fresh capability in the private harness home, outside the checkout. The broker checks the OS peer UID, capability, source, session name and a broker-generated ownership label. It uses full engine IDs for every command and removal. The daemon never sees the caller's original Docker options.

Only regular, single-link files and directories owned by the service UID on the work filesystem are copied. Symlinks, devices, directory traversal, sockets, hard links and oversized trees fail closed. Copies use directory-relative file descriptors and no-follow opens. A broker-owned snapshot is bound read-only at the original checkout path with [recursive mounts disabled](https://docs.docker.com/engine/storage/bind-mounts/#recursive-mounts). Extra Git guards and Sleipnir worktree arguments are recognized and discarded. The original worktree, session directory and credential files are never mounted by the broker. Shell commands see the files as copied when the session started. Later edits stay outside that snapshot. Use `/tmp` for scratch work. Isolated child worktrees and network-dependent builds are unsupported.

| Limit | Per sandbox unless specified |
|---|---|
| Simultaneous leases | 8 in the broker. Eight independent agents can share a source with separate snapshots |
| Snapshot | 256 MiB, 50,000 entries, 96 directory levels |
| Compute | 1 CPU, 1 GiB RAM, zero swap, 256 processes |
| Storage | Read-only root, 512 MiB private `/tmp`, 32 MiB shared memory |
| Network | [Docker none](https://docs.docker.com/engine/network/drivers/none/), verified loopback-only |
| Identity | UID and GID 65534, all capabilities dropped, no privilege escalation |
| Commands | 16 concurrent per lease, 10 minutes each, empty stdin |
| Arguments and output | 128 KiB of arguments, 1 MiB each for stdout and stderr |
| Lifetime | 110 minutes, with a finite two-hour container command and automatic removal as a fallback |

For eight independent agents per review, set `REVIEWER_WORKERS=1` with one broker. The broker buffers command output to enforce byte limits. A disconnect, timeout or overflow closes the entire lease. Failed removal or unverifiable ownership stops further admission. Stop the service cleanly before replacing a worker. After a crash or cleanup failure, recycle the disposable environment and discard its staging storage. A new process does not adopt earlier containers. No automated cleanup targets unrecognized containers.

## Verification without Docker

```sh
go test -race ./deploy/sandbox
go test ./deploy/sandbox -run '^$' -fuzz FuzzTranslate -fuzztime 20s
```

These tests use synthetic checkouts, a Unix socket and an in-memory engine double. They exercise protocol translation, rejection, ownership, resource controls, cleanup and concurrent leases. Run the provisioning checks and a synthetic review to validate the real deployment.
