# First start

A new user runs `pluxy init` or `pluxy serve`, gets a config with a client key and a management key,
and finishes setup in the panel or the CLI. Guide: [install](../../../../docs/user/install.md).

## The CLI

Start with `pv up-bare`.

| Do | Expect |
| --- | --- |
| Read `$PV_RUN/bare/init.txt` | `wrote <file>: core listens on 127.0.0.1:<port>`, and no management key, because the output is not a terminal |
| Read `$PV_RUN/bare/core.log` | `pluxy: listening on ...` and `first-run setup is not finished. Next: ...` |
| `pv run again -- pluxy init -config "$PV_RUN/bare/config.json"` | Exit 6; the file is unchanged |
| `pv cli status -- status` | `config revision 1 active` and `first run: setup is not finished` |
| `pv cli setup -- setup` | A `Clients:` table, a `Picks:` table and a `Next:` line; nothing changes |
| A chat request ([SKILL.md](../SKILL.md)) for any model | 404 `model_not_found`, a message that says to add an account, and a trace ID |

After `pv build --bundled`, `pv cli setup-yes -- setup --yes` installs the suggested providers and
stops at Accounts with exit 7.

## The panel wizard

| Core | Journey |
| --- | --- |
| `pv up -first-run` | `setup`: install Claude, add two test keys, connect Claude Code, and see its test request answered |
| `pv up -first-run -cpa` | `setup-cpa`: the step that switches from CLIProxyAPI |
| `pv build --bundled`, `pv up-bare` | `setup-bare`: the real providers, the first one's sign-in methods, and skipped steps |

`GET /setup` reports skipped steps in `skipped`. Opening Setup again resumes at the first step that is
neither done nor skipped. Leaving early puts a "Finish setting up pluxy" card on Overview.

## Switching from CLIProxyAPI

Run A is `pv up`, the upstream. In run B, after `pv build --bundled` and before `pv up-bare`:

```bash
fake-cpa "$PV_RUN/home" <a free port> <run A's base> <run A's client_key>
```

1. `pv cli switch -- setup --yes --cpa switch --tool none` finds the setup "with 5 accounts", brings
   11 items across and answers on CLIProxyAPI's port.
2. A chat to that port with the key `fake-cpa-client-key` and `fake-model` returns 200 from run A.
3. `pv cli back -- switch back --yes` returns pluxy to its own port and turns off the Claude accounts
   it shares with CLIProxyAPI. The symlinked auth file is still a symlink.

The Claude accounts hold made-up tokens, and core may try them against the real provider.

## Notes

- `pluxy setup`, `pluxy tool connect` and the panel write into the home folder core runs with. For a
  bare core that is `$PV_RUN/home`.
- The tools listed as installed are the ones on this machine's `PATH`.
