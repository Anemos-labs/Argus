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
- In delegated reviews each selected model runs its own coordinator and a share of the direct review workers. All groups run concurrently with different review questions. For example, eight workers and three models yield groups of three, three and two workers, plus three coordinators. Worker identities remain scoped to each group. The model's default reasoning setting applies.
- A positive dollar budget is divided equally between the models, rounded down to a millionth of a dollar per group. Each CLI process receives its own `--budget-usd` value. A deadline applies to the entire review. A failed group, unexpected billing route, exceeded share or missing worker invalidates the result. The CLI can cross its limit while requests are already in flight. Use provider-side spend limits where a strict billing ceiling is required.

The offline conformance test uses a synthetic CLI. It checks concurrent groups, distinct model assignments, isolation and failure handling without accessing Heimdallm. It supplies no evidence of a particular model's quality or availability.

## Runtime boundaries

- `run --json` reads the task from stdin. The Astra profile uses `--model chatgpt/gpt-6.3-astra`, `--agent-model chatgpt/gpt-6.3-astra=review`, `--agents-depth 1` and `--effort medium`. Each Heimdallm process binds both model flags to its own selected ID. Specify the work kind `review` when requesting children.
- [Plan mode](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/docs/SECURITY.md) limits operations to read-only review. Git access stays local. Web, MCP and global memory are disabled. Argus requires a standalone checkout free of pre-existing `.sleipnir` state.
- In Docker sandbox mode, the harness explicitly selects a Docker image, defaulting to `golang:1.26.10-bookworm`, and never enables sandbox networking. An explicit image avoids [automatic dependency downloads](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/sandbox/sandbox.go). Preload images and pin them by digest for reproducible deployments. The engine may otherwise need registry access.
- The [file-only worker](file-only.md) uses a pinned executable with kernel restrictions and no shell or engine mount. Every [PR review](evidence.md) uses an empty workspace. Public PRs, forks, bots and unverified authors also exclude saved notes.
- Only `DOCKER_HOST` and `HTTPS_PROXY` can pass through from the operator's environment. The harness supplies a dedicated home, state directory, fixed executable search path and isolated Git settings. The host still needs a separately isolated engine and egress policy. The CLI flags alone cannot isolate a Docker daemon.

## Reading a team result

**Requested** counts the worker slots allocated before launch. **Responded** counts distinct workers that completed a response. **Usable** counts the workers whose final response met the review schema. A coordinator does not count toward the worker total. Incomplete teams cannot publish a successful review.

**Nominated** counts distinct issues proposed by this model's coordinator, before combining the roster. **Corroborated** counts the actionable findings receiving at least one supporting vote from this model's workers. Two workers of the same model can agree. The list of supporting models shows how many distinct model groups voted for a finding. It is possible for a team's workers to support another coordinator's nomination.

Time and cost are separate measures. Token counts include each model's coordinator and all child responses, including unsuccessful attempts with recorded usage. A failed job may have incomplete usage. A zero on a failed job is not evidence that no requests were charged.

## Interpreting evidence

Every live PR has a limit of eight simultaneous independent reviewers per file. With one model and one small change, Argus requests eight reviews followed by one verification. A parallel Heimdallm pass can also make one shared request to select supporting context. A file that needs several passes is processed in separate rounds. Each round can use another eight reviewers. Retries, coordinator turns and verification can increase total calls. The original timeout, budget and voting requirements still apply.

In **Models and limits**, **Concurrent reviewers** sets the maximum shared across files for parallel Heimdallm work. It accepts 8–256. For example, five models and a limit of 256 provide up to 52 slots for the first model and 51 each for the others. Every model must contribute. Astra and the Docker gateway run one pass at a time with eight independent readers. Existing higher saved limits stay available when switching back to parallel reviews. The editor warns before a provider change would replace an incompatible saved value. Standalone evaluation profiles keep their own team sizes.

File-only Heimdallm PR reviews normally use one native Sleipnir queue per model. Freed slots take the next assignment within the queue. The configured team is a ceiling on concurrency. Each wave admits up to four assignments per slot, capped at 512 assignments. Separate sections of the same file never run in one wave. Deep reviews normally use four readers per pass. Other depths use three. Every selected model is represented, so larger rosters can increase these counts. A short wave can use up to eight readers per pass. For example, 128 slots with one model at deep depth can work through 512 assignments across 128 passes.

Every reader checks all assigned changes. To spread attention across a
group, Argus gives each file a starting reviewer. Extra readers can
start at another edit in the same file. When a pass has fewer readers
than perspectives, one reader can check several aspects, such as a user
action and what happens when two requests overlap.

