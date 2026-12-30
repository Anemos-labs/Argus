# Argus

Argus is a self-hosted GitHub App for pull request review. It uses [Sleipnir](https://github.com/Anemos-labs/Sleipnir) to coordinate independent, read-only checks of changed behavior and project safeguards. The name comes from Argus, the many-eyed guardian of Greek mythology.

The local console manages GitHub installations, review settings, path rules, model teams, jobs, repository maps and review memory. A single console administrator can manage every connected organization. Repository data is scoped by installation and project. Do not share an administrator login with people who should see only one organization.

Use **Overview** for setup progress, project status and recent activity. Once a project uses [outbound checks](docs/outbound-reviews.md) or signed events, reviews continue with the dashboard closed. Open [Performance](docs/operations.md) to compare wait times, outcomes and reported usage across projects. **Settings → Emergency pause** [stops new model work](docs/model-control.md) across every organization without disabling code maps.

### Follow a review

Paste a GitHub PR link into **Search** (Ctrl+K or ⌘ K) to find a saved report or open the review picker. **Run review** also accepts a number, `#42` or `owner/repo#42`. [Choose a PR and preview the commits](docs/review-workflow.md#finding-a-pull-request) before approving any work.

**Overview → Review queue** groups work by pull request. Choose a project and a category, then open a report. **Previous PR** and **Next PR** move through the matching reports. **Review queue** takes you back to your place. Use **Reviews** to find a specific run or earlier revision.

The report separates the run status from the merge check. A completed review can still fail a check. Jump to the findings, unmet rules, coverage or usage from the result. Search findings by title, file or category and narrow them by severity, private rating, GitHub discussion or [revision comparison](docs/review-workflow.md#reading-a-report).

Use the theme menu for Light, Dark or System. On a small screen, open the navigation menu to find it. Only your theme and sidebar choices persist in browser storage. **Explore sample data** opens a read-only workspace where you can try these controls.

**Overview → Live activity** shows the active pass, elapsed time, and verified paths. Open a running job for its deadline and full team breakdown. While the page is visible, the console checks a small authenticated activity feed every second. Closing the page leaves the review running.

* Open **Dependency map** when you want to inspect relationships. Drag to orbit or tilt, use the wheel or trackpad to zoom, and select the percentage to reset the camera. Incoming events leave the camera in place. **Expand** fills the window.
* Use **Clusters** to inspect connected files or select a file to follow its immediate links. The map shows a bounded sample of static relationships. Missing links can reflect sampling or unsupported imports. A target marks assigned work and cannot establish which files an individual agent read.
* Argus assigns at most eight independent reviewers to a file at once. On file-only Heimdallm reviews, **Concurrent reviewers** limits parallel work across files. With one model, a small, one-pass PR gets eight independent reviews and one final check, even with a limit of 128. Replies and active requests come from the runner. A verified path needs a complete set of independent answers and a final check for every piece. [How to read the counters](docs/harness.md#interpreting-evidence).
* The service discards the live feed when the job ends. The saved run includes coverage, results and reported usage. [Review dashboard design](docs/review-workflow.md).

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
2. **Bind evidence to commits.** The worker resolves current GitHub identities, fetches with a separate read-only token and verifies the exact commits. The diff uses the merge base. It reads Git objects without trusting settings, executable hooks or a report in the proposed checkout.
3. **Load context.** The [code map](docs/codemap.md) reuses unchanged Go, Python, Java, [C#](docs/codemap-dotnet.md), Rust and JS/TS records and reads changed objects for the PR overlay. Default-branch pushes refresh the trusted map even if individual PR reviews were skipped. Search the stored map for a path, follow callers and dependencies across several hops, and inspect the [context budget](docs/map-budget.md). Static analysis can miss dynamic dependencies.
4. **Check memory on eligible reviews.** Project notes are pinned to regular files on the default branch. Content, deletion, mode changes or expiry can make a note ineligible. A human can reconfirm or revoke it. Explicit organization policies have a separate lifetime and stay inside the installation and owner. See [memory](docs/memory.md) for limitations. Unchanged bytes cannot establish that a statement still makes sense. Before posting, Argus rechecks the exact set of notes it used, the default branch name and the trusted revision.
5. **Collect independent answers.** The default is eight workers plus a coordinator using Astra 6.3 at medium effort. At standard depth an Astra project can opt into eight independent sessions followed by a coordinator. A project can also opt into up to eight distinct Heimdallm models. On file-only reviews Argus dispatches Heimdallm workers directly across concurrent passes, then requests a separate check per model and eligible pass. Each model shares the worker count and budget. Review details show spending, usable responses, nominations and supporting models for each finding. The [harness guide](docs/harness.md) describes the credential and cost boundaries.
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
