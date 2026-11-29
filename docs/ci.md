# CI

Reference for the GitHub Actions workflows in `.github/workflows/` and the runners they use. Each
workflow file says exactly which jobs run and what each checks.

## Workflows

| Workflow | Runs on | What it does |
| --- | --- | --- |
| `ci.yml` | Every PR and every merge-queue group | Works out which folders the change touches (for a PR, the diff against its base; for a group, what it adds to the group ahead of it, or to `main` for the first group), runs the workflows below whose paths it touches as reusable workflows (`comment-check.yml` for every change), and runs `gate`, the one required check, which passes only when every chosen workflow passed. A change to `ci.yml` runs them all. |
| `next-ci.yml` | Through `ci.yml`, and pushes to `main`, touching `next/`, `README.md`, `AGENTS.md`, `docs/*.md` or `docs/design/*.md` (the docs `TestDocs` reads) | UI type check, lint and unit tests; panel build; `gofmt -l .`, `go build ./...`, `go vet ./...`, `staticcheck` and `govulncheck` (pinned, run with `go run`; govulncheck only warns), `go test -race ./...`; the panel's browser test in Chromium and the extension pages test in Chromium, Firefox and WebKit. A separate `bench` job runs `go run ./cmd/pluxy-bench -check`, which fails when pluxy's added latency or memory passes the budgets in `next/cmd/pluxy-bench/budget.go`. On Windows, `go vet` and the Windows tests of the packages that set file access lists (`internal/cred`, `internal/private`, `internal/core`, `internal/extconfig`, `internal/logfile`, `internal/server`, `internal/usage`, `internal/configdoc`, `internal/home`). |
| `next-app.yml` | Through `ci.yml`, and pushes to `main`, touching `next/` or the workflow | The desktop app: type check, lint, unit tests and build; `cargo fmt --check`, `cargo clippy`, `cargo test --locked`; format, clippy and tests of `next/app-tools`. The native test on Xvfb: `native-build` builds once, shard jobs (`next/app/native/shards.ts`) run their sessions on it and upload each session's last screenshot. The `app` job passes only when the others did. |
| `next-app-platforms.yml` | Through `ci.yml` when what it builds changes; daily on `main` (03:17 UTC); `workflow_dispatch` | The desktop app on `windows-latest` and `macos-latest`: the Rust crate's clippy and tests, and the native test sessions that run there. |
| `next-app-tools-platforms.yml` | Through `ci.yml` touching `next/app-tools/` or the app files its real-WSL tests run; daily on `main` (03:47 UTC); `workflow_dispatch` | The app tools on `windows-latest` and `macos-latest` (clippy and tests), and the `WSL 2` and `WSL 1` jobs on GitHub-hosted `windows-latest`. |
| `next-release.yml` | `next-v*` tags; PRs touching `next/Dockerfile`, `next/.dockerignore`, `next/compose.example.yaml`, `next/cmd/pluxy-pack/` or the workflow | PRs: builds the container image (amd64, and arm64 without running it), starts it, polls `/healthz`, checks the panel and the bundled packages, and packs every extension. Tags: also uploads the archives and `registry.json` to the GitHub release and pushes the image to `ghcr.io`. Not run through `ci.yml`. |
| `next-app-tools-pack.yml` | Through `ci.yml` touching the app tools' manifests or workspace, `next/cmd/pluxy-pack/` or the workflow; `next-v*` tags | Builds the app tools on each platform's runner and packs them with `pluxy-pack -app-tools`, keeping them as workflow artifacts and publishing nothing. |
| `comment-check.yml` | Every PR and every merge-queue group (through `ci.yml`, which always runs it) | Runs `make comment-check` (`go run ./cmd/pluxy-commentcheck`) in `next/` on the files the change adds or edits, in Go, Rust, TypeScript and JavaScript, CSS, shell and `.github/` workflow YAML, and fails when a comment on a line the change adds or edits is not one `AGENTS.md` allows: a licence header, a line a tool reads (`//go:build`, `//go:embed`, a shebang, `// prettier-ignore`), a lint suppression (`//nolint`, `//lint:ignore`, `biome-ignore`, `eslint-disable`, `@ts-expect-error`, `shellcheck disable=`), a comment with a link (`http://` or `https://`) to the issue, RFC or vendor doc behind it, or a doc comment on a public item (a Go exported identifier outside `internal/`, tests and `package main`; a Rust `pub` item; a TypeScript `/** */` above an `export`). Comments already in a file are never checked, and files that declare themselves generated are skipped. The check prints each file and line with the rule; run it before pushing with `make comment-check` in `next/` (`BASE=origin/main`; it includes uncommitted and untracked files). `next/cmd/pluxy-commentcheck/rules.go` lists every allowed form |

When you add a workflow, add a row here. A workflow that must pass before a merge to `main` runs
through `ci.yml`: give it a `workflow_call` trigger instead of a `pull_request` one, add a path case
and a job for it in `ci.yml`, and add the job to `gate`'s `needs`.

