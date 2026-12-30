# Argus

Argus is a self-hosted GitHub App that checks pull requests for changes that could break behavior or violate project rules. Independent reviewers inspect the changes. Argus checks their evidence, shows which files they verified and can post findings or a merge check on GitHub.

[Check a local change](docs/local-check.md) · [Try the console offline](#try-the-console) · [Connect GitHub](#connect-github) · [Choose what blocks a merge](#decide-what-blocks-a-merge)

## Before opening a PR

Run `go install ./cmd/argus` from this checkout. In the project you're editing,
use [`argus check`](docs/local-check.md) to find related tests, affected callers
and review gaps. Use `argus check --staged` for the next commit or
`argus check --base main` for the branch.

For the entire codebase, run `argus scan` on the committed revision or choose
[Repository scan](docs/repository-scan.md) in the console to explore the
saved default branch. These local checks use no model credits.

## What does a reviewer see?

Suppose a PR changes a rounding rule in `CalculatePrice`. The change may be one line. To check its effect, Argus can supply the checkout code that calls it, a test for a discounted basket and the documented rounding rule.

| Question | What Argus does |
| --- | --- |
| Just the last commit? | Compares the proposed revision with the [Git merge base](https://git-scm.com/docs/git-merge-base), a common ancestor of the PR and its target branch. This covers the combined changes across commits. Reviewers get the added and removed lines for their assignment. |
| What about files outside the diff? | Searches the proposed revision for related source, tests and docs. The service reads Git objects. Each isolated reviewer gets [selected excerpts](docs/briefing.md) with file names and line numbers. |
| Can a model ask for more? | On eligible parallel Heimdallm passes, one model can ask for up to four additional identifiers or locations. Argus looks them up in the screened revision and shares the results with the reviewers. |
| What about older code? | Earlier versions are off by default. To include them on future reviews, enable [Include earlier versions of changed files](docs/briefing.md#earlier-versions) once for the project. This can send deleted code to your provider. |
| How do I check what happened? | In the report, **Supporting context** counts the excerpts Argus prepared. **Review coverage** shows what passed verification on parallel runs. A file on the dependency map may never have reached a reviewer. |

[Public and private PR reviewers work in an empty workspace](#review-access-and-approval), without the checkout or Git credentials. The file-only worker also disables shell access. Approving a public revision starts a review with those limits in place.

### Will Argus remember a developer's explanation?

On a finding, **[File history](docs/finding-history.md#see-earlier-findings-on-a-file)** shows earlier findings and ratings on that file across retained PRs. It stays local. To let reviewers check short maintainer explanations against the next push, enable **[Use resolved discussions on the same PR](docs/briefing.md#resolved-discussions)** once in project settings. For a convention that should last across private PRs, [write a project note](docs/memory.md).

## Follow a review

1. **Find the PR.** Paste its GitHub link into **Search** (Ctrl+K or ⌘ K). **Run review** also accepts `42`, `#42` or `owner/repo#42`. [Preview the commits](docs/review-workflow.md#finding-a-pull-request) before approving the review.
2. **Check progress.** Open **Overview → Live activity** to see [time in the queue and time spent reviewing](docs/operations.md#why-is-my-review-taking-so-long). Open the job for its current step, deadline and team details. You can close the dashboard while it runs.
3. **Read the result.** The [report](docs/review-workflow.md#reading-a-report) separates review completion from the GitHub check. A completed review can still block a merge. A failed review with zero findings can leave files unverified. Open the coverage count to inspect any recorded gaps.
4. **Work through the queue.** Filter **Overview → Review queue** by project and category. **Previous PR** and **Next PR** keep those filters. Use **Reviews** for earlier attempts and [Performance](docs/operations.md) for timing, outcomes and reported usage.

### Why eight reviewers on a project with 128 slots?

**Concurrent reviewers** sets capacity across files. Argus assigns at most eight independent reviewers to a file at once, shared across models. A one-pass PR using one Heimdallm model on the file-only worker can use **ten provider calls**. One selects supporting code, eight review independently and one checks the answers. Extra passes, verification across several models and retries can add calls. [How to read the counters](docs/harness.md#interpreting-evidence).

Open **Dependency map** to follow callers and dependencies. Drag to orbit, scroll to zoom, select the percentage to reset, or use **Expand** for a larger view. **Clusters** groups connected files. The map samples static links and can miss dynamic calls.

**Explore sample data** opens a read-only workspace. Choose Light, Dark or System from the theme menu, inside the navigation drawer on a phone. Only your theme and sidebar choices persist in browser storage.

**Administrator access covers every connected organization.** Keep the login private. Argus scopes repository data by installation and project. **Settings → Emergency pause** [stops new model work](docs/model-control.md) across all organizations while keeping code maps available.

## Try the console

You can explore every page without an App key, model subscription or network access. Use the sample-data switch for a clearly marked, read-only preview. The real dashboard starts empty.

On Linux with Go, Docker and Bash, run these commands from a trusted checkout as a non-root user with Docker access.

```sh
release=$(mktemp -d)
deploy/isolated/build.sh "$release/argus.tar"
deploy/isolated/install.sh "$release/argus.tar"
deploy/isolated/verify.sh
```

The default container has a read-only root filesystem, no network beyond loopback, no published ports, no capabilities and no Docker socket. It accepts administration over a private Unix socket. On a separate client, open an SSH tunnel to the host.

```sh
deploy/isolated/tunnel.sh "$SSH_HOST" 7381
```

Visit [the console](http://127.0.0.1:7381/). The server's default token file is `~/.local/share/argus/admin.token`. Transfer the token through a private channel. If you have a private copy on this computer, use **Choose token file** and then **Sign in**. Selecting the file reads it locally. Only signing in submits the token. Keep it out of URLs, terminal recordings, issue reports and repository files. For a local development server without Docker, run the following and use the token file in the temporary directory.

```sh
umask 077
state=$(mktemp -d)
openssl rand -hex 32 > "$state/admin.token"
REVIEWER_STATE="$state" REVIEWER_ADMIN_TOKEN_FILE="$state/admin.token" go run ./cmd/reviewer
```

**An offline console cannot review pull requests.** The [deployment guide](docs/isolation.md) covers an offline installation and a separate live profile. Live reviews need restricted outbound HTTPS, an authorized [model login](docs/harness.md) and either the [file-only worker](docs/file-only.md) or a [dedicated sandbox worker](docs/sandbox.md). Manual PR selection works without a public endpoint. Signed webhook deliveries require separate HTTPS ingress. Never expose the admin listener or mount a host Docker socket into Argus.

On a managed installation, [connect ChatGPT through Sleipnir or add a Heimdallm key](docs/provider-setup.md) in **Settings → Review providers**. Saved credentials never appear in the dashboard. **Recheck runtime** checks local isolation and provider files without starting a model. See [verified upgrades](docs/guarded-upgrades.md) for existing guarded installations.

## Connect GitHub

1. Use [Settings → Register App](docs/github-registration.md) to create a private App, or use an existing App you administer. Leave webhooks off for manual reviews and automatic outbound checks.
2. Grant **Metadata read**, **Contents read** and **Pull requests read and write**. Enable **Issues write** for optional command reactions. Enable **Checks write** if a project will publish a merge check. For webhook delivery subscribe to Pull request and Issue comment, plus Push for automatic default-branch map refresh.
3. Install the App on the repositories you want to review. Open **Settings → Connect GitHub** and enter the App ID and RSA private key. With webhooks off, let Argus generate a private secret. For [signed deliveries](docs/webhooks.md), supply a matching 32–512 byte secret and forward only HTTPS `/webhook` to the separate webhook socket. UI-supplied credentials are stored in a private, unencrypted file. Protect the state volume. Supplying the App via deployment secrets locks credential changes in the UI.
4. Open **Projects → Add project**. Argus checks each installation and verifies the selected repository again before registration. Projects start with automatic PR reviews off. Use **Build code map** and select a known test PR via [Run review → Open pull requests](docs/github-inbox.md). Confirm the exact head, target branch and base. Check the walkthrough and reported coverage. Eligible private reviews can publish comments.
5. Choose **Check GitHub automatically** or **Signed webhooks** per project when ready. Only verified, private, same-repository PRs from eligible human contributors qualify. Command reviews also require the separate **Allow @argus review commands** setting and signed comment delivery. Each project defaults to four unattended starts per UTC day. Adjust **Daily start limit** before enabling a high-volume project.
6. For a private project, **Check the code map daily** keeps the default branch and [project memory evidence](docs/memory.md) under observation even when PRs go unreviewed. [Daily checks](docs/codemap.md#daily-checks) work in manual mode, use no model allowance and leave human renewal dates intact.

For a second organization, open [Projects → Add organization](docs/github-registration.md#add-another-organization), install the connected App on GitHub, then choose **Refresh repositories**. Keep the existing credentials.

### Review access and approval

**Every PR gets an isolated workspace.** Argus reads the approved commits and sends screened changes and selected context to the project’s provider. Reviewers receive no checkout or Git credentials. A private project can still use verified notes on eligible PRs.

**Public repositories, forks, bot authors and unverifiable origins require explicit review of each revision.** An operator confirms the current commits in the authenticated console. This permission expires in five minutes and works once. [Restricted reviews](docs/evidence.md) require the file-only worker. These reviews exclude saved notes and keep findings in Argus by default.

To publish [a PR summary and inline discussions](docs/review-trust.md#github-reports-for-restricted-reviews), open the project, select **Edit GitHub settings** and turn on **Post a summary and inline comments on GitHub**. Deployments without inline discussions offer **Post a summary on GitHub**. Each restricted revision still requires manual approval. For a saved run, choose **Reviews → Preview GitHub report** to approve a single publication without enabling future posts.

Argus updates one summary in **Conversation** and groups new findings in one GitHub review. Open **Files changed** to reply to each screened finding or resolve its discussion. **Sync discussions** refreshes thread status in Argus. Closing a discussion cannot verify a fix or turn a partial review into a passing check.

[Dependency, registry, build and workflow changes](docs/supply-chain.md) require a separate human check, including updates proposed by Dependabot. Verify the source, publisher, release and lockfile before completing the [checklist for that revision](docs/verification-checklist.md). Argus checks file names and Git submodule modes. A match cannot establish whether a package is trustworthy. Argus does not install changed dependencies. The [dependency comparison](docs/dependency-delta.md) shows selected npm, Go and Python changes, [base image declarations](docs/docker-declarations.md) and [literal action references](docs/action-declarations.md). See [review approval and merge checks](docs/review-trust.md) for GitHub permissions, operator steps and check conclusions.

### Try a policy before saving

Open a project and expand **How this policy works**. Select an example PR to see which reviews need approval, who can see the results and how the merge check behaves. Open **Edit settings** to [try other options and test path rules](docs/review-workflow.md#trying-project-settings) without starting a review.

### Decide what blocks a merge

**Off** sends no check. **Critical and high findings** fails the check on a confirmed critical or high finding. **Any confirmed finding** includes every severity. Unconfirmed concerns are advisory, including for [existing projects](docs/review-trust.md#upgrading-an-existing-project). Select **Also block on unconfirmed concerns** to require action on them at the same severity.

Both enabled thresholds require complete coverage, passing path rules, supply-chain verification when applicable and [a maintainer reply with a reason](docs/review-trust.md#replying-to-a-finding) on each Argus thread, including outdated discussions. Resolve the threads and run a fresh review.

To enforce the result, configure [GitHub branch protection](https://docs.github.com/en/repositories/configuring-branches-and-merges-in-your-repository/managing-protected-branches/about-protected-branches#require-status-checks-before-merging) to require resolved conversations and **Argus / review** from this App. Restricted revisions need an operator to start the review. Argus never approves, merges or rewrites a PR.

A [path rule](internal/policy/README.md) can require a separate changed file, such as a change to `tests/**` alongside `service/**`, or flag a change for human attention. A changed test path does not establish that the tests passed. Keep deterministic CI checks in place. A reviewer can miss a problem or misinterpret intent. Treat all proposed fixes as suggestions for human evaluation.

## How a review works

1. **Admit approved work.** The queue caps total and per-installation waiting work and schedules installations in turn. The service persists unattended starts before dispatch. [Outbound review records](docs/outbound-reviews.md) and [signed delivery receipts](docs/webhooks.md) survive restarts. Interrupted work is marked canceled in history and can be rerun manually.
2. **Bind evidence to commits.** The service resolves current GitHub identities, fetches with a separate read-only token and verifies the exact commits. The diff uses the merge base. The service reads Git objects without trusting settings, executable hooks or a report in the proposed checkout.
3. **Load context.** The [code map](docs/codemap.md) reuses unchanged Go, Python, Java, [C#](docs/codemap-dotnet.md), Rust and JS/TS records and reads changed objects for the PR overlay. Default-branch pushes refresh the trusted map even if individual PR reviews were skipped. Search the stored map for a path, follow callers and dependencies across several hops, and inspect the [context budget](docs/map-budget.md). Static analysis can miss dynamic dependencies.
4. **Check memory on eligible reviews.** Project notes are pinned to regular files on the default branch. Content, deletion, mode changes or expiry can make a note ineligible. A human can reconfirm or revoke it. Explicit organization policies have a separate lifetime and stay inside the installation and owner. See [memory](docs/memory.md) for limitations. Unchanged bytes cannot establish that a statement still makes sense. Before posting, Argus rechecks the exact set of notes it used, the default branch name and the trusted revision.
5. **Collect independent answers.** Argus uses [Sleipnir](https://github.com/Anemos-labs/Sleipnir) to coordinate reviewers. The default is eight workers plus a coordinator using Astra 6.3 at medium effort. At standard depth an Astra project can opt into eight independent sessions followed by a coordinator. A project can also opt into up to eight distinct Heimdallm models. On file-only reviews Argus dispatches Heimdallm workers directly across concurrent passes, then requests a separate check per model and eligible pass. Each model shares the worker count and budget. Review details show spending, usable responses, nominations and supporting models for each finding. The [harness guide](docs/harness.md) describes the credential and cost boundaries.
6. **Verify before publishing.** The service checks responder counts, structured answers, coverage and changed-line quotes. It requires two corroborating workers for survey and standard, three for deep. Corroboration uses line identity and shared terms, a heuristic. It checks the current head and base again. For ordinary reviews, an authenticated walkthrough is updated in place. New findings use GitHub COMMENT reviews, with a body fallback for rejected inline positions. [Compare revisions](docs/finding-history.md) in the console to see which observations recur or need another look.

The reviewer looks for functional regressions and failures of explicit protections such as consent, project isolation, access rules and retention. No exploit generation, project execution or automatic repair is part of the review protocol. Sending a review to a provider may disclose source and relevant notes. Choose models and projects according to your data handling requirements.

## Measure the tradeoffs

The [evaluation guide](docs/benchmarks.md) explains eight configurations at fixed model and effort. The default comparison uses A–C. D adds a code map. The optional E–H experiments vary the briefing, map and reviewer instructions. Track missed findings, clean controls, extra comments, citation accuracy, completion, latency and token use together.

- The [fixture guide](benchmarks/README.md) covers executable reference checks and a context stress generator.
- The [policy challenge](benchmarks/challenge/README.md) adds twelve held-out multi-file changes. [Self-review](benchmarks/selfreview/README.md) adds twelve cases for review services.
- [Constraints](benchmarks/constraints/README.md) adds eight cases with explicit input domains. [Continuity](benchmarks/continuity/README.md) checks 16 transfers of identical changes across different project rules.
- [Ledger](benchmarks/ledger/README.md) adds eight pairs of project administration changes, including three with two independent effects.

Developers can import and compare aggregate reports through the authenticated [evaluation archive API](docs/evaluation-history.md). The [multi-corpus comparison](docs/multicorpus.md) pairs matching runs across suites. [Local validation](docs/validation.md), [map retrieval tests](docs/map-proof.md), [memory replay](tests/memoryproof/README.md) and [publication checks](tests/publishproof/README.md) measure skipped-commit recovery and scope isolation.

The [first measured results](docs/experiments.md) include failed reviews, clean-control alarms and observed latency. A synthetic score cannot establish a ranking against other services. The [product comparison](docs/competitive-research.md) cites public descriptions and lists testable differences.

```sh
go vet ./...
go test -race ./...
go run ./cmd/argus-bench -split all -configs A,B,C,D,E,F,G,H
python3 benchmarks/fixtures/verify.py
```

This plans the evaluation without calling a model. With packaged fixtures, the authenticated [batch API](docs/batch-limits.md) can preview a plan even while model work is paused. API launches default to **one new trial** per submission. An explicit CLI `-live` run needs `-max-new-trials` to apply a batch limit. Each trial can use eight workers plus a coordinator. Neither a batch limit nor a dollar setting caps plan tokens. Never include model event streams or private fixtures when sharing benchmark results.

For browser tests on a trusted machine with Node.js 20+, install the lockfile dependencies and a Playwright browser.

```sh
cd tests/ui
npm ci --ignore-scripts
npx playwright install chromium
npm test
npm run test:embedded
```

## Upgrading from Reviewer

- The old container mounted the host Docker socket. Start a new isolated deployment and retire that mount. The original Compose environment is incompatible.
- `REVIEWER_LIVE` defaults to false. Use the UI for project policy, independent model selection and job management. Keep listeners, service secrets, deployment boundaries and the worker count in deployment configuration. See [the example environment](.env.example).
- The default mention is `@argus review`. Set `REVIEWER_BOT=reviewer` to retain the previous command. Legacy arbitrary environment forwarding, network-enabled sandboxes, retained clones and role overrides are no longer used.
- The harness uses Sleipnir v1.22.2's supported read-only `run` command. Each PR uses an ephemeral home and an empty worker directory. The previous built-in scan and reproduction workflow has been replaced with independent policy and behavior checks.
