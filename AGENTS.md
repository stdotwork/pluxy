# AGENTS.md

[README.md](README.md) says what pluxy is, and [CONTRIBUTING.md](CONTRIBUTING.md) has the layout, the
build and test commands, the code style and how pull requests work. This file adds what an agent
needs on top.

## Don't break the developer's machine

- **The developer may be running pluxy.** It can be serving their agent sessions, this one included.
  Don't stop, restart, reconfigure or load-test a core you did not start. Test on a random free port
  with a temporary `HOME`: a `pluxy` command without `--url` or `--config` finds the developer's own
  config.
- **Stop only processes you started**, by the PID you recorded. `pkill`, `killall` and matching by
  name also hit the developer's programs and other agents'.
- **Use the fakes, never real credentials.** Don't copy sign-ins out of the developer's pluxy,
  `~/.claude` or `~/.codex`.

## Finding your way

[docs/internals/architecture.md](docs/internals/architecture.md) maps each area to its entry files,
tests and fakes.

## Trying a change

When several agents share a Linux machine, run full suites and cold builds through
`scripts/shared-check` (see [CONTRIBUTING.md](CONTRIBUTING.md#shared-machines)). Give one agent
each broad check per revision. Close your finished workers before starting another batch.

The `verify-pluxy` skill in `.agents/skills/` starts a disposable core with fake providers and drives
the CLI, the client API, the panel and the desktop app as a user would.
