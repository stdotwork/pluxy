# CI

The GitHub Actions workflows in `.github/workflows/`, what runs on a pull request and in the merge
queue, and how to run the same checks locally. Each workflow file is the exact reference for its
jobs.

## How a change is checked

Pull requests go to `dev`, which needs a passing `gate` check and has no merge queue. `main` takes its
changes from `dev` through a merge queue. Pull requests and merge-queue groups run `ci.yml`. Its `changes` job works out which folders the
change touches (for a pull request, the diff against its base; for a merge-queue group, what the
group adds to the one ahead of it) and runs the matching workflows as reusable workflows. Its `gate`
job is the one required check: it passes only when every workflow `changes` chose passed. A change
to `ci.yml` runs every workflow.

A pull request runs the fast checks: build, vet (also cross-compiled for Windows and macOS),
`gofmt`, staticcheck, the source lints, govulncheck, the Go tests without `-race`, e2e, corpus and
conformance (`make test-quick`), the UI's and the app's type check, lint and unit tests, the app's
Rust checks, the comment check, the workflow lint and the PR checks.

A merge-queue group, and a pull request with the `full-ci` label, also runs the heavy jobs whose paths
the change reaches: the `-race` suite with
e2e, corpus and conformance; the browser tests; the benchmark check; the Windows core job; the Linux
native test; and the platform and pack workflows.

### The `full-ci` label

Adding the label runs `ci.yml` again with the heavy jobs. Without it, a change merged into `dev` first
meets them in the merge queue to `main`. It is worth the wait for a change that is mainly native or
platform code, or touches files, permissions, processes or paths, where Windows and macOS differ.

### Docs-only changes

A change is docs-only when every file it touches is one of these:

- a Markdown file under `docs/`;
- a Markdown file at the top of the repository, such as `README.md` or `AGENTS.md`;
- a `README.md` in any folder whose path does not start with a dot;
- `.github/pull_request_template.md`.

A `README.md` in a folder that a build ships whole is not docs: the `pluxy ext new` templates
(`cmd/pluxy/newpackage/`, embedded in core) and the add-ons' pages (`coding-tools/*/pages/`, packed into
their archives). When you embed or pack another folder, add it to the rule.

`ci.yml` then runs only `docs-check.yml`, besides the PR checks and `gate`. Any other file in the
change, including an image in `docs/` or Markdown that a test reads as data (`ui/tests/terms.md`),
runs the full selection. The checks this skips do not read these files, except two that read a doc and
so can first fail on a later change: `TestCLIExitTableOfTheDocs` in the end-to-end tests
(`docs/reference/cli.md`) and `install-check.sh` in `release.yml` (`docs/user/install.md`). The rule is
in `ci.yml` (`is_doc`) and in `.github/scripts/pr_checks.py` (`is_doc`), and
`.github/scripts/test_docs_only.py` checks that they agree.

## Workflows

When you add a workflow, add a row here. A workflow that must pass before a merge runs through
`ci.yml`: give it a `workflow_call` trigger instead of a `pull_request` one, add a path case and a
job for it in `ci.yml`, and add the job to `gate`'s `needs`.