## Pushes to `main`

`next-ci.yml` and `next-app.yml` also run on pushes to `main` touching their paths. Only a pull
request's run is cancelled by a newer push to the same branch, as `ci.yml`'s is; a push run to
`main` finishes, because a cancelled run skips its post steps, which are what save the caches
(`setup-go`, `setup-bun`, `Swatinem/rust-cache` with `save-if` on `main`, the apt cache). Caches
saved on `main` are the ones pull requests and merge-queue groups restore. A push run repeats what
the merge queue's group already proved on the same content, so it is there for those caches and to
show a failure on `main` itself; nothing else reads it (no badge, no `workflow_run`).

## Local checks

`make check` in `next/` runs the light checks `next-ci.yml` and `next-app.yml` run, from one set of
commands: `go build`, `go vet`, `gofmt -l`, `staticcheck` (its version is `STATICCHECK_VERSION` in
`next/Makefile`, which `next-ci.yml` runs through `make staticcheck`), the UI kit's type check, Biome
and unit tests, the desktop app's bun side without its build, `cargo fmt --check` for the app
and the app tools, and the comment check (`make comment-check`, against `origin/main`). It leaves out what is heavy: the whole `-race` suite (`make test`), clippy and
the Rust tests (`make tools`, `make app-rust`), the native test, and the browser tests
(`make ui-browser`), which run on CI and the devbox.

`make hooks` turns on `.githooks/pre-commit`, which checks the formatting of staged files. When a
tool it needs is missing it still lets the commit through, and prints a warning naming each check
that did not run.

## The `full-ci` label

The heavy jobs are `next-app.yml`'s Linux native build and shards, and all of
`next-app-platforms.yml`.

- A pull request's run leaves them out unless the pull request has the `full-ci` label.
- A merge-queue group always runs them.
- Adding the label starts `ci.yml` again.
- Label a pull request whose change is mainly native or platform code, or touches files,
  permissions, processes or paths, so Windows and macOS failures show before it is queued. Docs,
  core-only and CI pull requests go without it.

## Where jobs run

Every job runs on GitHub's runners unless a repository variable sends it elsewhere. Each variable
holds a `runs-on` value; when it is unset, the job runs on the GitHub runner it names.

| Variable | Jobs it takes |
| --- | --- |
| `PLUXY_LINUX_RUNNER` | `next-app.yml`'s `checks` job, when `PLUXY_LINUX_CLOUD_RUNNER` is unset. Never the native shards (they need `/dev/fuse`), `native-build` or `next-ci.yml`. |
| `PLUXY_WINDOWS_RUNNER` | The Windows leg of the `tools` job in `next-app-tools-platforms.yml` only. |
| `PLUXY_GATE_RUNNER` | `ci.yml`'s `changes` and `gate` jobs in merge-queue groups. Pull requests keep `ubuntu-latest`. |
| `PLUXY_LINUX_CLOUD_RUNNER` | `next-app.yml`'s `checks` (before `PLUXY_LINUX_RUNNER`) and `native-build`. |
| `PLUXY_MACOS_CLOUD_RUNNER` | A bare runner profile label (no `;key=value` settings). Outside pull requests: the macOS leg of `app` and of the `native` job's `package` and `platform` shards in `next-app-platforms.yml`, the macOS `build` job in `next-app-tools-pack.yml`, and the macOS `tools` job in `next-app-tools-platforms.yml` on daily and manual runs only. |

Rules that hold whatever the variables say:

- Only pushes, manual runs, merge-queue groups and pull requests from branches of this repository
  (except Dependabot's) can use a runner a variable names. Pull requests from forks run on GitHub's
  runners. The check is in the workflow files, which a fork can edit, so a fork's run also needs a
  maintainer's approval; check whether it changes `.github/workflows/` before approving.
- The native test shards and `next-app.yml`'s `app` job always run on GitHub's runners.
- Every Windows job except the one above stays on GitHub's runners: the registry tests need a runner
  that reports itself GitHub-hosted, the Windows `native` and `dialogs` jobs need a signed-in
  desktop session, and the WSL jobs need GitHub's Windows runners.
- The macOS `open` shard needs a GitHub-hosted runner, and `update` needs passwordless `sudo`. The
  `native` job checks its runner (`next/app/native/runner.ts`) through `PLUXY_EPHEMERAL_CI_RUNNER`,
  which accepts only a Namespace runner.
- The app tools' macOS Terminal launch tests run one at a time
  (`next/app-tools/execution/tests/launch_macos.rs`), as Terminal can miss a launch's Apple event
  (error -1712) on a busy runner.
- Jobs on runners a variable names restore caches but do not save them. Namespace runners report
  themselves self-hosted, so their Rust builds in `next-app.yml` start cold.
- Every job that installs Ubuntu packages does so through `.github/actions/apt-install`, which
  caches them and tries other mirrors when the runner's own fail.
