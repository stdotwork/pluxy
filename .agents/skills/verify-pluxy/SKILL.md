---
name: verify-pluxy
description: "Use to prove that a pluxy change works the way a user meets it, through the `pluxy` CLI, the client API (OpenAI, Anthropic, Gemini and Codex routes), the web panel or the desktop app: before calling the work done, when reviewing someone else's change, or when something in the running product looks wrong."
---

# Verify pluxy

Start a disposable core from the checkout under test, drive the surface the change touches as a user
would, keep the evidence, and stop what you started.

## Rules

- Drive only a core this run started. `scripts/pv` records the processes it starts and refuses a
  core whose port belongs to any other process. Other cores may be running on the machine.
- Run `pluxy` only through `pv cli`, `pv term` or `pv run`. They give it a home folder of its own; without
  them, `pluxy` finds the user's own config.
- Never give `pluxy` a `--url`, `--config` or `--key`: it would send this run's management key to
  another server, or act on another pluxy. `pv` refuses them, except in
  `pv run <name> -- pluxy init -config <file>` when the file is the config of this run's core. It cannot
  see inside `pv run <name> -- sh -c '...'`.
- Use the fake providers below. Never use a real API key or account.
- Stop processes by the PID `pv` recorded, never by name.

## Start a core

```bash
export PATH="$PWD/.agents/skills/verify-pluxy/scripts:$PATH"   # from the checkout's root
eval "$(pv new)"    # makes a run folder and exports PV_RUN; pv new <checkout> tests another checkout
pv build            # the panel, pluxy and the test harnesses, into $PV_RUN/bin
pv up               # a core with fake providers and seeded accounts, on a free port
pv doctor           # drive nothing until this prints "doctor: OK"
```

Later shells need the same `PATH` and `PV_RUN`. `pv help` lists every command and option. Several
runs can work side by side, but build them one after another, because they share the checkout's
`internal/panel/dist`.

Pick the core that fits the change:

| Command | What you get |
| --- | --- |
| `pv up` | Accounts `local-1` (provider `test/local`, model `fake-model`), `alpha-1` and `alpha-2` (`test/alpha`, `alpha-model`); packages `test/alpha`, `test/hostile` and `test/beta` (turned off) |
| `pv up -demo` | Adds accounts in most states, usage and request logs |
| `pv up -pool` | A realistic pool: Claude, Codex and Gemini accounts with subscriptions, API keys and quota problems, and a week of usage. It serves `claude-demo-*`, `gpt-demo-*` and `gemini-demo-*` |
| `pv up -store` | A signed and an unsigned registry with packages in every state |
| `pv up -pieces` | Secret guard, and a test package with a good and a bad Home card |
| `pv up -commands` | `pluxy/example-count`, a package that adds a command |
| `pv up -tools claude,codex` | Stand-in coding tools; `-tools none` finds no tools |
| `pv up -first-run [-cpa]` | A new install; `-cpa` adds a CLIProxyAPI setup to switch from |
| `pv up-bare [serve flags]` | `pluxy init`, then `pluxy serve`: the product's own first start, with no providers. Build with `pv build --bundled` to offer the real extensions |
| `pv up-linked [<n>]` | A home with linked devices. `PV_CORE=device-1` aims a `pv` command at a device |

`pv up` flags combine, except `-first-run` with `-store`. `tests/e2e/panelcore` implements them.

### What the fake provider answers

`fake-model` answers `v=<version> pid=<pid> done`. These models fail on purpose, once an account
lists them: `server-error` (500), `rate-limited` (429), `account-closed` (403), `silent` and `stall`
(never finish), `crash` (the extension exits mid-reply).

```bash
pv cli models -- account set local-1 'models=["fake-model","rate-limited","server-error"]'
```

`tests/e2e/testext/main.go` lists the account settings that shape quota, usage and replies.

### A real provider extension with a fake upstream

