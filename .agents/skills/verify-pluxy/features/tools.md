# Tools

A user connects a coding tool in one click, checks it with a test request, and undoes it. Any other
program gets an address, a key and an example. Guide:
[coding tools](../../../../docs/user/coding-tools.md).

## Coding tools

Entry points: the panel's Tools page; `pluxy tool list`, `show`, `connect`, `test` and `disconnect`;
and the [tool routes](../../../../docs/reference/management-api.md) under `/setup/clients`.

| Core | Journey |
| --- | --- |
| `pv up -tools claude,codex` | `tools`: connect, change the model, test, disconnect, and the page for another tool |
| `pv up -tools none` | `tools-none`: nothing found |
| `pv build --bundled --clients`, `pv up-bare` | `tools-codex-addon`: core installs the bundled add-on on the first connect, and Disconnect removes what it wrote |

`tools-codex-addon` needs `codex` on the machine's `PATH` and an account that serves a model Codex
knows. Set one up with `fake-upstream.py` as in [accounts](accounts.md), after writing `gpt-6-luna`
into `$PV_RUN/upstream/models`.

Check the change in two places: the tool's `state` in `GET /setup`, and the tool's own config file. A
bare core writes under `$PV_RUN/home`; a `pv up` core under `home/` beside the config that
`core.json` names.

## Show quota in another app

T3 Code and other programs read pluxy's quota with a quota key. Entry points: "Show quota in another app" on the
Tools page; `pluxy outside-tool`, `outside-tool connect t3code` and `outside-tool disconnect t3code`;
`pluxy key quota`.

`outside-tools` on `pv up -tools claude,codex` sets up a T3 Code folder in the core's own home,
connects it, reads its settings and disconnects it. Also check that the quota key reads
`GET /v0/quota` and `?usage=today`, follows changes with `Accept: text/event-stream`, and gets 401 on `/v1/*` and `/v0/management/*`.