**Selecting context** appears before parallel review when the pass has room for supporting code and more than one searchable file. Each eligible pass gets one selection task distributed across the configured models. Argus reserves a proportional share of the remaining budget for those tasks and charges their usage to the same review. Search responses earn no votes and cannot introduce findings. All readers and the verifier get that selection. In deep reviews with six to eight readers per pass and room in the budget, Argus splits the existing assignments into two rounds. Each early reader can request one more supporting excerpt by name or location. The second round and verifier can see that additional code. The second round gets pointers to valid changed lines raised in the first, without the earlier answers or vote counts. See [how lookups work](briefing.md#additional-lookups).

Argus checks the size of each queue before sending it to a worker. If
the request exceeds 8 MiB in transit or 40 MiB when expanded, Argus
divides the queue between whole assignments. It validates every part
before sending the first one. Parts run in order on the same model with
a shared deadline and budget. This adds no AI requests or votes. Replies,
including missing answers, keep their original positions.

Each assignment allows one provider completion with a limit of 4,096 output tokens. This ceiling includes reasoning tokens when the provider reports them as part of the output. The review budget stays the same. In native batches, Qwen4 and `heimdallm/tencent/hy4-flash` request direct answers with [reasoning effort](https://staging.heimdallm.com/docs/api/chat) set to `none`. Only Qwen4 also requests JSON object mode. Other models use the adapter’s advertised options. The restricted launcher supplies a compact read-only role. On large diffs Argus groups paths by the space needed to return their names as JSON and limits optional map links to the files in each assignment. This can increase the pass count without excluding any files. Only a reconciled session can retry missing assignments, once, under the same deadline and budget. A process failure, mismatched roster or missing ledger stops further dispatch. Timed-out and truncated answers cannot supply votes.

Argus discards malformed worker answers, missing checks and invalid line references. Once a path has enough readers, a lead from each selected model can check the group. Each credited path needs three independent readers for deep reviews or two for other depths, plus a final check. Every selected model must have a worker on the retained work. Findings still require independent corroboration.

Argus can [retry an incomplete final check](evidence.md#when-a-final-answer-fails) once. This includes a single truncated response with a complete usage report. It counts toward provider usage and the same budget and deadline. It adds no reviewers. If the provider fails on that request, Argus stops launching work and keeps results already verified in the group.

If only some paths meet those rules, Argus keeps the verified sections and their findings. The report counts that group as one partial pass. An invalid line in the final assessment disqualifies the affected path. If Argus cannot tie an error to an assigned path, it cannot separate the results.

A parallel group can split once. Argus sends only the missing pieces for fresh review when it has retained verified results. If there are no usable results or findings to keep, it can split the entire group. Either way, retries share the original time and budget. A path counts as verified only once all its sections pass. See [what a missed file means for merging](review-trust.md#if-argus-misses-a-file).

Active requests are dispatches awaiting an outcome. Replies, accepted answers, verified paths and provider turns measure different things. Output includes provider-reported reasoning and discarded attempts. A zero reasoning count means no reasoning tokens were reported. Path totals update after the verification round once all pieces pass.

Offline release tests replay 128 unique answers through the pinned launcher and parser, hold 256 simultaneous requests until all arrive, and check that assignment 129 can start while assignment one is still running in a 320-task queue.

Argus counts distinct non-coordinator IDs with a completed response containing output tokens. This establishes participation. It cannot prove simultaneous activity, independent reasoning or adequate coverage. A valid delegated stream needs a coordinator response, a successful terminal result, the requested number of responding workers and the expected billing route. The review layer separately checks the workers' answers.

Answer text stays in memory for structured extraction. For each tracked participant the parser keeps the latest completed turn with text. An interrupted retry, empty reply or tool call leaves the prior answer intact. A completed turn over 64 KiB invalidates that answer. The coordinator's terminal answer takes precedence. Never publish raw events, tool output or answers. Unfinished runs, model changes and reported effort adjustments invalidate a trial. [Sleipnir can adjust rejected effort settings](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/docs/PROVIDERS.md#reasoning-effort). Its event stream cannot independently attest every provider request.

The [terminal result](https://github.com/Anemos-labs/Sleipnir/blob/v1.22.2/internal/session/session.go) carries coordinator token counts and whole-session prices. Argus adds worker response usage and includes cache reads and writes in the input total. Auxiliary requests outside these events may be absent. A plan run has zero per-token charges. Its list-price estimate can be unavailable or zero. The dollar budget does not cap subscription usage, so enforce a wall-clock timeout and limit parallel trials.
