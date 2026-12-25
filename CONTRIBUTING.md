# Contributing to pluxy

pluxy is one Go module with a TypeScript UI kit and two Rust workspaces. This page covers setting
up, building, testing and opening a pull request. For how the code fits together, start with
[docs/internals/architecture.md](docs/internals/architecture.md).

## Repository layout

| Folder | What it is |
| --- | --- |
| `cmd/`, `internal/` | The `pluxy` command and core: client APIs, routing, accounts, the management API |
| `sdk/` | The Go extension SDK, the wire protocol (`sdk/protocol/`) and the conformance kit (`sdk/conformance/`) |
| `extensions/` | The extensions that ship with pluxy: providers, quota readers, Secret guard and others |
| `ui/` | The UI kit, and the web panel built from it, which core embeds |
| `desktop/` | The desktop app: the UI kit in a Tauri 2 window |
| `coding-tools/` | Native add-ons that connect coding tools to pluxy, in one Cargo workspace |
| `tests/` | End-to-end tests (`tests/e2e/`) and the differential corpus (`tests/corpus/`) |

## Prerequisites

- Go at the version in `go.mod`
- [Bun](https://bun.sh) 1.4.3, for the UI kit and the desktop app
- Rust 1.90 or newer, for `desktop/src-tauri` and `coding-tools`
- On Linux, for the desktop app: the WebKitGTK 4.1 and libayatana-appindicator development packages

## Build

Run `make` at the repository root to list the targets. The common ones:

```bash
make panel       # build the web panel that core embeds (go generate ./internal/panel)
make build       # core, the panel, the bundled extensions and the coding-tool add-ons, into dist/
make dev         # rebuild the panel on every edit and serve it from a demo core
make app-local   # a desktop app you can open, with core and the providers inside
```

The panel is built, not kept in git. Build it before building or testing core, or the panel's
end-to-end tests skip. [desktop/README.md](desktop/README.md) covers the desktop app.

## Test

Run the checks for what you changed, then the quick suite before you push.

| Area | Command |
| --- | --- |
| Go build, vet (also for Windows and macOS), gofmt, staticcheck, lints | `make go-check` |
| Go tests, as a pull request's CI runs them | `make test-quick` |
| Go tests with `-race`, end-to-end, corpus and conformance | `make test` |
| UI kit: type check, Biome, unit tests | `make ui` |
| UI kit in a headless browser | `make ui-browser` |
| Desktop app: TypeScript side, then Rust side | `make app`, `make app-rust` |
| Coding-tool add-ons: fmt, clippy, tests | `make tools` |

The end-to-end and conformance tests build `pluxy` and the extensions and run them on random ports
in temporary folders. No test needs a real account or API key: providers are tested against the
fakes described in [the architecture doc](docs/internals/architecture.md).

`make hooks` turns on an optional pre-commit hook that checks the formatting of staged files.

## Code style

- Follow the code around you. Prefer the Go standard library. The only external Go dependencies are
  `github.com/coder/websocket`, `gopkg.in/yaml.v3` and `golang.org/x/crypto` (for bcrypt); a new
  one needs a good reason in the PR.
- Change the extension protocol only together with its spec,
  [docs/reference/protocol.md](docs/reference/protocol.md).
- Code carries almost no comments. Say what code does through names, types and tests. A comment
  you add may only be:
  - a licence header;
  - a reason forced by something outside pluxy (a dependency, platform, vendor or protocol) that
    the code cannot make clear;
  - a lint suppression whose rule is wrong for that line;
  - a doc comment that defines a public API's contract;
  - a link to an issue or RFC for a constraint the code cannot express.

  Tool directives (`//go:build`, `//go:embed`, `// prettier-ignore` and the like) are not
  comments. `make comment-check` runs the same check CI does on the lines your branch adds.

## Docs

User guides live in `docs/user/`, references in `docs/reference/`, contributor material in
`docs/develop/`, `docs/internals/` and `docs/operations/`. [docs/README.md](docs/README.md) is the
index.

- Update a doc when your change makes it wrong. When behaviour changes, rewrite the affected text;
  don't append a second account of it.
- `docs/internals/` is for design decisions, constraints that span components and traps the code
  doesn't show. If reading the code answers the question, leave it out.
- `TestDocs` (`cmd/pluxy/docs_test.go`) fails when a doc names a `pluxy` command or flag, a
  `PLUXY_` variable, a path or a relative link that doesn't exist, or when code reads a `PLUXY_`
  variable no doc names.

## Pull requests

- Branch from `dev` and open the pull request against `dev`.
- One change per pull request. Say in the title when it changes behaviour.
- Use [Conventional Commits](https://www.conventionalcommits.org) for commits and titles, scoped to
  the component: `fix(core): …`, `feat(desktop): …`, `fix(ui): …`, `feat(extensions): …`,
  `fix(sdk): …`. Leave the scope out when a change spans components; use `ci:` for workflows and
  `docs:` for repo-wide documentation.
- Fill in the [pull request template](.github/pull_request_template.md). The Evidence section
  needs the commands and output, or steps and screenshots, that show the change works.
- A pull request runs the fast checks. The heavy jobs (the `-race` suite, browser and native tests,
  other platforms) run in the merge queue; add the `full-ci` label to run them on the PR, which is
  worth doing for native or platform changes. [docs/operations/ci.md](docs/operations/ci.md) has
  the details.

## Licensing

The root licence is not decided yet. pluxy began as forks of CLIProxyAPI, EasyCLIProxyAPI and
Cli-Proxy-API-Management-Center; their MIT notices, and those of other code pluxy keeps or adapts,
are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
