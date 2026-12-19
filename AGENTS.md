# AGENTS.md

pluxy is one product in three parts: a proxy (the core) that serves OpenAI-, Gemini-, Claude-
and Codex-compatible APIs through provider extensions, a desktop app that manages it, and a web
panel for it. The Go module and build commands live at the repository root.

## Layout

| Folder | What it is |
| --- | --- |
| `cmd/` and `internal/` | Commands and the proxy engine. Core, the SDK, extensions and tests share the Go module `github.com/stdotwork/pluxy` |
| `desktop/` | The desktop app: the UI kit's second build, in a Tauri 2 window |
| `coding-tools/` | Native add-ons for coding tools, including the setup programs run by core and the desktop app, in one Cargo workspace |
| `ui/` | The UI kit, and the web panel, its browser build, which core embeds |
| `extensions/` | The extensions that come with pluxy: providers (one program per kind of upstream, which core starts) and others, such as quota readers and Secret guard |
| `tests/corpus/` | The differential test corpus: pluxy's replies against replies recorded from CLIProxyAPI |
| `sdk/` | The Go extension SDK, including the protocol in `sdk/protocol/` and the conformance kit in `sdk/conformance/` |

[docs/source.md](docs/source.md) describes the rest of the source tree.

## What to build

[`docs/design/product.md`](docs/design/product.md) is the product direction, and the only one: when
it and anything else (old code, a comment, a branch, a PR description, a closed issue) disagree
about what pluxy should do or look like, the direction wins. If `.private/AGENTS.md` exists, read it
before starting: it points to the owner's fuller plan. [`docs/architecture.md`](docs/architecture.md)
describes the code as it is today. The web panel and the desktop app follow the direction too: where
their UI and it disagree, change the UI to match.

## Which rules apply

Before searching the tree, use the [architecture guide](docs/architecture.md) to find entry
files, tests and fakes. Follow nearby code except for comments.

- Prefer the Go standard library. The only external Go dependencies are `github.com/coder/websocket`,
  `gopkg.in/yaml.v3` and `golang.org/x/crypto` (bcrypt only).
