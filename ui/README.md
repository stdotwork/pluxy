# pluxy UI kit

The UI kit (`kit/`) is the Preact interface that core's web panel and the desktop app share, built
with Bun's bundler. It has two builds: the panel (`panel/`, embedded in core and served at
`/panel/`) and the desktop app ([`../desktop`](../desktop/README.md)).

| Folder | What it holds |
| --- | --- |
| `kit/` | What both builds share: `host.ts` (the `Host` interface a build implements), `api/` (management API calls by area), `strings.ts`, `privacy.ts`, `ui.tsx`, `parts/`, `shell.tsx`, `compat.ts` and `versionNotice.tsx` (what the kit compares with core's `management_api`, and the notice when they differ), `nav.ts` (places, settings sections and old addresses), `appFrame.tsx`, `sidebar.tsx`, `settingsModal.tsx`, `command.tsx` (the Ctrl K palette), `shortcuts.tsx` (the list `?` opens), `refresh.ts`, `reads.ts`, `refreshControl.tsx` and `refreshNotice.tsx` (the header's Refresh and what it could not read), `destinations.ts` (`PageDef`), `kit.css`, `theme/`, `extensions/`, `pages/` (core's pages, listed in `pages/core.ts`) |
| `kit/base/` | The base components new pages are built from (buttons, pills and plan pills, rows, settings groups, meters and pooled bars, popover, dialog, toasts, tabs, switches, empty and loading states, raw panes), their styles in `@layer kit`, and the maths behind them (`tiers.ts`, `pool.ts`, `when.ts`, `loading.ts`, `toasts.ts`). `e2e/specimen/base.tsx` shows each one in every state |
| `panel/` | The browser build: `main.tsx`, `browserHost.ts` (the kit's host in a browser), `status.ts` |
| `themes/` | The built-in theme files ([README](themes/README.md)) |
| `brand/` | The brand kit's art as it was locked, unedited, so Biome leaves it alone: the panel's favicon (`favicon.svg`, with `icon-16.png` for browsers without SVG icons) |
| `extension-pages/` | `pluxy-page.js`, the module an extension's page loads ([README](extension-pages/README.md)) |
| `tests/` | Unit tests (`bun test`) |
| `e2e/` | Browser tests (Playwright) against a real core |

## Rules for kit code

- A page lives in `kit/pages/<page>.tsx`, exports a `PageDef`, and is listed once in `corePages()`
  (`kit/pages/core.ts`). Its management calls go in `kit/api/<area>.ts`, wired in
  `kit/api/index.ts`; its styles in `kit/pages/<page>.css` inside `@layer kit`, imported at the end
  of `kit/kit.css`.
- Every text goes through `strings(namespace, {...})` (`kit/strings.ts`); only English ships.
- Use `useLoad` to read and `usePoll` to refresh; do not write a timer in a page.
- A page that shows what core holds calls `usePageRefresh()` (`kit/refresh.ts`), which puts Refresh in the
  header. It reads every `useLoad` on the page again; a read made another way joins in with
  `useRefreshSource`. Both take the name of what they read from `kit/reads.ts`, which the notice under the
  header shows when the read fails. A read that also runs by itself passes its outcome to the function
  `useRefreshSource` returns, so the notice goes once the data is read again. Give each thing read
  its own source, and bound a read with `answerWithin`, so one that hangs is named and Try again can read it.
- A new `data-part` hook, token or layout value goes into `kit/theme/contract.ts` in the same change.
- The kit imports nothing from `panel/`, `e2e/`, `tests/` or `../desktop`, and the app imports only `kit`
  and `themes` from `ui` (Biome `noRestrictedImports`, in `biome.json` here and in `../desktop/biome.json`).
- No raw colour value outside the theme tokens (`tests/colours.test.ts`), and no banned term in a
  `strings(...)` text (`tests/terms.test.ts`); the baselines in those tests may only shrink.
- A page gets a browser test in `e2e/<page>.spec.ts` and unit tests in `tests/`; `tests/fakeDom.ts`
  mounts a page without a browser.

## Build and test

Bun `1.4.3`. From this folder:

```bash
bun install --frozen-lockfile
bun run check          # tsc --noEmit
bun run lint           # Biome: lint and format check
bun run test           # unit tests
bun run build          # writes the panel to ../internal/panel/dist
bun run test:browser   # builds, then runs the browser tests
```

`bun run test:browser` needs Chromium once: `bunx playwright install chromium`. In CI, or with
`PLUXY_ALL_BROWSERS=1`, the extension pages test also runs in Firefox and WebKit
(`bunx playwright install firefox webkit`, and `bunx playwright install-deps webkit`).

The built panel is not kept in git: `go generate ./internal/panel` (from the repository root) runs `bun install`
and `bun run build` here and writes `internal/panel/dist`, which core embeds. Without it core
builds, but answers `/panel/` with 503.

## A core to look at

From the repository root: `make dev` builds the panel, starts a demo core on port `8330` (`make dev PORT=8331`),
prints the URL and management key, and rebuilds on each edit under `kit/`, `panel/`, `themes/` or
`extension-pages/`. Or run one by hand:

```bash
go generate ./internal/panel
go run ./tests/e2e/panelcore -demo -listen 127.0.0.1:8330
```

It prints one JSON line (`base`, `key`, `client_key`, `config`); open `<base>/panel/` and sign in
with `key`. Without `-demo` it starts a core with fake extensions and three unused accounts.
`-pool` instead of `-demo` fills it as a person's pool looks: Claude, Codex and Gemini (fake
extensions under those names) with plans from Free to Ultra, subscriptions beside API keys,
accounts out of quota, needing a sign-in and turned off, and a week of requests from three coding
tools.
