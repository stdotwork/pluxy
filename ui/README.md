# pluxy UI kit

The UI kit (`kit/`) is the Preact interface that core's web panel and the desktop app share, built
with Bun's bundler. It has two builds: the panel (`panel/`, embedded in core and served at
`/panel/`) and the desktop app ([`../desktop`](../desktop/README.md)). The rules every page's design
follows are in [DESIGN.md](DESIGN.md).

| Folder | What it holds |
| --- | --- |
| `kit/` | What both builds share: `host.ts` (the `Host` interface each build implements), `api/` (management API calls by area), `strings.ts`, the shell and navigation, `theme/`, `extensions/` and `pages/` (core's pages, listed in `pages/core.ts`) |
| `kit/base/` | The base components pages are built from, with their styles in `@layer kit`. `e2e/specimen/base.tsx` shows each one in every state |
| `panel/` | The browser build: `main.tsx`, `browserHost.ts` (the kit's host in a browser), `status.ts` |
| `themes/` | The built-in theme files ([README](themes/README.md)) |
| `brand/` | The brand art, kept unedited (Biome leaves it alone), including the panel's favicon |
| `extension-pages/` | `pluxy-page.js`, the module an extension's page loads ([README](extension-pages/README.md)) |
| `tests/` | Unit tests (`bun test`) |
| `e2e/` | Browser tests (Playwright) against a real core |

## Rules for kit code

- A page lives in `kit/pages/<page>.tsx` and exports its component. Its title goes in `kit/pages/titles.ts`,
  its component in one of `kit/pages/groups/`, and its entry in `corePages()` (`kit/pages/core.tsx`). Its
  management calls go in `kit/api/<area>.ts`, wired in `kit/api/index.ts`; its styles in
  `kit/pages/<page>.css` inside `@layer kit`, imported in `kit/pages.css`.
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
- No raw colour value outside the theme tokens (`tests/colours.test.ts`), and no term the glossary in
  `tests/terms.md` bans in a `strings(...)` text (`tests/terms.test.ts`). The baselines in those
  tests may only shrink.
- A page gets a browser test in `e2e/<page>.spec.ts` and unit tests in `tests/`; `tests/fakeDom.ts`
  mounts a page without a browser.

## Keeping it fast

- The panel loads the shell and Home first, and the other pages by group (`kit/pages/groups/`), quietly, once
  Home is up. What the shell or Home shows only sometimes also comes later: wrap it with `appearsLater`
  (`kit/later.tsx`). Before importing from another page into the shell or Home, move what you need to a small
  file of its own, as `kit/pages/toolMark.tsx` is.
- Bun can skip unused kit imports and combine small shared chunks. If a module needs to run just because
  it was imported, list it under `sideEffects` in `kit/package.json` alongside the stylesheets.
- Styles for the shell and Home go in `kit/first.css`, the base components' in `kit/last.css`, and all others
  in `kit/pages.css`, which loads later.
- `panel/early.ts` asks for Home's data while the code still downloads. A read Home adds goes in its list too.
- A request that finishes redraws only what it changed: keep state that follows requests in a small component
  of its own (`WatchInUse`), and wrap what it cannot change in `Kept` (`kit/kept.tsx`), naming all it shows.
- No CSS rule uses `:has()` on the page, its frame or its content: a row added anywhere would restyle all of
  it. Set a mark on the root with `useRootMark` instead.
- What moves for long moves by `transform` or `opacity`, as `kit/charts/travel.tsx` does.
- A long list draws only what is read: `kit/pages/logWindow.ts` draws the log's last 200 lines, and older ones
  as they are scrolled to.
- `bun run budget` checks the sizes, in CI too.
- `perf/measure.ts` measures first load and page switches on a slow phone, plus the work per successful
  chat request. A failed chat stops the measurement. During streaming, `api_calls` counts management
  requests that start in the interval. `api_kilobytes` counts decoded management response bodies in KiB,
  including data received on streams that were already open. It excludes headers and static assets.

## Build and test

Bun `1.4.3`. From this folder:

```bash
bun install --frozen-lockfile
bun run check          # tsc --noEmit
bun run lint           # Biome: lint and format check
bun run test           # unit tests
bun run build          # writes the panel to ../internal/panel/dist
bun run budget         # checks the size of that build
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
