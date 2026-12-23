# CI

Reference for the GitHub Actions workflows in `.github/workflows/` and the runners they use. Each
workflow file says exactly which jobs run and what each checks.

## Workflows

| Workflow | Runs on | What it does |
| --- | --- | --- |
| `ci.yml` | Every PR and every merge-queue group | Works out which folders the change touches (for a PR, the diff against its base; for a group, what it adds to the group ahead of it, or to `main` for the first group), runs the workflows below whose paths it touches as reusable workflows (`comment-check.yml` for every change that is not docs-only), or only `docs-check.yml` when every changed file is docs (see "Docs-only changes"), and runs `gate`, the one required check, which passes only when every chosen workflow passed. A change to `ci.yml` runs them all. A pull request without the `full-ci` label leaves the heavy jobs to the merge queue (see "The `full-ci` label"). Editing a PR's title or body, or adding or removing a label other than `full-ci`, starts a light run that skips them (see "PR body and review checks"). |
| `core.yml` | Through `ci.yml` touching product files, `README.md`, `AGENTS.md`, `docs/*.md` or `docs/design/*.md` (the docs `TestDocs` reads), unless the change is docs-only; daily on `main` (02:17 UTC); pushes to `main` changing `go.mod` or the workflow (see "Pushes to `main`"); `workflow_dispatch` | UI type check, lint and unit tests; panel build; `gofmt -l .`, `go build ./...`, `go vet ./...` for Linux and, cross-compiled, for Windows and macOS, `staticcheck` (`make staticcheck`: three runs, for Linux, Windows and macOS, since a finding such as an unused test helper can show in one build only) and `govulncheck` (pinned, run with `go run`; govulncheck only warns), the source lints in `internal/lint` (`make lint`), `go test -race ./...`; the panel's browser test in Chromium and the extension pages test in Chromium, Firefox and WebKit. A separate `bench` job runs `go run ./cmd/pluxy-bench -check`, which fails when pluxy's added latency or memory passes the budgets in `cmd/pluxy-bench/budget.go`, or when a core restarted with every provider installed runs any of them before a request. On Windows, without a C compiler: the panel build with no `sh` on `PATH`, `go build ./...`, `go vet ./...`, and the whole Go suite (`go test ./...`, without `-race`), with no `sh` on `PATH` and the panel required; the `e2e` package runs on its own after the other packages, as its parallel cores, run beside them, slow the other packages until their tests time out. While macOS CI is on, a `core (macos)` job runs the UI unit tests, the panel build, `go build ./...`, `go vet ./...` and `go test -race ./...` on macOS, and a `macOS install, service and uninstall` job runs `.github/scripts/macos-journey.sh`: it packs a darwin release, runs `install-check.sh` on it, then installs it for the runner's user with `install.sh`, runs it as the launch agent (killing core and the supervisor to see them come back, then stop, start and restart), adds an account against a fake upstream, sends a request, connects five coding tools, and checks that `pluxy uninstall` leaves no file, agent or process behind. It refuses to run outside GitHub Actions on macOS, as it changes the signed-in user's own folders. A pull request without `full-ci` runs `make test-quick` (`go test -short` without `-race`, leaving out `e2e`, `corpus` and `conformance`) instead of `go test -race ./...`, and skips the browser tests, `bench` and the Windows job. |
| `desktop.yml` | Through `ci.yml` touching product files, the workflow or the apt-install action, unless the change is docs-only; daily on `main` (02:47 UTC); pushes to `main` changing a file its caches are keyed on (`go.mod`, `desktop/src-tauri/Cargo.toml` and `Cargo.lock`, `desktop/native/appimage.ts`, `desktop/package.ts`), the workflow or `.github/actions/apt-install`; `workflow_dispatch` | The desktop app: type check, lint, unit tests and build; `cargo fmt --check`, `cargo clippy`, `cargo test --locked`; format, clippy and tests of `coding-tools`. The native test on Xvfb: `native-build` builds once, shard jobs (`desktop/native/shards.ts`) run their sessions on it and upload each session's last screenshot. The `app` job passes only when the others did. A pull request without `full-ci` skips `native-build` and the shards. |
| `desktop-platforms.yml` | Through `ci.yml` when what it builds changes (a pull request only with `full-ci`); daily on `main` (03:17 UTC); `workflow_dispatch` | The desktop app on `windows-latest`, and on `macos-latest` only while macOS CI is on (see "macOS CI"): the Rust crate's clippy and tests, and the native test sessions that run there. On macOS the `app` job also runs `make app-local`, checks the bundle (core, providers, add-ons, signature, the bundled core's version) and keeps its disk image for 7 days as the artifact `pluxy-local-build-macos-<arch>`. A manual run with `windows_local` set to `true` also keeps the runnable Windows app folder for 7 days as `pluxy-local-build-windows-<arch>`. Extract the whole folder before opening `pluxy-app.exe`. |
| `coding-tools-platforms.yml` | Through `ci.yml` touching `coding-tools/` or the app files its real-WSL tests run (a pull request only with `full-ci`); daily on `main` (03:47 UTC); `workflow_dispatch` | The app tools on `windows-latest`, and on `macos-latest` only while macOS CI is on (clippy and tests), and the `WSL 2` and `WSL 1` jobs on GitHub-hosted `windows-latest`. |
| `release.yml` | Manual runs (`workflow_dispatch`), `vX.Y.Z` or `vX.Y.Z-suffix` tags and PRs touching `Dockerfile`, `.dockerignore`, `compose.example.yaml`, `cmd/pluxy-pack/`, `cmd/pluxy/uninstall*.go`, `desktop/package.ts`, `desktop/native/appimage.ts`, `desktop/src-tauri/tauri.linux.conf.json`, `install.sh`, `.github/scripts/install-check.sh` or the workflow | [Builds and tests the release](#release-builds). Only a tag push can publish downloads and the container image. Runs outside `ci.yml`. |
| `coding-tools-pack.yml` | Through `ci.yml` touching the app tools' manifests or workspace, `cmd/pluxy-pack/` or the workflow (a pull request only with `full-ci`); `vX.Y.Z` or `vX.Y.Z-suffix` tags; `workflow_dispatch` | Builds the app tools on each platform's runner (macOS only while macOS CI is on, and then packed for the darwin platforms too) and packs them with `pluxy-pack -app-tools`, keeping them as workflow artifacts and publishing nothing. |
| `comment-check.yml` | Every PR and every merge-queue group (through `ci.yml`), except a docs-only change, whose Markdown files it does not read | Runs `make comment-check` (`go run ./cmd/pluxy-commentcheck`) at the repository root on the files the change adds or edits, in Go, Rust, TypeScript and JavaScript, CSS, shell and `.github/` workflow YAML, and fails when a comment on a line the change adds or edits is not one `AGENTS.md` allows: a licence header, a line a tool reads (`//go:build`, `//go:embed`, a shebang, `// prettier-ignore`), a version comment after a SHA-pinned `uses:` line (`# v4.4.0`, which Dependabot and `zizmor` read), a lint suppression (`//nolint`, `//lint:ignore`, `biome-ignore`, `eslint-disable`, `@ts-expect-error`, `shellcheck disable=`), a comment with a link (`http://` or `https://`) to the issue, RFC or vendor doc behind it, or a doc comment on a Go exported identifier in a package other programs import (not under `internal/`, `extensions/`, `examples/`, `tests/` or `cmd/`, and not in tests or `package main`; nothing in Rust, TypeScript or JavaScript counts, as none of it is published). Comments already in a file are never checked, and files that declare themselves generated are skipped. The check prints each file and line with the rule; run it before pushing with `make comment-check` at the repository root (`BASE=origin/main`; it includes uncommitted and untracked files). `cmd/pluxy-commentcheck/rules.go` lists every allowed form |
| `docs-check.yml` | Through `ci.yml` when every changed file is docs, and when `ci.yml` or `docs-check.yml` changes | `go test -v` of `TestDocs` (`cmd/pluxy/docs_test.go`: every `pluxy` command, flag, `PLUXY_` variable, relative link, repository path and quick-start command the docs name exists) and of `TestManagementErrorTable` (`internal/core`: the error table in `docs/management-api.md` matches the codes core answers), the only tests that read the docs; it fails when either test did not run, so a rename cannot make it pass empty |
| `newest-tools.yml` | Daily on `main` (04:23 UTC); `workflow_dispatch`. Never on a pull request and not part of `gate`: another company's release must not block a merge | One job per coding tool (Claude Code, Codex). Downloads its newest npm release without running install scripts, connects it to a core built from the checkout with `pluxy tool connect`, has it give a plain answer, make a tool call and take a second turn against a fake upstream, disconnects it, and checks its settings files are as they were (`TestRealToolsThroughPluxy` in `tests/e2e`). The run's error names the tool, the version and the step that failed; "was not downloaded" and "does not start" mean pluxy was not tested. It uses no build cache, as it runs programs nobody here has reviewed |
| `pr-checks.yml` | Every PR (through `ci.yml`); a merge-queue group skips it | Runs the unit tests of the scripts in `.github/scripts`, then the PR body check and the review check described in "PR body and review checks" |
| `workflow-lint.yml` | PRs and merge-queue groups (through `ci.yml`) touching `.github/`, unless the change is docs-only | `actionlint` (with the runner's `shellcheck`) and `zizmor` over `.github/`, each pinned by version; `zizmor`'s settings are in `.github/zizmor.yml`: it turns off `self-repository` (`$/` is not yet accepted by `actionlint` 1.7.12) and ignores two `cache-poisoning` findings on `setup-go` steps in `release.yml` and `coding-tools-pack.yml`, which cache only when the event is a pull request, never on the tag push that publishes, and one `adhoc-packages` finding in `newest-tools.yml`, whose purpose is to install a release no lockfile has yet (the ignores name a line, so move them when those steps move) |

When you add a workflow, add a row here. A workflow that must pass before a merge to `main` runs
through `ci.yml`: give it a `workflow_call` trigger instead of a `pull_request` one, add a path case
and a job for it in `ci.yml`, and add the job to `gate`'s `needs`.

## Docs-only changes

A change is docs-only when every file it touches is one of these: a Markdown file in `docs/`, a
Markdown file at the top of the repository (`README.md`, `AGENTS.md`, `CLAUDE.md`,
`THIRD_PARTY_NOTICES.md`), one of the component `README.md` files that `TestDocs` reads (`docFiles`
in `cmd/pluxy/docs_test.go`), or `.github/pull_request_template.md`. `ci.yml` then runs
`docs-check.yml` and nothing else it chooses (`pr-checks.yml` still runs on the PR, and `gate` as
always), in the PR's run and in the merge-queue group's. A change with any other file runs exactly
what it ran before, docs included. That covers an image or other non-Markdown file in `docs/`,
Markdown that tests read as data (`ui/tests/terms.md`), and every other `README.md` in the repository:
some sit in folders that a build embeds or packs whole, or that a test reads
(`cmd/pluxy/newpackage/`, an app tool's `pages/` folder, a `testdata/` folder).

The docs check runs the only checks a docs edit can fail: the Go tests that read the docs. The other
checks do not read these files: the comment check skips Markdown, Biome's settings leave `*.md` out,
and no build packs the files above. A merge-queue group compares with the group ahead of it, as
every group does, so a docs-only group behind a code change runs only the docs check, on top of that
code; the code change was checked by its own group, and the queue merges a group only once every
group ahead of it passed.

## Pushes to `main`

The merge queue pushes to `main` exactly the commit its group tested, so a run on every push would
test the same content a second time. `core.yml` and `desktop.yml` run on `main` for two other
reasons only:

- The caches. Pull requests and merge-queue groups restore only caches saved on `main` (a cache saved
  on their own ref serves only that ref). The jobs on GitHub's runners save them: `setup-go`'s, keyed
  on `go.mod`; the native release shard's `Swatinem/rust-cache`, keyed on the Rust toolchain and
  `desktop/src-tauri`'s `Cargo.toml` and `Cargo.lock`; the pinned downloads of the native test, keyed
  on `desktop/native/appimage.ts` and `desktop/package.ts`; and the apt cache. So each runs on a
  push to `main` that changes one of those files, or its own workflow file; a key that did not
  change saves nothing new. While `PLUXY_LINUX_CLOUD_RUNNER` is unset, `native-build` runs on
  GitHub's runners and also saves the `app` Rust cache, which is keyed on the app tools' Cargo files
  too; a change to those alone is saved by the next daily run.
- A daily run on `main` (02:17 and 02:47 UTC), which refreshes the apt cache (its key follows the
  Ubuntu archive, not a file here) and shows a failure on `main` itself, such as a test that
  depends on the date or on something outside the repository.

Only a pull request's run is cancelled by a newer push to the same branch; a run on `main` that has
started finishes, because a cancelled run skips its post steps, which are what save the caches (one
still waiting for a runner is replaced by a newer run of the same workflow on `main`). Nothing else reads
these runs (no badge, no `workflow_run`). `desktop-platforms.yml` and
`coding-tools-platforms.yml` run on `main` once a day only, at 03:17 and 03:47 UTC.
A `vX.Y.Z` or `vX.Y.Z-suffix` tag also starts `coding-tools-pack.yml`. That workflow checks the app tools separately and publishes nothing.

A commit that reaches `main` without the merge queue (a repository admin can bypass the ruleset)
gets no heavy run until the next daily run, unless it changes one of the files above: its pull
request ran only the fast checks unless it had `full-ci`. Merge through the queue.

## Release builds

On PRs and merge-queue groups, `ci.yml` selects `release-check` for the Release workflow's
PR paths, core self-update and version code, and the core and desktop version files.
It runs even without `full-ci`. It checks the shell scripts, compares the installer's first
download with the updater's using a fake downloader, validates both versions and tests archive
packing and interrupted updates with a fake core. The existing `gate` requires this job whenever
selected. The separate Release workflow still runs the full rehearsal on its own triggers.

To check the packages without pushing a tag, select **Release** in Actions and choose
the branch under **Run workflow**. [GitHub enables manual runs](https://docs.github.com/en/actions/how-tos/manage-workflow-runs/manually-run-a-workflow)
once the workflow on `main` includes `workflow_dispatch`. Manual runs and pull requests build
and test the same targets as a tag push. They use a temporary key for the installer test and
skip both publishing jobs.

- **Core.** `build-clients` compiles the coding-tool add-ons. `pack` checks the bundled registry
  and its archives. `core-archive` builds the panel and packs core for Linux (amd64 and arm64),
  Windows (amd64) and, with [macOS CI](#macos-ci) on, macOS (amd64 and arm64).
- **Installer.** `install-check` checks the shell scripts, then installs, starts, updates and
  removes core in a temporary home. It also checks that the installer refuses altered or unsigned
  downloads, a different signing key and a wrong version.
- **Desktop app.** `app-linux` builds the AppImage, `.deb` and `.rpm` on amd64 and arm64 Linux.
  It checks the build inside the `.deb` and runs the [release checks](../desktop/README.md#packages)
  on the AppImage.
- **Container.** `image-check` builds and runs the amd64 image. It checks health, the panel,
  bundled packages and version. On a fresh volume it checks that `pluxy status` reaches core
  and the extension pages port answers. It then builds the arm64 image.

Before tagging, check the versions. The tag sets the core and container versions. A branch
build takes the core version from [core-release.json](../desktop/core-release.json).
The Linux desktop packages always take their version from [tauri.conf.json](../desktop/src-tauri/tauri.conf.json).

On a `vX.Y.Z` or `vX.Y.Z-suffix` tag push, all four checks must pass before `release` signs the checksums and
uploads the [downloads](install.md), package archives and `registry.json` to GitHub. The `image`
job waits for that upload to succeed before pushing to `ghcr.io/stdotwork/pluxy`. A tag with
a suffix produces a prerelease and only a versioned image. A tag without a suffix also updates
the container tag `latest`. The workflow does not mark either GitHub release as **Latest**.

Use a [semantic version](https://semver.org/spec/v2.0.0.html) without build metadata.
Numeric components and numeric prerelease identifiers cannot have leading zeros.
Once a tag is public, keep it on the same commit even if packaging fails. Go can already
have recorded the module's checksum. Retry the same commit or
[publish a new version](https://go.dev/doc/modules/publishing) for a code fix.

### Test the installer locally

On Linux or macOS, start in the repository root with the [build tools](../README.md#quick-start), Bash,
Python 3, `jq`, `curl`, `tar`, `script`, `shasum` and either minisign or OpenSSL 3. The test
serves the archive on loopback and uses disposable signing keys. It leaves the build in
`$out` for inspection.

```bash
out=$(mktemp -d)
go generate ./internal/panel
go run ./cmd/pluxy-pack -out "$out" -core -core-archive "$(jq -r .version desktop/core-release.json)"
./.github/scripts/install-check.sh "$out"
```

The test first tries the installation commands in [the guide](install.md) with a local
stand-in for GitHub. The refusal messages that follow are expected. A successful run ends
with confirmation that `pluxy uninstall` removed everything the test installed.

## Local checks

`make check` at the repository root runs the light checks `core.yml` and `desktop.yml` run, from one set of
commands: `go build`, `go vet` (also with `GOOS=windows` and `GOOS=darwin`), `gofmt -l`, `staticcheck` for this system, Windows and macOS (its version
is `STATICCHECK_VERSION` in `Makefile`, which `core.yml` runs through `make staticcheck`), the source lints (`make lint`:
`go test` of `internal/lint`, whose rules flag hand-written forms that have a shared helper, each
with an allowlist of today's sites that may only shrink), the UI kit's type check, Biome
and unit tests, the desktop app's bun side without its build, `cargo fmt --check` for the app
and the app tools, and the comment check (`make comment-check`, against `origin/main`). `make test-quick` runs the Go
tests a pull request's CI runs. `make check` leaves out what is heavy: the whole `-race` suite (`make test`), clippy and
the Rust tests (`make tools`, `make app-rust`), the native test, and the browser tests
(`make ui-browser`), which run on CI and the devbox.

`make hooks` turns on `.githooks/pre-commit`, which checks the formatting of staged files. When a
tool it needs is missing it still lets the commit through, and prints a warning naming each check
that did not run.

## The `full-ci` label

The heavy jobs are `core.yml`'s `go test -race ./...` (with `e2e`, `corpus` and `conformance`),
browser tests, `bench` and Windows job; `desktop.yml`'s Linux native build and shards; and all of
`desktop-platforms.yml`, `coding-tools-platforms.yml` and `coding-tools-pack.yml`. A pull
request's run without them is the build, vet (also cross-compiled for Windows), `gofmt`,
staticcheck (also for Windows and macOS), the source lints, govulncheck, `make test-quick`, the UI kit's and the app's type check, lint and unit tests, the app's Rust
checks (`desktop.yml`'s `checks` job), the comment check, the workflow lint, the docs check and the
PR checks.

- A pull request's run leaves them out unless the pull request has the `full-ci` label.
- A merge-queue group always runs them.
- Adding the label starts `ci.yml` again.
- Label a pull request whose change is mainly native or platform code, or touches files,
  permissions, processes or paths, so Windows failures (and macOS ones, while macOS CI is on) show before it is queued. Docs,
  core-only and CI pull requests go without it.

## PR body and review checks

`pr-checks.yml` holds two checks, run on every pull request through `ci.yml`. `gate` needs the job, so a PR cannot be queued while either fails. A merge-queue group has no body or labels, so it skips the job and `gate` requires it skipped there; the PR's own run is the check.

**PR body.** The body needs the headings of the PR template (`.github/pull_request_template.md`), in order: `## Why`, `## What changed`, `## Scope`, `## Tradeoffs`, `## Evidence`, `## Merge danger`. `## Scope` and `## Evidence` are required, a heading present must have text, and nothing comes before the first heading. `## Evidence` fails when it says nothing (`n/a`, `none`, `TBD`) or promises evidence instead of showing it (`will be added`, `to follow`, `TODO`, `coming soon`, `added later`); words inside code spans and code blocks are not read as promises, so command output may contain them. A PR that changes only docs (`docs/`, root and `**/README.md` files, the PR template) is not checked: it has no behaviour to show evidence for. The Markdown files that tests read, such as `ui/tests/terms.md`, are not docs. A PR opened by `dependabot[bot]` is not body-checked either: its CI is its evidence (the check reads the PR author, which a user cannot take). The review check still applies to it.

**Review of risky changes.** `.github/risky-paths.txt` lists the files whose change needs a review before it merges: the extension protocol and its spec, credential and token storage, secret handling and redaction, the client-key and management-key checks and the management API, TLS and client-address handling, routing, and each extension's login, OAuth and endpoint forwarding. One glob per line (`*` stays in a folder, `**` crosses folders); a line starting with `!` leaves matching files out (test files). The check fails while the PR changes a listed file and has no `review-passed` label. A reviewer who neither wrote nor fixed the change (for an agent, a separate session) posts a review of it on the PR, its findings are fixed or answered, and then the label is added. The label is checked as it stands, so a push after the label does not remove it. Every pattern must match a tracked file (a unit test checks it), so a rename or deletion must update the list.

**Light runs.** Editing the title or body (not the base branch) and adding or removing a label other than `full-ci` start `ci.yml` again, but the `changes` job and so every workflow it chooses are skipped. `pr-checks` runs again with the new body and labels, and the `last-full-run` job waits until every earlier run of the same commit (created before this run, or before this attempt started when it is a rerun) has finished, then passes only when the latest of them whose `changes` job ran passed its workflows: the step "Every chosen workflow passed" of that run's `gate` succeeded (`.github/scripts/last_full_run.py`). A run cancelled before any of its jobs started does not count. While GitHub's API does not yet list that step, that run's `changes` or `gate` job, or all of that run's jobs, the job waits and reads them again instead of failing, within its 180 minutes: during an Actions incident GitHub listed finished jobs without their steps for over half an hour. `gate` passes only when both passed. Light runs have a concurrency group of their own (the PR's group with `-light` added), because GitHub cancels the run already pending in a group when another joins it: in the PR's own group, a light run started while a full run waited there would cancel that full run. A newer light run cancels an older one; full runs and light runs never cancel each other. Only the newest `ci.yml` run of a commit decides the PR's `gate`, so after rerunning a failed full run, also rerun the newest light run of that commit (a body or label change since the push), and not an older one: an older light run rerun now cancels the newer one.

## macOS CI

macOS CI is off. No workflow starts a macOS job on any trigger (pull requests with `full-ci`,
merge-queue groups, the daily runs, manual runs without the `macos` input below, tags), and `gate` neither waits for nor fails over
the missing jobs: the macOS legs are left out of each job's matrix, so Windows and Linux jobs run as
before. `coding-tools-pack.yml` and `release.yml`'s `pack` job pack for Linux and Windows only while it is off.

To turn it back on, set the repository variable `PLUXY_MACOS_CI` to `on` (Settings, Secrets and
variables, Actions, Variables; or `gh variable set PLUXY_MACOS_CI --body on`). Every macOS job
returns on the next run, and deleting the variable or setting it to anything else turns them off
again. Nothing else changes; `PLUXY_MACOS_CLOUD_RUNNER` below still picks where the macOS jobs run.

To run the macOS jobs once while it stays off, start a manual run with the `macos` input set to
`true`. `core.yml`, `desktop-platforms.yml`, `coding-tools-platforms.yml` and
`coding-tools-pack.yml` each take it, and run their macOS legs on that run only, beside their
other jobs:

```bash
for w in core desktop-platforms coding-tools-platforms coding-tools-pack; do
  gh workflow run "$w.yml" --ref main -f macos=true
done
```

Pull requests and merge-queue groups never wait for a Mac this way.

## Where jobs run

Every job runs on GitHub's runners unless a repository variable sends it elsewhere. Each variable
holds a `runs-on` value; when it is unset, the job runs on the GitHub runner it names.

| Variable | Jobs it takes |
| --- | --- |
| `PLUXY_LINUX_RUNNER` | `desktop.yml`'s `checks` job, when `PLUXY_LINUX_CLOUD_RUNNER` is unset. Never the native shards (they need `/dev/fuse`), `native-build` or `core.yml`. |
| `PLUXY_WINDOWS_RUNNER` | The Windows leg of the `tools` job in `coding-tools-platforms.yml` only. |
| `PLUXY_GATE_RUNNER` | `ci.yml`'s `changes` and `gate` jobs in merge-queue groups. Pull requests keep `ubuntu-latest`. |
| `PLUXY_LINUX_CLOUD_RUNNER` | `desktop.yml`'s `checks` (before `PLUXY_LINUX_RUNNER`) and `native-build`. |
| `PLUXY_MACOS_CLOUD_RUNNER` | Only while macOS CI is on. A bare runner profile label (no `;key=value` settings). Outside pull requests: `core.yml`'s `core (macos)` and `macOS install, service and uninstall` jobs, the macOS leg of `app`, of `dialogs` and of the `native` job's `package` and `platform` shards in `desktop-platforms.yml`, the macOS `build` job in `coding-tools-pack.yml`, the macOS `build-clients` job in `release.yml`, and the macOS `tools` job in `coding-tools-platforms.yml` on daily and manual runs only. |

Rules that hold whatever the variables say:

- Only pushes, scheduled runs, manual runs, merge-queue groups and pull requests from branches of
  this repository (except Dependabot's) can use a runner a variable names. Pull requests from forks run on GitHub's
  runners. The check is in the workflow files, which a fork can edit, so a fork's run also needs a
  maintainer's approval; check whether it changes `.github/workflows/` before approving.
- The native test shards and `desktop.yml`'s `app` job always run on GitHub's runners.
- Every Windows job except the one above stays on GitHub's runners: the registry tests need a runner
  that reports itself GitHub-hosted, the Windows `native` and `dialogs` jobs need a signed-in
  desktop session, and the WSL jobs need GitHub's Windows runners.
- The macOS `open` shard needs a GitHub-hosted runner, and `update` needs passwordless `sudo`. The
  `native` and `dialogs` jobs check their runner (`desktop/native/runner.ts`) through
  `PLUXY_EPHEMERAL_CI_RUNNER`, which accepts only a Namespace runner.
- The app tools' macOS Terminal launch tests run one at a time
  (`coding-tools/execution/tests/launch_macos.rs`), as Terminal can miss a launch's Apple event
  (error -1712) on a busy runner.
- Jobs on runners a variable names restore caches but do not save them. Namespace runners report
  themselves self-hosted, so their Rust builds in `desktop.yml` start cold.
- Every job that installs Ubuntu packages does so through `.github/actions/apt-install`, which
  caches them and tries other mirrors when the runner's own fail. apt checks each cached or
  downloaded package against the signed package index it just fetched, so neither the cache nor a
  fallback mirror is trusted with what is installed. Only jobs given `save: 'true'` save the cache,
  and only from pushes, scheduled runs and manual runs; they run on GitHub's runners (the native
  shards), so the scheduled run on `main` saves it.
