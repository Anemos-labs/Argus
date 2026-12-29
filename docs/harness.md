# Sleipnir review harness

Argus uses the same `internal/harness` package for reviews and live evaluation. Default reviews and all live benchmark trials request [GPT-6.3 Astra](https://developers.openai.com/api/docs/models/gpt-6.3-astra) with medium reasoning effort through the ChatGPT plan. Every child uses the same route. Trials can vary the task, depth, team size and sandbox image without changing the model. Projects can separately opt into a paid Heimdallm roster.

## Compatibility

Use [Sleipnir v1.22.2](https://github.com/Anemos-labs/Sleipnir/releases/tag/v1.22.2). Preflight runs only `version` and `run --help` on the trusted executable in a temporary empty home. It checks the release and the flags for delegation, reasoning, permissions, sandboxing and event output. It sends no model request and does not test authentication, Docker or plan availability.

The installed CLI can be checked offline from the Argus source tree.

```sh
ARGUS_TEST_CLI="$(command -v sleipnir)" go test -count=1 -run '^TestInstalledCLI$' ./internal/harness
```

For a release upgrade, check the [command reference](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/docs/CLI.md), [event emitter](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/session/sink.go) and [terminal result format](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/cmd/sleipnir/run.go) against the new tag. Update the pinned version and conformance fixtures together, then run the offline tests and a live synthetic review.

## Dedicated Astra login

On a guarded installation with managed providers, use [Settings → Review providers](provider-setup.md). The steps below apply to a separately provisioned login.

Create a service-specific [Sleipnir ChatGPT login](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/docs/PROVIDERS.md#authentication) in a private directory outside any repository or sandbox mount. Run the login as the account that owns that directory. A local setup can use the following commands.

```sh
profile="${XDG_STATE_HOME:-$HOME/.local/state}/argus/profile"
install -d -m 0700 "$profile" "$profile/.sleipnir" "$profile/state"
(
    cd "$profile" || exit 1
    HOME="$profile" SLEIPNIR_HOME="$profile/state" sleipnir login chatgpt
)
export REVIEWER_CHATGPT_FILE="$profile/.sleipnir/chatgpt.json"
```

The path must be absolute. Argus checks for a nonempty regular `chatgpt.json` file with mode `0600` in a directory with mode `0700`. The directory may also hold the login's locks and temporary renewal files. Omit `config.json` or use an empty object. Additional files, provider settings and role overrides are rejected.

Only Sleipnir reads the login. It needs write access to the dedicated directory for [atomic renewal and cross-process locking](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/chatgptauth/chatgptauth.go). Each run links the directory into a fresh home and stores session data separately. Keep the entire profile off the agent's workspace mount. Never copy a personal login or include its contents in diagnostics.

## Optional Heimdallm roster

When the operator enables this route, the selected project's review context is sent to an external inference marketplace. Confirm that each organization's handling requirements permit these providers before enabling a project. Sleipnir v1.22.2 uses [the Heimdallm API](https://staging.heimdallm.com/docs) at [`api-staging.heimdallm.com`](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/session/providers.go#L48) over HTTPS. Keep that destination disabled for deployments using Astra alone.

- Set `HEIMDALLM_API_KEY_FILE` to the absolute path of a regular file outside the checkout, owned by the process user with mode `0400` or `0600`. The file must contain a single key. Argus passes it to Sleipnir as `HEIMDALLM_API_KEY`. Each process gets a fresh home without a ChatGPT login.
- Set one to eight unique IDs of the form `heimdallm/author/model`. Use lowercase catalogue names with letters, digits, dots, underscores or hyphens. Routing expressions and URLs are rejected. An empty roster selects Astra.
- In delegated reviews each selected model runs its own coordinator and a share of the direct review workers. All groups run concurrently with different review questions. For example, eleven workers and three models yield groups of four, four and three workers, plus three coordinators. Worker identities remain scoped to each group. The model's default reasoning setting applies.
- A positive dollar budget is divided equally between the models, rounded down to a millionth of a dollar per group. Each CLI process receives its own `--budget-usd` value. A deadline applies to the entire review. A failed group, unexpected billing route, exceeded share or missing worker invalidates the result. The CLI can cross its limit while requests are already in flight. Use provider-side spend limits where a strict billing ceiling is required.

The offline conformance test uses a synthetic CLI. It checks concurrent groups, distinct model assignments, isolation and failure handling without accessing Heimdallm. It supplies no evidence of a particular model's quality or availability.

## Runtime boundaries

- `run --json` reads the task from stdin. The Astra profile uses `--model chatgpt/gpt-6.3-astra`, `--agent-model chatgpt/gpt-6.3-astra=review`, `--agents-depth 1` and `--effort medium`. Each Heimdallm process binds both model flags to its own selected ID. Specify the work kind `review` when requesting children.
- [Plan mode](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/docs/SECURITY.md) limits operations to read-only review. Git access stays local. Web, MCP and global memory are disabled. Argus requires a standalone checkout free of pre-existing `.sleipnir` state.
- In Docker sandbox mode, the harness explicitly selects a Docker image, defaulting to `golang:1.26.10-bookworm`, and never enables sandbox networking. An explicit image avoids [automatic dependency downloads](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/sandbox/sandbox.go). Preload images and pin them by digest for reproducible deployments. The engine may otherwise need registry access.
- The [file-only worker](file-only.md) uses a pinned executable with kernel restrictions and no shell or engine mount. [Restricted reviews](evidence.md) also omit the checkout and project memory.
- Only `DOCKER_HOST` and `HTTPS_PROXY` can pass through from the operator's environment. The harness supplies a dedicated home, state directory, fixed executable search path and isolated Git settings. The host still needs a separately isolated engine and egress policy. The CLI flags alone cannot isolate a Docker daemon.

## Reading a team result

**Requested** counts the worker slots allocated before launch. **Responded** counts distinct workers that completed a response. **Usable** counts the workers whose final response met the review schema. A coordinator does not count toward the worker total. Incomplete teams cannot publish a successful review.

**Nominated** counts distinct issues proposed by this model's coordinator, before combining the roster. **Corroborated** counts the actionable findings receiving at least one supporting vote from this model's workers. Two workers of the same model can agree. The list of supporting models shows how many distinct model groups voted for a finding. It is possible for a team's workers to support another coordinator's nomination.

Time and cost are separate measures. Token counts include each model's coordinator and all child responses, including unsuccessful attempts with recorded usage. A failed job may have incomplete usage. A zero on a failed job is not evidence that no requests were charged.

## Interpreting evidence

Astra accepts 8 to 32 workers. A Heimdallm roster accepts 8 to 256 total workers. With five models and 256 workers, the first gets 52 workers and each other model gets 51. All five groups must finish. The shared review timeout and budget still apply across all passes. In delegated mode a coordinator chooses when to spawn workers within a pass.

Restricted file-only Heimdallm reviews dispatch a wave of independent read-only tasks directly through Sleipnir. With enough pending work, 128 workers cover 16 passes concurrently and 256 cover 32. Each pass gets at least eight readers including every selected model. A short final wave distributes the full team across the remaining passes. Provider queues, timeouts and spending limits can reduce actual overlap.

A separate round asks each model for one final check per eligible pass. Invalid assessments leave the affected pass unverified. After a reconciled worker session, Argus keeps complete answers and retries only failed, empty or interrupted slots once within the original deadline and remaining model share. An incomplete answer never counts as a vote, even if its continuation resembles a complete response. Missing assignments leave their passes unverified. A failed process, mismatched roster or missing cost ledger stops further dispatch. All rounds draw from the same deadline and remaining budget. The dashboard counts dispatched requests awaiting a response as active and updates verified paths after validation, once all pieces of each path have passed. The restricted launcher reports usage for every provider turn. Only the completed child report can supply the vote for its assignment. An offline release test sends 129 turns through the pinned launcher and the Argus parser and requires 128 unique final answers. The pinned build also tests 256 simultaneous requests with a synthetic provider that holds every reply until all workers arrive.

Argus counts distinct non-coordinator IDs with a completed response containing output tokens. This establishes participation. It cannot prove simultaneous activity, independent reasoning or adequate coverage. A valid delegated stream needs a coordinator response, a successful terminal result, the requested number of responding workers and the expected billing route. The review layer separately checks the workers' answers.

Answer text stays in memory for structured extraction. For each tracked participant the parser keeps the latest completed turn with text. An interrupted retry, empty reply or tool call leaves the prior answer intact. A completed turn over 64 KiB invalidates that answer. The coordinator's terminal answer takes precedence. Never publish raw events, tool output or answers. Unfinished runs, model changes and reported effort adjustments invalidate a trial. [Sleipnir can adjust rejected effort settings](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/docs/PROVIDERS.md#reasoning-effort). Its event stream cannot independently attest every provider request.

The [terminal result](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/session/session.go) carries coordinator token counts and whole-session prices. Argus adds worker response usage and includes cache reads and writes in the input total. Auxiliary requests outside these events may be absent. A plan run has zero per-token charges. Its list-price estimate can be unavailable or zero. The dollar budget does not cap subscription usage, so enforce a wall-clock timeout and limit parallel trials.
