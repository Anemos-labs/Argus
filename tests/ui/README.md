# Argus browser checks

The embedded console uses plain JavaScript modules. There is no frontend build step. Only these tests need Node, Playwright and axe-core.

The sign-in screen loads a small shell. [Page modules](../../internal/console/web/pages.js)
load as you navigate. Keep shared controls independent of pages that use
them. Add each new stylesheet once to [console.css](../../internal/console/web/console.css)
in cascade order, using the same one-line import form. Both the browser
fixture and the embedded server combine these files.

From this directory, with Node 22 and the Go version specified by the repository installed, run

```sh
npm ci --ignore-scripts
npx --no-install playwright install chromium --only-shell
npm test
npm run test:embedded
```

## Reproduce a CI run

Match the job name in the [CI workflow](../../.github/workflows/ci.yml).
For `browser_tests (1/5)` run this from `tests/ui`.

```sh
node suites.mjs 1/5
```

Replace `1/5` with the group that failed. Use `npm run test:embedded` for
the embedded job. It runs the Go-backed tests one at a time.
To see which files a group runs without launching Chromium, use
`node suites.mjs 1/5 --list`. To run just the repository scan tests, use
`node --test scan.cjs`.

The five browser groups each run up to two files at once. A file can also run
two cases together. Each case gets its own browser context and intercepted
responses. Keep mutable fixtures, clocks and pending requests local to a case.
Use `npm test` to run all five groups one file at a time.

When you add a `.cjs` suite, put it in one group in [suites.mjs](suites.mjs).
Choose a shorter group using recent CI times. Every run checks that the
groups cover each suite exactly once. CI also checks the number and order of
the matrix entries, including the embedded job. Keep shared code in
`browser.cjs` or `support/`. Put every test suite directly in `tests/ui`.

## What the checks cover

The `npm test` suite intercepts all browser requests and serves local assets with a restrictive Content Security Policy. It checks authentication, organization selection, project settings, the Heimdallm catalog, model allocation, team activity, review triage and the inline GitHub PR list. It exercises map queries, suggested tests and memory health. Feedback checks cover all four ratings, clearing, original finding order and drafting project memory with a file path only.

The suite checks five viewport widths and flags serious or critical axe findings. These automated checks complement manual keyboard, screen reader and visual testing.

For changes to navigation, exercise a slow page, a missing module and a
sign-out during loading. The embedded server tests also check release
URLs, compression and cache validators. Intercepted browser traffic
cannot demonstrate real repeat-visit cache performance.

First-install checks cover offline and live profiles, host-managed credentials, local provider status, manual GitHub App registration and webhook setup. Registration tests intercept navigation before any GitHub request. Runtime checks simulate a slow response, an overlapping check, isolation failure and expired sessions. They verify that provider and review controls follow the latest state after success or failure. The shared `browser.cjs` harness only serves synthetic responses.

Revision checks use synthetic PR metadata. They verify that previews and queueing are separate actions, stale or consumed approvals require a fresh preview, and restricted reviews require the file-only runtime. They also check that dependency and build changes stay visible without a second approval and that older decisions stay readable. Navigation checks verify that old evaluation bookmarks return to Overview and that the dashboard leaves benchmark APIs untouched, including on mobile and in the sample workspace.

The embedded suite builds the Go command once. Each test starts a fresh offline loopback server with a temporary state directory, throwaway credentials and a separate browser context. One test saves, changes and clears a private rating on a synthetic review and verifies that no memory was created. The suite needs no existing deployment, GitHub installation or model access.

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
