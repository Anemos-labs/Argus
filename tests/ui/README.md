# Argus browser checks

The embedded console uses plain JavaScript modules. There is no frontend build step. Only these tests need Node, Playwright and axe-core.

From this directory, with Node 22 and the Go version specified by the repository installed, run

```sh
npm ci --ignore-scripts
npx --no-install playwright install chromium --only-shell
npm test
npm run test:embedded
```

The first suite intercepts all browser requests and serves local assets with a restrictive Content Security Policy. It checks authentication, organization selection, project settings, model allocation, review triage, map queries, memory, evaluation controls and error paths. It checks five viewport widths and flags serious or critical axe findings. These automated checks complement manual keyboard, screen reader and visual testing.

The embedded suite builds the Go command, starts an offline loopback server with an isolated temporary state directory, and opens the actual console. It generates throwaway credentials and synthetic repository metadata for each test. It uses neither an existing deployment nor a real GitHub installation. No review model or benchmark is launched.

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
