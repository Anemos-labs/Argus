# Argus browser checks

The embedded console uses plain JavaScript modules. There is no frontend build step. Only these tests need Node, Playwright and axe-core.

From this directory, with Node 22 and the Go version specified by the repository installed, run

```sh
npm ci --ignore-scripts
npx --no-install playwright install chromium --only-shell
npm test
npm run test:embedded
```

The first suite intercepts all browser requests and serves local assets with a restrictive Content Security Policy. It checks authentication, organization selection, project settings, the Heimdallm catalog, model allocation, team activity, review triage and the on-demand GitHub PR picker. It exercises map queries, suggested tests, memory health, evaluation controls, byte-preserving report imports and comparisons between compatible reports. Feedback checks cover all four ratings, clearing, original finding order and drafting project memory with a file path only.

The suite checks five viewport widths and flags serious or critical axe findings. These automated checks complement manual keyboard, screen reader and visual testing.

First-install checks cover offline and live profiles, host-managed credentials, local provider status, manual GitHub App registration and webhook setup. Registration tests intercept navigation before any GitHub request. Runtime checks simulate a slow response, an overlapping check, isolation failure and expired sessions. They verify that provider and evaluation controls follow the latest state after success or failure. The shared `browser.cjs` harness only serves synthetic responses.

Evaluation checks simulate deployments with different sets of benchmark corpora. They verify compatibility with legacy fixture requests, holdout-only splits and case limits for Challenge, Argus self-review and Constraints, explicit selection of evidence-only runs, and separate runtime and corpus labels in comparisons.

Revision checks use synthetic PR metadata. They verify that previews and queueing are separate actions, stale or consumed approvals require a fresh preview, and restricted reviews require the file-only runtime. The tests also cover opt-in supply verification for matching commits and comparisons across Docker, file-only and evidence-only reports.

The embedded suite builds the Go command once. Each test starts a fresh offline loopback server with a temporary state directory, throwaway credentials and a separate browser context. The history check calls `bench.Preview` on the synthetic fixtures in this repository with A–E, including the experimental independent panel. It imports the unstarted file-only plan twice to check deduplication and compares its metadata with an unstarted evidence-only Challenge plan. Another test saves, changes and clears a private rating on a synthetic review and verifies that no memory was created. The suite needs no existing deployment, GitHub installation or model access.

To exercise the same checks in Firefox and WebKit, install the corresponding Playwright browsers and their platform libraries, then run

```sh
npx --no-install playwright install firefox webkit
ARGUS_UI_BROWSER=firefox node --test console.cjs embedded.cjs
ARGUS_UI_BROWSER=webkit node --test console.cjs embedded.cjs
```

## Fonts

The console ships the Latin variable weight files from the following Fontsource packages. The SIL Open Font License texts are bundled next to the fonts in `internal/console/web`.

| Package | Version | File |
| --- | --- | --- |
| @fontsource-variable/inter | 6.0.1 | inter.woff2 |
| @fontsource-variable/manrope | 6.0.0 | manrope.woff2 |
| @fontsource-variable/jetbrains-mono | 6.0.1 | jetbrains-mono.woff2 |