A change inside a provider extension needs the real extension. Use a second run as its upstream:

1. Run A: `pv up`. Note `base` and `client_key` in its `$PV_RUN/core.json`.
2. Run B: `pv build --bundled`, `pv up-bare`, then:

   ```bash
   export PV_UP_BASE=<run A's base> PV_UP_KEY=<run A's client_key>
   pv cli install -- setup apply --pick pluxy/openai-compatible
   pv run account -- sh -c 'printf "%s\n" "$PV_UP_KEY" | pluxy account add pluxy/openai-compatible --input base_url="$PV_UP_BASE/v1"'
   ```

A request to run B for `fake-model` now answers with `X-Pluxy-Provider: pluxy/openai-compatible`, and
`pv cli upstream -- usage events` in run A shows it arriving.

`scripts/fake-upstream.py <state folder>` is an upstream that refuses keys on demand
([accounts](features/accounts.md)). `scripts/login-lab` runs a command beside fake Claude and Codex
sign-in servers, in a network namespace that reaches nothing else.

## Drive it

- **CLI:** `pv cli <name> -- <pluxy args>`. Check the [exit code](../../../docs/reference/cli.md) as
  well as the output, and use `--json` for assertions.
- **What a person sees in a terminal:** `pv term <name> --size 80x24 -- <pluxy args>` runs it in tmux and
  prints the last screen; output in a pipe is the plain form. `--keys 'Down Enter'` presses keys, `--colour`
  keeps the colours. Look at 60, 80 and 120 columns. With no core up, it sees a computer without pluxy.
- **Client API and anything else:** `pv run <name> -- <command>`, with `PV_BASE`, `PV_KEY` (the
  management key), `PV_CLIENT_KEY` and `PV_CONFIG` set. Single-quote shell code so that the
  variables expand inside. `curl` exits 0 on an HTTP error, so print the status:

  ```bash
  pv run chat -- sh -c 'curl -sS -D - "$PV_BASE/v1/chat/completions" \
    -H "Authorization: Bearer $PV_CLIENT_KEY" -H "Content-Type: application/json" \
    -d "{\"model\":\"fake-model\",\"messages\":[{\"role\":\"user\",\"content\":\"hi\"}]}"'
  ```

- **Web panel:** `pv panel journeys/<name>.journey.ts` signs in and drives headless Chromium.
  [journeys/README.md](journeys/README.md) lists the journeys and how to write one.
- **Desktop app:** `scripts/app-desktop` runs a local build on a private X server
  ([desktop app](features/desktop-app.md)).

[features/README.md](features/README.md) lists what a user can do and every way to reach it. Read the
file for the surface you changed. Testing one convenient entry point does not prove the others.

## Evidence

Everything lands in `$PV_RUN/evidence/`, which `pv down` keeps:

- `cmd/NNN-<name>.txt`: each `pv cli`, `pv term` and `pv run` call with its exit code and output.
- `panel/<journey>/`: a screenshot and an ARIA snapshot per step, and `journey.log`.
- `core/`: core's logs, usage, state and redacted config, after `pv collect`. Run it before
  `pv down`, which deletes the harness's folder.

Evidence holds the run's throwaway keys and local paths. Keep it out of commits; quote output and
attach screenshots instead.

A proof shows:

- the real user path, not a management call that stands in for a click;
- the state before and after the action;
- the effect through a second view, such as an account added in the panel and read with
  `pluxy account list`, or a request found in `pluxy usage events`;
- the failures a user can meet: a wrong key, an unknown model, an upstream error.

Report what you drove, where the evidence is, and what you did not drive and why.

## Clean up

Run `pv down` after every attempt, failed ones too. It stops only what the run started. Delete the
run folder once nobody needs the evidence.

## Keep this skill working

A journey that fails because a label or selector moved is out of date: fix it in the same change. A
journey that fails on what the user should see is a product bug: report it. Update the feature file
when a command, page or seeded account changes.
