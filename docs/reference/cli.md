# Command-line reference

`pluxy` is one program. `pluxy serve` runs core; most other commands call a running core's
[management API](management-api.md). Every command describes itself, so this page covers what they
share: help, finding core, output and exit codes. The [index](#command-index) at the end says which
guide covers which command.

## Help

| Command | What it prints |
| --- | --- |
| `pluxy help` | Every command, with those that installed extensions add |
| `pluxy help account` | The commands whose names start with `account` |
| `pluxy account add -h` | One command's usage, examples and flags |
| `pluxy help --json` | Every built-in command, flag and example as JSON, for scripts and agents |

`pluxy completion` says how to turn on completion with Tab in your shell: `bash`, `zsh`, `fish` or
`powershell`. It completes commands and flags and, while pluxy runs, the names of your accounts, coding
tools, computers, keys, models and settings.

## Shared flags

Every command that calls core takes these:

| Flag | What it does |
| --- | --- |
| `--url <address>` | Core's address, such as `http://127.0.0.1:7589` |
| `--key <key>` | The management key |
| `--config <file>` | The config file to read core's address and key from |
| `--json` | Print core's reply as JSON |
| `--fields <names>` | With `--json`, keep only these names, such as `accounts.id,accounts.health.state` |
| `--verbose` | Say on standard error which core is called, and where its address and key came from |

Flags take one dash or two and may come before or after a command's arguments. All but `--fields`
may also come before the command itself. An
[extension's command](../user/extensions.md#commands-packages-add) gets everything after its name
unchanged, so there they must come first.

### Discover commands without parsing help text

Ask for one command or group, such as `pluxy help account --json`, to get each command's
positional `arguments` in order. Each has a `name`
and, when true, `optional` or `repeatable`. Scoped help also includes management
`routes` (method and path template). These describe possible calls, not an authorization check.
The full index (`pluxy help --json`) includes `aliases` and skips route and argument details.
The `events` entry lists built-in `event_types`. Extensions can add their own. See
[following events](../user/usage.md#following-events-from-a-script).

## How a command finds core

The address and the key each come from the first of:

1. `--url` and `--key`;
2. `PLUXY_URL` and `PLUXY_MANAGEMENT_KEY`;
3. the config file: the one `--config` names, else `config.json` in
   [pluxy's home](config.md#where-the-config-is);
4. the desktop app's own core, when pluxy's home has no config. The command says so when it uses it.

Commands that start, replace or remove pluxy itself, such as `pluxy serve`, `pluxy setup` and
`pluxy service`, never use the desktop app's core.

On core's computer you need no key: while core runs, it keeps a local key beside its config that only
your user can read. `pluxy` sends a key it found this way only to a core on the same computer. To call
one elsewhere, turn on [remote management](../user/remote-access.md#on-your-local-network) there and
give both:

```bash
export PLUXY_URL=https://pluxy.example.com
export PLUXY_MANAGEMENT_KEY=<management key>
pluxy status
```

## Names

Where a command takes an account, a key or a package, give its name or its ID: `pluxy off "Side project"`
and `pluxy off side-project` are the same. When two share a name, the command lists their IDs and
changes nothing. On a terminal you can leave the name out and choose from a list.

`pluxy accounts`, `pluxy models`, `pluxy tools`, `pluxy keys` and `pluxy devices` list each kind, and
`pluxy add`, `pluxy connect` and `pluxy history` are short for `account add`, `tool connect` and
`usage events`. `pluxy help` shows the everyday commands and `pluxy help all` every one.

## Output and prompts

- On a terminal, output is laid out for its width and coloured; `NO_COLOR=1` turns colours off. In a pipe
  or a file it is plain.
- Results go to standard output. Errors, warnings and sign-in instructions go to standard error.
- With `--json`, the result is the management API's reply, unchanged, and an error is
  `{"error": {"code": "...", "message": "..."}}` on standard error.
- A command asks questions only on a terminal. `--yes` confirms in advance; an unverified package needs
  [its digest](../user/extensions.md#trust) instead.
- Secrets are read from standard input, so they stay out of your shell history: `pluxy account add`
  reads the API key there, and `api_key=-` or `<setting>=-` reads a new value for an account or a
  package.
- Where a command takes a config, usage or join-code file, `-` reads it from standard input.
- Commands that rewrite the config file, such as `pluxy settings set` and `pluxy key add`, take
  `--if-match <hash>` with the `hash` that `pluxy config show --json` prints. If the file changed
  since, nothing is written and the command exits 6.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done. |
| 1 | Failed for a reason not listed here, or `pluxy doctor` found something broken. |
| 2 | The command line is wrong, or core found the request invalid. |
| 3 | No core answered at the address. |
| 4 | Core refused the key or the caller. |
| 5 | Not found: an ID, name or model core does not have, or no config or key to call core with. |
| 6 | The change was refused: it conflicts with core's state, the file already exists, an unverified package was not agreed to, or an account `pluxy link` was to give to your home stays here. |
| 7 | Not finished yet: a sign-in or link request waits for a person, your home has not confirmed an account it was given, or core has not come back from a restart. |
| 130 | Ctrl-C, `SIGTERM` or `SIGHUP` ended the command. |

An extension's command exits with a code of its own.

## Command index

| Commands | What they do | Guide |
| --- | --- | --- |
| `pluxy setup` | Start pluxy, sign in and connect tools, step by step | [Install](../user/install.md#set-up-pluxy) |
| `pluxy` | On a terminal, a live view of accounts, running requests and what needs you | [Accounts](../user/accounts.md#check-your-accounts) |
| `pluxy start` | Start pluxy in the background | [Background service](../user/background-service.md) |
| `pluxy use`, `pluxy on`, `pluxy off`, `pluxy refresh` | Choose the account that goes first, turn accounts on and off, read what is left now | [Accounts](../user/accounts.md#everyday-changes) |
| `pluxy panel`, `pluxy open` | Open the web panel in your browser, signed in | [Install](../user/install.md#open-the-web-panel) |
| `pluxy doctor` | Find what is wrong and offer to fix it | [Background service](../user/background-service.md#when-pluxy-does-not-start) |
| `pluxy repair` | Put right settings or a taken port that keep pluxy from starting | [Background service](../user/background-service.md#when-pluxy-does-not-start) |
| `pluxy init`, `pluxy serve` | Write a first config; run core in the foreground | [Configuration](config.md#a-first-config) |
| `pluxy service`, `pluxy stop`, `pluxy restart` | Keep core running, stop it, restart it | [Background service](../user/background-service.md) |
| `pluxy status`, `pluxy glance` | The live view's contents once; what needs you, and the quota left | [Accounts](../user/accounts.md#check-your-accounts) |
| `pluxy version`, `pluxy update`, `pluxy uninstall` | Show the version, update pluxy, remove it | [Install](../user/install.md#update-pluxy) |
| `pluxy settings`, `pluxy config`, `pluxy reload` | Change settings, check and replace the config, go back to an earlier one | [Configuration](config.md#change-settings) |
| `pluxy account` | Add, change, check and remove accounts | [Accounts](../user/accounts.md) |
| `pluxy tool`, `pluxy outside-tool` | Connect coding tools; show quota in T3 Code | [Coding tools](../user/coding-tools.md) |
| `pluxy mcp` | The agent tools, as an MCP server | [Coding tools](../user/coding-tools.md#give-an-agent-pluxys-tools) |
| `pluxy key` | Client, quota and agent keys, and the management key | [What each key reaches](../internals/security.md#keys-and-what-each-reaches) |
| `pluxy model`, `pluxy route` | What clients can ask for; which account a request would use | [Routing](../user/routing.md) |
| `pluxy strategy`, `pluxy chain`, `pluxy session`, `pluxy outage` | Strategies, fallback chains, session pins, and what answers while a provider fails | [Routing](../user/routing.md#strategies) |
| `pluxy undo` | Take back the newest change to the settings, an account or the appearance | [Settings](config.md) |
| `pluxy ask` | Send one message through pluxy and print the answer | [First request](../user/first-request.md) |
| `pluxy why` | What happened to one request, and what to do | [Usage](../user/usage.md#find-a-request) |
| `pluxy usage`, `pluxy log`, `pluxy events`, `pluxy request` | Totals and past requests, logs, live events, running requests | [Usage](../user/usage.md) |
| `pluxy spending`, `pluxy spending set` | Read limits and totals or replace limits with [JSON from standard input](management-api.md#spend-limits) | [Spend limits](../user/usage.md#spend-limits) |
| `pluxy alerts`, `pluxy alerts set`, `pluxy alerts test` | Read the rules, replace them with [JSON from standard input](management-api.md#alerts) or test the saved address | [Alerts](../user/settings.md#alerts) |
| `pluxy ext`, `pluxy notifications`, `pluxy pieces` | Install and manage packages; what they report and show | [Extensions](../user/extensions.md), [writing one](../develop/extensions.md) |
| `pluxy theme`, `pluxy appearance` | The look of the panel and the app | |
| `pluxy device`, `pluxy link`, `pluxy unlink`, `pluxy home` | Link a home and its devices | [Devices](../user/devices.md) |
| `pluxy network setup` | Open the phone and computer setup guide in the panel | [Remote access](../user/remote-access.md) |
| `pluxy network` | Check how other computers can reach pluxy | [Remote access](../user/remote-access.md) |
| `pluxy import`, `pluxy switch` | Bring a CLIProxyAPI setup across | [Switch from CLIProxyAPI](../user/switching-from-cliproxyapi.md) |
