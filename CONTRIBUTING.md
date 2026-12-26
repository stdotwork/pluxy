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

## Set up

You need Go at the version in `go.mod` (a newer `gofmt` formats some files differently). For the UI kit and the panel, [Bun](https://bun.sh) 1.4.3. For
the desktop app and `coding-tools`, Rust 1.90 or newer; on Linux the app also needs the WebKitGTK 4.1
and libayatana-appindicator development packages.

```bash
git clone https://github.com/stdotwork/pluxy.git
cd pluxy
git switch dev
make panel        # build the web panel that core embeds
make test-quick   # the Go tests a pull request runs
```

The panel is built, not kept in git. Without it, core still builds, and the panel's end-to-end tests
skip.

## Build and run

`make` lists the targets. The common ones:

```bash
make dev         # rebuild the panel on every edit and serve it from a demo core
make build       # core, the panel, the bundled extensions and the coding-tool add-ons, into dist/
make app-local   # a desktop app you can open, with core and the providers inside
```

[desktop/README.md](desktop/README.md) covers the desktop app, and [ui/README.md](ui/README.md) the UI
kit.

## Test

| Area | Command |
| --- | --- |
| Go build, vet (also for Windows and macOS), gofmt, staticcheck, lints | `make go-check` |
| Go tests, as a pull request runs them | `make test-quick` |
| Go tests with `-race`, end-to-end, corpus and conformance | `make test` |
| UI kit: type check, Biome, unit tests | `make ui` |
| UI kit in a headless browser | `make ui-browser` |
| Desktop app: TypeScript side, then Rust side | `make app`, `make app-rust` |
| Coding-tool add-ons: fmt, clippy, tests | `make tools` |

No test needs a real account or API key: providers are tested against
[fakes](docs/internals/architecture.md#test-fakes). The end-to-end and conformance tests build `pluxy`
and the extensions and run them on random ports in temporary folders.

`make hooks` turns on an optional pre-commit hook that checks the formatting of staged files.

### Shared machines

On Linux with util-linux, run a heavy check from the repository root with
`scripts/shared-check make test` or `scripts/shared-check make app-rust`. The command waits for
other wrapped checks in the same clone, including its linked worktrees. Separate clones and
unwrapped commands run independently. Keep focused checks outside the queue.

The wrapper defaults `GOMAXPROCS`, `CARGO_BUILD_JOBS` and `RUST_TEST_THREADS` to two each.
Set them before the command to tune them. These are per-process settings. Child processes
can use more than two cores in total. Wrap the outer command only, and use it for checks that
exit, since a background process can keep the lock open.

If `/tmp` uses RAM and space is tight, point `TMPDIR` at a private folder on disk before
running the check. Keep each worktree's Cargo outputs separate.

## Code style

- Follow the code around you, and prefer the Go standard library. The only external Go dependencies
  are `github.com/coder/websocket`, `gopkg.in/yaml.v3` and `golang.org/x/crypto` (for bcrypt).
- Change the extension protocol together with its spec,
  [docs/reference/protocol.md](docs/reference/protocol.md).
- Code carries almost no comments: names, types and tests say what it does. CI refuses an added
  comment (`make comment-check`) unless it is one of these:
  - a licence header;
  - a reason forced by something outside pluxy (a dependency, platform, vendor or protocol) that
    the code cannot make clear;
  - a lint suppression whose rule is wrong for that line;
  - a doc comment that defines a public API's contract;
  - a link to an issue or RFC for a constraint the code cannot express.

  Tool directives (`//go:build`, `//go:embed`, `// prettier-ignore` and the like) are not comments.

## Docs

[docs/README.md](docs/README.md) is the index: user guides in `docs/user/`, references in
`docs/reference/`, and contributor material in `docs/develop/`, `docs/internals/` and
`docs/operations/`.

- When a change makes a doc wrong, rewrite the affected text. Most code changes need no doc change.
- `docs/internals/` is for design decisions, constraints that span components and traps the code
  doesn't show. Leave out what reading the code answers, such as lists of fields or files.
- `TestDocs` (`cmd/pluxy/docs_test.go`) fails when a doc names a `pluxy` command or flag, a
  `PLUXY_` variable, a path or a relative link that doesn't exist, or when code reads a `PLUXY_`
  variable no doc names.

## Pull requests

- Open the pull request against `dev`, with one change in it. `main` takes its changes from `dev`.
- Titles and commits use [Conventional Commits](https://www.conventionalcommits.org), scoped to the
  component: `fix(core): …`, `feat(desktop): …`, `fix(ui): …`, `feat(extensions): …`, `fix(sdk): …`.
  Leave the scope out when a change spans components; use `ci:` for workflows and `docs:` for
  documentation.
- Fill in the [pull request template](.github/pull_request_template.md). CI checks that the Evidence
  section shows the commands and output, or the steps, that prove the change works.
- The `gate` check must pass. It runs the fast checks; the heavy jobs (the `-race` suite, browser and
  native tests, Windows and macOS) run only with the `full-ci` label. Ask for it when you change
  native or platform code.
- A change to the files in `.github/risky-paths.txt` (credentials, redaction, key checks, routing, the
  protocol) also needs a review, after which a maintainer adds the `review-passed` label.

[docs/operations/ci.md](docs/operations/ci.md) has the details.

## Licensing

pluxy's own licence is not decided yet. The MIT notices of the projects it began from, and of other
code it keeps or adapts, are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
