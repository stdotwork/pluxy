# AGENTS.md

Read [README.md](README.md) for what pluxy is and [CONTRIBUTING.md](CONTRIBUTING.md) for the
layout, build and test commands, code style and pull request conventions. This file adds what an
agent working in the repository needs on top of that. Treat it as good defaults: the developer's
instructions override anything here.

## Ways to do damage

1. **The live proxy.** The machine you are on may be running the developer's own pluxy, serving
   their agent sessions, possibly this one. Never stop, signal, restart, reconfigure or load-test a
   core you did not start. Test on a random free port with a temporary `HOME`. `pluxy` with no
   `--url` or `--config` finds the real config, so give every test command its own.
2. **Killing by pattern.** Never `pkill`, `killall` or kill a PID found by matching a name or path:
   other agents run the same programs. Stop only processes whose PID you recorded when you started
   them.
3. **Real credentials.** Tests and checks use the fake providers, never a real account or API key.
   Never copy sign-ins out of the developer's pluxy, `~/.claude` or `~/.codex`.

## Finding your way

[docs/internals/architecture.md](docs/internals/architecture.md) maps each area to its entry files,
tests and fakes. Read it before searching the tree.

## Verifying

- Run the checks for the area you changed (CONTRIBUTING.md, "Test"), and `make test-quick` before
  you push. Leave the full `make test` suite to CI unless your change needs it.
- For a change a user meets (the CLI, the client API, the panel, the desktop app), use it in a
  running core as a user would before calling it done. The `verify-pluxy` skill in
  `.agents/skills/` starts a disposable core with fake providers and drives each surface.

## Docs

Most code changes need no doc change. When one does, follow CONTRIBUTING.md, "Docs". Don't
document every field, narrate control flow, list files or summarise pull requests: types, tests and
code already record the implementation, and anything that can drift will.

## Plans and notes

Don't commit plans, research notes or scratch files. Keep temporary material outside the worktree.


## Pull requests

- Base pull requests on `dev`.
- When you add a workflow, add a row for it in [docs/operations/ci.md](docs/operations/ci.md). A
  workflow that must pass before merge runs through `ci.yml` (a `workflow_call` trigger, a path
  case and a job there, and the job in `gate`'s `needs`).
