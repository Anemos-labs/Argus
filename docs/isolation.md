# Run Argus with an isolated control plane

**The default deployment is offline.** It serves the UI, stores settings and accepts local administration over a private Unix socket. It has no network interface beyond loopback, published ports, Git client, model login, shell or Docker engine access. Live GitHub operations, reviews and model evaluations require the [separate live deployment](#live-review) and its external infrastructure.

| Boundary | Offline | Live review |
| --- | --- | --- |
| Browser | SSH to the admin socket | Same |
| GitHub deliveries | Disabled | Separate webhook socket behind a TLS reverse proxy |
| Reviewer network | Docker `none` | Shares a `none` namespace with the loopback proxy bridge |
| Outbound service access | None | Four pinned HTTPS destinations on a filtered network, with one optional provider |
| Execution | Static Go program | Sleipnir with a separate sandbox gateway or a kernel-confined file-only worker |
| Credentials | Private admin token and any saved app configuration | Also a dedicated Sleipnir login |

All long-running containers run as a non-root UID with all capabilities dropped, a read-only root filesystem, bounded memory, CPU and processes, no new privileges and no Docker engine socket. The host administrator and Docker daemon remain trusted. Keep the service data on a private encrypted filesystem. GitHub App settings can include a private key and webhook secret protected by filesystem permissions. Keep the state, work directories, login, backups and tokens out of source control and build contexts.

## Offline install

Use Linux, Bash, OpenSSH, Docker Engine, curl, GNU coreutils and flock. The build client also needs BuildKit and the Go toolchain specified in [go.mod](../go.mod). Use an ordinary non-root account with Docker access. These examples assume a conventional Docker Engine with direct UID mapping. For a remapped or rootless daemon, provision equivalent UID permissions on the host before deployment. Keep private directories at mode 0700 and secrets at 0600.

### Install on the Docker host

If the trusted checkout and Docker daemon are on the same Linux host, run the following from the checkout as a non-root user with Docker access. This creates an offline installation.

```sh
release=$(mktemp -d)
deploy/isolated/build.sh "$release/argus.tar"
deploy/isolated/install.sh "$release/argus.tar"
deploy/isolated/verify.sh
```

Continue with [Connect the browser](#connect-the-browser). To build on a separate client, follow the remote procedure below.

### Install from another machine

Run the following from the repository root on the build client. Set `SSH_HOST` to the intended SSH destination. Verify the host key and use a trusted checkout. Set the build architecture to `arm64` for an ARM64 server.

```sh
release=$(mktemp -d)
deploy/isolated/build.sh "$release/argus.tar" amd64
ssh "$SSH_HOST" 'umask 077 && mkdir -p "$HOME/.local/share/argus-release"'
scp "$release/argus.tar" "$release/argus.tar.sha256" \
  deploy/isolated/common.sh deploy/isolated/prepare.sh \
  deploy/isolated/install.sh deploy/isolated/verify.sh \
  "$SSH_HOST:.local/share/argus-release/"
ssh "$SSH_HOST" 'cd "$HOME/.local/share/argus-release" && bash install.sh argus.tar'
```

The packaging path disables Go module downloads, builds a static Linux executable, sends only the binary and build recipe to Docker, and creates a scratch image. The UI and image label carry the short Git revision with a `-dirty` suffix for uncommitted changes to the Go application. Set `ARGUS_VERSION` to an explicit release identifier when building from a source archive or through Compose. The installer checks the bundled SHA-256 manifest for transfer damage. Authenticity comes from the trusted build and SSH connection. Never load an archive from an untrusted source.

The host service defaults to `argus` with data in `$HOME/.local/share/argus`. For a separate deployment choose a unique `ARGUS_CONTAINER` and short absolute `ARGUS_HOME`. Set them consistently on the host. The installer creates the admin token once. A subsequent install stages the new image, replaces only a matching managed container, checks isolation and socket health, and restores the previous container on failure. Back up state before upgrading. Image rollback keeps the existing data directory and cannot undo a data migration.

### Connect the browser

```sh
deploy/isolated/tunnel.sh "$SSH_HOST" 7381
```

Open [Argus on loopback](http://127.0.0.1:7381/) while the command is running. For a custom remote data location set `ARGUS_REMOTE_SOCKET` to the absolute remote path ending in `/run/admin.sock`. Admin login uses the token in `$ARGUS_HOME/admin.token` on the host. Transfer it privately using a password manager or encrypted channel. Keep it out of URLs, shell history, chat and logs. Closing the tunnel removes the local listener. SSH must permit local forwarding to Unix sockets. No remote HTTP port or LAN firewall opening is required.

You can paste the admin token or choose a private local copy with **Choose token file**. The installer creates only the server copy. If you keep a client copy, one possible location is `~/.local/share/argus-reviewer/admin.token`, with the directory set to mode 0700 and the file to 0600. The picker reads a single small text file locally and clears the file selection. It accepts a token of 32–512 printable ASCII characters without internal spaces. Only **Sign in** sends the value to the console. Avoid shared computers. The token grants access across organizations.

The tunnel uses [OpenSSH local forwarding](https://man.openbsd.org/ssh.1#L) to a Unix socket. Binding only to loopback limits reachability to processes on the client PC. Login still matters on shared machines. Never expose the admin socket through the public webhook proxy.

### Verify or use Compose

Run `bash verify.sh` in the host release directory to check the managed container, mounts, limits, user, dropped capabilities, ports, network mode, token permissions and socket health. On a Linux build client, `deploy/isolated/smoke.sh` exercises a disposable install, inspects the process capability mask, seccomp mode and network devices, checks the UI, rejects a damaged archive, and verifies restart and upgrade persistence.

The root [Compose file](../docker-compose.yml) provides the same offline limits when building from source. Run from a trusted checkout on the Docker host. Choose either the installer or Compose for a data directory. Keep a single writer per state directory.

```sh
export ARGUS_UID="$(id -u)" ARGUS_GID="$(id -g)"
deploy/isolated/prepare.sh
docker compose --env-file /dev/null up -d --build
deploy/isolated/verify.sh
```

The source build can fetch its digest-pinned Go image. The offline packaging path above works with the toolchain already present and no registry connection. Docker documents the [none network driver](https://docs.docker.com/engine/network/drivers/none/), [runtime constraints](https://docs.docker.com/engine/containers/run/) and [daemon trust boundary](https://docs.docker.com/engine/security/).

## Live review

Choose either [Linux namespace filtering](#linux-namespace-filtering) or an [externally filtered network](#externally-filtered-network) for outbound access. The default live profile requires the separate sandbox gateway. For reviews limited to reading project files, the Linux launcher also supports [file-only workers](#file-only-workers). The offline deployment never changes modes automatically. Stop the offline service before reusing its state or socket directories.

```text
browser ── SSH ── admin.sock ───────────────┐
GitHub ── TLS ingress ── github.sock ───────┤
                                            ▼
                                  Argus and Sleipnir
                                  ├── review.sock ── sandbox gateway profile only
                                  └── loopback proxy bridge
                                               │ Unix socket
                                               ▼
                                         egress broker ── filtered IPv4 HTTPS
```

### Provision the boundary

1. Set `ARGUS_HOME` to an absolute data root. Run `deploy/isolated/prepare-live.sh` as the dedicated service account on the destination. For file-only workers use `deploy/isolated/prepare-live.sh --file-only` and skip step 2.
2. For the gateway profile, follow the [sandbox gateway instructions](sandbox.md). The live image installs the restricted RPC program as `/usr/local/bin/docker`. It expects only the gateway socket at `$ARGUS_HOME/engine/review.sock`. Configure the same absolute `$ARGUS_HOME/work` path, service identity and immutable sandbox image digest on both sides. Run the gateway with a dedicated rootless engine in a disposable networkless worker environment with cgroup limits. The engine and work directories must both be owned by the service identity with mode 0700. Never substitute a Docker daemon socket.
3. For [UI-managed credentials](managed-upgrade.md), defer login setup until after startup. Otherwise provision the dedicated Sleipnir login as `$ARGUS_HOME/auth/chatgpt.json` with mode 0600. The folder must be 0700 and dedicated to this login. Leave `config.json` absent or use an empty JSON object. The reviewer needs directory write access for native refresh locks and atomic token rotation. The sandbox never receives this directory. Use the account authorized for Argus and keep personal Sleipnir state separate.
4. On a trusted operator machine with Go, resolve the four default service names. Use `resolve-heimdallm` for the managed and external Heimdallm profiles. Inspect the IPv4 destinations before deploying and refresh the pins if their DNS records change.

```sh
PINS=$(mktemp)
go run ./deploy/isolated/egress resolve > "$PINS"
```

5. Keep approved pins outside the repository. Exclude addresses belonging to the host, LAN or internal services, including publicly routed ranges used locally. The kernel enforces destination IPs. The trusted host controls routing and NAT. A public IPv4 address alone cannot prove where the host routes a packet.
6. Skip public ingress for manual reviews or [outbound checks](outbound-reviews.md). For signed events only, route the GitHub webhook endpoint through a TLS reverse proxy to `$ARGUS_HOME/webhook/github.sock`. The ingress must preserve the original request body and GitHub signature headers. It must never receive access to the admin socket, login directory or state.

Build on a trusted build machine. Both [live images](../deploy/isolated/Dockerfile.live) fetch the pinned Sleipnir v1.22.2 module and verify its content digest. They include Git for the reviewer and the synthetic evaluation corpus. Only the gateway image includes the RPC shim. The proxy uses a separate scratch image. The images contain no account credentials. For a disconnected host, transfer these images through the same trusted release channel using Docker image save and load.

### File-only workers

Use this profile for read-only reviews on Linux/amd64. It requires the [Linux namespace filter](#linux-namespace-filtering), Docker Compose 2.24.4 or newer with [`!override` support](https://docs.docker.com/reference/compose-file/merge/#replace-value), Landlock ABI 4 or newer, and seccomp. The container policy must permit installing the worker's additional restrictions. Keep the Docker seccomp profile enabled. Startup checks the pinned executable and kernel controls with a synthetic job and no provider login. If the check fails, the service refuses file-only startup.

Run the build on a trusted Linux/amd64 machine. Transfer `argus-egress:local`, `argus-kernel:local` and `argus-fileonly:local` to the target if needed. The [file-only build](../deploy/fileonly/compat/main.go) modifies a verified copy of Sleipnir to support the confined runtime. Review the included license and provenance under `/usr/local/share/licenses/sleipnir/` before use.

```sh
deploy/isolated/kernel.sh build-fileonly
```

On the target, complete the [shared provisioning](#provision-the-boundary) for file-only workers. Use the following commands for the default profile. For authenticated provider setup in the UI follow the [managed deployment guide](managed-upgrade.md).

```sh
export ARGUS_HOME
deploy/isolated/kernel.sh check
deploy/isolated/kernel.sh up-fileonly "$PINS"
```

The [overlay](../deploy/isolated/fileonly.yml) sets `ARGUS_WORKER_MODE=file-only`. It removes the sandbox image setting and the entire engine mount. This profile requires no gateway, Docker socket or worker image digest. The reviewer retains its private state, work directory, admin token, socket directories and dedicated login at `$ARGUS_HOME/auth`. Preparation also creates `auth/locks` with mode 0700 for login renewal. Keep unrelated files out of both directories.

The [worker launcher](../deploy/fileonly/main_linux_amd64.go) grants read-only access to the job’s empty PR workspace (or synthetic files in checkout evaluations), write access to a private session directory, and only the selected provider's authentication. It allows the pinned static executable and CA bundle. Network requests use the same private loopback proxy. The worker cannot run a shell or project tests. Its findings can cite verified changes, with no claim of execution. The trusted executable shares the reviewer's container and may still observe some filesystem metadata.

#### Verify a running file-only deployment

Run [verify-fileonly.sh](../deploy/isolated/verify-fileonly.sh) on the Linux Docker host as the service account, with the same `ARGUS_HOME` used for startup. The verifier uses Python 3 with the standard library. Match the startup profile by adding `--managed` for UI-managed credentials or `--heimdallm` for the external read-only key. Omit both for the default profile.

```sh
deploy/isolated/verify-fileonly.sh
```

The verifier selects the three `argus-guarded` containers by project and data directory labels. It checks their identities, resource limits, dropped privileges, exact mounts, network namespaces, proxy settings, public IPv4 pin lists and private socket permissions. It requires a healthy bridge, requests `/healthz` through the admin Unix socket and runs the packaged worker's synthetic isolation check. A mismatch, failed check or container replacement exits with a nonzero status. The verifier leaves the services running.

No login, key, pin file or service log is opened. The check makes no DNS queries, provider calls, webhook deliveries or LAN probes. It validates the configured addresses against the broker's public IPv4 rules. Confirm the ownership and routing of the approved addresses separately. The verifier relies on the broker's startup proof and bridge health status for firewall readiness. It does not reread the kernel rules or verify a real model session.

### Linux namespace filtering

The [kernel launcher](../deploy/isolated/kernel.sh) adds a firewall only inside a fresh broker network namespace. It uses Docker's existing bridge and requires no custom host firewall rules or pre-provisioned network. Use a local Linux Engine, Docker Compose with [`!reset` support](https://docs.docker.com/reference/compose-file/merge/#reset-value), normal UID mapping, seccomp, and a kernel with nftables and connection tracking. The Docker daemon and specified images must be trusted.

Run `build` on the trusted build machine to produce `argus-egress:local`, `argus-kernel:local` and `argus-live:local`. If needed, transfer those images to the target first. The `check` command exercises the real kernel in a newly created container with Docker networking set to `none`. It uses synthetic addresses, no outside connections, no credentials and no existing service data. It checks that the socket stays closed before verification, rejects mismatched namespace IDs, reads back the active rules, tests the private bridge and confirms restart discards the previous proof.

```sh
deploy/isolated/kernel.sh build
deploy/isolated/kernel.sh check
```

After completing the shared provisioning steps, set `ARGUS_HOME` to the private service directory, `ARGUS_SANDBOX_IMAGE` to the exact digest used by the worker and `PINS` to the reviewed destination file. Use the launcher for all guarded starts. Running the Compose overlay directly omits the one-shot verifier.

```sh
export ARGUS_HOME ARGUS_SANDBOX_IMAGE
deploy/isolated/kernel.sh up "$PINS"
```

The launcher enforces startup order.

1. Start only a fresh non-root broker with all capabilities dropped. Check its deployment label, identity and Docker network mode. Compare the [namespace device and inode](https://man7.org/linux/man-pages/man7/namespaces.7.html) with the launcher's. The broker waits on a per-start abstract Unix socket in its [own namespace](https://man7.org/linux/man-pages/man7/network_namespaces.7.html). Its proxy remains closed.
2. A disposable [helper](../deploy/isolated/Dockerfile.kernel) joins that exact [container network namespace](https://docs.docker.com/engine/network/#container-networks). It runs as UID 0 with only [`NET_ADMIN`](https://docs.docker.com/engine/containers/run/#runtime-privilege-and-linux-capabilities), a read-only filesystem, no service mounts and no credentials. It checks both namespace IDs again. The peers check each other's [Unix socket credentials](https://man7.org/linux/man-pages/man7/unix.7.html) and the expected policy.
3. The helper creates one [nftables](https://netfilter.org/projects/nftables/manpage.html) `inet` table in a single transaction. Input, output and forwarding default to drop. Only pinned IPv4 TCP destinations on port 443 and established replies from those addresses and port are accepted. DNS, IPv6 and all other IP traffic are blocked. An existing table, unsupported kernel, extra capabilities, stale proof or unexpected readback prevents activation. The helper never flushes rules or replaces a table.
4. The broker opens its private socket only after the helper verifies the installed table. The launcher waits for the helper to exit and checks the bridge before starting the reviewer. No privileged process stays running. The broker still enforces hostname and TLS checks independently.

The launcher checks the webhook socket and requires an HTTP 200 from the admin socket's `/healthz` endpoint. On startup failure it attempts to stop the stack it created. To stop, recover after an interruption, change pins, or switch worker modes, run `deploy/isolated/kernel.sh down` with the same `ARGUS_HOME`. This works for both worker modes, including the optional provider, without the old pins or digest. It preserves state and keys. After shutdown, use `up` or `up-fileonly` with the reviewed pins. Automatic restarts are disabled. A fresh broker must complete verification after each reboot or failure. Verify the provider login, GitHub App installation and selected worker separately before enabling production repositories.

### Externally filtered network

For [live.yml](../deploy/isolated/live.yml) without the kernel launcher, provision an **external filtered Docker network** dedicated to the broker. Deny access to the gateway host, LAN, internal subnets, metadata services, other containers, IPv6 and the deployment's own public IPs. Permit only outbound IPv4 TCP 443 to the approved addresses and return traffic. Include host input and forwarded traffic in the policy. Verify the firewall independently. The default Docker bridge alone is insufficient.

Set `ARGUS_EGRESS_NETWORK` to the pre-provisioned network name and `ARGUS_SANDBOX_IMAGE` to the local digest accepted by the gateway. Keep the approved pin file outside the repository on the target machine. Include the project Compose files there. In this example `PINS` points to the absolute path of that file.

```sh
export ARGUS_UID="$(id -u)" ARGUS_GID="$(id -g)"
export ARGUS_HOME="$HOME/.local/share/argus"
export ARGUS_EGRESS_NETWORK ARGUS_SANDBOX_IMAGE
docker compose -f deploy/isolated/live.yml --env-file "$PINS" config --quiet
docker compose -f deploy/isolated/live.yml --env-file "$PINS" build broker reviewer
docker compose -f deploy/isolated/live.yml --env-file "$PINS" up -d --no-build
docker compose -f deploy/isolated/live.yml --env-file "$PINS" exec -T bridge /argus-egress ready
```

The readiness command confirms the bridge passes a deliberately disallowed request to the broker and receives a denial. It contacts no outside service. It does not prove host firewall configuration, GitHub App installation, provider access, model availability or successful PR review. Check the admin console over SSH, configure the GitHub App and verify delivery and a known review in an authorized test repository before enabling production projects.

### Optional Heimdallm team

The default deployment has no Heimdallm key mount or route. For [UI-managed credentials](managed-upgrade.md), use the guarded file-only profile with `--managed` and skip manual key provisioning. For the external-key profile, provision an authorized service key at `$ARGUS_HOME/heimdallm.key` as a regular file owned by the service UID, mode 0400 or 0600. Keep it outside the ChatGPT login directory. The [explicit overlay](../deploy/isolated/heimdallm.yml) mounts only this file read-only at `/run/secrets/heimdallm`. The container receives the file path in `HEIMDALLM_API_KEY_FILE`. Never pass the key as a Compose variable or build argument.

The additional host is `api-staging.heimdallm.com`, the endpoint in [Sleipnir v1.22.2](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/session/providers.go#L43-L48) and the [Heimdallm API documentation](https://staging.heimdallm.com/docs). Verify the destination and the project's data-sharing policy before enabling this team. Generate the expanded pins on the trusted machine and inspect the added addresses.

```sh
PINS=$(mktemp)
go run ./deploy/isolated/egress resolve-heimdallm > "$PINS"
```

For an external read-only key with Linux namespace filtering, start a fresh deployment with `deploy/isolated/kernel.sh up "$PINS" --heimdallm` or `deploy/isolated/kernel.sh up-fileonly "$PINS" --heimdallm`. The launcher rejects additional provider pins unless an eligible provider profile is selected. For the external network profile, update the external firewall and use the same overlay for each Compose command.

```sh
docker compose -f deploy/isolated/live.yml -f deploy/isolated/heimdallm.yml --env-file "$PINS" config --quiet
docker compose -f deploy/isolated/live.yml -f deploy/isolated/heimdallm.yml --env-file "$PINS" up -d --no-build
```

The overlay enables a separate broker mode. Merely setting an environment variable on the default broker cannot authorize this destination. Select the intended team in the UI. To revoke access, revert to the base live configuration, remove the additional firewall permission and rotate the service key.

### What the egress policy enforces

The bridge listens only on `127.0.0.1:18080` in the reviewer's networkless namespace. It forwards to a private socket shared only with the broker. By default the broker permits HTTPS CONNECT on port 443 for exactly `github.com`, `api.github.com`, `api.openai.com` and `auth.openai.com`. Sleipnir v1.22.2 uses the third host for its built-in ChatGPT plan transport and the fourth for native login renewal. Regenerate pins when upgrading from a profile using the browser host. It checks the TLS server name with Go's [ClientHello parser](https://pkg.go.dev/crypto/tls#ClientHelloInfo) and forwards the original bytes. Clients retain certificate validation. No private CA, decryption or request logging is involved.

The broker dials pinned IPv4 literals, never performs DNS at request time, and rejects [special-use address ranges](https://www.iana.org/assignments/iana-ipv4-special-registry/iana-ipv4-special-registry.xhtml). Invalid pins block startup. An unapproved CONNECT target, a mismatched server name or malformed TLS is denied before any upstream dial. The application cannot use arbitrary ports or hosts. The policy allows traffic to the approved services and cannot inspect encrypted URLs or enforce per-repository access. The namespace firewall or external network policy constrains the broker itself. Keep its approved destinations synchronized with the broker configuration.

Run `go test -race ./deploy/isolated/egress` for the policy, TLS forwarding and socket tests. All test traffic stays in memory or on loopback.

The optional `deploy/isolated/smoke-live.sh` integration test needs Linux, Docker Compose with `!reset` support and jq. Its build phase can fetch the pinned external build dependencies. The runtime test then disables networking even for the broker, verifies the provider overlay with a synthetic key, checks the packaged fixtures and restricted client, and logs in to the actual UI API over a temporary Unix socket. It performs no GitHub or model requests and removes its disposable stack afterward.

## Local development without Docker

For a read-only sample, run `go run ./cmd/argus demo`. To exercise the offline admin service with temporary state instead, use a private directory and keep its token out of shell history and source control.

```sh
umask 077
state=$(mktemp -d)
openssl rand -hex 32 > "$state/admin.token"
REVIEWER_STATE="$state" REVIEWER_ADMIN_TOKEN_FILE="$state/admin.token" go run ./cmd/reviewer
```

Sign in through the loopback URL shown by the service. Choose the token file in the temporary directory. Only **Sign in** submits it. Stop the server when finished and remove the temporary state when you no longer need it.

## Upgrading from Reviewer

- The old container mounted the host Docker socket. Start a new isolated deployment and retire that mount. The original Compose environment is incompatible.
- `REVIEWER_LIVE` defaults to false. Use the UI for project policy, independent model selection and job management. Keep listeners, service secrets, deployment boundaries and the worker count in deployment configuration. See [the example environment](../.env.example).
- The default mention is `@argus review`. Set `REVIEWER_BOT=reviewer` to retain the previous command. Legacy arbitrary environment forwarding, network-enabled sandboxes, retained clones and role overrides are no longer used.
- The harness uses Sleipnir v1.22.2's supported read-only `run` command. Each PR uses an ephemeral home and an empty worker directory. The previous built-in scan and reproduction workflow has been replaced with independent policy and behavior checks.
