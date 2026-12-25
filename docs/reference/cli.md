# Command-line reference

`pluxy` is one program. `pluxy serve` runs core and `pluxy init` writes a first config. Every other
command is a client of a running core and calls its [management API](management-api.md).

- `pluxy help` lists the commands. `pluxy help <text>` lists those whose names start with `<text>`.
- `pluxy <command> -h` prints a command's usage, examples and flags. `pluxy -h` is `pluxy help`.
- A group with no command after it, such as `pluxy account`, lists its commands.
- `pluxy help --json` lists every command and flag as JSON, for scripts and agents.
- `pluxy completion <shell>` prints shell completion.

For tasks, read the guides: [install](../user/install.md), [coding tools](../user/coding-tools.md),
[accounts](../user/accounts.md), [routing](../user/routing.md), [usage and logs](../user/usage.md)
and the [background service](../user/background-service.md).

## Flags every client command takes

| Flag | What it does |
| --- | --- |
| `--url <address>` | Core's address, such as `http://127.0.0.1:7589`. Must start with `http://` or `https://`. |
| `--key <key>` | The management key. |
| `--config <file>` | The config file to read core's address and key from. |
| `--json` | Print the API's reply body unchanged on standard output (`{}` for an empty reply). Errors go to standard error as `{"error": {"code": "...", "message": "..."}}`. |
| `--fields <names>` | With `--json`, keep only these names of the reply, comma-separated. A dot goes into an object (`id,health.state`); a name inside an array applies to each item (`accounts.id`). A name the reply lacks exits 2. A streaming command prints nothing until it ends. |
| `--verbose` | Say on standard error which core is called and where its address and key came from. |

An empty `--url ""` or `--key ""` exits 2 rather than falling back to another source.

Flags may come before, between or after a command's arguments, with one dash or two. The flags above
may also come before the command: `pluxy --json account list` is `pluxy account list --json`. A
command line of flags only, such as `pluxy --config <file>`, runs `pluxy serve`. A flag only
`pluxy serve` takes (`--port`, `--listen` and so on) before a client command exits 2. `--` ends
flag parsing.

### `--if-match`

Commands that change the config file also take `--if-match <hash>`: `config apply`,
`config restore`, `settings set`, `chain set`, `chain remove`, `ext keys add`, `ext keys remove`,
and `add`, `set` and `remove` of `key`, `key quota` and `key agent`. Core saves the change only
while the file still has that hash, the `hash` that `pluxy config show --json` or
`pluxy settings list --json` prints (`sha256:<hex>`; `*` matches any). Otherwise nothing is
written and the command exits 6.

### How a command finds core

The address and the key each come from the first of:

1. `--url` and `--key`;
2. `PLUXY_URL` and `PLUXY_MANAGEMENT_KEY`;
3. the config file: `--config <file>`, else `config.json` in pluxy's home ([config.md](config.md#where-the-config-is));
4. when pluxy's home has no config and neither `PLUXY_HOME`, `--url` nor `PLUXY_URL` is set, the
   config of the core the desktop app runs (`dev.pluxy.desktop/core/config.json` in the user data
   folder). The command then says on standard error that it uses the desktop app's pluxy (with
   `--json`, as `{"notice":{"code":"app_core",...}}`).

`pluxy serve`, `init`, `setup`, `update`, `service`, `uninstall` and `key management` skip step 4:
they act on pluxy's home or the config `--config` names. A `config.json` in the current folder is
never read unless `--config` names it.

From a config file the command takes the `listen` address and the key: `management_key` while it
is still in clear, otherwise core's local key, which core writes at each start to
`state/local-management-key` beside the config. A key from the config is sent only to a core on this
computer (a loopback address, `localhost` or an address of one of its network interfaces;
`0.0.0.0` and `::` are dialled at `127.0.0.1`), and never through `HTTP_PROXY` or `HTTPS_PROXY`.
For another address, give the key with `--key` or `PLUXY_MANAGEMENT_KEY`; otherwise the command
exits 5.

The local key file must be a regular file of at most 256 bytes, and outside Windows owned by you and
readable and writable only by you; otherwise the command exits 5. When the config holds only a hash
and the local key file is missing, core is not running on that config, and the command exits 5.

## Output and prompts

- Output is aligned columns with no colour. Help goes to standard output; errors to standard error.
- Control characters in text from a client or an upstream are shown escaped (`\x1b`) on a terminal.
- Nothing asks a question unless standard input is a terminal. Commands that ask take `--yes`.
- When core's management API version differs from this `pluxy`'s, the command prints a
  `pluxy: warning:` line on standard error naming which side to update (with `--json`,
  `{"warning":{"code":"management_api_mismatch",...}}`), then runs as usual.
- Sign-ins (`account add`, `account login`, `account finish`) print the address to open or the
  code to type on standard error, then poll core every 2 seconds until the sign-in ends. Core ends a
  sign-in 15 minutes after it starts. Ctrl-C, `SIGTERM` and `SIGHUP` cancel it.
- Sign-in values come from `--input name=value`, then from standard input, one line each, in the
  order `pluxy account methods` lists them. An empty line or the end of input leaves an optional
  value out. A secret is never taken from `--input`. On a terminal it is read with echo off; when
  echo cannot be turned off, the command exits 2 (pipe the secret instead).
- An error that names something core does not have ends with the command that lists the valid ones,
  such as `; pluxy account list`. With `--json` the `message` leaves that out.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done. |
| 1 | The call failed for a reason not listed below, including a 409 or 422 on a command that only reads (`pluxy log show` while file logging is off). |
| 2 | The command line or request is invalid: unknown command or flag, missing argument, malformed `--url`, a file argument that does not exist, or a 400 from core. |
| 3 | No core answered at the address. |
| 4 | Refused: no key, a wrong key, a call from another machine, or a lockout (401 or 403). |
| 5 | Not found: a 404 (an ID, name, package or coding tool core does not have), `pluxy route` for a model no account serves, `pluxy ext run` of a command its package lacks, or no key the command may send (no config, a key it will not send to that address, or only a hash and no local key). |
| 6 | Core refused a change (409, 412 or 422) from a command that changes something, `pluxy init` found the file already there, or an unverified package was not agreed to. Nothing was changed. |
| 7 | Waiting for a person: a sign-in needs a browser or a code and `--no-wait` was given. |
| 130 | Ctrl-C, `SIGTERM` or `SIGHUP` ended the command. It prints nothing more, except what to do next where there is something; with `--json`, nothing. |

An [extension command](#extension-commands) exits with its own code (0 to 255).

### Error codes

With `--json` the error's `code` is one of these, or one of core's own
([management-api.md](management-api.md)), or an extension command's (`extension_crashed`,
`extension_timeout` and the like).

| `code` | Where it comes from |
| --- | --- |
| `invalid_request` | An invalid command line, or a 400 from core (exit 2) |
| `not_found` | A 404, or something pluxy itself did not find: a coding tool, a model no account serves, a package's command (exit 5) |
| `unauthorized`, `blocked`, `remote_disabled`, `local_only` | Core refused the key or the caller (exit 4) |
| `conflict`, `in_config`, `refused`, `unserved`, `invalid_config`, `unsupported`, `unverified` | Core or the package gate refused a change, or `pluxy init` found its file (exit 6; 1 for a command that only reads; 2 for `conflict` from an extension command name in several packages) |
| `logging_off` | File logging is off (`pluxy log show`, `pluxy log clear`) |
| `unreachable` | No core answered (exit 3) |
| `waiting` | A sign-in waits for a person (exit 7) |
| `failed` | Anything else (exit 1), and a reply that is not core's error object, such as a proxy's HTML page (the exit code follows its HTTP status) |

## Core

### `pluxy serve`

Runs core in the foreground. `pluxy` followed by a flag does the same, and so does `pluxy` alone
when standard input or output is not a terminal. On a terminal, `pluxy` alone only prints a hint.

With no config at its path, core writes a first config as `pluxy init` does. When standard error is
a terminal, that first start prints the panel's address and the new management key once; otherwise
the log names `pluxy key rotate-management --show-key`. `SIGHUP` reloads the config. Ctrl-C or
`SIGTERM` stops core after running requests finish, waiting at most 10 seconds.

