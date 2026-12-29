# File-only review worker

Choose this optional Linux/amd64 profile when a review can run from source files and the prepared PR context. The trusted Sleipnir process can read the checkout. It cannot run a shell, invoke Git, compile a project, execute project tests or change the checkout. A review from this profile cannot attest that a command passed. Use the [separate rootless worker](sandbox.md) for reviews requiring commands.

## Deployment boundary

Follow the [isolation guide](isolation.md) to prepare a dedicated worker and approved egress pins. Select `prepare-live.sh --file-only`, `kernel.sh build-fileonly` and `kernel.sh up-fileonly "$PINS"` from [deploy/isolated](../deploy/isolated/). The [Compose overlay](../deploy/isolated/fileonly.yml) selects `ARGUS_WORKER_MODE=file-only` and omits the Docker worker socket and image setting. Use the same mode for any comparison runs. The [benchmark CLI](benchmarks.md) selects this launcher with `-file-only`.

Run the worker as a nonroot UID and GID with all capabilities dropped, a read-only image, no new privileges, a private writable `/tmp`, and explicit memory, CPU, process and disk limits. Keep the Docker socket, host directories and other projects out of this worker. Only the trusted service should choose the working directory, home, provider, CLI arguments and proxy. Use a disposable, standalone checkout without pre-existing Sleipnir settings or Git credentials. Keep it immutable while reviews run.