- Change the extension protocol and its [spec](docs/protocol.md) together.
- Before editing code or workflows, read the [comment rules](docs/standards.md#comments).
  Use names, types and tests. Keep tool directives. Only licence headers, external constraints,
  justified lint suppressions, public API contracts and issue or RFC links can qualify.
  When in doubt, delete the comment.
- For docs, design decisions or changes to documented behaviour, follow the
  [documentation rules](docs/standards.md#documentation). Fix discrepancies between docs and
  code. The `TestDocs` allowlists may only shrink.

## Build and test

Start each command at the repository root unless stated otherwise. Run `make` to list targets.
The commands below are the reference for CI.

- `make build` puts core with the panel, bundled extensions and coding-tool add-ons in `dist`
  (`OUT=<folder>`).
- `make app-local` builds a [runnable desktop app](desktop/README.md#the-local-build) with core,
  provider extensions and coding-tool add-ons in `desktop/local-build`.
- `make dev` watches `ui`, rebuilds the panel on each edit and serves it from a demo core (`PORT=8330`).
- Run `make check`, `make lint`, `make test`, `make ui`, `make app`, `make app-rust` or `make tools`
  for [local checks](docs/ci.md#local-checks). `make all` runs `check`, `ui` and `app`.
- `make hooks` enables the optional pre-commit hook that checks staged files for formatting.

### Repository root

Use the Go version in `go.mod` for the compiler and `gofmt`. [Build the web panel](#web-panel)
first so core embeds it and the panel tests run.

```bash
go build ./...
go vet ./...
CGO_ENABLED=0 GOOS=windows go vet ./...                    # the Windows build and its tests type-check
CGO_ENABLED=0 GOOS=darwin go vet ./...                     # the macOS build and its tests type-check
CGO_ENABLED=1 go test -race -count=1 -timeout 20m ./...   # -race needs cgo; includes tests/e2e/ and the conformance kit
gofmt -l .                                   # in a clean checkout, must print nothing
make lint                                    # the source lints in internal/lint, with allowlists that may only shrink; CI runs them
make staticcheck                             # staticcheck v0.8.2 for this system, Windows and macOS, not a module dependency; must print nothing
go run golang.org/x/vuln/cmd/govulncheck@v1.10.0 ./...         # needs network (vuln.go.dev)
```

The `tests/e2e` and conformance tests build `cmd/pluxy` and the extensions with `go build`, run them on
random free ports and Unix sockets in temporary folders, and stop them when done.

### Web panel

The [web panel](ui/README.md#build-and-test) needs Bun `1.4.3`. Git does not track the built
panel. Without it, the panel's e2e tests skip by default and fail with `PLUXY_REQUIRE_PANEL=1`,
as in CI. Firefox and WebKit run only the extension pages test.

```bash
go generate ./internal/panel     # bun install and bun run build in ui/, writing internal/panel/dist
cd ui && bun run check && bun run lint && bun run test   # type check, Biome, unit tests
cd ui && bun run test:browser    # the browser test, headless Chromium (bunx playwright install chromium once); PLUXY_ALL_BROWSERS=1 also runs Firefox and WebKit, as CI does
```

### Desktop app

The [desktop app](desktop/README.md#build-and-test) needs Rust and, on Linux, the WebKitGTK 4.1
and libayatana-appindicator development packages. Run `bun install` in `ui` first for the UI kit.
Use a temporary HOME for tests because they start real cores through
`go run ./tests/e2e/panelcore`. The native test needs `xvfb-run` and
`dbus-run-session`, and gives each run its own HOME, XDG folders, X server and session bus.

```bash
cd desktop && bun install --frozen-lockfile && bun run check && bun run lint && bun run test && bun run build
cd desktop/src-tauri && cargo fmt --check && cargo test --locked
cd desktop && bun run test:native   # the real app on Xvfb, in each connection mode
```

### Coding tools

`coding-tools/` holds the native programs the desktop app runs on demand (such as the Codex session
reader) and the libraries they share. This Cargo workspace is never linked into the app. The native
test builds the programs it packs.

```bash
cd coding-tools && cargo fmt --check && cargo clippy --locked --all-targets -- -D warnings && cargo test --locked
```

### Corpus

The [differential test corpus](tests/corpus/README.md) in `tests/corpus/` compares pluxy's
replies with CLIProxyAPI's recorded replies. The case files are the reference. The repository
does not include CLIProxyAPI, so the corpus cannot run it or re-record its replies.

## CI

For PRs and merge-queue groups, `ci.yml` selects checks by path. Its `gate` job is the one
required check. [Docs-only changes](docs/ci.md#docs-only-changes) run `docs-check.yml`
and PRs still run their PR checks.

PRs normally run the fast checks, including `make test-quick` for Go. The merge queue runs
the heavy jobs for affected components. Add [`full-ci`](docs/ci.md#the-full-ci-label) to PRs
mainly changing native or platform code to rerun checks with those jobs before queuing.
Leave it off docs, core-only and CI PRs. Workflows with `workflow_dispatch` can also run
manually on a branch.

When adding a workflow in `.github/workflows/`, add a row to the [workflow table](docs/ci.md#workflows).
For a required check on `main`, use `workflow_call` in place of `pull_request`, add a path case
and a job in `ci.yml`, and include the job in `gate`'s `needs`. See
[pushes to `main`](docs/ci.md#pushes-to-main) and [where jobs run](docs/ci.md#where-jobs-run).

## How changes flow

- `main` is the only long-lived branch. Work on a task branch and open a PR against `main`.
- One concern per PR. A change in behaviour goes in its own PR, and the PR title says so.
- Use Conventional Commits for commit messages and PR titles. Scope product changes to the
  component they affect, for example `fix(core)`, `feat(desktop)`, `fix(ui)`, `feat(extensions)`
  or `fix(sdk)`. Omit the scope when a change spans components. Use `ci: ...` for workflows
  and `docs: ...` for repo-wide documentation.
- Open PRs ready for review, not as drafts. The owner reviews and merges.
- Licensing: the upstream MIT notices of CLIProxyAPI, its Management Center and EasyCLIProxyAPI,
  whose copies this repository once held, and of the Pi adapter in
  `coding-tools/pi-setup/adapter/`, with the files pluxy keeps or adapts from them, are in
  `THIRD_PARTY_NOTICES.md`. The root license is not decided yet; do not
  add one.