| Flag | What it does |
| --- | --- |
| `-config <file>` | The config file (default: `config.json` in pluxy's home). |
| `-listen <address>` | Serve on this address for this run, such as `0.0.0.0:7600`. The config file is not changed, except that a first start writes it. Not with `-port` or `-listen-fd`. |
| `-port <n>` | Serve on this port at the config's address for this run (`0`: a free port). Not with `-listen` or `-listen-fd`. |
| `-listen-fd <n>` | Serve on the listening TCP socket inherited at this file descriptor, for a program that starts core and keeps the socket. |
| `-own-listen-fd` | With `-listen-fd`: the socket is core's own, handed over by a core restarting into a new version, so core may still move to a new port and restart itself. |
| `-safe-mode` | Start no extensions. Client requests fail; the management API works. |
| `-watch-interval <duration>` | How often to look for config file changes (default `1s`; `0` turns it off). |
| `-bundled <index.json>` | The index of the bundled package registry (default: `bundled/index.json` beside the program). |
| `-ext <source>` | Try a package for this run, as `pluxy ext try` does, without asking. After a registry URL, put the package ID after a space: `-ext 'https://example.com/index.json acme/themes'`. May be repeated. |
| `-version` | Print the version, commit and build date, then exit. With `-json`, as JSON. |

### `pluxy init`

Writes a first config without starting core: listening on `127.0.0.1`, with a new client key and a
new management key stored as a bcrypt hash. On a terminal it shows the management key once;
otherwise it names `pluxy key rotate-management --show-key`. It never replaces a file, refuses a
`.yaml` path, and exits 6 when the file exists.

| Flag | What it does |
| --- | --- |
| `-config <file>` | Where to write the config (default: `config.json` in pluxy's home). |
| `-port <n>` | The port (default: 7589, or the next free port when it is taken; `0`: a free port). |
| `-json` | Print one object and never a key: `config`, `listen`, `home` (whether it is pluxy's home config), `app_config` (the desktop app core's config, when there is one) and `management_key_command`. |

### `pluxy version`

Prints `pluxy <version> (<commit>, <date>)`. A build from a git checkout with no release version
reports a Go pseudo-version such as `v0.0.0-20261220043126-f4c4e4fd379e`, with `+dirty` when the
tree had changes. A build with no version recorded prints `pluxy dev (no commit or build date
recorded)`. `--json` prints `{"version","commit","built"}`. `pluxy -version` does the same.

### `pluxy completion <shell>`

Prints the completion script for `bash`, `zsh`, `fish` or `powershell`, such as
`pluxy completion bash > /etc/bash_completion.d/pluxy`. It also completes command names after
`pluxy help`. Any other shell exits 2.

### `pluxy help`

Lists where to begin, the commands, pluxy's home folder, then a `From extensions` block with the
commands installed packages add. The block comes from the core the command finds (waiting at most 3
seconds); when core cannot be asked, the block says why and the exit code is still 0. An extension
command hidden by one of pluxy's own is marked with the `pluxy ext run` line that runs it.

`pluxy help <name>` lists the commands whose names start with `<name>` and the examples of the one
named exactly. When none matches, it asks core for an extension command of that name; a name that is
nobody's exits 2.

`pluxy help --json` prints `global_flags` once and `commands`, each with `command`, `usage`,
`summary`, `flags` (`name`, `value`, `default`, `usage`) and `examples` (`line`, `what`). A
command that does not take the global flags has `"global_flags": false`. It does not ask core:
`pluxy ext commands --json` lists extension commands.

These older names still work and are not listed: `pluxy logs` (`log show`), `pluxy requests`
(`request list`), `pluxy devices` (`device list`), `pluxy client` (`tool`) and `pluxy quota-source`
(`outside-tool`).

### `pluxy status`

Core's state: the config revision and any config warnings, the address it answers at (and an
address saved for the next restart), the build, each extension's state, process ID and restart
count, the counters of package rules, program hooks, routing strategies and virtual models, and
the devices asking to link.

### `pluxy glance`

What needs you (accounts that need attention, devices asking to link) and, per provider, the pooled
quota left and when it resets.

### `pluxy reload`

Reload the config file now.

### `pluxy restart`

Restart core in place to apply a pending address or TLS change. Core reads its config file again;
`-port` or `-listen` given to `pluxy serve` does not carry over. When the address and TLS stay the
same, core first waits up to 2 minutes for client requests to finish, then gives the rest 30
seconds; when they change, it restarts at once and gives requests 10 seconds. The command waits for
core to answer again and exits 7 when it does not. Core answers 409 when another program owns its
socket (the desktop app) and 422 when the config, its TLS files or the new address cannot be used.

### `pluxy stop`

Stops pluxy on this computer: the background service when it runs this config (it starts again at
the next boot or sign-in), otherwise core itself, waiting up to 30 seconds. Only a caller on core's
computer may stop it (403 `local_only`).

### `pluxy events`

Follows core's [events](management-api.md#events), one line per event, until Ctrl-C (exit 130).
When core ends the stream, the command exits 1. With `--json`, each event is printed as core sent
it, one object per line.

| Flag | What it does |
| --- | --- |
| `--package <id>` | Only events about this package. |
| `--type <type>` | Only events of this type, such as `package.changed` or `ext.<package>.<event>`. Repeat the flag or separate types with commas. |

### `pluxy notifications`

The last notifications packages raised, newest first.

### `pluxy request list`

The requests core is serving now, oldest first.

### `pluxy request cancel <trace>`

Cancel a request core is serving, by its trace ID.

### `pluxy pieces <slot>`

The UI pieces enabled extensions contribute to a slot, and the registry's suggested packages for
it ([`GET /pieces`](management-api.md#pieces)). `<slot>` is `home.card`, `account.detail`,
`usage.chart`, `request.detail`, `extension.detail`, `tools.connection`, `tray` or
`routing.strategy`.

| Flag | What it does |
| --- | --- |
| `--account <id>` | The account, for `account.detail`. |
| `--request <trace>` | The request, for `request.detail`. |
| `--package <id>` | Only pieces from this package. |

## Config and settings

### `pluxy config show`

The config file, with secrets replaced by placeholders.

### `pluxy config history`

The last 50 versions of the config file core ran, and of signed-in accounts' settings and the
appearance, newest first: `ID`, `WHAT`, `WHEN`, `BY`, `CHANGED` and `WHY`. `*` marks the version in
use. Account and appearance versions have ten-digit IDs from 1000000001 and never hold a secret.

### `pluxy config history show <id>`

What a kept version held, with secrets replaced by placeholders and without its keys. An ID that is
not in the list exits 5; one that is not a number exits 2.

### `pluxy config restore <id>`

Put a kept version back as a new change. Client, quota and agent keys and the management key stay as
they are now. An account version restores its settings but never its sign-in, keys or secret
values; an account removed since, now set in the config file, or whose secrets would go to another
address exits 6. For an account or appearance version, `--if-match` takes the `now_hash` that
`pluxy config history show <id> --json` prints. Takes [`--if-match`](#--if-match).

### `pluxy config validate <file>`

Check a config file as a reload would, without saving it (`-` reads standard input). Prints `valid`
and exits 0, or the mistake and exits 1.

### `pluxy config apply <file>`

Replace core's config file with `<file>` (`-` reads standard input) and reload it. Prints the new
hash, or exits 6 when core refuses it. Takes [`--if-match`](#--if-match).

### `pluxy settings list [group]`

Every setting, by its `config.json` name: `NAME`, `VALUE`, `DEFAULT`, `TYPE` (with its unit) and
`ABOUT` (which says when a restart is needed, or that the device's home manages it). A group such as
`routing` shows only its settings; one that has none exits 2. `--json` prints
`{"settings": [...], "hash": "..."}`.

### `pluxy settings get <name>...`

The value of each setting named. One setting prints its value alone; several print a table. An
unknown name exits 2 and suggests close or renamed names.

### `pluxy settings set <name=value>...`

Change settings by the names `pluxy settings list` prints, all or none. Text is taken as it is, a
list as JSON or comma-separated items (`trusted_proxies=127.0.0.1,10.0.0.0/8`; nothing after `=`
empties it), anything else as JSON. `null` restores the default. A name given twice exits 2. Core's
refusal of a name or value exits 2; a setting a CLIProxyAPI `config.yaml` cannot hold, or one the
device's home manages, exits 6. After a `listen` change, standard error says whether the address
applies now or after `pluxy restart`, and which coding tools need `pluxy tool connect --all`. Takes
[`--if-match`](#--if-match).

## Setup

### `pluxy setup`

Sets pluxy up on this computer: starts core, looks for coding tools and a CLIProxyAPI setup,
installs providers, signs in and connects coding tools. The steps are Found, Switch (only when a
CLIProxyAPI setup is found), Install, Accounts, Tools and Done. See the
[guided setup](../user/install.md#set-up-pluxy) for how the walk goes.

- On a terminal (standard input, output and error) with no `--yes` or `--json`, it asks at each
  step. `s` at a question records the step as skipped. Running it again skips steps that are done
  or skipped.
- With `--yes`, it asks nothing, does every step that needs no person, and lists what is left.
- Otherwise it prints what core found and the suggested picks and changes nothing. On a terminal
  with `--json` it prints core's [`GET /setup`](management-api.md) reply.

When no core runs on this computer, the walk asks where pluxy should run: on this computer, on
another computer (it explains `--url` and `--key` and exits 0), or on this computer as a device of
your home (it then links as `pluxy link` does and goes on to Tools and Done only). `--yes` starts it
here. Setup never starts a core when `--url` or `PLUXY_URL` names one. Without a terminal or
`--yes`, a missing core exits 5.

| Flag | What it does |
| --- | --- |
| `--yes` | Ask nothing and take each step's usual answer. A sign-in needs a person, so the Accounts step stops with exit 7 and names the `pluxy account add` command to run. |
| `--start <how>` | How to start core when none runs: `service` (the [background service](../user/background-service.md)), `process` (a background process logging to `logs/background.log`, until the computer restarts or `pluxy stop`) or `no`. Default: `service` where pluxy can install one (systemd on Linux, macOS, Windows), else `process`. |
| `--cpa <what>` | With `--yes`, what to do with a CLIProxyAPI setup: `switch`, `copy` (accounts, keys and settings only) or `skip`. Default: leave it. |
| `--pick <id>` | With `--yes`, install this pick instead of the suggested ones, such as `pluxy/claude` (may be repeated). |
| `--tool <id>` | With `--yes`, connect only this coding tool, or `none` (may be repeated; default: every one found). |
| `--update-check` | With `--yes`, turn on the daily package update check (`--update-check=false` turns it off). |
| `--unverified` | Install unverified picks without asking on a terminal. |
| `--sha256 <digest>` | Agree to install the unverified package with this digest (may be repeated). See [Installing an unverified package without a terminal](#installing-an-unverified-package-without-a-terminal). |

`--cpa`, `--pick`, `--tool` and `--update-check` without `--yes` exit 2.

With `--yes`, the command exits 0 when setup is finished, 7 when a step waits for a person and 1
when a step failed. Without `--json` it prints one line per step, with `next:` lines under a step
that waits. With `--json` it prints one object:

| Field | What it holds |
| --- | --- |
| `core` | `url` and `config`; when setup started core, `how`, `pid`, `log`, `starts_at_boot` and `why` (why it cannot start at boot). |
| `steps` | One object per step: `step` (`found`, `switch`, `install`, `accounts`, `tools`, `done`), `state`, `text`, `did`, `next` and `error`. |
| `finished` | Whether first-run setup is finished. |
| `next` | The commands to run next, in order. |

A step's `state` is `done`, `skipped`, `open` (setup can finish without it), `waiting` (needs a
person or a choice) or `failed`.

### `pluxy setup skip <step>`

Record a first-run setup step as skipped, so neither `pluxy setup` nor the panel asks again:
`switch`, `install`, `accounts` or `tools`.

### `pluxy setup scan`

Look for coding tools, sign-ins and existing setups again.

### `pluxy setup apply`

Install and enable setup picks. A pick that comes back unverified is installed only with consent;
otherwise it is reported as `unverified` with its digest and the command exits 1.

| Flag | What it does |
| --- | --- |
| `--pick <id>` | The package to install and enable (may be repeated). |
| `--yes` | Apply the suggested picks without asking when `--pick` is not given. |
| `--unverified` | Install unverified picks without asking on a terminal. |
| `--sha256 <digest>` | Agree to install the unverified package with this digest (may be repeated). |
| `--update-check` | Turn the daily package update check on (`=false`: off). With no `--pick`, only this is set. |

### `pluxy setup use-sign-in <from>`

Move a sign-in found on core's computer into pluxy and point its tool at pluxy, so only pluxy renews
it. `<from>` is `codex` (`~/.codex/auth.json`, which stays so Codex keeps its conversations).
`claude-code` exits 6: sign in with `pluxy account add pluxy/claude` instead.

### `pluxy setup done`

End first-run setup.

### `pluxy import cpa <config.yaml>`

Copy a CLIProxyAPI setup (its `config.yaml` and auth folder) into pluxy and report what came across,
what changed and what did not.

| Flag | What it does |
| --- | --- |
| `--auth-dir <folder>` | The auth folder (default: the config's `oauth.auth-dir`). |
| `--dry-run` | Report what the import would do and write nothing. |

### `pluxy switch cpa [config.yaml]`

Replace CLIProxyAPI with pluxy: import its setup, stop it, and answer on its address so tools set up
for it keep working. Without a file, it uses the setup `pluxy setup` found. Asks first unless
`--yes`. See [Switching from CLIProxyAPI](../user/switching-from-cliproxyapi.md).

| Flag | What it does |
| --- | --- |
| `--auth-dir <folder>` | The auth folder (default: the config's `oauth.auth-dir`). |
| `--dry-run` | Say what the switch would do and change nothing. |
| `--yes` | Switch without asking. |

### `pluxy switch back`

Undo `pluxy switch cpa`: hand the sign-ins back to CLIProxyAPI, move pluxy to its old address and
start CLIProxyAPI again.

| Flag | What it does |
| --- | --- |
| `--dry-run` | Say what switching back would do and change nothing. |
| `--yes` | Switch back without asking. |

## Coding tools

The tools are `claude-code`, `codex`, `opencode`, `pi`, `omp`, `claude-desktop`, `grok-build`,
`hermes`, `gemini-cli`, `aider`, `crush` and `kilo` (`claude`, `codex-cli`, `oh-my-pi`, `grok`,
`hermes-agent`, `gemini`, `kilo-cli` and `kilocode` also work). A tool pluxy does not know exits 5.
See [Connect a coding tool](../user/coding-tools.md).

### `pluxy tool list`

The coding tools, after core looks for them again (waiting up to ten seconds): `TOOL`, `NAME`,
`FOUND`, `CONNECTED` (`yes`; `yes, set up by hand`; `points elsewhere`; `can't change`;
`not checked`; `no`), `MODEL`, `AGENT TOOLS` (`on`, `off` or `-`) and `CONFIG`. `--json` prints
`{"clients": [...]}` with `id`, `name`, `found`, `connected`, `connected_by_pluxy`, `state`,
`model`, `agent_tools` (`on`, `off`, `unsupported`) and `config`.

### `pluxy tool show <tool>`

Print what to paste into a tool's config to point it at core. A `--model` core does not serve exits
1.

| Flag | What it does |
| --- | --- |
| `--key-id <id>` | The client key to reference, from `pluxy key list`. |
| `--model <model>` | The model the tool starts with (default: the best match). |

### `pluxy tool connect [tool]`

Point a coding tool on core's computer at core. Core installs the tool's add-on from the bundled
packages when needed, writes the tool's settings with a client key made for it, keeps a copy of
the file to put back, and prints the paths it changed and the model the tool starts with. It also
adds [`pluxy mcp`](#pluxy-mcp) to Claude Code, Codex, OpenCode, Pi, Gemini CLI and Kilo CLI.

With no account yet (no models served), a first connect exits 6 and writes nothing. A `--model` core
does not serve exits 6. Claude Code also takes its own aliases (`opus`, `sonnet`, `haiku`, `fable`,
`best`, `opusplan`) and the `[1m]` suffix. Connecting Claude Code again replaces each model core no
longer serves.

| Flag | What it does |
| --- | --- |
| `--all` | Instead of a tool, update every tool not set up for the address core answers at now, T3 Code on this computer included. |
| `--model <model>` | The model the tool starts with (default: the best match). |
| `--label <name>` | A name for the client key made for the tool (default: the tool's name). |
| `--agent-tools` | Add pluxy's agent tools (default: on for a new connection, else as it was; `--agent-tools=false` leaves them out). |

### `pluxy tool agent-tools <tool> on|off`

Add [`pluxy mcp`](#pluxy-mcp) to a connected tool (`on`), or remove the MCP server and the
permissions it added (`off`), leaving the rest of the connection alone. `on` also works for a tool
whose settings point at this pluxy but that pluxy did not connect. A tool that does not point at
this pluxy exits 6. Restart the tool to read the change.

### `pluxy tool disconnect <tool>`

Put a tool's settings back as they were before `pluxy tool connect`, and remove the client key,
add-on and agent tools connect added. For a tool that only had agent tools added, it removes those
and leaves the rest.

### `pluxy tool test <tool>`

Check the tool's saved settings and send one short request inside pluxy, printing the model,
latency, account and reply. When the saved address is not the one core listens on now, the test
stops with exit 1 before sending. A failed request exits 1. It does not show that the tool itself
can reach pluxy: send a message from the tool for that.

| Flag | What it does |
| --- | --- |
| `--key-id <id>` | Test with this client key, without checking the saved address. |
| `--model <model>` | Ask this model, without checking the saved address. |

## Outside tools

An outside tool reads pluxy's quota with a quota key from
[`GET /v0/quota`](management-api.md#quota-for-outside-tools). The only tool pluxy sets up itself is
`t3code`.

### `pluxy outside-tool`

The address outside tools read quota from, and whether T3 Code on core's computer reads it.

### `pluxy outside-tool connect <tool>`

Write the quota source, with a quota key made for it, into T3 Code's `settings.json` (in
`$T3CODE_HOME/userdata`, else `~/.t3/userdata`). A first connect also adds
[`pluxy mcp`](#pluxy-mcp) as T3 Code's MCP server `pluxy`. Exits 6 when T3 Code is not installed on
core's computer.

| Flag | What it does |
| --- | --- |
| `--agent-tools` | Add `pluxy mcp` too (default: on for a first connect, else as it was; `=false` leaves it out). |

### `pluxy outside-tool agent-tools <tool> on|off`

Add `pluxy mcp` to T3 Code (`on`) or remove it (`off`); the quota source stays. Exits 6 when T3 Code
is not installed, its `settings.json` has comments or trailing commas, or `mcpServers.pluxy` is an
entry pluxy did not add.

### `pluxy outside-tool disconnect <tool>`

Remove pluxy's quota source and MCP server from the tool, and the quota key made for it. Entries
pluxy did not add stay. Exits 6 when nothing of pluxy's is there.

## Agent tools

### `pluxy mcp`

Serves pluxy's tools to a coding agent over MCP on standard input and output. A coding tool starts
it as an MCP server. It finds core as every client command does, so on core's computer it needs no
key. Over HTTP, an agent on another computer reaches the read-only tools at core's `/mcp` with an
[agent key](#pluxy-key-agent-add); see [Agent tools](../user/coding-tools.md#give-an-agent-pluxys-tools).

| Tool | What it answers |
| --- | --- |
| `status` | What needs a person (accounts signed out, broken, cooling or out of quota, with why, until when and the fix) and the quota left per provider. |
| `quota` | Each account's plan, health and limits; `provider` narrows it. |
| `refresh_quota` | One account's quota, read from its provider now (no model request). Over `/mcp` it reuses a reading less than a minute old. |
| `models` | The models clients can ask for, with provider and accounts; `provider` narrows it. |
| `route` | As `pluxy route`, for the calling session or the one `session` names. A model no account offers returns `served: false`. |
| `recent_requests` | The newest requests (`limit` up to 50, `failed`, `since` such as `24h`), with trace ID, status, error code, `error` and `retry_at`. |
| `request_detail` | One request's log by trace ID, without request bodies unless `include_bodies` is `true`. Over `/mcp`, no bodies, client address or headers. |
| `clients` | The coding tools on core's computer, whether each is connected, and its starting model. Not over `/mcp`. |
| `set_client_model` | Connect a tool or change its starting model, as `pluxy tool connect <tool> --model <model>`. Not over `/mcp`. |
| `pin_session` | Pin the calling session, or `session`, to `account`, as `pluxy session pin`. Not over `/mcp`. |
| `unpin_session` | Unpin it; `was_pinned` says whether it was pinned. Not over `/mcp`. |

Every tool but `set_client_model`, `pin_session` and `unpin_session` only reads, and says so in its
MCP annotations. Answers are compact JSON; times are RFC 3339 in UTC.

The calling session is the session ID the tool sends pluxy with its model requests. Codex sends it
on each tool call (`_meta.sessionId`), OpenCode too (`_meta["ai.opencode/sessionID"]`), and Claude
Code starts the server with `CLAUDE_CODE_SESSION_ID`. That variable does not follow `/clear`: after
it, pass `session` set to the current `$CLAUDE_CODE_SESSION_ID`. An OpenCode subagent's requests
carry its parent's session ID, so pin the parent. Pi, Gemini CLI and Kilo CLI send neither, so
`pin_session` and `unpin_session` need `session`.

`pluxy mcp` speaks MCP revisions `2026-07-28`, `2025-11-25`, `2025-06-18`, `2025-03-26` and
`2024-11-05`. Any argument besides its flags exits 2.

| Flag | What it does |
| --- | --- |
| `--config <file>` | The config file to read core's address and key from (default: pluxy's home config). |
| `--url <address>` | Core's address (default: `$PLUXY_URL`, else the config's). |
| `--key <key>` | The management key (default: `$PLUXY_MANAGEMENT_KEY`, else core's local key). |

## Accounts

See [Add and manage accounts](../user/accounts.md).

### `pluxy account methods`

How each running extension adds an account: each sign-in method's `KIND`, `ACCESS`
(`subscription`, `key` or `-`) and inputs, marked `(secret)` or `(optional)`, then each input's
label, in the order values are read from standard input.

### `pluxy account add <provider>`

Add an account by signing in, following the sign-in to its end.

| Flag | What it does |
| --- | --- |
| `--method <method>` | The sign-in method from `pluxy account methods` (default: the only one). |
| `--input <name=value>` | A value the sign-in asks for (may be repeated). Never a secret. A name an `api_key` method does not list exits 2. |
| `--id <id>` | The account's ID (default: `acc_` and 8 hex digits). |
| `--label <name>` | A name for the account (one line, at most 64 characters). |
| `--quota-only` | Only show this account's quota; route no requests to it. |
| `--no-wait` | Print the sign-in's address or code and the command that finishes it, then exit 7, leaving the sign-in running. |
| `--update-existing` | When the sign-in is for an account pluxy already has, put it on that account. |
| `--login-proxy <url>` | Sign in through this proxy (`http`, `https`, `socks5`, `socks5h`, or `direct` for none), for this sign-in only. |
| `--keep-proxy` | With `--login-proxy`: save that proxy as the account's `proxy_url`. Without it, exits 2. |

A sign-in for an account pluxy already has (the same upstream account, or the same key, `base_url`
and `proxy_url`) adds nothing: the command exits 6 with `same_account` and prints the
`pluxy account finish <sign-in> --update-existing` command, which works for 10 minutes. On a device,
a sign-in for an account the home already lends exits 6 too.

### `pluxy account login <id>`

Sign in to an account again. It takes `--method`, `--input`, `--no-wait` and `--login-proxy` as
`account add` does. Without `--login-proxy`, the sign-in goes through the account's `proxy_url`,
else core's. On an account being moved to the home, the new sign-in cancels the move.

### `pluxy account finish <sign-in>`

Finish, check on or cancel a running sign-in, such as one `--no-wait` left. `<sign-in>` is the ID
`--no-wait` printed (`login-3`). The `--input` values are sent first; a name the sign-in does not ask
for exits 2. With `--no-wait` it exits 0 when the sign-in is done and 7 while it waits. An unknown ID
exits 5.

| Flag | What it does |
| --- | --- |
| `--input <name=value>` | A value the sign-in asks for (may be repeated). |
| `--no-wait` | Send the values, read the sign-in once and stop. |
| `--update-existing` | Put a sign-in that ended `same_account` on the account pluxy already has. |
| `--cancel` | Cancel the sign-in. Not with the other flags. |

### `pluxy account import <file>`

Add an account from a credential file: a Google service account key becomes a Vertex account, a
Codex `auth.json` a Codex account (a copy: Codex keeps renewing its own, and the two sign each other
out), anything else is read as a CLIProxyAPI credential file. `-` reads a service account key or an
`auth.json` from standard input.

| Flag | What it does |
| --- | --- |
| `--location <region>` | Vertex region for a service account key, such as `us-central1` (default: `global`). |

### `pluxy account list`

Every account and its state. `ACCESS` is `subscription` (an `oauth` sign-in), `key` (`api_key`),
the credential's own kind, or `-`. `HEALTH` adds `(quota only)` for a quota-only account. `QUOTA` is
the tightest window of the last reading (`{n}% left (<label>)`). `WHY` is what the provider said,
`UNTIL` when a cooldown ends or the next retry, and `FIX` the command that brings the account back.
An account held so it does not spend paid usage is `exhausted`. Listing asks no provider.

| Flag | What it does |
| --- | --- |
| `--provider <id>` | Only this provider's accounts, such as `pluxy/claude`. |
| `--health <state>` | Only this health state, such as `healthy` or `needs_login`. |
| `--kind <access>` | Only `subscription`, `key`, or a kind an extension defines. |

### `pluxy account show <id>`

One account and its state, one field per line. `--json` prints `{"account": {...}}`.

### `pluxy account set <id> <name=value>...`

Change an account: `disabled`, `label`, `priority`, `weight`, `quota_only`, `spend_paid_usage`,
`disable_cooling`, `max_concurrency`, `request_retry`, `prefix`, `models`, `excluded_models`,
`model_alias`, `proxy_url`, `headers`, `timeouts` or `settings`; `null` restores any but
`disabled`. `api_key=-` reads a new API key from standard input; a key on the command line exits 2.
The keys are described in [config.md](config.md#accounts). For an account set in the config file,
core edits its entry there (it takes no `label`). On a CLIProxyAPI `config.yaml`, the command exits
6 with `in_config`.

### `pluxy account enable <id>`, `pluxy account disable <id>`

Turn an account on or off. An account turned off stays off across reloads and restarts.

### `pluxy account remove <id>`

Remove an account and its credential.

### `pluxy account refresh <id>`

Renew an account's credential now.

### `pluxy account clear <id>`

Forget the cooldowns and blocks routing holds against an account, and end its provider's pause.

### `pluxy account test <id>`

For a Claude subscription, read fresh usage limits (this does not prove a model can answer). For any
other account, or with `--model`, send one small request. A working reply ends a `needs_login` block;
a `banned` one stays. A quota-only account exits 2.

| Flag | What it does |
| --- | --- |
| `--model <model>` | Send a request to this model, also for a Claude subscription. |

### `pluxy account quota <id>`

An account's usage windows as its provider reports them, and its banked resets, read now. An account
with nothing to report prints `no usage to report: <why>` and exits 0. A turned-off account shows its
last kept reading, or exits 1 when it has none.

| Flag | What it does |
| --- | --- |
| `--max-age <duration>` | Return core's kept reading when it is at most this old, such as `2m`. |

### `pluxy account use-reset <id> <reset>`

Spend one of the account's banked resets, which resets some usage limits and cannot be undone.
`pluxy account quota` lists them under `resets:`. Without `--yes` it asks on a terminal, and
refuses without one. When the provider's answer is lost (exit 1 with a 502), it prints a request ID;
retry with `--request-id`, which never spends a second reset.

| Flag | What it does |
| --- | --- |
| `--yes` | Use the reset without asking. |
| `--request-id <id>` | Retry a failed attempt with the ID it printed. |

### `pluxy account quota-history <id>`

The quota readings pluxy kept of an account (30 days), oldest first, each marked `check` (pluxy
asked) or `reply` (a reply showed it). Asks no provider.

| Flag | What it does |
| --- | --- |
| `--since <time>` | From this RFC 3339 time, or this long ago (`24h`, `7d`). |
| `--until <time>` | Up to this RFC 3339 time. |

### `pluxy account models <id>`

The models an account serves.

### `pluxy account move-to-home <id>`

Move a sign-in or API key this device holds to its home, which keeps it and lends it back. Exits 2
over plain `http` unless the home is on this computer or reached through an encrypted network method
(such as a tailnet). See [Devices](../user/devices.md).

## Routing and models

See [How pluxy routes requests](../user/routing.md).

### `pluxy route <model>`

The accounts a request for `<model>` would try now, in order, with why each is there, and the
accounts left out with their reasons and when they come back. Nothing is sent. Under a package's
strategy or for a virtual model, it shows what the package answers now. With `--json` it prints
`GET /route`; when no account serves the model, it still prints the reply, writes a `not_found`
error to standard error and exits 5.

| Flag | What it does |
| --- | --- |
| `--account <id>` | Answer for a request that names this account (as the `X-Pluxy-Account` header does). |
| `--session <id>` | Answer for a request of this session: show its pin or binding and try its account first. |

### `pluxy model list`

Every model clients can ask for, and the accounts that serve it. A virtual model shows its package
and `virtual`.

### `pluxy model refresh`

Ask providers for their model lists again now.

| Flag | What it does |
| --- | --- |
| `--account <id>` | Refresh only this account. |

### `pluxy strategy list`

The routing strategies, core's and those packages add, which one is selected, and what each does.
Select one with `pluxy settings set routing.strategy=<strategy>`.

### `pluxy chain list`

The fallback chains. On a device whose home manages them, they are the home's.

### `pluxy chain set <name> <step>...`

Set the fallback chain for a model name (1 to 8 steps). A step is
`model[@provider][+kind][:account,account]`. `kind` is `oauth`, `api_key` or a kind an extension
defines, such as `service_account`. A model whose name holds a colon or ends in `+word` ends with
`@`: `llama3:8b@`. What follows the last `@` is a provider only when it is an extension ID, so
`claude-opus-4-7@20260416` is a model. On a device whose home manages chains, exits 6. Takes
[`--if-match`](#--if-match).

### `pluxy chain remove <name>`

Remove a fallback chain. Takes [`--if-match`](#--if-match).

### `pluxy session pins`

The pinned sessions, their accounts, and until when each pin lasts if the session sends nothing.

### `pluxy session pin <session> <account>`

Send every request of a session, for the models the account serves, to that account alone. The
session is the ID the tool sends pluxy, such as Claude Code's `$CLAUDE_CODE_SESSION_ID`. An unknown
account exits 5; a quota-only account exits 6.

### `pluxy session unpin <session>`

Route a pinned session as usual again. A session that is not pinned exits 5.

## Usage and logs

See [Usage, costs and logs](../user/usage.md).

### `pluxy usage`

Request and token totals, with cost and average time to first token, broken down by one
dimension. `COST` is what API-key requests cost; `SUB AT API PRICES` is what subscription requests
would have cost at API prices. `--by key` adds a `(no client key)` row, `--by account` and
`--by provider` a `(no account)` or `(no provider)` row, and `--by device` a `(this pluxy)` row.

| Flag | What it does |
| --- | --- |
| `--by <what>` | `model` (default), `account`, `key`, `provider` or `device`. |
| `--since <time>` | From this RFC 3339 time, or this long ago (`24h`, `7d`). |
| `--until <time>` | Up to this RFC 3339 time. |
| `--model <model>` | Only this model. |
| `--account <id>` | Only this account. |
| `--provider <id>` | Only this provider. |
| `--client-key <id>` | Only this client key. |
| `--device <device>` | Only this device's requests, by name or ID; this pluxy's own name for its own. |
| `--failed <true\|false>` | Only failed (`true`) or successful (`false`) requests. |
| `--bucket <span>` | Time-series bucket size, `1s` to `24h`. |
| `--buckets <n>` | Number of time-series buckets, 1 to 1440 (default: core's, 30). |

### `pluxy usage events`

Recorded requests, oldest first, or newest first with `--before` or `--last`. Columns include
`TRACE`, `KEY`, `DEVICE` (on a home), `FIRST TOKEN`, `COST` (`sub` marks a subscription request at
API prices), and when present `RETRY AT` and `ERROR` (the message the client got, at most 300
characters, secrets removed).

| Flag | What it does |
| --- | --- |
| `--last <n>` | The newest `n` events, newest first. Not with `--after`, `--before` or `--limit`. |
| `--limit <n>` | At most this many events (default: core's, 100). |
| `--after <seq>` | Oldest first, events after this sequence number. |
| `--before <seq>` | Newest first, events before this sequence number (`0` for the latest page). |
| `--error-code <code>` | Only requests that failed with this code, such as `rate_limit` (comma-separated). |
| `--since`, `--until`, `--model`, `--account`, `--provider`, `--client-key`, `--device`, `--failed` | As for `pluxy usage`. |

### `pluxy usage export`

The recorded requests as CSV, newest first, as the panel's Export writes them. With
`--format jsonl`, every record kept in the usage files, oldest first, one JSON object per line, for
`pluxy usage import`.

| Flag | What it does |
| --- | --- |
| `--format <format>` | `csv` (default) or `jsonl`. |
| `--since`, `--until`, `--model`, `--account`, `--provider`, `--client-key`, `--device`, `--failed`, `--error-code` | As for `pluxy usage events`. |

### `pluxy usage import <file>`

Add the records of a `pluxy usage export --format jsonl` file (`-` reads standard input), 500 at a
time, skipping those core already has and those older than `usage.keep_days`. Imported records count
in `pluxy usage` but are not listed by `pluxy usage events` or the CSV export. A line that is not
JSON, or a record core refuses, stops the import with exit 2; batches already sent stay.

### `pluxy log show`

Lines of core's log file. While file logging is off (`logs.to_file`), it says how to turn it on and
exits 1.

| Flag | What it does |
| --- | --- |
| `--limit <n>` | At most this many lines (default: core's, 1000). |
| `--after <unix-seconds>` | Only lines after this time. |

### `pluxy log errors [name]`

The error logs, or one error log's text.

### `pluxy log request <id>`

The request log of the request with this trace ID.

### `pluxy log clear`

Empty `main.log` and delete its rotated files; request and error logs stay. While file logging is
off, exits 6.

## Keys

Client keys let coding tools call core. Quota keys only read quota, for outside tools. Agent keys
only reach the read-only agent tools at `/mcp`. On a device, the home's client and quota keys are
listed as `from home` and work there too; `show`, `set` and `remove` of them exit 6.

| Command | What it does |
| --- | --- |
| `pluxy key list` | The client keys, masked, with where each comes from. |
| `pluxy key add` | Add a client key and print it. Takes `--label` and `--if-match`. |
| `pluxy key set <id> label=<name>` | Name a client key; `label=null` removes the name. Takes `--if-match`. |
| `pluxy key show <id>` | Print a client key. |
| `pluxy key remove <id>` | Remove a client key. Removing the last one exits 6. Takes `--if-match`. |
| `pluxy key quota list` | The quota keys, masked. |
| `pluxy key quota add` | Add a quota key and print it. Takes `--label` and `--if-match`. |
| `pluxy key quota set <id> label=<name>` | Name a quota key. Takes `--if-match`. |
| `pluxy key quota show <id>` | Print a quota key. |
| `pluxy key quota remove <id>` | Remove a quota key. Takes `--if-match`. |
| `pluxy key agent list` | The agent keys, masked. A home does not share them with its devices. |
| `pluxy key agent add` | Add an agent key and print it; standard error names the `/mcp` address. Takes `--label` and `--if-match`. |
| `pluxy key agent set <id> label=<name>` | Name an agent key. Takes `--if-match`. |
| `pluxy key agent show <id>` | Print an agent key. |
| `pluxy key agent remove <id>` | Remove an agent key. Takes `--if-match`. |

`--label <name>` is one line of at most 64 characters.

### `pluxy key management`

Where the management key the `pluxy` commands use comes from. `--show-key` prints it, when the
command holds it.

### `pluxy key rotate-management`

Replace the management key with a new one, of which pluxy keeps only a hash. Anyone using the old
key must sign in again.

| Flag | What it does |
| --- | --- |
| `--show-key` | Print the new key on standard output, once. |
| `--yes` | Rotate without asking. |

## Extensions

Packages add providers, coding-tool add-ons, themes, rules, hooks, routing strategies and commands.
Writing one is covered in [extensions.md](../develop/extensions.md).

### `pluxy ext list`

Installed packages: ID, version (`(pinned)`, `(update: <version>)`), title, kinds, enabled, state
(`(on trial until core stops)`, a rollback), trust and source. Trust is `Verified by <key>`,
`Comes with pluxy`, `Unverified` or `Revoked`. The last line says when updates were last checked.

### `pluxy ext available`

What each registry offers, with each package's trust and versions.

### `pluxy ext search <words>...`

Search every registry for packages whose ID, publisher, title or summary holds every word, ignoring
case. Exits 5 when nothing matches.

| Flag | What it does |
| --- | --- |
| `--kind <kind>` | Only packages that add this kind, such as `provider` or `theme`. |

### `pluxy ext install <source> [id]`

Install a package and enable it.

| Source | Installs |
| --- | --- |
| `publisher/name[@version]` | The package from the configured registries. |
| `https://.../index.json publisher/name[@version]` | The package from that registry index, once. |
| `github:owner/repo[@tag]` | The package in that GitHub release's `index.json` (latest release without a tag). Give `id` when it lists several. |
| `git+https://...[#ref]` | A shallow clone of that branch or tag, installed as a folder. |
| `./<folder>` | A copy of the folder. |
| `./<file>.tar.gz` | The package file, uploaded to core, so it works with a core on another computer. |

An argument is a path when it starts with `.`, `/` or `~`, is not of the form
`publisher/name[@version]`, or names a file or folder in the current folder. Folders and git sources
are read on core's computer, so they work only from a `pluxy` there; elsewhere, pack the folder with
`pluxy-pack` and install the file. Installing another version keeps the old one for
`pluxy ext rollback`.

| Flag | What it does |
| --- | --- |
| `--version <release>` | The release to install (default: the newest this core can run). |
| `--registry <name>` | The registry to install from (default: the first that has it). |
| `--replace` | Replace a package installed from another source, or with other files at the same version. |
| `--unverified` | Install an unverified package without asking, on a terminal. |
| `--sha256 <digest>` | Agree to install the unverified package with this digest (may be repeated). |

A package is unverified when no key core trusts vouches for it: anything from git, a folder or a
file, and anything from a registry whose index is not signed by a trusted key. It runs as you and
can read pluxy's keys and every account's sign-in. Before installing one, `pluxy` shows its ID,
version, contributions, permissions and `sha256` digest, and asks `Install it? [y/N]`. Core then
installs exactly what was shown; if the source changed in between, it exits 6.

#### Installing an unverified package without a terminal

Without a terminal, or with `--json`, `pluxy` never asks, and `--unverified` alone exits 6. Agree in
two runs:

1. Run the command with no consent flag: `pluxy ext install ./my-package`. It installs nothing,
   exits 6 and shows the facts with their `Digest:` (with `--json`, the error carries `gate.sha256`).
2. If the package is what you meant, run it again with that digest:
   `pluxy ext install --sha256 <digest> ./my-package`.

If the source changed between the runs, core shows another digest, nothing is installed and the
command exits 6. `pluxy ext try`, `ext update`, `ext pin`, `setup` and `setup apply` take `--sha256`
the same way.

### `pluxy ext try <source> [id]`

Install a package for this run of core only; it is gone when core stops unless `pluxy ext keep`
keeps it. Takes the same sources and flags as `pluxy ext install`. A package already installed exits
6.

### `pluxy ext keep <id>`

Keep a package that is on trial, so it stays installed when core stops.

### `pluxy ext enable <id>`, `pluxy ext disable <id>`

Turn an installed package on or off.

### `pluxy ext remove <id>`

Remove a package's files, previous version, settings and data. Its accounts stay and show
`no_provider` until the package is installed again. A coding-tool add-on whose tool is still
connected is not removed: disconnect the tool first.

### `pluxy ext update [id]...`

Check the registries now and install every update offered, or only those of the packages named.
Only packages from a registry, a registry URL or a GitHub release that are not pinned are checked.
Core offers the first release above the installed one, by Semantic Versioning, that runs here and is
not revoked. Naming a package with no update exits 5. When some updates fail, the others are still
installed, and the exit code is that of the last failure.

| Flag | What it does |
| --- | --- |
| `--check` | Only list the updates (`ID`, `INSTALLED`, `UPDATE`, `TRUST`); install nothing. |
| `--unverified` | Install an unverified update without asking, on a terminal. |
| `--sha256 <digest>` | Agree to install the unverified update with this digest (may be repeated). |

### `pluxy ext rollback <id>`

Switch a package back to the version it had before its last update. Exits 6 when there is no
previous version, it was revoked, or its files changed. When the package is enabled, the previous
version must start, or the current one stays.

### `pluxy ext pin <id>[@<version>]`

Keep a package at its version: core never offers or installs an update. With `@<version>`, core
first installs that version from the package's own source (not for git, folder or file sources).
Takes `--unverified` and `--sha256`.

### `pluxy ext unpin <id>`

Let a pinned package be offered updates again.

### `pluxy ext settings <package> [name=value]...`

Show or change the settings a package declares. With no pairs, it prints `NAME`, `TYPE`, `VALUE`
and `ABOUT`; a write-only value shows as `(set)` or `(not set)`. With pairs, it changes them, all or
none. `name=` clears a setting. `name=-` reads the value from standard input, one line per `-`, with
echo off on a terminal for a write-only setting. A value the package refuses exits 6. A package core
does not run, or one with no settings, exits 5.

```bash
printf '%s\n' "$TOKEN" | pluxy ext settings <package> token=- timeout=30
```

### `pluxy ext keys`

The keys core trusts to vouch for packages: `pluxy's own` (built in) and `yours`.

### `pluxy ext keys add <name> <key>`

Trust a key: the public key line `pluxy-pack -keygen` printed, or its `.pub` file. `<name>` is what
`Verified by <name>` shows. Takes [`--if-match`](#--if-match).

### `pluxy ext keys remove <name>`

Stop trusting a key. Installed packages keep the trust they were installed with. Takes
[`--if-match`](#--if-match).

### `pluxy ext new <folder>`

Write a new package into an empty or missing folder and print the next steps. Needs no core.

| `--kind` | What it writes |
| --- | --- |
| `provider` | A Go module with a manifest and a provider on pluxy's SDK that answers one model, `<name>-model`, with a fixed reply, and a conformance test. |
| `hook` | A Go module with one `request` `gate` hook that refuses a request whose last message holds `stopword`, and tests. |
| `router` | A Go module with a virtual model `auto` and a strategy `least-busy`, and tests. |
| `command` | A Go module with one command named after the package that prints a greeting, and tests. |
| `theme` | A package with one theme, `themes/<name>.json`. |
| `rules` | A package with one `request` rule that refuses a request holding a PEM private key. |

| Flag | What it does |
| --- | --- |
| `--kind <kind>` | What the package adds (above). |
| `--id <publisher/name>` | The package's ID (default: `local/` and the folder's name). |
| `--sdk <folder>` | A pluxy checkout to build against instead of this build's Go module version. Required for a build with no module version. |
| `--json` | Print `id`, `kind`, `folder`, `next` and, when `go mod tidy` failed, `warnings`. |

### `pluxy ext dev <folder>`

Try a package folder in a core on this computer and reinstall it on each change: it builds the
folder first when it has a `go.mod`, installs it as a trial, and watches for changes (300 ms after
the files settle). A failed build keeps the previous copy running. The package's log lines are
printed as they come. Ctrl-C removes the trial and exits 130.

## Extension commands

An enabled package can add commands. They run in the package's program on core's computer and get
no standard input. `pluxy ext commands` lists them, and `pluxy help` shows them.

### `pluxy <name> [args]...`

Run extension command `<name>`. pluxy's own commands and groups always win. Every word after
`<name>` goes to the command unchanged, `--json` and `--url` included. To pass pluxy's own flags,
put them before the name (`pluxy --url <address> --key <key> <name>`), or use `pluxy ext run`.
The command's output reaches the same streams, and pluxy exits with its code. On a terminal, control
characters other than newline, tab, carriage return, colour and erase-line sequences are escaped.

| Exit | When |
| --- | --- |
| 0 to 255 | The command's own exit code. |
| 1 | The command failed with no exit code (it timed out or crashed), or core could not start it (503) or runs too many (429). |
| 2 | No enabled package has the command, two do (run `pluxy ext run` instead), an argument is not valid UTF-8, no config or address says where core is, or core refused the request. |
| 3 | No core answered, or the connection ended before the command did. |
| 4 | The management key is missing or wrong. |
| 5 | `pluxy ext run` names a command the package does not have. |
| 130 | Ctrl-C, `SIGTERM` or `SIGHUP`. |

### `pluxy ext run <package> <command> [args]...`

Run a package's command by naming the package: when two packages share a name, a command is hidden
by one of pluxy's own, or you need to pass pluxy's flags (before `<package>`). A package that does
not exist exits 2.

### `pluxy ext commands`

The commands of enabled packages: `NAME`, `PACKAGE` and `SUMMARY`.

## Devices and home

A home lends its accounts to linked devices. See [Devices](../user/devices.md).

### `pluxy device list`

The linked devices, this pluxy's home, the link requests waiting and the join codes still valid.
Columns include `JOIN CODE`, `MISSING PROVIDERS` (extensions a device online lacks for the accounts
lent to it), `LAST HOUR`, `TODAY` and `OS`.

### `pluxy device add`

Print `pluxy link pxj_...` to run on another computer. The join code links one computer within 10
minutes, with nothing to approve. Treat it like a password; it is printed once. For one computer, the
home also takes link requests for that time and prints `pluxy link <address>` lines to approve by
match phrase instead. When no other computer can reach this pluxy, it prints the fixes on standard
error and makes no code (with `--computers`, it exits 6).

| Flag | What it does |
| --- | --- |
| `--for <duration>` | How long, such as `30m` (default 10m, or 1h for several computers; at most 720h, and past 1h only the code links). |
| `--computers <n>` | How many computers the code links, at most 1000 (default 1). With several, only the code links. |
| `--address <address>` | One more address for the code, tried first, such as `https://pluxy.example.com`. |

### `pluxy device code revoke <code>`

End a join code, by the ID `pluxy device list` shows. Computers it linked stay linked.

### `pluxy device close`

Stop taking link requests, decline those waiting and end every join code.

### `pluxy device approve <match>`, `pluxy device decline <match>`

Approve or decline a link request by the match phrase the device shows, or its name or request ID.

### `pluxy device show <device>`

A linked device by name or ID: whether it is online, its version and system, and its accounts and
packages as it last reported them.

### `pluxy device remove <device>`

Unlink a device: its link token stops working. When accounts lent to it have credentials that keep
working (API keys, setup tokens), the command lists them: replace each at its provider, then in
pluxy with `pluxy account set <id> api_key=-` or `pluxy account login <id>`.

### `pluxy link [home]`

Link this pluxy to a home at `http://host:port`, `https://host` or `host[:port]` (http on port
7589). It prints a match phrase to approve on the home and waits: exit 0 once linked, 6 when
declined, 1 when the request expires. Ctrl-C withdraws the request.

With a join code (`pxj_...`) in place of the address, it links at once. `pluxy link -` reads the code
or address from standard input. An ended code exits 6; an incomplete or unknown one exits 2.

Without an address, it looks for homes on the machines the [network methods](#pluxy-network) see
(up to about 25 seconds) and, on a terminal, asks which to link to. It exits 5 when it finds none and
6 when none takes link requests. Without a terminal or with `--json`, it only lists them.

On a pluxy linked already, the address is its home's new address; another pluxy's address exits 6.
On a home, or a pluxy already linked or waiting, linking exits 6.

| Flag | What it does |
| --- | --- |
| `--name <name>` | The name the home shows for this computer (default: its host name). |
| `--no-wait` | Print the match phrase and exit 7; `pluxy link status` shows the result. |

### `pluxy link status`

Whether this pluxy is linked or linking, its connection to its home, and the home's known
addresses.

### `pluxy unlink`

Unlink from the home, or withdraw a waiting link request. Exits 6 while the home has not answered
the first request.

### `pluxy home take-over <backup>`

Make this pluxy the home after the old home is gone for good. `<backup>` is a copy of the old home's
`credentials` folder. Core checks every record first and changes nothing when one fails. It then
unlinks from the old home and takes each account as its own under the same ID. Running it again
skips accounts already taken. Other devices then run `pluxy unlink` and `pluxy link` to this pluxy.

## Network

### `pluxy network`

How other computers reach core, per network method: `local` (this computer's networks) and
`tailscale`. For each it prints the state, core's addresses, what Tailscale serves, and the other
machines it sees. What must change before others can reach core is printed as `warning:` and
`to fix:` lines on standard error; it still exits 0. `pluxy network status` does the same.

### `pluxy network share <method>`

Share core through a network method while core keeps listening only on this computer. Only
`tailscale` shares. It runs `tailscale serve --bg`, never Funnel: `https` on port 443 when the
tailnet has HTTPS certificates, else `http` on port 80, moving to 8443 or 8080 when something else
holds the port. It prints the share's address and the `pluxy link` line for devices.

The share lasts until `pluxy network unshare tailscale`, across core and computer restarts. Core
records it in `state/tailscale-share.json`, checks it every 30 seconds and puts it back if it goes
missing. While core is stopped, whatever listens on core's port gets the share's traffic.

It exits 6 and changes nothing when Tailscale is not installed, running or signed in, MagicDNS is
off, both ports are taken, Funnel is on for the port, core listens on an address Tailscale cannot
forward to, or core's user may not change what Tailscale serves (on Linux, `sudo tailscale set
--operator=<user>`). It exits 1 when Tailscale fails (`tailscale_failed`) or does not answer within
20 seconds (`no_answer`); the share is then kept and finished once Tailscale answers.

### `pluxy network unshare <method>`

Stop sharing core. `tailscale` removes only the route pluxy set up, and ends the connections of
devices that came through it, naming those that went offline. When Tailscale cannot be reached, it
exits 6 (1 for `tailscale_failed` and `no_answer`) and core removes the route once Tailscale is back.

## Background service

These commands act on this computer's pluxy, found by its config file, and take only `--config` and
`--json`. With `--json` each prints the service state, as `pluxy service status --json` does. See
[Run pluxy in the background](../user/background-service.md).

### `pluxy service install`

Install the service for the config (writing a first config when there is none) and start it. It
waits until core answers, or prints the last log lines and exits 3. It exits 1 and changes nothing
for a config whose port is `0`, a port another program holds, or a program in Go's build cache. For
another config than the installed service's, it exits 6. Run again, it rewrites the service when the
program or `PATH` changed.

### `pluxy service status`

Whether the service is installed, running and answering. Exits 0 when core answers, 3 when it is
installed but core does not answer, 5 when no service is installed.

| `--json` field | What it holds |
| --- | --- |
| `installed` | Whether the service is installed. |
| `unit` | The unit file, launch agent file, or sign-in task name. |
| `program`, `config` | The program the service runs and its config. |
| `state`, `detail` | `active`, `activating`, `inactive`, `failed` or `not-installed`, and `running`, `dead`, `auto-restart` or `start`. |
| `pid`, `since`, `restarts` | Core's process, when it started, and how often it was restarted. |
| `enabled`, `starts_at_boot` | Whether it starts by itself, and whether at boot rather than at sign-in. |
| `url`, `answering` | Core's address and whether `GET /healthz` answered. |
| `logs` | Where its log is. |

### `pluxy service start`, `pluxy service stop`, `pluxy service restart`

Start, stop or restart the service. Start and restart wait until core answers. Stop lets core finish
its requests for up to 30 seconds. With no service installed, they exit 5.

### `pluxy service run`

What the service runs on macOS and Windows: `pluxy serve -config <file>`, with output in
`logs/service.log`, started again 2 seconds after it stops. A second one for the same config exits
1.

### `pluxy service remove`

Stop and remove the service, and turn lingering off when `pluxy service install` turned it on. The
config, accounts, usage and logs stay. With no service installed, it exits 0; with `--config` naming
another config than the service's, it exits 6.

## Update and uninstall

See [Update](../user/install.md#update-pluxy) and [Uninstall](../user/install.md#uninstall-pluxy).

### `pluxy update`

Update pluxy to the release GitHub marks latest, verify it against the release key, and restart core
into it. It acts on the core it reaches ([`POST /update`](management-api.md#updating-pluxy)); with
no core answering and no `--url` or `PLUXY_URL`, it updates the program it runs as.

It exits 6 and changes nothing where pluxy does not own its files: a source build, a package
manager's install, the desktop app's core, a core on a socket another program handed it, or a core in
a container. It also exits 6 when the signature or checksum does not match, another update runs, or
the new version fails to start (core then goes back to the earlier one). It exits 7 when core does
not come back as the new version within 3.5 minutes.

| Flag | What it does |
| --- | --- |
| `--check` | Only say whether a newer pluxy is out and whether this one can update itself. |
| `--rollback` | Put back the version the last update replaced, kept in `previous/`, and restart. Exits 6 when none is kept. With no core running, `previous/pluxy update --rollback` works too. |

With `--json`, it prints the [`GET /update`](management-api.md#updating-pluxy) object; with no core
running, `{"action", "from", "to", "at"}`.

### `pluxy uninstall`

Take the pluxy of one config off this computer. It takes no `--url` or `--key`. It lists what it will
do, asks `Uninstall pluxy? [y/N]`, then:

1. stops sharing core through network methods, and puts back every coding tool it connected (starting
   core in the background for that if needed);
2. removes the extensions;
3. stops pluxy, removing the background service when it runs this config;
4. deletes the config and the `credentials`, `packages`, `state`, `usage` and `logs` folders beside
   it, then the folder when empty;
5. removes the program and link `install.sh` placed, as `install.json` lists them. In a folder
   unpacked from a release archive, it removes `previous/` and leaves the folder.

Before step 4, a terminal is asked again whether to delete the config and sign-ins. When a step
fails, nothing after it is removed and the command exits 1; run it again after fixing the cause.
Without a terminal it exits 2 unless `--yes` is given. It never removes a program `install.sh` did
not place, the desktop app, or the app's core.

| Flag | What it does |
| --- | --- |
| `--yes` | Ask nothing and do every step. |
| `--keep-data` | Skip step 4, so a later install finds the config and sign-ins. |
| `--json` | Print `config`, `done`, `kept`, `failed` and `program` as one object. Needs `--yes`. |

## Themes and appearance

| Command | What it does |
| --- | --- |
| `pluxy theme list` | The selected theme, the built-in ones (`pluxy/default`, `pluxy/atelier`, `pluxy/midnight`, `pluxy/paper`, `pluxy/terminal`), stored themes and package themes (`<publisher>/<name>/<theme>`). |
| `pluxy theme show <id>` | A stored or package theme's JSON. |
| `pluxy theme add <file>` | Store a theme JSON file. `--id <publisher/name>` sets its ID. |
| `pluxy theme remove <id>` | Remove a stored theme. A package's theme goes with its package. |
| `pluxy theme set <id>` | Select a theme. An unknown theme exits 5. |
| `pluxy theme clear` | Clear the selected theme. |
| `pluxy appearance` | The look every panel and app window of this core follows: `theme`, `mode` (`system`, `light`, `dark`), `plans` (`accent`, `metal`, `ink`), `density` and `layout.frame`, `layout.nav`, `layout.list`, `layout.detail`, `layout.width`, `layout.tabs`. `-` means the theme decides. |
| `pluxy appearance set <name=value>...` | Change the look, such as `mode=dark` or `layout.list=cards`. `null` restores the theme's own. A name or value core does not take exits 2. |