The launcher requires [Landlock ABI 4 or later](https://docs.kernel.org/userspace-api/landlock.html), [seccomp filters](https://docs.kernel.org/userspace-api/seccomp_filter.html), [close_range](https://man7.org/linux/man-pages/man2/close_range.2.html) and [execveat](https://man7.org/linux/man-pages/man2/execveat.2.html). The container runtime must permit these operations. A host security policy can block them even on a recent kernel. Keep the outer security policy enabled. If any required operation fails, leave this profile disabled.

Landlock restricts opening files and listing directories. It leaves some [path metadata queries](https://docs.kernel.org/userspace-api/landlock.html#filesystem-flags) outside that boundary. The Go runtime needs `stat` on paths, so the trusted binary could still learn whether a guessed path exists and some of its metadata. Use a separate per-job filesystem namespace wherever names or metadata are sensitive. The bundled profile shares a container with the trusted Argus service. That service mounts its state and admin token. The confined child gets no file-content grant for either. The launcher cannot make authorized source or the selected provider credential confidential from Sleipnir itself.

## Readiness

Run `/usr/local/bin/argus-fileonly check` inside the intended worker container. Exit zero and `file-only isolation verified` mean the launcher did all of the following.

1. Created a disposable synthetic checkout, login directory, home and session under `/tmp`. The restricted child receives no provider credential.
2. Verified nonroot identity, empty capability sets, a single active loopback interface, a root-owned regular CA bundle and a root-owned pinned static Sleipnir ELF.
3. Installed no-new-privileges, Landlock and a default-deny seccomp filter. Tested checkout reads, denial of checkout writes and mode changes, denial of an unrelated file read and UNIX sockets, plus creation and locking of temporary files in private storage.
4. Executed `sleipnir version` from the checked file descriptor and observed exit zero within 15 seconds.

The check makes no provider request and does not confirm proxy reachability, login freshness, model access or response quality. The service should separately check the supported Sleipnir release and flags. A launcher setup failure exits 125. A launched review preserves the CLI exit status. Require both successful process completion and the expected complete JSON result before accepting a review. Never retry a failed confinement check by launching the CLI directly.

## Runtime contract

| Input | Required behavior |
| --- | --- |
| Command | Run `/usr/local/bin/argus-fileonly` with the harness-generated `run --json` arguments, `--mode plan`, `--git local`, `--no-mcp --no-web --no-memory`, an explicit model and one delimited goal. The launcher rejects unknown flags and command-sandbox options. |
| Working tree | Use `$REVIEWER_WORK/job-*/src` as the actual current directory. The containing job directory must be private, owned by the worker and mode 0700. The launcher trusts the service’s choice of job, checks the canonical layout and grants read/list access only to this checkout. |
| Session | Use a fresh sibling `argus-home-*` as `HOME`, with `SLEIPNIR_HOME=$HOME/state`. Both must be mode 0700. All three temporary-directory variables point to a fresh private directory below this home. The caller removes the entire home when the process exits. |
| Dedicated login | Mount only the service login at `/run/argus-auth` and link `$HOME/.sleipnir` directly to that path. The directory must be canonical, mode 0700 and owned by the worker. Keep `chatgpt.json` a regular, single-link file owned by that UID at mode 0600. The launcher creates or validates the private `locks` directory. The provider can atomically refresh its login. |
| Optional keyed provider | Pass only the explicitly selected `HEIMDALLM_API_KEY` through the harness environment. This path receives no Landlock grant for the dedicated login. Use a separate home per process. |
| Network | Without a proxy all socket creation is denied. With `HTTPS_PROXY=http://127.0.0.1:18080`, the launcher requires a namespace containing only active loopback. The filter admits only IPv4 TCP client sockets and Landlock limits connections to port 18080. The surrounding namespace limits destination IPs. Keep the namespace isolated for the full job and restrict the upstream CONNECT broker to approved destinations. |
| Streams | Use pipes or `/dev/null` for stdin, stdout and stderr. Go’s `exec.Cmd` with a reader, buffered writers or nil streams works. Regular files, terminal devices and sockets fail the stream check. All other inherited descriptors close on exec. |

The policy grants read and execute access to the exact verified Sleipnir inode, read access to `/etc/ssl/certs/ca-certificates.crt`, and write access only to the private home and selected login. The syscall filter denies permission changes, arbitrary process creation, link creation, `readlink`, device ioctls, executable memory mappings and network listeners. Go runtime threads share the process restrictions. Any unrecognized syscall fails closed. The filter cannot substitute for outer resource limits, safe file mounts or a restricted broker.

## Build and provenance

Use a separate build stage for this profile. The ordinary sandboxed CLI and module cache stay unchanged. From the repository root, build with the pinned Go toolchain and disable cgo.

```sh
export CGO_ENABLED=0
go mod download github.com/anemos-labs/sleipnir@v1.22.2
go run ./deploy/fileonly/compat \
  "$(go env GOMODCACHE)/github.com/anemos-labs/sleipnir@v1.22.2" \
  /tmp/argus-sleipnir /out
go build -C /tmp/argus-sleipnir -mod=readonly -trimpath -buildvcs=false \
  -ldflags='-s -w -buildid= -X main.version=v1.22.2' \
  -o /out/sleipnir ./cmd/sleipnir
go test -C /tmp/argus-sleipnir -mod=readonly -trimpath -buildvcs=false \
  -run '^TestArgus' -count=1 -timeout=90s ./internal/session
go build -trimpath -buildvcs=false \
  -ldflags="-s -w -buildid= -X main.sleipnirSHA256=$(sha256sum /out/sleipnir | cut -d' ' -f1)" \
  -o /out/argus-fileonly ./deploy/fileonly
```

Install the two root-owned executables at mode 0555 under `/usr/local/bin`. Ship and prominently display the complete `/out/SLEIPNIR-LICENSE` and `/out/SLEIPNIR-PROVENANCE` with this modified build. The packaged image installs them as `LICENSE` and `PROVENANCE` under `/usr/local/share/licenses/sleipnir/`.

The [pinned source](https://github.com/Anemos-labs/Sleipnir/tree/v1.22.2) has Go module checksum `h1:gLeTZDlJ6QH1Dmt61y9rYwJz7iLG8n6EJr+mT6VQOuk=`. The build helper verifies the [Go h1 directory checksum](https://pkg.go.dev/golang.org/x/mod/sumdb/dirhash#Hash1) across the entire copied tree before editing. A different release, cache edit, existing staging directory or ambiguous replacement aborts preparation.

The isolated CLI keeps the upstream release number for protocol checks. Its separate provenance notice describes the changes.

- The login refresh writer and session metadata writer verify that newly created temporary files already have mode 0600, one link and the worker’s UID. Neither writer tries to change permissions.
- Renewal verifies the exact home alias and dedicated directory identity, then uses the upstream shared file lock with one canonical path across process homes. A failure to acquire the lock aborts renewal.
- The Git guard uses the pinned startup path after verifying `argv[0]`. It does not need to read a process symlink. The kernel still prevents launching Git or any hook.
- A launcher-only `--evidence-only` prefix selects [restricted tools](restricted-tools.md). The model sees no tools except the read-only delegation control in a delegated coordinator's session. Ordinary jobs do not receive this prefix.

Sleipnir v1.22.2 uses the [Business Source License 1.1](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/LICENSE). The terms permit modification, redistribution and non-production use. While the production restriction applies, the additional use grant requires combined annual revenue for the user and affiliates below US$10 million in the last completed fiscal year. Other production use requires commercial permission. Check the linked terms, including the change date and the requirement to display the license on copies.

## Independent tests

Run `go test -race ./deploy/fileonly/...` as an unprivileged Linux/amd64 user. The kernel tests build a static stand-in, create synthetic temporary trees and use two temporary TLS listeners on loopback. They exercise descriptor removal, private state, login replacement, offline and allowed-port behavior, unrelated-file denial, checkout immutability, restricted process creation, Go thread creation and error propagation. Additional tests verify that separate homes contend for the same synthetic login lock. No test needs a provider credential or external model request. Kernel-dependent tests skip on unsupported hosts. Production readiness always fails when a required control is missing.