| Workflow | Runs on | What it does |
| --- | --- | --- |
| `ci.yml` | Every pull request and merge-queue group | Chooses the workflows below and runs `gate`, the required check. Also runs `release-check` when the change touches release, installer, self-update or version files. |
| `core.yml` | Through `ci.yml` for product files, the top-level guides and Markdown under `docs/` (unless docs-only); daily on `main`; manual | UI checks and panel build; `gofmt`, build, vet for Linux, Windows and macOS, staticcheck, the source lints and govulncheck; the Go tests; the browser tests; the Windows core job; the `bench` job (`go run ./cmd/pluxy-bench -check`); the macOS jobs while macOS CI is on. |
| `desktop.yml` | Through `ci.yml` for product files (unless docs-only); daily on `main`; manual | The app's type check, lint, unit tests and build; `cargo fmt`, clippy and tests for the app and `coding-tools`; the native test on Xvfb, built once and run in shards (`desktop/native/shards.ts`). |
| `desktop-platforms.yml` | Through `ci.yml` when what it builds changes (a pull request only with `full-ci`); daily; manual | The app on Windows, and on macOS while macOS CI is on: clippy, tests and the native sessions. A manual run with `windows_local` keeps a runnable Windows app folder as an artifact for 7 days. |
| `coding-tools-platforms.yml` | Through `ci.yml` for `coding-tools/` and the app files its WSL tests run (a pull request only with `full-ci`); daily; manual | The coding-tool add-ons on Windows (and macOS while macOS CI is on), and the WSL 2 and WSL 1 jobs. |
| `coding-tools-pack.yml` | Through `ci.yml` for the add-ons' manifests and workspace or `cmd/pluxy-pack/` (a pull request only with `full-ci`); release tags; manual | Builds the add-ons on each platform and packs them with `pluxy-pack -app-tools`. Publishes nothing. |
| `comment-check.yml` | Through `ci.yml` for every change that is not docs-only | `make comment-check`: fails when a line the change adds or edits carries a comment the rule in [CONTRIBUTING.md](../../CONTRIBUTING.md#code-style) does not allow. `cmd/pluxy-commentcheck/rules.go` lists the allowed forms. |
| `docs-check.yml` | Through `ci.yml` for docs-only changes and changes to itself | Runs `TestDocs` and `TestManagementErrorTable`, the fast tests that read the docs, and fails if either did not run. |
| `pr-checks.yml` | Through `ci.yml` on pull requests only | The unit tests of `.github/scripts`, then the PR body and review checks below. |
| `workflow-lint.yml` | Through `ci.yml` for changes under `.github/` | `actionlint` and `zizmor`, each pinned. `zizmor`'s settings are in `.github/zizmor.yml`. |
| `newest-tools.yml` | Daily on `main`; manual | Connects the newest Claude Code and Codex from npm to a core with fake upstreams, and checks an answer, a tool call, a second turn and disconnect. Not part of `gate`, since a release of theirs can break it. |
| `release.yml` | Release tags, manual runs, and pull requests touching its packaging files | Builds and tests the release; only a tag push publishes. See [release.md](release.md). Runs outside `ci.yml`. |

### Pushes to `main`

The merge queue pushes to `main` exactly the commit its group tested, so `main` gets no run per
merge. `core.yml` and `desktop.yml` run on a push to `main` only when it changes a file their caches
are keyed on (`go.mod`, the app's `Cargo.toml` and `Cargo.lock`, `desktop/native/appimage.ts`,
`desktop/package.ts`, the apt-install action, or the workflow itself): pull requests and merge-queue
groups can only restore caches saved on `main`. The daily runs refresh the apt cache and catch
failures that depend on the date or on something outside the repository.

A commit that reaches `main` without the merge queue gets no heavy run until the next daily run.

## PR checks

`pr-checks.yml` runs on every pull request, and `gate` needs it. A merge-queue group has no body or
labels, so it skips the job there.

**PR body.** The body needs the headings of the PR template (`.github/pull_request_template.md`), in
order. `## Scope` and `## Evidence` are required, every heading present must have text, and nothing
comes before the first heading. `## Evidence` fails when it says nothing (`n/a`, `none`, `TBD`) or
promises evidence instead of showing it (`TODO`, `to follow`); text in code spans and blocks is not
read as a promise. Docs-only pull requests and Dependabot's are not body-checked.

**Review of risky changes.** `.github/risky-paths.txt` lists the files whose change needs a review
before it merges: the extension protocol and its spec, credential storage, redaction, key checks and
the management API, TLS and client-address handling, routing, and each extension's login and
forwarding. The check fails while a pull request changes a listed file and has no `review-passed`
label. Someone who did not write or fix the change reviews it on the pull request, the findings are
fixed or answered, and then the label is added. Each pattern in the list must match a tracked file
(a unit test checks this), so a rename or deletion must update the list.

**Light runs.** Editing a pull request's title or body, or adding or removing a label other than
`full-ci`, runs `ci.yml` again without choosing any workflow. `pr-checks` runs with the new body and
labels, and `last-full-run` waits for the earlier runs of the same commit and passes only if the
latest full one passed (`.github/scripts/last_full_run.py`). Only the newest `ci.yml` run of a commit
decides the pull request's `gate`. So after rerunning a failed full run, rerun the newest light run of
that commit too.

## Running the checks locally

From the repository root, `make` lists the targets.

| Target | Runs |
| --- | --- |
| `make check` | The light checks: Go build, vet for this system, Windows and macOS, `gofmt`, staticcheck, the source lints, the UI kit's and the app's type check, Biome and unit tests, `cargo fmt --check`, and the comment check against `origin/dev` |
| `make test-quick` | The Go tests a pull request runs |
| `make test` | The whole Go suite with `-race`, including e2e, corpus and conformance |
| `make ui-browser` | The UI's browser tests in headless Chromium |
| `make tools`, `make app-rust` | Clippy and the Rust tests of `coding-tools` and the app |
| `make comment-check` | The comment check (`BASE=origin/dev`; includes uncommitted and untracked files) |
| `go test ./cmd/pluxy -run TestDocs -count=1` | The docs check |

`make hooks` turns on `.githooks/pre-commit`, which checks the formatting of staged files. When a
tool it needs is missing, it lets the commit through and names each check that did not run.
`CHECK_AGENT_SIZE=1 git commit` also refuses a staged file over 20,000 bytes that `.gitattributes` marks
`pluxy-agent`, apart from lockfiles and generated files.

## macOS CI

macOS CI is off unless the repository variable `PLUXY_MACOS_CI` is `on`. While it is off, no
workflow starts a macOS job, and release builds pack for Linux and Windows only. To turn it on, set
the variable (`gh variable set PLUXY_MACOS_CI --body on`); deleting it turns it off again.

To run the macOS jobs once while it is off, start a manual run with the `macos` input:

```bash
for w in core desktop-platforms coding-tools-platforms coding-tools-pack; do
  gh workflow run "$w.yml" --ref main -f macos=true
done
```

## Where jobs run

Every job runs on GitHub's runners unless a repository variable names another runner. Each variable
holds a `runs-on` value.

| Variable | Jobs it takes |
| --- | --- |
| `PLUXY_LINUX_RUNNER` | `desktop.yml`'s `checks` job, when `PLUXY_LINUX_CLOUD_RUNNER` is unset |
| `PLUXY_LINUX_CLOUD_RUNNER` | `desktop.yml`'s `checks` and `native-build` jobs |
| `PLUXY_WINDOWS_RUNNER` | The Windows leg of `coding-tools-platforms.yml`'s `tools` job |
| `PLUXY_GATE_RUNNER` | `ci.yml`'s `changes` and `gate` jobs in merge-queue groups |
| `PLUXY_MACOS_CLOUD_RUNNER` | The macOS jobs outside pull requests, while macOS CI is on. A bare runner profile label |

- Pull requests from forks, and Dependabot's, always run on GitHub's runners. The check is in the
  workflow files, which a fork can edit, so a fork's run also needs a maintainer's approval: check
  whether it changes `.github/workflows/` before approving.
- The native test shards, `desktop.yml`'s `app` job and every other Windows job stay on GitHub's
  runners: the shards need `/dev/fuse`, the Windows registry tests need a runner that reports itself
  GitHub-hosted, and the WSL and native Windows jobs need GitHub's Windows images.
- Jobs on a runner a variable names restore caches but do not save them.
- Jobs that install Ubuntu packages do so through `.github/actions/apt-install`, which caches them
  and falls back to other mirrors. apt checks every package against the signed index it just
  fetched, so neither the cache nor a mirror is trusted with what is installed.
