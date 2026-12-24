# Command-line reference

`pluxy` is one program. `pluxy serve` runs core and `pluxy init` writes a first config; every other
command is a client of a running core and calls its [management API](management-api.md). This page
is generated from `pluxy help` and each command's `-h` output, so it lists every command and flag.
`pluxy help <name>` lists the commands whose names start with that text, and `pluxy <command> -h`
prints the command's usage, one to three examples, each with what it does, and its flags, then exits 0.
`pluxy -h` and `pluxy --help` print what `pluxy help` prints; `pluxy serve -h` prints core's own flags.
`-h` names every flag with two dashes (`--json`); a flag also takes one dash. A command group with no
command after it (`pluxy account`, `pluxy key`, `pluxy ext`) prints its commands and exits 0; with
`--json` it prints `pluxy help --json <group>`.

For an agent: `pluxy help --json` lists every command and flag once, `pluxy <command> --json` prints
core's reply, `--fields` cuts it down, and `pluxy completion <shell>` makes a shell complete them.
A coding agent that should not or cannot run shell commands can use [`pluxy mcp`](#pluxy-mcp) instead.
Core's own index of its API calls is `GET /v0/management/` ([management-api.md](management-api.md#the-index)).

## Flags every client command takes

| Flag | What it does |
| --- | --- |
| `--url <address>` | Core's address, such as `http://127.0.0.1:7589`. It must start with `http://` or `https://` (an empty `--url ""` exits 2 instead of falling back to `PLUXY_URL` or the config). |
| `--key <key>` | The management key (an empty `--key ""` exits 2 instead of falling back to `PLUXY_MANAGEMENT_KEY` or the config). |
| `--config <file>` | The config file to read core's address from, and the management key for a core on this computer: the config's while it is in clear, else core's local key beside it. Without it: the config in pluxy's home, else the desktop app's core when pluxy's home has none. |
| `--json` | Print the API's reply body unchanged on standard output (`{}` for an empty reply). Errors go to standard error as the API's error object, `{"error": {"code": "...", "message": "..."}}`; see [the error codes](#error-codes). |
| `--verbose` | Say on standard error which core is called and where its address and key came from. With `--json`, write that line as `{"core":{"url":"...","url_from":"...","key_from":"...","config":"..."}}` (omitting empty fields). |
| `--fields <names>` | With `--json`: print only these names of the reply, separated by commas, with a dot going into an object (`id,health.state`); a name that goes through an array applies to each item (`accounts.id`). Without `--json` it exits 2. An array with no items keeps its name (`"events":[]`), and an item that lacks the name stays in the array without it. A name the reply lacks exits 2, says which, and says what the reply has there, or the full name when it sits inside an array (`id` gives "did you mean accounts.id?"). The output comes when the command ends, so a command that streams (`pluxy events`) prints nothing until then. |

A command that changes the config file takes one more flag, `--if-match <hash>`: `pluxy config apply`,
`config restore`, `key add`, `key set`, `key remove`, `key quota add`, `key quota set`,
`key quota remove`, `key agent add`, `key agent set`, `key agent remove`, `chain set`, `chain remove`, `ext keys add`, `ext keys remove` and
`settings set`. Core saves the change only while the config file still has that version, the `hash`
that `pluxy config show --json` or `pluxy settings list --json` prints (`sha256:<hex>`; `*` matches any); when
the file changed since, core refuses it, nothing is written, and the command exits 6, so an agent
reads, decides and writes without overwriting another writer's change
([management-api.md](management-api.md#changing-the-config)).

Flags may come before, between or after a command's arguments, with one dash or two. The flags every client command takes (`--json`, `--verbose`, `--config`, `--url`, `--key`) may also come before the command, as with `git` and `kubectl`: `pluxy --url http://127.0.0.1:7589 --key <key> status` is `pluxy status --url http://127.0.0.1:7589 --key <key>`, and so are `pluxy --json account list` and `pluxy --config <file> key list`. This holds when the flags are followed by a command word (a pluxy command, a group or an extension command); a command line of flags only, such as `pluxy --config <file>` or `pluxy -port 0`, still runs `pluxy serve`. A flag only `pluxy serve` takes (`--port`, `--listen`, ...) before a client command exits 2 and says to put it after `serve`; before `serve`, `init`, `version` or `completion` the flags move to that command. `--` ends flag parsing: every word after `--` is taken as a plain argument (so `--json` after `--` is not treated as a flag). Extra arguments name the first unexpected word and exit 2.

The address and the key each come from the first of: `--url` and `--key`; the environment variables
`PLUXY_URL` and `PLUXY_MANAGEMENT_KEY`; the config file (`--config <file>`, else `config.json` in
pluxy's home; see [config.md](config.md)); and last, when pluxy's home has no config and neither
`PLUXY_HOME`, `--url` nor `PLUXY_URL` was given, the config of the pluxy the desktop app runs
(`dev.pluxy.desktop/core/config.json` in the user data folder: `~/.local/share` or `$XDG_DATA_HOME` on
Linux, `~/Library/Application Support` on macOS, `%LOCALAPPDATA%` on Windows). The command then calls
that core and says so on standard error, one line, `pluxy: using the desktop app's pluxy at <address>
(<config>), ...`; with `--json` the line is `{"notice":{"code":"app_core","message":"..."}}`, and
standard output holds the reply alone. `--verbose` names that config as the desktop app's core instead.
A key given with `--key` or `PLUXY_MANAGEMENT_KEY` and no address goes to that core too. Every client
command takes this step, `pluxy stop` and `pluxy restart` included, which then stop or restart the
app's core. So does `pluxy <name>`, an extension command run by its name (`pluxy ext run` and
`pluxy ext commands` are client commands like the rest). `pluxy help` and `pluxy help <name>` ask the app's
core for the `From extensions` block the same way, but print no notice. When the app's core is not
running, a command says to start the desktop app, and `pluxy help` lists no extension commands and says
that no core is listening at the app core's address.
`pluxy serve`, `pluxy init`, `pluxy setup`, `pluxy update`, `pluxy service`, `pluxy uninstall` and
`pluxy key management` do not take this step: they act on pluxy's home, or on the config `--config`
names. A `config.json` that merely sits in the current folder is
never used: a folder you work in, such as a repository someone else controls, cannot stand in for
your own config. Only to word a hint, pluxy looks at it when it is a regular file (not a link) of
at most 1 MiB; when it is a JSON object with at least one key of a pluxy config (`listen`,
`client_keys`, `management_key` and so on), `--verbose` and the error for a missing config name it
and say that `--config config.json` reads it. From the config come
its `listen` address and the management key: its `management_key` while that is still in clear, and
otherwise core's local key, which core writes at each start to `state/local-management-key` beside
the config and takes only from this computer
([management-api.md](management-api.md#where-the-key-is-kept)). A key from the config, in clear or
local, is sent only to a core on this computer: an address that is a loopback IP, `localhost` or an
IP address of one of this computer's network interfaces, whether it comes from `--url`, `PLUXY_URL`
or the config's `listen` (where `0.0.0.0` and `::` are dialled at `127.0.0.1`); other names are not
looked up. It never goes through a proxy (`HTTP_PROXY`, `HTTPS_PROXY`). For any other address the
command takes no key from the config, sends nothing, and exits 5 saying to give that core's key with
`--key` or `PLUXY_MANAGEMENT_KEY`, or, when the address is a name, to pass `--url` with the IP address
of a core on this computer. The
command reads the local key only from a regular file, not a symbolic link, at most 256 bytes, and
outside Windows owned by you and readable and writable by you only; it refuses any other, names the
file and why, and exits 5. When core refuses the local key, the command reads the file once more and
tries again, in case core restarted. When the config holds only a hash and the local key file is
missing, core is not running on that config, or has not started since this version of pluxy: the
command exits 5 and says to start core or to give a key with `--key` or `PLUXY_MANAGEMENT_KEY`.

## Output and prompts

- Output is aligned columns with no colour. Help goes to standard output and exits 0; errors go to
  standard error.
- When a client command reaches a core whose management API number (the `X-Pluxy-Management-API`
  header of its replies, [management-api.md](management-api.md#rules-every-call-follows)) is outside what this
  `pluxy` speaks, it prints one line on standard error before going on, naming both versions and
  which to update: `pluxy: warning: the core at <address> (pluxy <version>, management API <n>) is
  newer than this pluxy (pluxy <version>, management API <n>), so some commands may not work. Update
  this pluxy.`, or, when core is the older one, `... Update the core: pluxy update, or the desktop app
  for the core it runs.` The command then runs as usual and its exit code is unchanged. With `--json`
  the warning is one JSON object on a line of its own on standard error,
  `{"warning":{"code":"management_api_mismatch","message":"..."}}`, before the error object when the
  command fails, and standard output stays the command's JSON. A core that sends no header (one older than this check) gets no
  warning.
- On a terminal, control characters in text that came from a client or an upstream are shown
  escaped (such as `\x1b`).
- Nothing asks a question unless standard input is a terminal. Commands that ask take `--yes`.
- `pluxy account add`, `pluxy account login` and `pluxy account finish` print the address to open or
  the code to type on standard error, then poll core every 2 seconds until the sign-in ends. Values
  come from `--input name=value`, else from standard input one line each, in the order
  `pluxy account methods` lists the method's inputs; an empty line, or the end of standard input,
  leaves an optional input out. A secret is never taken from `--input`: it is read from standard
  input too. For `pluxy account add` and `pluxy account login`, an `--input` name that an `api_key`
  sign-in does not list is refused with exit 2 before anything is sent, naming the inputs it takes
  (and the other method of the extension that takes the name, if one does); a browser or device
  sign-in may ask for more once it has started, so there a name that nothing took is reported on
  standard error when the sign-in ends. Before the sign-in
  starts, a browser method's optional values are not asked for or read from standard input; give one
  with `--input`.
- In a browser sign-in an empty line is not an answer: the command waits on. When core says the
  command's call came from another computer, the command says that the page the browser ends on will
  not load there and that its address, from the address bar, has to be pasted, given on standard
  input, or sent with `pluxy account finish`. When every value of the prompt is optional and core is on
  this computer, the sign-in can finish by itself, and a pasted line is still taken.
- On a terminal a secret is read with echo turned off; when pluxy cannot turn echo off it does not
  read the secret from the terminal, says so, and exits 2: pipe it on standard input instead. When
  it cannot turn echo back on afterwards, it says so on standard error, with how to get echo back
  (`stty echo`, or closing the terminal), and the command's result is unchanged.
  Ctrl-C, `SIGTERM` and `SIGHUP` cancel the sign-in. Core ends a sign-in 15 minutes after it
  started.

## Exit codes

| Code | Meaning |
| --- | --- |
| 0 | Done. |
| 1 | The call failed (any error not listed below), including a 409 or 422 on a command that only reads (`pluxy log show` while logging to a file is off). |
| 2 | The command line or the request is invalid (unknown command or flag, missing argument, malformed `--url`, a file argument that does not exist, a 400 from core). |
| 3 | No core answered at the address. |
| 4 | Refused: no key, a wrong key, a call from another machine, or a lockout (401 or 403). |
| 5 | Not found: a 404 (an ID, name or package core does not have; a coding tool it does not know), `route` for a model no account serves, `pluxy ext run` of a command its package does not have, or a command with no key to send: no config file to read, a config whose key the command does not send to that address (not on this computer), or a config that holds only a hash of the key and no local key beside it that the command may use. |
| 6 | Core refused a change (409, 412 or 422) from a command that changes something (a command that only reads exits 1 for the same refusal), `pluxy init` found the config file already there, or `pluxy` did not install an unverified package because it was not agreed to (no consent flag and no terminal, a question answered no, or a `--sha256` that is not the digest core shows now). Nothing was changed. Also `pluxy link` when an account it was to give to the home stays here: the link itself is made. |
| 7 | Waiting: a sign-in needs a browser or a code and `--no-wait` was given, `pluxy link --no-wait` asked the home, or `pluxy link` made the link and the home has not confirmed an account it was given yet. |
| 130 | Ctrl-C, `SIGTERM` or `SIGHUP` ended the command. It prints nothing more, except a note on what to do next where there is one (a sign-in cancelled, `pluxy setup` to carry on), and with `--json` nothing at all. |

An extension command's own exit code (0 to 255) is the code pluxy exits with, so it can be any of the
numbers above; see [Extension commands](#extension-commands).

An error that names a thing core or pluxy does not have (an account, key, package, theme, chain,
log or request) ends with `; ` and the command that lists the valid ones, such as `pluxy account list`
for an unknown account. With `--json` the error's `message` leaves that out.

### Error codes

With `--json` the `code` of an error is one of:

| `code` | Where it comes from |
| --- | --- |
| `invalid_request` | The command line is invalid, such as a command name no pluxy or extension command has (exit 2), or a 400 from core |
| `not_found` | A 404 from core, or a thing pluxy itself did not find: a coding tool, a model no account serves, a command of the package `pluxy ext run` names (exit 5) |
| `unauthorized`, `blocked`, `remote_disabled`, `local_only` | Core refused the key or the caller (exit 4) |
| `conflict`, `in_config`, `refused`, `unserved`, `invalid_config`, `unsupported`, `unverified` | Core, or the package gate, refused a change, or `pluxy init` found its file already there (exit 6; 1 for a command that only reads; 2 for `conflict` from an extension command whose name is in several packages) |
| `logging_off` | File logging is off (`pluxy log show`, `pluxy log clear`) |
| `unreachable` | No core answered (exit 3) |
| `waiting` | A sign-in or a link request waits for a person, or an account is still on its way to the home (exit 7) |
| `failed` | Anything else pluxy ran into (exit 1), and a reply that is not core's error object, such as a proxy's HTML page (the exit code then follows its HTTP status) |

Any other code is core's own, as [the management API](management-api.md#rules-every-call-follows)
lists them, or an extension command's (`extension_crashed`, `extension_timeout` and the like).

## Running core

### `pluxy serve`

Runs core. `pluxy` with a flag first does the same, and so does `pluxy` with nothing after it when
standard input or output is not a terminal (a script, a service manager, a container). On a terminal,
`pluxy` alone starts nothing: it says to run `pluxy serve` or `pluxy setup`, and that `pluxy help` lists
every command. On a first start with no
config it writes one, as `pluxy init` does. When standard error is a terminal, that first start also
prints the panel's address and the management key, once, after the listening lines: the key is not
written to the log or to any file, and pluxy keeps only its hash. When it is not a terminal (the app, a
service, a pipe), nothing shows the key, and the log names `pluxy key rotate-management --show-key`,
which makes a new one and shows it once. `SIGHUP` reloads the config; Ctrl-C or `SIGTERM` stops
core after running requests finish (at most 10 seconds). It runs in the foreground: to keep pluxy
running in the background, [`pluxy setup`](#pluxy-setup) starts it for you, and
[`pluxy service install`](#pluxy-service-install) makes it a service.

| Flag | What it does |
| --- | --- |
| `--config <file>` | The config file (default: `config.json` in pluxy's home). |
| `-safe-mode` | Start no extensions: client requests fail, the management API works. |
| `-watch-interval <duration>` | How often to look for config file changes (default `1s`; `0` does not watch; a negative duration exits 2). |
| `-bundled <index.json>` | The index of the registry of bundled packages (default: `bundled/index.json` beside the program, when it exists). |
| `-listen <address>` | Serve on this IP address and port, such as `127.0.0.1:7600` or `0.0.0.0:7600`, for this run instead of the config's `listen`; the config file is not changed (the `listen` setting, or Settings in the panel, changes it for good). On a first start the new config is written with it. Not with `-port` or `-listen-fd`. |
| `-port <n>` | Serve on this port, at the config's address, for this run instead of the config's port (`0`: a free port); the config file is not changed, and a first start writes the new config with it. Not with `-listen` or `-listen-fd`. |
| `-listen-fd <n>` | Serve on the listening TCP socket inherited at this file descriptor instead of binding `listen`; for a program that starts core and keeps the socket (must be non-negative). |
| `-own-listen-fd` | With `-listen-fd`: the socket is core's own, handed over by the core this one replaces on [`pluxy update`](#pluxy-update), so core can still move to a new port at once and restart itself with `pluxy restart`, as when it opens the socket itself. Core adds it when it restarts into a new version; a program that keeps the socket leaves it out. |
| `-ext <source>` | Try a package for this run of core, as `pluxy ext try` does: once core listens, it installs the package as a trial and enables it, without asking, since typing the flag is the consent. `<source>` is any source `pluxy ext install` takes; after a registry URL, put the package's ID after a space, as in `-ext 'https://example.com/index.json acme/themes'`. May be repeated. A package that fails to install is logged, and core keeps running. |
| `-version` | Print the build's version, commit and build date, then exit (`pluxy version` does the same). |
| `-json` | With `-version`: print `{"version":"...","commit":"...","built":"..."}` on standard output and exit 0 (using `--json` without `-version` exits 2). |

### `pluxy init`

Writes a first config without starting core: listening on `127.0.0.1`, with a new client key and a
new management key, of which the file holds only a bcrypt hash. When standard output is a terminal it
shows the management key once; otherwise it shows no key and names
`pluxy key rotate-management --show-key`, which makes a new one and shows it once. It never replaces a
file and refuses a `.yaml` path.

With `--json` it prints one JSON object on standard output and nothing on standard error, and never
a management key or its hash, also on a terminal:

| Field | What it holds |
| --- | --- |
| `config` | The config file written. |
| `listen` | The address core listens on. |
| `home` | `true` when the file is pluxy's home config (no `-config`). |
| `app_config` | Only when `home` is `true` and the desktop app keeps a pluxy of its own: its config file, which shares no keys or accounts with this one. |
| `management_key_command` | The command that makes a management key and shows it once. |

Errors go to standard error as `{"error":{"code","message"}}`, with the exit codes of the table above.

| Flag | What it does |
| --- | --- |
| `-config <file>` | Where to write the config (default: `config.json` in pluxy's home). |
| `-port <n>` | The port core listens on (default: `7589`, or the next free port when 7589 is taken; `0`: a free port). |
| `-json` | Print the file written, its listen address and whether it is pluxy's home config as one JSON object on standard output, never a key; errors go to standard error as `{"error":{"code","message"}}`. |

### `pluxy version`

Prints `pluxy <version> (<commit>, <date>)` and exits. A build from a git checkout that no release
stamped, such as `go build ./cmd/pluxy` or `make build`, reports Go's version for the commit, such as
`v0.0.0-20261220043126-f4c4e4fd379e`, with `+dirty` added when the tree had changes, and the commit
and its time. A build made without the version recorded, such as one from a folder with no git
history, prints `pluxy dev (no commit or build date recorded)`. With `--json`, prints
`{"version":"...","commit":"...","built":"..."}` and exits 0. `pluxy -version` (with `--json` too)
does the same.

### `pluxy completion <shell>`

Prints the script that completes `pluxy` commands and flags in `bash`, `zsh`, `fish` or
`powershell`; put it where the shell loads completions, such as
`pluxy completion bash > /etc/bash_completion.d/pluxy`. The script asks `pluxy` for the words that fit
the line so far, so it follows the program. It also completes command names after `pluxy help`.
For example, type `pluxy help account li` and press Tab to get `pluxy help account list`.
Any other shell exits 2.

### `pluxy mcp`

Serves pluxy's tools to a coding agent over MCP (the Model Context Protocol), on standard input and
output, so an agent can ask pluxy itself how much quota is left, why a request failed or which model
to use. A coding tool starts it as an MCP server and stops it when the tool exits, by closing its
input; nothing else runs it, and core does not change. Each tool calls the management routes of the
matching `pluxy` command against the core it finds as every client command does, so on core's computer it needs no key: it uses core's
local key, and the tool's config holds only the command. `--url` points it at a core on another
computer, with the management key in `$PLUXY_MANAGEMENT_KEY`; `--config` and `--key` are as for
[every client command](#flags-every-client-command-takes).

| Tool | What it answers |
| --- | --- |
| `status` | Whether anything needs the person (accounts signed out, broken, cooling or out of quota, with why, until when and the fix), and the quota left per provider and when it resets, as `pluxy glance` and `pluxy account list` |
| `quota` | Each account's plan, health and limits, with share left and reset time; `provider` narrows it to one provider |
| `refresh_quota` | Reads one account's quota from its provider now, as `pluxy account quota <id>`; it sends no model request. Over `/mcp` it reuses a reading less than a minute old |
| `models` | The models clients can ask for, with their provider and accounts; `provider` narrows it |
| `route` | The accounts a request for a model would try now, in order, and why each other account that offers it is left out, as `pluxy route`; a model no account offers is an answer with `served` `false`, not an error. For the calling session (below), or the one `session` names, it is `pluxy route --session`: the account the session is pinned or bound to comes first |
| `recent_requests` | The newest requests, newest first (`limit`, at most 50), only failed ones with `failed` `true`, and only recent ones with `since` (such as `24h`), each with its trace ID, status, error code and, for a failed one, `error` (the message the client was sent) and `retry_at` (when it was told to try again) |
| `request_detail` | One request's log by its trace ID, as `pluxy log request`, without the request bodies (the prompts) unless `include_bodies` is `true`. Over `/mcp` it also leaves out the replies' bodies, the client's address and its headers, and has no `include_bodies` |
| `clients` | The coding tools on core's computer, whether each is connected, and the model it starts with. Not over `/mcp` |
| `set_client_model` | Connects a coding tool, or changes the model it starts with, as `pluxy tool connect <tool> --model <model>` |
| `pin_session` | Pins the calling session (below), or the one `session` names, to the account `account` names, as [`pluxy session pin`](#pluxy-session-pin-session-account), and says how to unpin it |
| `unpin_session` | Unpins the calling session, or the one `session` names, as [`pluxy session unpin`](#pluxy-session-unpin-session); `was_pinned` says whether it was pinned |

The calling session is the session ID the coding tool sends pluxy on its model requests, which the
tool gives its MCP server: Codex sends it on each tool call (`_meta.sessionId`, the `Session-Id`
header of its requests), OpenCode too (`_meta["ai.opencode/sessionID"]`, its `X-Session-Id`), and
Claude Code starts the server with `CLAUDE_CODE_SESSION_ID` (its `X-Claude-Code-Session-Id`), which
`pluxy mcp` reads only when the client that started it says it is Claude Code. An OpenCode subagent's
or fork's requests carry the ID of the session it came from while its tool calls carry its own, so a
pin made inside one covers none of its requests; pin the session it came from, which covers them. The
Claude Code variable stays as it was when the server started: after `/clear`, Claude Code's requests
are a new session while the server still holds the old ID, so `pin_session` says to pin the new
conversation by calling it again after `/clear` with `session` set to the value of
`$CLAUDE_CODE_SESSION_ID` in Claude Code's shell, which follows it. A tool that gives neither (Pi,
Gemini CLI, Kilo CLI) needs `session`; without it `pin_session` and `unpin_session` say so.

Every tool but `set_client_model`, `pin_session` and `unpin_session` only reads, and says so in its MCP annotations. A tool's answer is
compact JSON, given both as text and as structured content; times are RFC 3339 in UTC, and
`resets_in` is the time left when the tool answered. A command that fails is a tool error whose text
is the command's error message. `pluxy mcp` speaks protocol revision `2026-07-28` and the revisions
before it that start with `initialize` (`2025-11-25`, `2025-06-18`, `2025-03-26`, `2024-11-05`), so
older clients work too.

[`pluxy tool connect`](#pluxy-tool-connect-tool) adds it to Claude Code, Codex, OpenCode, Pi,
Gemini CLI and Kilo CLI by itself, as the server `pluxy`, with every tool that only reads allowed to run
without asking (Pi has no setting to ask, so it runs every tool);
[`pluxy tool agent-tools`](#pluxy-tool-agent-tools-tool-onoff) turns that off and on again. To add
it by hand, or to another tool:

```bash
claude mcp add pluxy -- pluxy mcp
codex mcp add pluxy -- pluxy mcp
```

Other tools take the same command, `pluxy mcp`, as a stdio server in their MCP settings. An argument
other than its flags exits 2; `pluxy mcp -h` prints its flags.

#### An agent on another computer

An agent on another computer, or in a sandbox that cannot run `pluxy`, reaches the same tools over
HTTP at core's `/mcp`, with an agent key that [`pluxy key agent add`](#pluxy-key-agent-add) makes and
prints. That key reaches the tools about accounts and requests that only read and nothing else: not
`set_client_model`, not `clients`, not `pin_session` or `unpin_session` (pin a session there with
[`pluxy session pin`](#pluxy-session-pin-session-account) on core's computer), not the request or reply bodies, the client addresses or the
headers of the request log (`request_detail` takes no `include_bodies` there), and no other route of
core; it works whatever `management_allow_remote` says ([management-api.md](management-api.md#agent-tools-over-http)).
The address is core's as the agent's computer reaches it, such as `http://192.168.1.20:7589/mcp`;
a new core listens on `127.0.0.1` only, and [`pluxy network`](#pluxy-network) says what to change so
other computers reach it. Give the agent the address and the key:

```bash
claude mcp add --transport http pluxy http://192.168.1.20:7589/mcp --header "Authorization: Bearer <agent key>"
codex mcp add pluxy --url http://192.168.1.20:7589/mcp --bearer-token-env-var MCP_AGENT_KEY
```

Codex keeps that as `[mcp_servers.pluxy]` with `url` and `bearer_token_env_var = "MCP_AGENT_KEY"` in
its `config.toml`, and reads the key from that variable in the environment it starts in. T3 Code
takes the server in its `settings.json` (`~/.t3/userdata/settings.json`), with the key in an
environment variable too:

```json
{
  "mcpServers": {
    "pluxy": {
      "url": "http://192.168.1.20:7589/mcp",
      "headers": { "Authorization": "Bearer ${MCP_AGENT_KEY}" }
    }
  }
}
```

Other tools take the address as a streamable HTTP server with the header `Authorization: Bearer
<agent key>`.

| Flag | What it does |
| --- | --- |
| `--config <file>` | the config file to read core's address from, and the management key for a core on this computer (default: the config in pluxy's home) |
| `--key <value>` | the management key (default: `$PLUXY_MANAGEMENT_KEY`, else, for a core on this computer, core's local key) |
| `--url <value>` | core's address, such as `http://127.0.0.1:7589` (default: `$PLUXY_URL`, else from the config) |

### `pluxy help`

Starts with where to begin (`pluxy setup` on a terminal, `pluxy setup --yes --json` for scripts and
agents), then lists the commands and the folder that is pluxy's home, then a `From extensions` block with the
commands installed packages add (see [Extension commands](#extension-commands)): each one's name and
usage, then its summary and the title of its package. The block comes from core: pluxy asks the core
it finds as any command with no flags does (the desktop app's core included, with no notice), waits at most 3 seconds, and never prompts. When core
cannot be asked (no config, nothing listening, a wrong key, no answer in time) the block is one line
that says extension commands could not be listed and why, and the exit code is still 0. When core's
address is not on this computer (not `localhost`, a loopback IP or an IP address of one of this computer's network interfaces) the heading adds `(they run on the core at <address>)`. An
extension command that has the name of one of pluxy's own is marked `(hidden by pluxy's own; run: pluxy ext run <package> <name>)`.

`pluxy help <name>` lists the commands whose names start with that text, then the examples of the command
named exactly that, if there is one. When the name starts none, pluxy
asks core for an extension command of that name and prints its usage, its summary, its package (title and
ID) and, for a core on another computer, where it runs; a name that is nobody's exits 2.

`pluxy help --json` (or `pluxy help <name> --json`) prints pluxy's own commands, or those whose names
start with `<name>`, as one JSON object for scripts and agents. `global_flags` holds, once, the flags of
[every client command](#flags-every-client-command-takes) (`--json`, `--config`, `--url`, `--key`,
`--verbose`, `--fields`); `commands` has `serve`, `init`, `version`, `completion`, `mcp` and every client
command, each with `command`, `usage`, `summary`, `flags` (each flag's `name`, the `value` it takes,
its `default` and `usage`; only the flags of that command) and `examples` (`line` and `what`). A
command that does not take the global flags (`serve`, `init`, `version`, `mcp`, `service ...`,
`ext new`) has `"global_flags": false` and lists the flags it takes, `--json` and `--config` among them
where it has them. An older spelling of a command (`pluxy logs`, `pluxy requests`, `pluxy devices`, `pluxy client`, `pluxy quota-source`)
still works, and is not listed. It does not ask core, so extension commands are not in it; `pluxy ext
commands --json` lists those. A name that starts no command exits 2.

## Background service

pluxy can run as your own user's background service, with no administrator rights:

- **On Linux with systemd** it starts at boot, comes back 2 seconds after it stops, however often
  that happens, and keeps serving after you sign out. systemd runs `pluxy serve -config <file>` with
  the program that installed it.
- **On Windows** it starts when you sign in, comes back 2 seconds after it stops, and stops when you
  sign out. A sign-in task in Task Scheduler runs [`pluxy service run`](#pluxy-service-run) with the
  program that installed it, without a window. Starting at boot, before anyone signs in, would need
  an administrator, so pluxy does not offer it.
- **On macOS** it starts when you sign in, comes back 2 seconds after it stops, and stops when you
  sign out. A launch agent, `dev.pluxy.core`, runs [`pluxy service run`](#pluxy-service-run) with the
  program that installed it. As on Windows, starting at boot would need an administrator, so pluxy
  does not offer it.

These commands work on this computer's own pluxy, found through its config file, so they take only
`--config` and `--json`. With `--json` each prints the service's state as the object
`pluxy service status --json` prints.

### `pluxy service install`

Installs the service for the config file (`--config`, else the config in pluxy's home), writing a first config when there is none, and starts it. On Linux it writes the
systemd user unit `pluxy.service` in `~/.config/systemd/user/` (`$XDG_CONFIG_HOME/systemd/user/`
when that is set), with the `PATH` the command ran with, so the coding tools setup looks for are
found, less duplicate folders and temporary ones (under `/tmp`, `/var/tmp`, `/dev/shm`, `/run/user`,
`/var/folders` or the folder `TMPDIR` names). To start before anyone signs in it turns on lingering for your user
(`loginctl enable-linger`); when the system refuses, the service starts at sign-in instead, which
needs nothing more, and the command ends with an optional line naming the `sudo` command that turns
lingering on. On Windows it registers the sign-in task
`pluxy-<your user's SID>` for your user only, which runs whether or not the computer is on battery.
On macOS it writes the launch agent `~/Library/LaunchAgents/dev.pluxy.core.plist`, with the `PATH`
the command ran with (less the same folders), and loads it into your sign-in session (`launchctl bootstrap gui/<uid>`, or
`user/<uid>` when nobody is signed in at the screen, as over SSH); launchd's own messages about it go
to `logs/launchd.log` beside the config.
It waits until core answers at the config's `listen` address, or prints the service's last log
lines and exits 3.

It refuses with exit 1, changing nothing, a config whose `listen` port is `0` (a service needs a
port that stays the same), a port another program holds (such as `pluxy serve` in a terminal), and
a program run from Go's build cache. For a held port it asks the pluxy at the config's address which
program holds it, and says so: the desktop app's own pluxy (the app starts it and keeps its
port while it is open; the message points to the app's "Keep pluxy running when the app is closed"
setting, or to quitting the app first), `pluxy serve`, or, when nothing answers as that config's pluxy, that it
cannot tell. On Windows it also refuses a program or config path holding a
`"` or a `%`, which a sign-in task cannot carry. Run again for the same config, it rewrites the unit,
task or launch agent when the program (or, on Linux and macOS, `PATH`) changed and restarts the service; for another config
it exits 6, since one service runs one pluxy: `pluxy service remove` it first.

### `pluxy service status`

Whether the service is installed, running and answering: its address, process, when it starts,
config, program, unit file, sign-in task or launch agent, and where its logs are (`journalctl --user -u
pluxy.service` on Linux; on macOS and Windows `logs/service.log` beside the config, core's output with the
time of each line, cut to its last megabyte when it passes 8 MB). It exits 0 when core answers, 3 when the service is
installed but core does not answer (with its last log lines), and 5 when no service is installed.

| `--json` field | What it holds |
| --- | --- |
| `installed` | Whether the service (`pluxy.service`, the launch agent on macOS, or the sign-in task on Windows) is installed. |
| `unit` | The unit file's path, on macOS the launch agent's file, or on Windows the sign-in task's name. |
| `program`, `config` | The program the service runs and its config file. |
| `state`, `detail` | The service's state (`active`, `activating`, `inactive`, `failed`; `not-installed`) and its detail (`running`, `dead`, `auto-restart`; on macOS and Windows also `start` while core starts). On Linux both are systemd's. |
| `pid`, `since`, `restarts` | Core's process, when it started, and how many times it was started again after it stopped. |
| `enabled`, `starts_at_boot` | Whether it starts by itself, and whether that is at boot (lingering is on) rather than at sign-in. |
| `url`, `answering` | Core's address from the config, and whether `GET /healthz` answered there. |
| `logs` | Where its log is: the `journalctl` command on Linux, the file on macOS and Windows. |

### `pluxy service start`, `pluxy service stop`, `pluxy service restart`

Start, stop or restart the installed service; start and restart wait until core answers. Stopping
asks core to finish its requests and stop, and ends it after 30 seconds if it has not. A stopped
service starts again at the next boot or sign-in. With no service installed they exit 5.

### `pluxy service run`

What the service runs on macOS and Windows: it starts `pluxy serve -config <file>`, writes its output to
`logs/service.log` beside the config, and starts it again 2 seconds after it stops, until
`pluxy service stop` (or Ctrl-C, or signing out) stops it. Only one runs for a config; a second
exits 1. When it ends without stopping core, as when it is killed, core stops too, so none is left
holding the port: on Windows it ends with it; elsewhere it notices within a second and stops as on
Ctrl-C, finishing its requests. It works on Linux too, though there systemd does this job.

### `pluxy service remove`

Stops the service, disables it, deletes its unit file, task or launch agent (and, on Linux, the folders `~/.config/systemd/user` and `~/.config/systemd` when that leaves them empty) and turns lingering off again when `pluxy
service install` turned it on. The config, accounts, usage and logs stay ([`pluxy uninstall`](#pluxy-uninstall) takes them out too). With no service installed
it exits 0 and says so; with `--config` naming another config than the service's it exits 6 and
changes nothing.

## Updating

### `pluxy update`

Updates pluxy to the release GitHub marks latest, and restarts core into it. It works on the core it
reaches, as other commands do (`--url`, `--key`, `--config`), through [`POST /update`](management-api.md#updating-pluxy); when no core answers and no `--url` or `PLUXY_URL` names one, it updates the program it runs as, which the next start then runs.

pluxy updates itself only where it owns its files: a release that [`install.sh`](install.md) installed (an `install.json` beside the program), or a folder unpacked from a release archive (the program `pluxy` with `bundled/` beside it). Anywhere else it changes nothing, says why and exits 6: a source build (version `dev`), a program a package manager installed (Homebrew, Nix, Snap, Flatpak, Scoop, Chocolatey, WinGet, or one in a system folder such as `/usr/bin`; it names the command that updates it), the desktop app's own core (the app updates it), a core that runs on a socket another program handed it (`-listen-fd` without `-own-listen-fd`: that program updates it), and a core in a container (`/.dockerenv`, `/run/.containerenv`, or the variable `container` or `KUBERNETES_SERVICE_HOST` set: pull a newer image).

An update:

1. reads the newest release and stops, exit 0, when it is not newer than the one running;
2. downloads that release's `SHA256SUMS` and `SHA256SUMS.sig` and refuses, exit 6, unless the signature is by the release key that `install.sh` holds too and names `SHA256SUMS`, and the file lists this computer's archive (`pluxy-<version>-<os>-<arch>.tar.gz`) exactly once;
3. downloads the archive into a folder beside the program, refuses it unless its SHA-256 is the signed one, unpacks it (only plain files and folders inside the archive's own folder), and checks that its `pluxy --version` names the version it was asked for;
4. puts the new files in place, the program last, and moves the files it replaced into `previous/` in the install folder, in place of an older `previous/`. For an `install.sh` install it rewrites `install.json` with the new version and `previous`, so [`pluxy uninstall`](#pluxy-uninstall) removes it too. It never replaces a file it did not put there. An update cut off half way (a crash, a full disk) is finished or undone when core next starts, or by the next `pluxy update`. Two updates of the same install never run at once: the second exits 6. Any refusal before this step changes no file;
5. restarts core. Core waits until no client request runs, for up to 2 minutes, then stops taking new connections (they wait, they are not refused), gives the requests that still run up to 30 seconds, stops its extensions and starts the new version in the same process, on the same socket. A core that runs as a background service stays the same service process. `pluxy stop` during that wait stops core, and its next start runs the new version. When the new version does not start, core puts the earlier files back and starts the earlier version, and `pluxy update` says so and exits 6. The update stays pending until the new version has run and answered for a minute. When it stops before that (it exits or crashes; a stop that was asked for does not count), its next start, by the background service or by hand, puts the earlier files back and starts the earlier version instead; the log, `pluxy status`, `pluxy update --check` and the panel's Updates page then say pluxy went back by itself and why, and a `pluxy update` still waiting says so and exits 6. On Windows, core run by the background service stops and the service starts the new version; a core started any other way keeps running the old version until it is stopped and started again (`pluxy restart` does not do it: it restarts the program that runs now). Until then `pluxy update` says `Installed pluxy <version>.` and how to run it, `pluxy update --check` says which version is installed while the old one still runs, and `pluxy restart` says it restarts as the old version.

The config, sign-ins, usage, logs and installed extensions are not touched. Packages installed from pluxy's bundled registry take the new version's files at core's next start, as [extensions.md](extensions.md#packages-that-come-with-pluxy) says.

While it works, `pluxy update` says which versions it updates from and to, and it waits until core answers as the new version, then says so. When core does not come back as the new version within 3.5 minutes it exits 7.

| Flag | What it does |
| --- | --- |
| `--check` | only says whether a newer pluxy is out, and whether this pluxy updates itself (and why not); installs nothing |
| `--rollback` | puts back the files in `previous/` (the version the last update replaced), keeping the current ones in `previous/` in their place, and restarts core; exits 6 when no earlier version is kept. With no core running, the program in `previous/` does it too (`previous/pluxy update --rollback`), for when the current version does not run at all |

With `--json`, `--check` prints the object [`GET /update`](management-api.md#updating-pluxy) returns, and an update or rollback prints it once core runs the new version. With no core running, it prints `{"action", "from", "to", "at"}` for what it installed.

## Uninstalling

### `pluxy uninstall`

Takes pluxy off this computer, the pluxy of one config file (`--config`, else the config in pluxy's home). It works on this computer's own pluxy, so it takes no `--url` or `--key` and ignores `PLUXY_URL` and `PLUXY_MANAGEMENT_KEY`. It lists what it will do, asks `Uninstall pluxy? [y/N]`, then does these in order:

1. **Stops sharing core and puts back the coding tools.** Each network method that shares core stops sharing it, as [`pluxy network unshare`](#pluxy-network-unshare-method) does, and uninstall prints `Stopped sharing core through <method>`; a Tailscale route that served core before `pluxy network share` stays, and uninstall lists it as kept. While pluxy is not running, uninstall stops the share itself, without starting pluxy. When a share cannot be stopped (Tailscale does not answer, or `PLUXY_TAILSCALE` names a program that is not there), uninstall removes nothing more, names the method, the reason, the address where it still serves core and the command that removes it by hand (for Tailscale, such as `tailscale serve --https=443 --set-path=/ off`), and exits 1. Then every tool pluxy connected gets its settings back as they were, by [`pluxy tool disconnect`](#pluxy-tool-disconnect-tool), and the client key pluxy made for it is removed. When a tool is connected and pluxy is not running, uninstall starts pluxy in the background for this and stops it again. When pluxy cannot be started for that or a tool cannot be put back, uninstall removes nothing more, names the tool and the reason, and exits 1: do what the message says, then run it again.
2. **Removes the extensions**, each with its settings and data, as `pluxy ext remove` does. Accounts stay until step 4.
3. **Stops pluxy.** When the background service is for this config, it is removed, as [`pluxy service remove`](#pluxy-service-remove) does, which stops it. Otherwise core is asked to stop, as [`pluxy stop`](#pluxy-stop) does. A background service for another config stays and is listed.
4. **Deletes pluxy's data**: the config file, and the folders `credentials`, `packages`, `state`, `usage` and `logs` beside it, then the folder itself when nothing else is in it. A `credentials_dir` or `packages.dir` that the config puts outside that folder stays and is listed, and so does any other file in the folder. Nothing is deleted when step 3 failed, or when the config cannot be read. Then, unless step 3 failed, it removes the folders named `pluxy-ext-<number>` in the temporary folder, and in `/tmp` (`%PUBLIC%` on Windows) when that is another folder, whose extension no longer runs (their socket is gone or refuses, and they are over a minute old): a core that was killed instead of stopped leaves them there, while a core that stops removes its own. It prints one line for each of those folders that it removed some from, naming the folder.
5. **Removes the program `install.sh` placed.** When the `pluxy` program that runs has an `install.json` beside it that names it ([install.md](install.md)), uninstall removes the link in the bin folder, the files `install.json` lists and the folder when nothing else is in it. A link that does not point to that program, a file not listed and an `install.json` that is not for this program stay, listed. Nothing is removed when an earlier step failed, so a second run finishes the job. A program that was not placed by `install.sh` (one built from source, or the app's own core) stays. In a folder unpacked from a release archive (the program with `bundled/` beside it), uninstall removes `previous/`, the earlier version [`pluxy update`](#pluxy-update) kept there, and names the folder, which stays for you to delete.

On a terminal it asks a second time before step 4: `Delete pluxy's config and sign-ins in <folder> too? They cannot be brought back. [y/N]`; `n` keeps them, as `--keep-data` does. Without a terminal it asks nothing and exits 2 unless `--yes` is given.

| Flag | What it does |
| --- | --- |
| `--yes` | ask nothing: do all five steps, the config and sign-ins included unless `--keep-data` is also given |
| `--keep-data` | skip step 4: the config, sign-ins, usage and logs stay, so a later install finds them |

It prints each thing it did as it does it, then a `Kept <what>: <why>` line for each thing it left, and a `Could not remove <what>: <error>` line on standard error for each thing it could not remove. It exits 0 when everything it set out to do is done, and 1 when a step failed. When no config, no service for it and no program `install.sh` placed exist, it says so and exits 0. With `--json` it prints one object when it ends: `config`, `done` (the lines it printed), `kept` and `failed` (each with `what` and `why`, or `error`) and `program`, the path of the program, only when it stays.

A `pluxy` program that `install.sh` did not place is not removed: uninstall names it last, as it does the desktop app and the core the app runs, which it never removes.

## Status and control

### `pluxy glance`

What needs you and the quota left, from `GET /glance`: how many accounts need attention, then for each
provider that has quota readings its pooled limits (the share left and when it resets). A device
that asks to link to this pluxy is named with its match phrase and the command that approves it.
With `--json` it prints core's reply.

### `pluxy pieces <slot>`

Pieces that enabled extensions contribute to a UI slot, and the registry's suggested packages for it,
from [`GET /pieces`](management-api.md#pieces). `<slot>` is one of `home.card`, `account.detail`,
`usage.chart`, `request.detail`, `extension.detail`, `tools.connection`, `tray` or `routing.strategy`.
With `--json` it prints core's reply unchanged.

| Flag | What it does |
| --- | --- |
| `--account <id>` | the account ID for the `account.detail` slot |
| `--package <id>` | only pieces from this package (`publisher/name`) |
| `--request <trace>` | the request trace ID for the `request.detail` slot |

### `pluxy status`

Core's state: config versions, any warnings from the active config (printed as `warning:` lines after the config revision), extensions (each one's state, its program's process ID while it runs, `-` otherwise, and how often core has restarted it), build (and, on a line of its own, this `pluxy`'s version when it is not core's), and each package rule with how often it ran,
matched, refused a request and ran past its package's time budget, and whether core has paused the
package's rules after repeated overruns. Each program hook follows: its phase and mode, how often it
was called, refused, ran past its budget, found no free connection in time, failed and, for a reply
tap, dropped events, its p50 and p99 time, and whether its breaker is open.
Then each routing strategy and virtual model packages add: whether it is in use, how often it was
asked, decided, fell back to core's own routing, ran past its budget, found no free connection in
time and failed, how often core did not ask it while its breaker was open (those requests fell back
too), its p50 and p99 time, whether its breaker is open, and its last failure. When
`routing.strategy` names a package's strategy that no package that is turned on offers, it says so
and which built-in strategy routes meanwhile. The line `answers at <address>` says where core answers now; when the config holds another address that waits for a restart, it adds `<address> is saved for the next restart` (and, when core can restart itself, that running `pluxy restart` applies it).
The devices asking to link to this pluxy are listed too, each with its match phrase and the command
that approves it.

### `pluxy reload`

Reload the config file now.

### `pluxy restart`

Restart core in place, in the same process, to apply an address or TLS change that waits for a restart ([`POST /restart`](management-api.md#core)). Core reads its config file again and answers at the address that file holds; a `-port` or `-listen` given to `pluxy serve` does not carry over. When the address and TLS stay the same, core waits as [`pluxy update`](#pluxy-update) does: until no client request runs, for up to 2 minutes, then it stops taking new connections (they wait, they are not refused) and gives the requests that still run up to 30 seconds. `pluxy stop` during that wait stops core. When the address or TLS changes, core restarts at once and gives the requests that run 10 seconds. The command prints the address core will answer at, and when that address is a change, that `pluxy tool connect --all` points the tools connected with it at the new address; it returns once core answers again, and exits 7 when core does not. With `--url` it does not wait for a core that leaves that URL. The restart runs the program that runs now: when `pluxy update` has installed another version that core does not run yet (on Windows without the background service), it says so and how to run that version. Core refuses with 409 when another program owns its listening socket (`-listen-fd`, as the desktop app does: restart it there), and with 422 when the config file or its TLS does not load or the saved address cannot be opened; core then keeps running as it is.

### `pluxy stop`

Stops pluxy on this computer. When the background service is for this config and running, it stops the service as [`pluxy service stop`](#pluxy-service-start-pluxy-service-stop-pluxy-service-restart) does, and it starts again at the next boot or sign-in. Otherwise it asks core to finish its requests and stop ([`POST /stop`](management-api.md#core)) and waits up to 30 seconds for it to stop answering; a core started by `pluxy setup --start process` or `pluxy serve` stays stopped until it is started again. Core takes the request only from this computer: from another it answers 403 `local_only`.

### `pluxy request list`

The requests core is serving now, oldest first. `pluxy requests` does the same.

### `pluxy events`

Follows core's [events](management-api.md#events) until you press Ctrl-C, which ends it with exit 130.
When core ends the stream (because it stopped, for one) the command says so and exits 1. Without
`--json` it prints one line per event: the local time, the event's type and what happened. For
`package.changed` that is the package, its version and the states it went from and to, such as
`acme/sunset 1.0.0  not_installed → active`, with the error after the new state when it failed.
The other types print one line too: `request.started` the model, the client key's label (its ID when it has none, `-` for no key), the endpoint and the trace ID; `request.finished` the model (and the model that served it when it differs), the account, the status or error code, the latency, the time to first token, the input and output tokens and the cost (as `pluxy usage events` shows it); `account.changed` the account and the states it went from and to, with `until` and the reason when there are any; `quota.updated` the account and each limit's share left and reset time; `config.changed` the revision and the sections that changed; `notification` the package's title (its ID when it has none), the tone, and the title with the body after a colon; `client.changed` the tool, its state, whether pluxy connected it and whether its agent tools are on, such as `claude-code  configured, connected by pluxy, agent tools on`; `core.started` the version, why and the revision. A type this command does not know prints its data as compact JSON. `--type` takes any text, because packages publish their own `ext.<package>.<event>` types: a type core does not publish matches nothing, so the command waits and prints no event. Once core has set the stream up, a line on standard
error says it is listening; an event that comes after dropped ones adds a line there saying how many
were lost. With `--json` it prints each event as it came from core, one JSON object per line, with no
`ready` event and no line on standard error.

| Flag | What it does |
| --- | --- |
| `--package <id>` | only events about this package (`publisher/name`) |
| `--type <type>` | only events of this type, such as `package.changed` (repeat the flag or separate types with commas; default: every type) |

### `pluxy notifications`

The last notifications packages raised ([management-api.md](management-api.md#notifications)),
newest first. Each is a line with the local time, the package's title (its ID when it has none), the
tone and the title, then the body on the lines after it when there is one, with a blank line between
notifications. `no notifications` when there are none. With `--json` it prints core's reply.

### `pluxy request cancel <trace>`

Cancel a request core is serving, by its trace ID.

### `pluxy config show`

The config file, with its secrets replaced by placeholders.

### `pluxy config history`

The last 50 versions of the config file that core ran, and the last 50 versions of signed-in
accounts' settings and of the appearance, newest first: `ID` (the revision number the
panel shows too; an account's or the appearance's has ten digits, from 1000000001), `WHAT` (`config file`, `account <id>` or `appearance`), `WHEN`, `BY` (who changed it, in the panel's words: "pluxy command", "panel",
"app", "another program", "file edited by hand", "file read at start", or "pluxy" itself), `CHANGED`
(the top-level keys, or the account or appearance settings) and `WHY` (what changed, such as `changed routing.strategy, usage.keep_days`). `*` marks the version in use, of the config file, of each account and of the appearance. Core keeps a
version once it runs it, from any of those, so a change made in the panel can be put back from here: a
`pluxy account set` or `pluxy appearance set` too. An account's versions never hold its sign-in,
keys or any other secret ([management-api.md](management-api.md#changing-the-config)).
`--json` prints [`GET /config/history`](management-api.md#changing-the-config).

### `pluxy config history show <id>`

What a kept version held, with its secrets replaced by placeholders and without the client, quota and
agent keys and the management key; an account's or the appearance's settings as JSON. A number that is not a version of the list exits 5 (not found), and one that is not a
number exits 2.

### `pluxy config restore <id>`

Put a kept version back, as a new change. The client keys, their labels, the quota and agent keys and
the management key stay as they are now: a restore never lets a removed key back in, and never changes the key you use. It
says when the file already is that version and changes nothing. Core refusing the file now is exit 6.
`--if-match` works as for `pluxy settings set`.

An account's version puts back its settings (priority, label, models, headers and the rest) and never
its sign-in or keys: they, and every secret header, setting or proxy password, stay as they are now,
and the lines under the result say what stayed. An account removed since or now set in the config file,
or a change that would move an account holding a key, a sign-in, or a secret header or setting to
another address, is exit 6 with the reason (and how to move it instead), and nothing changes. An
appearance version puts back the theme and the look. For an account's or the appearance's version,
`--if-match` names the `now_hash` that `pluxy config history show <id> --json` prints.

### `pluxy config validate <file>`

Check a config file as a reload would, without saving it; `-` reads standard input. It prints `valid`
(and core's notices) and exits 0, or the mistake and exits 1. `--json` prints core's reply.

### `pluxy config apply <file>`

Replace core's config file with `<file>` (`-` reads standard input) and reload it, through
[`PUT /config`](management-api.md#changing-the-config). It prints the new config hash, or exits 6
when core refuses the file or `--if-match` does not match the current config's hash. `--json` prints
core's reply.

| Flag | What it does |
| --- | --- |
| `--if-match <hash>` | change the config only while its version is this hash (see [the flags above](#flags-every-client-command-takes)) |

### `pluxy settings list [group]`

Every setting, by its key in `config.json`, in a table of `NAME`, `VALUE`, `DEFAULT`, `TYPE` (with
its unit, such as `integer, ms`, or the words a text setting takes) and `ABOUT` (one plain line; a
setting used only after a restart says so). A group, such as `routing` or `logs`, shows only its
settings. The names are the ones `pluxy settings get` and `pluxy settings set` take, and the panel
shows under each setting. `extensions.<id>.model_alias` and `extensions.<id>.excluded_models` get a
row per extension that sets them. On a device whose home manages a setting (the `routing` group and
the model names), its `ABOUT` starts with `Managed on your home <name>.`
([link.md](link.md#settings-a-home-manages)). With `--json` it prints `{"settings": [...], "hash": "..."}`: each
setting as [`GET /settings/schema`](management-api.md#settings) describes it, with its `value`, and the
config's `hash` for `--if-match`. A group that holds no setting exits 2 and names the close ones.

### `pluxy settings get <name>...`

The value of each setting named: one setting prints its value alone (text as it is, a list or an
object as JSON), several print a table of names and values. With `--json` it prints an object of
names and values. A name that is not a setting exits 2 and names the settings with close names, or
the new name of one that was renamed, such as `there is no setting
"observability.logs.logging-to-file": it is now logs.to_file`.

### `pluxy settings set <name=value>...`

Change settings by the names `pluxy settings list` prints, such as `logs.to_file=true` or
`routing.max_wait_ms=30000`, in the units it shows. A value is read by the setting's type: text as
it is (`drop_policy=reject`), a list as a JSON list or as items separated by commas
(`trusted_proxies=127.0.0.1,10.0.0.0/8`; nothing after the `=` empties it), anything else as JSON
(`true`, `3`, `{...}`). `null` puts a setting back to its default. All change or none. Give at least
one pair; a word without `=` exits 2. A name given twice, or also as the start of another
(`routing=1` with `routing.strategy=x`), exits 2 and sends nothing. It prints each setting named
with its new value. Core's refusal of a name or value is exit 2, with the close names when the name
is not a setting, and of a setting a CLIProxyAPI `config.yaml` has no place for (409 `conflict`)
exit 6, as is a setting a device's home manages, with a message that names the home. Core answers the change as [`PATCH /settings`](management-api.md#settings) does.

After a change of `listen`, standard error carries notes on what the new address leaves behind: that the address applied at once or waits for a restart (`pluxy restart` applies it), the coding tools that are not set up for it (`pluxy tool connect --all` updates them, T3 Code on this computer included), and that programs pluxy cannot update itself, such as T3 Code on another computer, need the new address.

## Setup and coding tools

### `pluxy setup`

Sets pluxy up on this computer, the same steps the panel and the desktop app take: start pluxy, see what is here, switch from CLIProxyAPI, install the kinds of AI account you use, sign in, and connect your coding tools. It runs three ways:

- **On a terminal** (standard input, output and error all terminals, no `--yes` or `--json`), it walks the steps one at a time and asks at each, as below.
- **With `--yes`**, it asks nothing, takes each step's usual answer and says what is left: see [Setting up without a person](#setting-up-without-a-person). This is the way for scripts and coding agents.
- **Otherwise** (no terminal, or `--json` without `--yes`), it only shows what core found and the suggested picks, as below, and changes nothing.

**Starting pluxy.** When no pluxy is running on this computer (no config yet, a config whose core has never started, or nothing answering at its address), the walk says so and asks `Where should pluxy run?`, with three answers (`Answer [1/2/3, Enter for 1]`):

1. **On this computer**: starts pluxy here, as below, and walks the steps.
2. **On another computer**: says how this command reaches a pluxy on another computer (`--url` and `--key`, or `PLUXY_URL` and `PLUXY_MANAGEMENT_KEY`, given to each command, as pluxy keeps no saved connection), sets nothing up here and exits 0.
3. **On this computer, as a device of my home**: starts pluxy here, as below, then **Link to your home**: looks for homes as [`pluxy link`](#pluxy-link-home) without an address does, asks which one to link to (or for the home's address, when it finds none or none takes link requests; Enter looks again), shows the match phrase to approve on the home with `pluxy device approve`, and waits for the answer. A link that fails or is declined says why and asks again, except where this pluxy cannot be a device (it is a home, it is linked or waiting for a home already, or the address given is this pluxy: a `409 conflict`): setup then says why, that `pluxy link status` shows this pluxy's link and that a home cannot also be a device, and exits 6. Then it goes on to **Tools** and **Done** only (`1/2 Tools`, `2/2 Done`): the home lends its accounts and the providers they need ([link.md](link.md#accounts-a-home-lends)).

`--yes` starts pluxy here without asking, as the first answer does. It writes a first config when there is none, as [`pluxy init`](#pluxy-init) does, then starts core in the background one of two ways, chosen by `--start`:

- `service` (the default where a systemd user service manager runs, on macOS and on Windows): installs and starts pluxy's [background service](#background-service), which starts at boot (on macOS and Windows, when you sign in) and again if it stops.
- `process` (the default anywhere else, such as a container): starts `pluxy serve` as a background process of its own, with its output in `logs/background.log` beside the config. It runs until the computer restarts or [`pluxy stop`](#pluxy-stop) stops it; `pluxy serve` starts it again.

`--start no` starts nothing. Setup never starts a core when `--url` or `PLUXY_URL` names one, and waits up to 30 seconds for the new core to answer. Without a terminal and without `--yes`, a missing core stops `pluxy setup` with exit 5 and names `pluxy setup --yes`.

**The walk on a terminal** goes through **Found** (what core found, in plain lines), **Switch** (only when a CLIProxyAPI setup is found), **Install**, **Accounts**, **Tools** and **Done**. Each header counts the steps that apply (`1/5 Found`, `2/5 Install`, ..., or `1/6 Found` with Switch). While core is still scanning it says `Looking at this computer…` and waits up to ten seconds.

- **Switch** explains what switching does and asks `Switch to pluxy now? [y/N/c/s]`. `y` runs [`pluxy switch cpa`](#pluxy-switch-cpa-configyaml) on the found setup: its plan, its own confirmation, then the switch. `c` only copies its accounts, keys and settings into pluxy, as [`pluxy import cpa`](#pluxy-import-cpa-configyaml) does, and leaves CLIProxyAPI running. `N` or Enter moves on; `s` records the skip.
- **Install** numbers the picks, ticks the suggested ones and asks `Install <names>? [Y/n/s, or numbers to change the ticks]`; numbers tick and untick, and the list is shown again. `Y` installs as `pluxy setup apply` does, except that each unverified pick shows its facts and its digest and asks `Install it? [y/N]` of its own (`--unverified` and `--sha256` still decide about unverified packages). With nothing ticked, Enter moves on.
- **Accounts** asks `Sign in to <provider> now? [Y/n/s]` for each installed provider with no account that can take requests, and runs [`pluxy account add`](#pluxy-account-add-provider) for it (asking which sign-in method first when the provider has several). After each account it says how the pool stands: with two accounts pluxy shares the work between them, with one it asks `Add another <provider> account? [y/N]`.
- **Tools** asks `Connect <tool>? ... [Y/n/s]` for each installed coding tool that is not set up and that core can connect, and runs [`pluxy tool connect`](#pluxy-tool-connect-tool); for a tool core cannot connect it names `pluxy tool show <tool>`. When no account can take requests yet, it says so before asking.
- **Done** prints a summary (the pools, the tools that use pluxy, the steps not done), asks the update-check question below when it has not been answered, and asks `Finish setup? [Y/n]`; `Y` ends first-run setup as `pluxy setup done` does, then says what comes next: adding a working account when there is none, starting connected tools again so they read their new settings, and `pluxy tool test <tool>` to send one short message through pluxy as that tool would.

`s` at a question records the skip for that whole step (`pluxy setup skip`); any other answer that moves on records nothing. Running `pluxy setup` again skips the steps that are done (Switch: the setup was switched or brought across; Install: a provider is installed and running; Accounts: an account of a running provider is not turned off and does not need signing in again; Tools: an installed tool is set up) or skipped, and says so. When a step fails, the walk prints the error and goes on to the next step; a failed sign-in asks again for the same provider. Ctrl-C at a question stops the walk with exit 130 and the end of standard input with exit 1, and a core that cannot be reached or refuses the management key stops it with that error's exit code; running it again carries on where it stopped.

Without terminals and without `--yes`, `pluxy setup` prints what core found and the picks; on a terminal with `--json` it prints core's [`GET /setup`](management-api.md) reply.

| Flag | What it does |
| --- | --- |
| `--yes` | ask nothing and take each step's usual answer: start pluxy when it is not running, install the suggested picks, connect the coding tools found once an account works, and finish setup when nothing is left. A sign-in needs you, so it stops there (exit 7) and names the `pluxy account add` command for each kind of account, which opens a sign-in page or reads an API key; run it, then `pluxy setup --yes` again |
| `--start <how>` | how to start pluxy when it is not running on this computer: `service`, `process` or `no` (default: `service` where systemd runs, on macOS and on Windows, else `process`) |
| `--cpa <what>` | with `--yes`, what to do with a CLIProxyAPI setup found on this computer: `switch` (bring it across, stop it and answer at its address), `copy` (bring its accounts, keys and settings across only) or `skip` (stop suggesting it); default: leave it |
| `--pick <id>` | with `--yes`, install this pick instead of the suggested ones, such as `pluxy/claude`, or `pluxy/openai-compatible` for any service you reach with a base URL and an API key (may be repeated) |
| `--tool <id>` | with `--yes`, connect only this coding tool, such as `claude-code`, or `none` to connect none (may be repeated; default: every one found) |
| `--update-check` | with `--yes`, check for updates once a day and turn off any extension withdrawn for safety (`--update-check=false` turns it off) |
| `--unverified` | install picks that are unverified without asking on a terminal (a pick is unverified when no key core trusts vouches for it, such as one from a build whose bundled packages do not match the digest it was built with) |
| `--sha256 <digest>` | agree to install the unverified package whose digest (sha256, in hex) core showed in its consent text or gate, for agents and scripts that run without a terminal (may be repeated) |
| `--json` | with `--yes`, print one JSON report at the end, as below; without `--yes`, print core's setup reply unchanged |

`--cpa`, `--pick`, `--tool` and `--update-check` without `--yes` exit 2.

After the picks, `pluxy setup` prints a `Pools:` table (PROVIDER, KIND, ACCOUNTS: how many) of the accounts in service. A provider pick the person passed over by installing another provider shows `no (passed over)` under SUGGESTED, and is not named in `Next:` or applied by `--yes`. In a first run with accounts, when one provider has only one account of a kind, an `Also:` line after `Next:` says how to add a second (`pluxy account add <provider>`): pluxy then shares the work between them and moves on when one runs out.

On a terminal, after the picks (in the walk: at Done, also after setup is finished), `pluxy setup` asks once `Check extensions for updates once a day? This also turns off any extension withdrawn for safety. [y/N]` when `packages.update_check` is off and setup has not recorded an answer. The answer is kept, so it is not asked again, and a yes turns on `packages.update_check`. It does not ask with `--yes` or `--json`.

#### Setting up without a person

`pluxy setup --yes` runs every step that needs no person, in the walk's order, and stops at what does:

1. **Start**: starts pluxy as above when none runs.
2. **Found**: waits up to ten seconds for core to finish looking at this computer.
3. **Switch**, when a CLIProxyAPI setup is found: does what `--cpa` says; without it, leaves the setup alone and lists `pluxy setup --yes --cpa switch` and `--cpa copy` as choices.
4. **Install**: installs the `--pick` picks, else the suggested ones not yet installed, as [`pluxy setup apply`](#pluxy-setup-apply) does. An unverified pick is installed only with `--sha256` or `--unverified`; otherwise the step fails and lists `pluxy setup --yes --sha256 <digest>`.
5. **Accounts**: a sign-in needs a person (a browser, a code or a key), so when no account works yet the step waits and lists `pluxy account add <provider>` for each installed provider, with `--input <name>=<name>` for each value its only sign-in method needs besides a secret, to fill in. [`pluxy account add`](#pluxy-account-add-provider) prints the address or code, or reads a key from standard input.
6. **Tools**: once an account works, connects every coding tool found that core can connect (or those `--tool` names), as [`pluxy tool connect`](#pluxy-tool-connect-tool) does. Before that it waits, so a tool is never pointed at a pluxy that cannot answer it.
7. **Done**: when no step waits or failed, ends first-run setup, as [`pluxy setup done`](#pluxy-setup-done) does.

Run it again after doing what it lists: steps that are done stay done. It exits 0 when setup is finished, 7 when a step waits for a person, and 1 when a step failed; a core that cannot be started or reached exits as the [exit codes](#exit-codes) say. Without `--json`, it prints one line a step (`Install: installed Claude (pluxy/claude)`, with `  next: <command>` lines under a step that waits) and what to do last. With `--json`, it prints one object on standard output when it ends:

| Field | What it holds |
| --- | --- |
| `core` | the core it set up: `url`, `config`; when setup started it, `how` (`service` or `process`), `pid`, `log` (for a process), `starts_at_boot`, and `why` (why it cannot start at boot) |
| `steps` | one object a step that ran: `step` (`found`, `switch`, `install`, `accounts`, `tools`, `done`), `state`, `text` (what happened, in words), `did` (the picks installed, tools connected or setup brought across), `next` (commands that move it on) and `error` (`code` and `message`, when it failed) |
| `finished` | whether first-run setup is finished |
| `next` | the commands to run next, in order: those of the steps that wait or failed, then `pluxy setup --yes`; when setup is finished, `pluxy tool test <tool>` for a connected tool |

A step's `state` is `done`, `skipped` (by a person, earlier or with `--cpa skip`), `open` (left as it is, and setup can finish without it), `waiting` (needs a person or a choice before setup can finish) or `failed`.

### `pluxy setup skip <step>`

Record that a first-run setup step is skipped, so `pluxy setup` and the panel do not ask about it again: `switch`, `install`, `accounts` or `tools`. Another word exits 2 and sends nothing. With `--json`, it prints core's reply, the whole setup, as [`POST /setup/skip`](management-api.md) does.

### `pluxy setup use-sign-in <from>`

Move a sign-in found on core's computer into pluxy and point its tool at pluxy, so only pluxy renews
it: `codex` (Codex's `~/.codex/auth.json`, which stays, so the tool keeps its earlier conversations).
`claude-code` is refused and exits 6: pluxy does not take Claude Code's sign-in, and on macOS, where
Claude Code keeps it in the Keychain, the message says to sign in with
[`pluxy account add pluxy/claude`](#pluxy-account-add-provider) instead. It
prints the account that now holds the sign-in, the tool it connected, and any step that failed and what to do; see
[`POST /setup/sign-ins/{from}/use`](management-api.md#use-a-sign-in-found-on-this-computer).
On a computer linked to a home a new account then goes to the home; `--only-here` keeps it here. An account
pluxy already had goes to the home only if it was going there before, and `--only-here` keeps it here too,
unless the home already has it (exit 6). A new account whose tool could not be connected stays here, also when
the command is run again; the command then says how to send it. One that was going to the home before still
goes when its tool could not be connected; the command says so, how to keep it here, and how to connect the tool
once the home has it. While a move of the account to the home is
pending, a newer sign-in is refused (exit 6), and the message says how to finish or cancel the move. When the tool
is signed in to another account while the command runs, pluxy keeps the first account, does not take the other or
change its sign-in file, and says to run the command again for the other one. When the tool is signed out or given an
API key while the command runs, or its sign-in file cannot be used any more, pluxy keeps the account and says to
connect the tool with `pluxy tool connect`.

### `pluxy setup scan`

Look for coding tools, sign-ins and existing setups again.

### `pluxy setup apply`

Install and enable setup picks.

| Flag | What it does |
| --- | --- |
| `--pick <value>` | package ID to install and enable (may be repeated) |
| `--yes` | apply suggested picks without asking when --pick is not given |
| `--unverified` | install picks that are unverified without asking on a terminal (a pick is unverified when no key core trusts vouches for it, such as one from a build whose bundled packages do not match the digest it was built with) |
| `--sha256 <digest>` | agree to install the unverified package whose digest (sha256, in hex) core showed in its consent text or gate, for agents and scripts that run without a terminal (may be repeated) |
| `--update-check` | check for updates once a day and turn off any extension withdrawn for safety (`--update-check=false` turns it off); with no `--pick`, only this is set |

Picks that come with pluxy install with no question. In a build without the bundled registry's
digest, such as one made with `go run`, they are unverified. `pluxy setup apply` first sends the picks
without any consent. A pick that comes back unverified is shown with its facts and its digest, and
is installed only when it is agreed to: with `--sha256 <digest>` for that digest, with `--unverified`
on a terminal, or by answering `Install it? [y/N]` on a terminal. Core then installs only the
release and digest that were shown. A pick that is not agreed to is reported as `unverified` in the
table, with its digest and the `--sha256` to run again with, and the command exits 1. With `--json` it prints core's
reply with the results of both calls merged; each `unverified` result holds its `gate`, and its
`sha256` is what `--sha256` takes. See [Installing an unverified package without a
terminal](#installing-an-unverified-package-without-a-terminal).

### `pluxy setup done`

End first-run setup.

### `pluxy import cpa <config.yaml>`

Bring a CLIProxyAPI setup (its config.yaml and auth folder) across and print what came, what changed and what did not.

| Flag | What it does |
| --- | --- |
| `--auth-dir <value>` | the auth folder (default: the config's oauth.auth-dir) |
| `--dry-run` | report what the import would do, and write nothing |

### `pluxy switch cpa [config.yaml]`

Move from CLIProxyAPI to pluxy: import its setup, stop it, and answer on its address so the tools set up for it keep working (without a file named, the setup pluxy setup found). It shows the plan and asks first unless `--yes` is given.

| Flag | What it does |
| --- | --- |
| `--auth-dir <value>` | the auth folder (default: the config's oauth.auth-dir) |
| `--dry-run` | say what the switch would do, and change nothing |
| `--yes` | switch without asking |

### `pluxy switch back`

Undo `pluxy switch cpa`: hand the sign-ins back to CLIProxyAPI, move pluxy to its old address and start CLIProxyAPI again.

| Flag | What it does |
| --- | --- |
| `--dry-run` | say what switching back would do, and change nothing |
| `--yes` | switch back without asking |

### `pluxy outside-tool`

The address outside tools such as T3 Code read pluxy's quota from (`GET /v0/quota`, [management-api.md](management-api.md#quota-for-outside-tools)), which takes a quota key and no client key, and whether T3 Code on core's computer reads it, with any problem reading its settings. `pluxy quota-source` does the same, as `pluxy quota-source connect`, `agent-tools` and `disconnect` do what `pluxy outside-tool connect`, `agent-tools` and `disconnect` do. A tool on another computer gets this address and a key from `pluxy key quota add`; in T3 Code that is Settings, Providers, Usage providers, Add HTTP source.

### `pluxy outside-tool connect <tool>`

Set up an outside tool on core's machine to read pluxy's quota, with a quota key made for it. Today the tool is `t3code`: core writes the source into T3 Code's `settings.json` (in `$T3CODE_HOME/userdata`, or `~/.t3/userdata`; a core that does not see your shell takes `T3CODE_HOME` from the setting `tools.env`), and T3 Code picks it up by itself. Exits 6 when T3 Code is not installed on core's computer.

A first connect also adds [`pluxy mcp`](#pluxy-mcp) to T3 Code as its MCP server `pluxy` (`mcpServers.pluxy` in the same file), started as this pluxy program with `mcp --config <the config core runs on>`, so the agents T3 Code runs (Claude, Codex, OpenCode, Cursor and the ACP agents) can ask pluxy about quota, models, routes and failed requests, with no key in T3 Code's files. A session that is already open reads it when it starts again. Connecting again keeps them as they are; `--agent-tools=false` leaves them out, and `--agent-tools` puts them in. When they cannot be added the quota source is still connected, and the command says why on standard error. When core later starts from another path (the desktop app's core does after an update), it moves the entry to the program it runs now. [`pluxy outside-tool agent-tools`](#pluxy-outside-tool-agent-tools-tool-onoff) turns them off and on alone.

| Flag | What it does |
| --- | --- |
| `--agent-tools` | also add pluxy mcp as T3 Code's MCP server (default: on for a first connect, else as it was; `--agent-tools=false` leaves it out) |

### `pluxy outside-tool agent-tools <tool> on|off`

Add [`pluxy mcp`](#pluxy-mcp) to T3 Code as its MCP server (`on`), or take it out again (`off`); the quota source stays as it is. The command prints the settings file it changed and, for `on`, that the agents can ask pluxy. Exits 6 when T3 Code is not installed on core's computer, when its `settings.json` is one core refuses (comments, trailing commas), or when `mcpServers.pluxy` is an entry pluxy did not add, which stays as it is.

### `pluxy outside-tool disconnect <tool>`

Take pluxy out of an outside tool's quota sources and MCP servers and remove the quota key made for it. A source or server pluxy did not set up stays; when nothing of pluxy's is there to take out, the command exits 6.

### `pluxy tool list`

`pluxy client` is the same command under its older name: `pluxy client list`, `show`, `connect`, `disconnect` and `test` take the same flags and give the same output and exit codes.

The coding tools pluxy knows, after core looks for them again (as `pluxy setup scan` does; it waits
up to ten seconds, then shows the last look's result and says so), in a table of `TOOL`, `NAME`, `FOUND` (whether it is on core's computer), `CONNECTED` (`yes`; `yes, set
up by hand` for a tool pointed at core outside pluxy, which pluxy has no copy to put back for;
`points elsewhere`; `can't change`; `not checked`; or `no`), `MODEL` (the model a tool pluxy
connected starts with, read from its file), `AGENT TOOLS` (`on` when pluxy added [`pluxy mcp`](#pluxy-mcp) to
the tool, `off`, or `-` for a tool it cannot add it to) and `CONFIG` (its config file). With `--json` it prints
`{"clients": [...]}`, each tool with `id`, `name`, `found`, `connected`, `connected_by_pluxy`,
`state` (as `GET /setup` gives it), `model` (left out when not known), `agent_tools` (`on`, `off` or
`unsupported`) and `config`.

If you run OpenCode in a VS Code terminal, check that `CONFIG` points to the [global OpenCode
config](https://opencode.ai/docs/config/#locations) for the same user and machine. Even before the
add-on is installed, pluxy shows `opencode.json` when only that file exists and `opencode.jsonc`
otherwise. Kilo CLI follows the same rule for `kilo.json` and `kilo.jsonc`. If OpenCode behaves
differently in one project, check that project's settings too. They can override the global file.

### `pluxy tool show <tool>`

Print what to paste into a coding tool's config to point it at core, for each tool `pluxy tool connect` takes. A tool pluxy does not know exits 5 and names the known ones, as `pluxy tool connect`, `disconnect` and `test` exit 5 for it. A `--model` core does not serve exits 1 and names `pluxy model list`, as for `pluxy tool connect`.

| Flag | What it does |
| --- | --- |
| `--key-id <value>` | client key ID from pluxy key list to reference |
| `--model <value>` | model the tool starts with, one from pluxy model list (default: the best match) |

### `pluxy tool connect [tool]`

Point a coding tool on core's machine at core, in one step: core runs the tool's add-on, as the desktop app does, which writes its settings with a key made for it and keeps the file as it was. It works for `claude-code`, `codex`, `opencode`, `pi`, `omp`, `claude-desktop`, `grok-build`, `hermes`, `gemini-cli`, `aider`, `crush` and `kilo` (`grok`, `hermes-agent`, `gemini`, `kilo-cli` and `kilocode` name some of them too), installing the add-on from the packages that come with pluxy when it is not there, and picks the models the tool starts with from the ones core serves; `--model` names the first, and the command says the model the tool starts with. With no account yet, so that core serves no model, a first connect exits 6, writes nothing and says to add an account first. Connecting Claude Code again keeps the models core serves and puts a served one in place of each model core does not serve (by the same tier rule as the first connect), and says which it replaced. A `--model` core does not serve exits 6, writes nothing, and names `pluxy model list`; Claude Code also takes the aliases it resolves itself (`opus`, `sonnet`, `haiku`, `fable`, `best`, `opusplan`) and the `[1m]` suffix, and for Claude Desktop, which takes only Claude model names, a served model of another family is refused with how to give it a Claude name. Pass `--all` instead of a tool name to update every tool that is not set up for the address core answers at now (such as after changing pluxy's port), T3 Code on this computer included; it prints a line per tool and exits 0 unless one could not be updated. `pluxy tool disconnect <tool>` puts the files back and removes what connect added. Each tool's files are where the tool itself reads them, honouring its folder variable (`CODEX_HOME`, `CLAUDE_CONFIG_DIR`, `XDG_CONFIG_HOME` for OpenCode, Crush and Kilo CLI, `PI_CODING_AGENT_DIR`, `HERMES_HOME`, `GROK_HOME`, `GEMINI_CLI_HOME` and the others in [the management API](management-api.md#connect-and-disconnect-a-coding-tool)), and the command prints the paths it changed; a core that does not see your shell is told the folders with `pluxy settings set tools.env='{"CODEX_HOME":"/path"}'`.

Connecting Claude Code, Codex, OpenCode, Pi, Gemini CLI or Kilo CLI also gives it pluxy's agent tools: core adds [`pluxy mcp`](#pluxy-mcp) as the tool's MCP server `pluxy` (in Claude Code's `~/.claude.json`, in Codex's `config.toml`, in OpenCode's and Kilo's config files, in Pi's `mcp.json`, in Gemini CLI's `settings.json`, with a policy file beside it), started as this pluxy program with `mcp --config <the config core runs on>`, so the agent always reaches this core with core's local key and the tool's files hold no secret. Its read-only tools run without asking (Claude Code's `permissions.allow` in its settings file lists them; Codex approves them one by one and asks for the rest; OpenCode's and Kilo's `permission` list them and a policy file of Gemini CLI's allows them; Pi asks for nothing, so it runs every tool, `set_client_model` too); `set_client_model`, which changes a tool's settings, and `pin_session` and `unpin_session`, which change routing, still ask in the others. A new connection gets them unless `--agent-tools=false` is given; connecting again keeps them as they are unless `--agent-tools` says otherwise. When they cannot be added the tool is still connected, and the command says why on standard error. When core later starts from another path (the desktop app's core does after an update), it moves the tools' entries to the program it runs now. [`pluxy tool agent-tools`](#pluxy-tool-agent-tools-tool-onoff) turns them off and on alone.

| Flag | What it does |
| --- | --- |
| `--agent-tools` | also add pluxy mcp as the tool's MCP server, with its read-only tools allowed without asking (default: on for a new connection, else as it was; `--agent-tools=false` leaves them out) |
| `--all` | update every tool that is not set up for the address core answers at now |
| `--label <value>` | a name for the client key made for the tool (default: the tool's name) |
| `--model <value>` | model the tool starts with, one from pluxy model list (default: the best match) |

### `pluxy tool agent-tools <tool> on|off`

Add [`pluxy mcp`](#pluxy-mcp) to a Claude Code, Codex, OpenCode, Pi, Gemini CLI or Kilo CLI that pluxy connected, as `pluxy tool connect` does (`on`), or take out the MCP server and the permissions it added (`off`), leaving the rest of the connection and every other setting as they are; it prints the files it changed. `off` runs the add-on even when the add-on is turned off, as `pluxy tool disconnect` does. `on` also works for a tool that pluxy did not connect itself but whose settings point at this pluxy, such as one the desktop app's tool page connected: pluxy then keeps a record of the agent tools alone, and `off` takes them out again. A tool that does not point at this pluxy (connect it first) and any other tool exit 6 and change nothing; a word other than `on` or `off` exits 2. Start the tool again so it reads the change.

### `pluxy tool disconnect <tool>`

Put back a coding tool's settings as they were before pluxy tool connect, remove the client key it made and the add-on it installed. It runs the add-on even when the add-on is turned off. Pluxy's agent tools go with them: the MCP server and the permissions connect added are taken out, and a file connect made for them is removed. For a tool pluxy added only its agent tools to (`pluxy tool agent-tools <tool> on` on a tool connected another way, such as from the desktop app), it takes those out, says the tool's settings still point at pluxy, and leaves them for whatever made them to undo.

### `pluxy tool test <tool>`

Check the tool's saved settings on core's computer and send one short request inside pluxy.
The command prints the model that answered, the latency, the account and the reply. To check
that the tool itself can reach pluxy, send a message from the tool.

Without either flag below, pluxy checks the tool's setup, client key and starting model.
If pluxy still has a record of connecting the tool, it also compares any saved local address
with the address it listens on now. A mismatch stops the test before it sends a request
(exit 1). For a direct connection, run `pluxy tool connect <tool>` and restart the tool.

If you use a local forwarder, keep its address. Run `pluxy tool test <tool> --model <name>`
or `pluxy tool test <tool> --key-id <id>` to test inside pluxy without checking or contacting
the saved address. A failed request exits 1.

| Flag | What it does |
| --- | --- |
| `--key-id <value>` | Use a client key from `pluxy key list` even without a saved connection. Without `--model`, ask the tool's saved model or, if none is available, the best match. |
| `--model <value>` | Ask this model, even if pluxy does not list it. Without `--key-id`, the tool's saved client key must still match a key pluxy holds. |

### Use Codex Cloud beside pluxy

Codex Cloud runs on OpenAI's servers and takes only a ChatGPT sign-in. A Codex that pluxy
connected uses a pluxy key instead, so `codex --cloud` stops with `This account is not supported by
the cloud conversation preview`. Keep that Codex as it is, and give Cloud a second Codex folder,
`~/.codex-cloud`, with its own sign-in. Cloud tasks then use your ChatGPT plan directly, outside
pluxy's accounts, logs and usage totals.

You need Bash on Linux, macOS or WSL, and a Codex CLI that has `--cloud` (checked with 0.179.0).
Save [the launcher](../examples/codex-cloud) as `~/codex-cloud`, then sign in once:

```bash
chmod +x ~/codex-cloud
~/codex-cloud login
```

On a computer without a browser, use `~/codex-cloud login --device-auth`. Then, from a checkout of
your project:

```bash
~/codex-cloud
~/codex-cloud exec "<task>"
~/codex-cloud exec resume <thread-id> "<message>"
```

The first opens a Cloud session in the terminal, the second runs one task, and the third sends a
follow-up to it (`exec --json` prints the thread ID). `codex` still goes through pluxy, and you can
run both at once.

- **Do not run plain `codex login` on a Codex that pluxy connected.** It replaces pluxy's key, and
  Codex then sends your ChatGPT token to pluxy's address, which refuses it. `pluxy tool connect codex`
  puts the key back.
- `--cloud cannot enforce the local config override` means the `codex` that ran is a wrapper that adds
  its own `-c` setting. The launcher already goes around the one in the Arch and Omarchy package. For
  another, set `CODEX_CLOUD_CLI` to the path of the real program.

## Accounts

### `pluxy account methods`

How each running extension can add an account: its sign-in methods and what each asks for. A table
lists each method's `KIND` (how it signs in) and `ACCESS` (`subscription` or `key`, as the extension
declares it, `-` when it does not), and its inputs by name, marked `(secret)` or `(optional)`. Under it, each method with
inputs gets a block that gives every input's label, as the extension sends it (for
`pluxy/openai-compatible`, the label of `wire_api` lists its values), in the order a value is read
from standard input. With `--json` it prints the API's reply unchanged.

### `pluxy account add <provider>`

Add an account by signing in, following the sign-in to its end and asking for what it needs. Without a
terminal, values come from `--input name=value`, and every value not given there, secrets included,
is read from standard input, one line each, in the order `pluxy account methods` lists the method's
inputs; an empty line, or the end of standard input, leaves an optional input out. A sign-in that
needs nothing beyond the `--input` values reads nothing from standard input.

| Flag | What it does |
| --- | --- |
| `--id <value>` | the account's ID (default: a new one, `acc_` and 8 hex digits) |
| `--label <value>` | a name for the account (one line, at most 64 characters) |
| `--input <name=value>` | one value the sign-in asks for, name=value (may be repeated). Every value not given here is read from standard input, one line each, in the order pluxy account methods lists the inputs; an empty line, or the end of standard input, leaves an optional one out. A secret is never taken from here: it is read from standard input too (on a terminal, from a prompt with echo off) |
| `--keep-proxy` | with --login-proxy: save that proxy as the account's proxy_url, so its requests keep using it |
| `--login-proxy <value>` | sign in through this proxy (an http, https, socks5 or socks5h URL, or direct for none); it is used for this sign-in only |
| `--method <method>` | the sign-in method, one of those pluxy account methods lists for the extension (default: the extension's only one) |
| `--no-wait` | print the sign-in's address or code and the command that finishes it, then stop, leaving it running in core |
| `--only-here` | on a computer linked to a home: keep the account on this computer instead of giving it to the home, which lends it to your other computers ([link.md](link.md#moving-a-sign-in-to-the-home)) |
| `--quota-only` | only show this account's quota and route no requests to it |
| `--update-existing` | when the sign-in is for an account pluxy already has, put it on that account instead of adding none |

A sign-in for an account pluxy already has (the same upstream account, or the same key for the same `base_url` and `proxy_url`) adds no second
account: without `--update-existing` the command exits 6 with the error code `same_account`, names
that account, and prints the `pluxy account finish <sign-in> --update-existing` command that puts the
new sign-in on it, which works while core keeps the sign-in (10 minutes after it ended). With
`--update-existing` it puts the sign-in on that account at once and reports it as signed in again; the
account's name and settings stay. On a device, a sign-in for an account the home already lends it, and
that works there, exits 6 with `same_account` too, and there is nothing to update.

`--login-proxy socks5://127.0.0.1:1080` sends this sign-in through that proxy instead of core's global
`proxy_url`; `--login-proxy direct` sends it through none. The proxy is not saved unless you add
`--keep-proxy`, which sets the new account's `proxy_url` to it; `--keep-proxy` without
`--login-proxy` exits 2. The URL is `scheme://[user:password@]host[:port]`; a proxy core refuses
exits 2 with core's message. The command line, with any password in it, can be seen by other programs
on this computer and may be kept in the shell's history.

### `pluxy account login <id>`

Sign in to an account again, following the sign-in as account add does. On an account with a move to the home pending, the new sign-in cancels that move. It does not take back a copy the home already took, and a later move sends the new sign-in there too; an account that goes to the home by itself is sent again at once.

| Flag | What it does |
| --- | --- |
| `--input <name=value>` | one value the sign-in asks for, name=value (may be repeated). Every value not given here is read from standard input, one line each, in the order pluxy account methods lists the inputs; an empty line, or the end of standard input, leaves an optional one out. A secret is never taken from here: it is read from standard input too (on a terminal, from a prompt with echo off) |
| `--login-proxy <value>` | sign in through this proxy (an http, https, socks5 or socks5h URL, or direct for none); it is used for this sign-in only |
| `--method <method>` | the sign-in method, one of those pluxy account methods lists for the extension (default: the extension's only one) |
| `--no-wait` | print the sign-in's address or code and the command that finishes it, then stop, leaving it running in core |

Without `--login-proxy` the sign-in goes through the account's own `proxy_url`, else core's global one.

### `pluxy account finish <sign-in>`

Finish, check on or cancel a sign-in that is still running, such as one `--no-wait` left, following it as account add does.

`<sign-in>` is the ID that `--no-wait` prints (`sign-in: login-3`), `login.id` in its `--json` reply.
`--cancel` cancels the sign-in in core (`DELETE /logins/{id}`) and exits 0; it cannot be combined with `--input`, `--no-wait` or `--update-existing`.
The values given with `--input` are sent first; a name the sign-in does not ask for, or a secret, is
refused with exit 2 and nothing is sent. A value core refuses leaves the sign-in running. A sign-in
that has already ended is only reported, and nothing is sent to it, except that `--update-existing` puts
a sign-in that ended `same_account` on the account pluxy already has. With `--no-wait` the command
exits 0 when the sign-in is done, 7 while it still waits, and as `pluxy account add` does when it
failed. With `--json` on a terminal it asks for nothing: when the sign-in waits for a value it exits
2 and leaves the sign-in running (use `--no-wait` to read it). An ID core does not have exits 5. It
reads the sign-in 2 seconds after sending a value, so a provider slower than that still shows as
waiting (7): run it again.

| Flag | What it does |
| --- | --- |
| `--cancel` | cancel the running sign-in in core and exit |
| `--input <name=value>` | one value the sign-in asks for, name=value (may be repeated). Every value not given here is read from standard input, one line each, in the order pluxy account methods lists the inputs; an empty line, or the end of standard input, leaves an optional one out. A secret is never taken from here: it is read from standard input too (on a terminal, from a prompt with echo off) |
| `--no-wait` | send the values, read the sign-in once and stop, leaving it running in core |
| `--update-existing` | when the sign-in is for an account pluxy already has, put it on that account instead of adding none |

### `pluxy account remove <id>`

Remove an account and its credential.

### `pluxy account refresh <id>`

Renew an account's credential now.

### `pluxy account move-to-home <id>`

Move a sign-in or an API key this pluxy holds itself to its home now. An account added while this pluxy is linked goes there by itself; for one that has gone already, the command says where it is. The home keeps it (a sign-in with its refresh token) and lends it back to this pluxy, where it goes on working and is never refreshed again ([link.md](link.md#moving-a-sign-in-to-the-home)). The home must be online, and the move is refused (exit 2) over plain `http` unless the address is this computer or one a network method encrypts (with Tailscale running here with its own network interface, not userspace networking, a machine on the tailnet, by its address or its MagicDNS name, so the home's Tailscale share works), and for an account whose `proxy_url` or a setting names this computer while the home is on another one. Prints the home's name and the ID it keeps the account under, and, when that ID is another account's on this pluxy, the ID the account keeps here. When the home already lent this account here, that one stays, turned on if either was on. When the home's pluxy answers without taking it (it has that account turned off or gave its ID to another one, does not run its extension, no longer knows this device, or is too old to take moves), the command fails, says why, and the account stays here, refreshing again. When the move was sent but the home did not confirm it, the command fails and says the move is pending: the account stays moving (a sign-in is not refreshed) until the home confirms it on the next connect, and `pluxy account list` and `pluxy account show` mark it as moving. When a new sign-in cancels the move while it is on its way, the command fails and says the home took a copy, which it keeps beside this pluxy's.

### `pluxy account set <id> <name=value>...`

Change an account: disabled (true or false), only_here (on a computer linked to a home, true: it stays on this computer; false: it goes to the home by itself), label (its name), priority, weight, quota_only (true: only show its quota), spend_paid_usage (true: use paid extra usage when the plan runs out), disable_cooling, max_concurrency, request_retry, prefix, models, excluded_models, model_alias, proxy_url, headers, timeouts, settings (null sets any but disabled and only_here back), or `api_key=-` (reads a new API key from standard input, with echo off on a terminal; a key on the command line is refused with exit 2).

For an account set in core's config file, core writes the change into that account's entry in the
file and keeps the rest of the file as it was; such an account takes no label, and its ID and key
change only in the file. When core runs on a CLIProxyAPI `config.yaml`, its accounts change only in
that file: the command is refused (`in_config`) and nothing is written.

### `pluxy account import <file>`

Add an account from a credential file: a Google service account key (a JSON object with a private_key and a project_id) is imported as a Vertex account, a Codex `auth.json` (with `tokens` or an `auth_mode`) as a Codex account through [`POST /codex/import`](management-api.md), any other file as a CLIProxyAPI credential file (- reads a service account key or an `auth.json` from standard input). An imported `auth.json` is a copy: Codex keeps renewing its own, and the two sign each other out. To move Codex's sign-in into pluxy instead, use `pluxy setup use-sign-in codex`.

| Flag | What it does |
| --- | --- |
| `--only-here` | on a computer linked to a home: keep the account on this computer instead of giving it to the home |
| `--location <region>` | Vertex region for a Google service account key, such as `us-central1` (default: `global`); exits 2 for any other kind of file |

### `pluxy account list`

Every account and its state, or those that fit `--provider <extension ID>`, `--health <state>` (such
as `healthy` or `needs_login`) and `--kind <access>` (`subscription`, `key`, or the credential's own
kind); the filters go to core, so `--json` prints the filtered reply. `ACCESS` is `subscription` for an account whose credential is `oauth` (a
sign-in, including a Claude setup token), `key` for one that is `api_key`, the credential's own kind
for any other, and `-` when it has none. `QUOTA` is the tightest window of the account's last quota reading as `{n}% left (<label>)`, leaving out paid usage such as Claude's Extra usage,
which replies keep current (see [management-api.md](management-api.md#quota-readings)); listing
reads nothing from providers. `WHY` says what the provider said and, after refusals, how many in a row
since when; `UNTIL` is when a cooldown ends or when pluxy next tries an account it took out; `FIX` is
the one thing that brings the account back, as a command where there is one. An account held back so
it does not spend paid usage once its plan runs out is `exhausted` until the plan resets, and its
`FIX` is `pluxy account set <id> spend_paid_usage=true`, which lets the provider bill it. An account that only
shows its quota (`quota_only`) has `(quota only)` after its `HEALTH`.

### `pluxy account show <id>`

One account and its state, as `pluxy account list` shows it, one field to a line. With `--json` it
prints `GET /accounts/{id}`: `{"account": {...}}`.

### `pluxy account enable <id>`

Turn an account on.

### `pluxy account disable <id>`

Turn an account off.

### `pluxy account clear <id>`

Forget what routing holds against an account.

### `pluxy account test <id>`

For a Claude OAuth subscription, pluxy asks for fresh usage limits and shows how much is left. A successful check means Anthropic returned usage information. It does not confirm that a model can answer or clear a sign-in ban. Some setup tokens cannot read usage.

To send a small request instead, specify a model with `--model`. Other accounts send a request by default. An account that only shows its quota (`quota_only`) takes none: core refuses it and the command exits 2. A model reply also ends a `needs_login` ban routing put on the account; a `banned` one stays.

| Flag | What it does |
| --- | --- |
| `--model <value>` | send a request to this model even for a Claude subscription |

### `pluxy account quota <id>`

An account's usage windows, as its provider reports them, and the banked resets it holds: it asks the provider now unless `--max-age` lets core return a recent kept reading.

An account with no plan or balance to read, such as an API key of a provider that has plans, has nothing to report: the command prints `no usage to report: <why>` and exits 0 (with `--json`, `{"quota":null,"message":"<why>"}`). An amount left reads `12.5 credits left` or `$25.00 left`, like the panel's. A turned-off account is not asked: the command shows the last reading kept, as its `fetched:` line dates it, and with none kept exits 1 saying the account is turned off and giving `pluxy account enable <id>`.

| Flag | What it does |
| --- | --- |
| `--max-age <duration>` | return core's kept reading when it is at most this old, such as `2m` or `120s`, without asking the provider |

### `pluxy account use-reset <id> <reset>`

Spend one of an account's banked resets, which resets some of its usage limits and cannot be undone.
`pluxy account quota <id>` lists the resets under `resets:`, each with the `<reset>` id to give here.
Without `--yes` it asks `Use reset "<label>" on <id>? It cannot be undone. [y/N]` on a terminal, and
refuses to run without one: add `--yes`. It prints the outcome and how many resets are left. When
the provider's answer is lost (exit 1 with a 502), the command prints a request id: run it again with
`--request-id <id>`, which never spends a second reset.

| Flag | What it does |
| --- | --- |
| `--request-id <id>` | the `id` a failed attempt printed, to retry it: the same id never spends a second reset |
| `--yes` | use the reset without asking |

### `pluxy account quota-history <id>`

The quota readings pluxy kept of an account, oldest first: when each was read, whether pluxy asked
the provider (`check`) or a reply showed it (`reply`), and the share left of each window. It
asks the provider nothing. pluxy keeps them for 30 days
([management-api.md](management-api.md#quota-readings)).

| Flag | What it does |
| --- | --- |
| `--since <value>` | from this time (RFC 3339) or this long ago (such as 24h or 7d) |
| `--until <value>` | up to this time (RFC 3339) |

### `pluxy account models <id>`

The models an account serves.

## Home and devices

How a home and its devices link is in [link.md](link.md).

### `pluxy device list`

The devices linked to this pluxy, its home, the link requests waiting for an answer, and the join
codes that still link computers, with how many joined. `JOIN CODE` names the code a device joined
with, by its ID, once some device joined with one. For a
device online, `MISSING PROVIDERS` names the extensions of the accounts this pluxy lends it that it
does not run, such as a provider it has not installed ([link.md](link.md#accounts-a-home-lends)).
`LAST HOUR` and `TODAY` count the requests the device served in the last hour and since midnight, from the
usage records it sends this pluxy ([link.md](link.md#usage-a-device-sends-its-home)). A pluxy
names itself by its computer's host name, without the `.local` a Mac's network name ends in. `OS`
names the system as the panel does (`macOS`, `Linux`, `Windows`), and `--json` keeps the name the
device sent (`darwin`, `linux`, `windows`).

### `pluxy device add`

Link other computers to this pluxy. It prints `pluxy link pxj_...`, to run on the device: the **join
code** in it links one computer in the next 10 minutes, with nothing to approve
([link.md](link.md#join-codes)). `--computers 30` makes one code for 30 computers, good for an hour
unless `--for` says otherwise. Treat a code like a password. The code is printed once, and
[`pluxy device code revoke`](#pluxy-device-code-revoke-code) ends it early.

For one computer and at most an hour, devices may also ask to link without the code in that time: on the
device, run `pluxy link` with this pluxy's address, then approve its match phrase here. For that it prints
`pluxy link <address>` for the best address of this computer (a share through a network method,
then a tailnet's, then a home network's) and the others after it, each marked with its kind. When
no other computer can reach this pluxy (it listens only on this computer and is not shared), it
prints a warning and the fixes on standard error, `pluxy settings set listen=0.0.0.0:7589` or
[`pluxy network share tailscale`](#pluxy-network-share-method), makes no join code, and still exits 0; with
`--computers` it exits 6. `--json` prints the replies of [`POST /devices/linking` and `POST
/devices/codes`](management-api.md#devices-and-home-link) as one object: `open`, `until`, `addresses`,
`reachable` and `why`, and `code` and `join` (the join code) when one was made.

| Flag | What it does |
| --- | --- |
| `--for <duration>` | how long, such as 30m (default 10m, or 1h for several computers; at most 720h, and past 1h only the code links) |
| `--computers <n>` | how many computers the join code links, at most 1000 (default 1); with several, only the code links |
| `--address <address>` | one more address of this pluxy for the join code, tried first, such as `https://pluxy.example.com` behind a reverse proxy |

### `pluxy device code revoke <code>`

End a join code, named by the ID `pluxy device add` and `pluxy device list` show: it links no more
computers. The computers it linked stay linked; `pluxy device list` shows which they are, and `pluxy
device remove` takes one off.

### `pluxy device close`

Stop taking link requests now, decline those still waiting, and end every join code.

### `pluxy device approve <match>`

Approve a link request, named by the match phrase the device shows (or its name or request ID): the
device links to this pluxy.

### `pluxy device decline <match>`

Decline a link request, named by its match phrase (or the device's name or the request ID).

### `pluxy device show <device>`

A linked device, named by its name or ID: whether it is online, its pluxy version and system, and its
own accounts and packages as it last reported them, with when. Each account shows its provider,
whether it is the device's own (`this device`) or lent by this pluxy (`the home`), its state
(`turned off` when it is) and why. A device reports them each time it connects and again when
they change, at most every 5 seconds; this pluxy keeps the last report until it stops or the
device is removed. A device that has not reported since this pluxy started, or whose pluxy is older
than the report, says so. `--json` prints the device as [`GET /devices`](management-api.md#devices-and-home-link)
lists it, with `status`.

### `pluxy device remove <device>`

Unlink a device, named by its name or ID: its link token stops working, and a device online is told
at once. When the device was lent accounts whose credential keeps working after it is gone (API keys,
setup-tokens, credentials with no expiry or a far one), the command lists them after `unlinked <name>`
and says to replace each key at its provider and then in pluxy with `pluxy account set <id> api_key=-`
(or `pluxy account login <id>` for a sign-in); it prints nothing more when there are none. With
`--json` the reply holds them as `keys`. A device removed while offline is listed the same way: the
device keeps the keys on its disk until it connects.

### `pluxy link [home]`

Link this pluxy to your home, the pluxy at the address given (`http://host:port`, `https://host`, or
`host[:port]` for http on port 7589): prints a match phrase to approve on the home on standard error,
then waits until it is answered. It exits 0 once linked, 6 when the home declines, and 1 when the
request expires. When its request was replaced while it waited, by another terminal that unlinked and
linked to another home or to the same one again, it gives no account to any home, says what this
pluxy is linked to or waits for now and what to run, and exits 6; `pluxy setup` stops there too.
Ctrl-C, `SIGTERM` and `SIGHUP` withdraw the request, not a later one or a link already made. A core
older than [`DELETE /link/requests/{match}`](management-api.md#devices-and-home-link) can only
withdraw whichever request waits, so there the command leaves its own waiting, where the home can
still approve it, and says how to withdraw it. At one of the questions below
they stop the command at once: before the link, nothing is linked; at the question about accounts,
the link stays and so do the accounts.

While the home has not answered at all yet, `pluxy link status` says that this pluxy is linking and
since when; after a try that failed, it says when and why, until the next one or a restart of core.

With a join code (`pxj_...`, from [`pluxy device add`](#pluxy-device-add) on the home) in place of the
address, it links at once and exits 0, and nothing is approved. `pluxy link -` reads the code (or the
address) from one line of standard input, which keeps it out of the shell's history and the process
list. It exits 6 when the code ended (used up, run out or revoked), and 2 when it is not whole or
the home does not know it. On a pluxy linked to that home already, the code is not used.

On a pluxy linked already, the address is its home's new one: when the pluxy there is that home, the
link stays and nothing is approved again, and the command exits 0. Another pluxy's address changes
nothing and exits 6; `pluxy unlink` comes first to link to another home. `--name` does nothing then,
and nothing is asked about accounts, but `--move-accounts` gives the ones it names, so the same
command can be run again for an account that could not go the first time.

Accounts that were on this computer already stay its own unless you say so. On a terminal the command
lists them once linked and asks which to give to the home, none by default; without one, or with
`--json`, `--move-accounts` says it, and without the flag they stay and the command names them on
standard error. The home then renews the ones it was given and lends them to this computer and your
others ([link.md](link.md#moving-a-sign-in-to-the-home)). An account added later goes by itself.

The command waits, at most 30 seconds, to see what becomes of the accounts it gives, and says which
the home has now. It exits 6 when one stays on this computer, with why and what would fix it: over
plain `http` on a home network, for example, the link works but no account goes, as a move sends the
account's secret. It exits 7 when the home has not confirmed one in that time. An account that is gone
from this computer is not taken for one the home has, also when the home lends another under the same
ID or name: unless the home confirmed that very account, the command says that it is not known and
exits 7. Only the sign-in you chose is sent, and only to the home you chose: one signed in again here
meanwhile stays, and the command exits 6 and gives it when run again. The link stays either
way, and `pluxy link status` shows the accounts still here (`pluxy account list` on a core whose link
status does not list them). With `--json` it prints the link's status
on standard output in both cases, and the error object on standard error.

A core on this computer that lists no `sign_in` for its accounts is older than this check and can only
be told an ID, so the command links but gives it no account to send. It says so and what to do:
update that core (`pluxy update`, or the desktop app for the core it runs), then run `pluxy link` with
the home's address and `--move-accounts`. With `--move-accounts` it exits 6; without it, it asks no
question it could not keep to, names the accounts that stay and exits 0, and `pluxy setup` goes on.
The home's version does not matter for this. `pluxy account set <id> only_here=false` and
[`pluxy account move-to-home`](#pluxy-account-move-to-home-id) send whatever sign-in the ID has when
they run, on any core.

Without an address it looks for homes on the other machines the [network methods](#pluxy-network)
see, such as your tailnet ([`GET /link/homes`](management-api.md#devices-and-home-link); it can
take up to about 25 seconds), and lists each with its name, the machine it runs on, its address,
the method that found it, and whether it takes link requests now; when two machines answer as the
same home, it lists both and says so, as one copies the other. On a terminal, with one home
taking link requests it asks `Link to <name>? [Y/n]`; with several it numbers them and asks
`Which home? [1-N]`; then it links as above. It exits 5 when it finds no home (saying why when
there was nothing to look at, such as Tailscale not running here, with the fix), and 6 when no home
found takes link requests (run `pluxy device add` on the home first). Without a terminal, or with
`--json`, it only lists the homes (with `--json`, the reply of `GET /link/homes`), links nothing,
and exits 0. On a home, or a pluxy linked or waiting already, it exits 6, as `GET /link/homes` would.

| Flag | What it does |
| --- | --- |
| `--move-accounts <all, none or id,id>` | what happens to the accounts already on this computer once it is linked: `all` gives them to the home, `none` keeps them here, and account IDs give those (one the home lends this computer already is not given again: the command names it and says so). An ID that is not an account here exits 2 before anything is asked of the home, and so do `--no-wait` with it and, without a terminal, no home's address or join code |
| `--name <name>` | the name the home shows for this computer (default: its host name) |
| `--no-wait` | print the match phrase and stop (exit 7), leaving the request to be answered on the home; `pluxy link status` shows the result |

### `pluxy link status`

Whether this pluxy is linked to a home, and its connection to it. When it knows several addresses
of its home, it lists them, with the one in use and why the others did not work the last time it
looked ([link.md](link.md#the-addresses-a-device-knows)). While the home cannot be reached, it says
how to give its new address. It also lists the accounts that are only on this
computer or not at the home yet, with why.

### `pluxy unlink`

Unlink this pluxy from its home, or withdraw a link request still waiting; the home is told when it
can be reached. It exits 6 while the home has not answered the first request yet, as that cannot be
cancelled ([link.md](link.md#linking-a-device)).

### `pluxy home take-over <backup>`

Make this pluxy the home after its old home is gone for good. `<backup>` is a folder holding copies of the old home's credential files (its `credentials` folder, one `.json` file per account): it reads only the folder's regular `.json` files (not symlinks or subfolders), opens each once, and refuses before sending when the request they make would be larger than 1 MiB, the most a management request carries. Core checks every record first, and a refused take-over changes nothing, the link included: it refuses when this pluxy is a home already, a record is not a valid sign-in, an ID appears twice, an account ID is used here, or this pluxy's own copy of a record's upstream account is turned off, waiting for a new sign-in or on hold. Once all pass, it unlinks from the old home if it is linked, then takes each account in the folder as this pluxy's own, under the same ID. An account this pluxy is still moving to its old home gets its move cancelled and stays this pluxy's own, unless the backup shows that the home took it and has a sign-in from it that does not need a new login; the command lists them. Run again after it stopped partway, it skips the accounts it already took, even when they were refreshed since. Other devices run `pluxy unlink`, then `pluxy link <address>` of this pluxy ([link.md](link.md#when-the-home-is-gone-for-good)).

## Network

### `pluxy network`

How other computers reach core, one network method at a time: `local`, the network this computer
is on, and `tailscale`, a tailnet through the Tailscale installed on this computer
([`PLUXY_TAILSCALE`](config.md#environment-variables) names its `tailscale` program when it is not
on `PATH` or where Tailscale installs it). `pluxy network status` does the same. For each method it
prints its state, core's addresses through it, each with its kind, and for the local network the
address core listens on; for Tailscale, its version and program, the tailnet with MagicDNS and HTTPS
certificates on or off, and this computer's name and addresses on it. Then what Tailscale serves on
this computer (each port, path and target, whether Funnel is on for the port, and whether it stays
or lasts only while the command that set it up runs), and the other machines each method sees,
online first. When something must change before other computers reach core through a method, such
as core listening only on this computer, or Tailscale not installed, not running, not signed in or
with MagicDNS off, it prints `warning:` with the method and `to fix:` with the command or setting
on standard error, and still exits 0. HTTPS certificates being off on the tailnet is a `note:`.
While core is shared through a method, it prints the share's address and whether it works now.
Reading Tailscale changes nothing in it. `--json` prints the reply of
[`GET /network`](management-api.md#network).

### `pluxy network share <method>`

Share core through a network method, so the other computers on it reach core at one address while
core keeps listening only on this computer. Only `tailscale` shares now; another method, or one
`pluxy network` does not list, is an error. It prints the share's address and the `pluxy link`
command for devices, with the method's notes on standard error, and `pluxy device add` gives that
address first from then on, while Tailscale runs.

`tailscale` serves core with `tailscale serve --bg` and never turns on Funnel. When the tailnet has
HTTPS certificates, the share is `https` on port 443, `https://<computer>.<tailnet>.ts.net`;
otherwise it is plain `http` on port 80, `http://<computer>.<tailnet>.ts.net:80`, the computer's
full MagicDNS name (WireGuard encrypts it between machines). When Tailscale already serves
something that is not pluxy's on that port, the share takes the next one, 8443 or 8080, and it
never changes what it did not set up, except a route that already forwarded to core exactly so,
which it takes as its share (see `pluxy network unshare`). Tailscale forwards only to this computer's `127.0.0.1` or
`localhost`, so the share forwards to `127.0.0.1` and core's port when core listens on `127.0.0.1` or
on every address, and to `localhost` when core listens only on IPv6 (`::1`, or `::` without IPv4);
when core listens on one other address, such as `192.168.1.5`, the share is refused with the fix
`pluxy settings set listen=127.0.0.1:<port>` (or `0.0.0.0:<port>`). Core records the share in `state/tailscale-share.json`, checks it at start and every 30
seconds, and puts it back when it is gone (for example after Tailscale's serve settings were
reset), forwarding to core's address at that moment. Tailscale answers a route only under the name
this computer had when it was set up, so when that name changes, core serves the share again under
the new one and its address follows; the route under the old name stays in Tailscale, answering
nothing. It leaves a port alone that something else took
meanwhile, and when Funnel is turned on for the share's port, it takes its share off that port and
reports it, until Funnel is off again.

The share lasts until `pluxy network unshare tailscale`: Tailscale keeps serving it when core stops
and after this computer restarts, so a home stays reachable across restarts. While core is not
running, whatever program listens on core's port then gets the requests devices send to the share,
with their keys; [`pluxy uninstall`](#pluxy-uninstall) removes the share. The home lists
each device that comes through the share, and its link request, at `127.0.0.1`, not at the tailnet
address Serve names: a device can send that header itself through a raw forward
([link.md](link.md#addresses-the-home-gives)). It counts each device's wrong keys apart where Tailscale
runs as root (on macOS the Standalone app or the open-source `tailscaled`, not the Mac App Store app;
on Windows the `Tailscale` service as LocalSystem, as its installer sets it up). Where it cannot
count them apart (behind the Mac App Store app, on macOS when it cannot tell that Tailscale runs as
root, or on Windows when the `Tailscale` service is not running as LocalSystem), the share's output
says so in a `note:`.

When it cannot share, it prints why and `to fix:` with the command or setting on standard error.
It exits 6 and changes nothing when Tailscale is not installed, not running, not signed in or
waiting for approval; core's user may not change what Tailscale serves (the fix is `sudo tailscale
set --operator=<that user>` on Linux and on a Mac whose Tailscale is the command-line one, such as
Homebrew's, and running pluxy as an administrator of this computer on Windows and with the
Tailscale app on a Mac); MagicDNS is off; both ports are taken; Funnel is on for the port; or core
listens on an address Tailscale cannot forward to. It exits 1
when Tailscale refused the change for another reason or failed after it (`tailscale_failed`), or did
not answer within 20 seconds (`no_answer`). When Tailscale refused the change itself, nothing
changed. When Tailscale took the change and then could not list what it serves, or listed it
without pluxy, and after `no_answer`, Tailscale may serve core already: pluxy keeps the share as
its own, `pluxy network` shows it as `trouble` until it works, core finishes it once Tailscale
answers, and `pluxy network unshare tailscale` removes it. `--json` prints [`POST
/network/{method}/share`](management-api.md#network)'s reply, or its error.

### `pluxy network unshare <method>`

Stop sharing core through a network method. `tailscale` removes only the route pluxy set up (the
path `/` of its port), and leaves what else Tailscale serves as it is, including a route someone put
in pluxy's place and a route that served core exactly so before `pluxy network share` (pluxy took
it as its share, but did not set it up). Such a route is left in place until core's address
changes: core then forwards it to the new address, logs that it did, and counts it as its own, so
unshare removes it. When Tailscale is no longer installed (no `tailscale` program on `PATH` or where
Tailscale installs it, and `PLUXY_TAILSCALE` not set), it forgets the share; when `PLUXY_TAILSCALE`
names a program that is not there, it exits 6 (`not_installed`) and keeps the share. While
Tailscale cannot be reached, it exits 6 with the fix (exit 1 for `tailscale_failed` and
`no_answer`, as for `share`), and core removes its route once Tailscale is back. A
`tailscale_failed` can also come after the route was removed, when pluxy could not delete its
record of the share; core deletes it later.

Once pluxy's route is gone, core ends the link connection of each device that came through the
share at once, so the home's `pluxy device list` shows those devices offline then: Tailscale stops
answering the share's address but leaves a connection that is in use open. Core cannot tell
`tailscale serve` from another proxy on this computer, so it ends every device connection that
reaches it from this computer with forwarding headers, such as `X-Forwarded-For`; a device that comes
through another such proxy, or another `tailscale serve` route to core, connects again within about a
second. When the share is the route pluxy took over at its share port, one that served core exactly
so before the share, that route stays and so do its connections; connections through any other route
or proxy to core are ended only when pluxy removes a route of its own, and when no route was removed,
such as when Tailscale is gone, nothing is ended. A device linked at the share's address stays offline while core is not shared.
Unshare reads `GET /devices` before and after, and when a linked device that was online is offline
after, it names those devices in a warning on stderr (also with `--json`), with
`pluxy network share <method>` to bring them back.

## Routing and models

### `pluxy route <model>`

The accounts a request for a model would try now, in order, and why each other account is left out. Nothing is sent. The table of accounts to try shows, for each, why it sits there (`pinned`, only account, first choice, last free in its group, backup, or what its strategy does: takes turns, fills first, by weight, least busy, soonest reset), the name upstream gets when it differs from the one asked (an alias or a prefix), its tightest quota window for the model when pluxy has read one, and a note when the account is on trial after being taken out or its provider program crashed. Lines under it say when a request stops after a number of tries and when a conversation already under way stays on its account. The left-out table gives each account's reason (cooling down, usage used up, paid usage (plan limits used up while paid extra usage is available and `spend_paid_usage` is off), busy, banned, needs sign-in, turned off, quota only, excluded, renamed, needs prefix, other kind of access or other provider, not in the chain step, weight 0, not the named account), when it comes back, and the detail. Accounts that do not offer the model are counted in one line, and accounts of a provider that is turned off, not installed or not running are counted per provider. With `--session <id>` it answers for a request of that session: when the session is [pinned](#pluxy-session-pin-session-account) to an account that serves the model, it says so and until when, and that account is the only one tried, as for `--account`; when that account does not serve the model, or its provider is turned off, not installed or not running, it says the pin does not apply and why. It shows only the session's own pin: a sub-session, which sends its own ID and names a pinned session as its parent, follows the parent's pin, but `--session` with the sub-session's ID does not show that pin. Otherwise it says which account and upstream model the session is bound to and until when, and puts that account first when it is free (only the session's own binding counts, not its parent's). Under a package's routing strategy it shows the order the strategy gives when asked now, marked with its name, and says the strategy is asked again when the request arrives; when the strategy cannot be asked, it says the strategy picks when the request arrives and shows pluxy's own order. For a virtual model it shows the real models the package's router would try when asked now, numbered as chain steps (with `--session`, as that session's next request would get them; a router that reads the prompt sees none), its fallback model when the router gives no model an account serves or cannot be asked, and otherwise names the router, which chooses when the request arrives. With `--json` it prints the reply of `GET /route` as it is; when no account serves the model it still prints that reply (its `left_out` says why), also writes `{"error": {"code": "not_found", "message": "no account serves <model>. See pluxy model list."}}` to standard error, and exits 5.

| Flag | What it does |
| --- | --- |
| `--account <value>` | answer for a request that names this account, as the `X-Pluxy-Account` header does: its ID or public ID. Every other account is left out. An unknown account ends with a not-found error |
| `--session <id>` | answer for a request of this session: shows its pin or binding and puts its account first when free |

### `pluxy strategy list`

The routing strategies: core's own and those of installed packages, which one is selected, and what
each does. Select one with `pluxy settings set routing.strategy=<strategy>`; a package's is named
`<package>/<strategy>`.

### `pluxy chain list`

The fallback chains. On a device whose home manages them, they are the home's, and standard error
says `managed on your home <name>: change them there` ([link.md](link.md#settings-a-home-manages)).

### `pluxy chain set <name> <step>...`

Set a model name's fallback chain; a step is `model[@provider][+kind][:account,account]`, where `kind` is the kind of access of an account: `oauth` (a subscription sign-in), `api_key`, or one an extension defines such as `service_account`, in lowercase letters, digits and underscores (a model with a colon, or a `+` and such a word at its end, ends with `@`: `llama3:8b@`; what follows the last `@` is a provider only when it is an extension ID, so `claude-opus-4-7@20260416` is a model). On a device whose home manages its chains it exits 6 and
names the home, as `pluxy chain remove` does.

### `pluxy chain remove <name>`

Remove a fallback chain: the name goes back to one provider's accounts of one kind, sign-ins or API keys.

### `pluxy session pins`

The sessions pinned to an account: each session, its account's name and public ID, and until when the
pin lasts if the session sends no request.

### `pluxy session pin <session> <account>`

Send every request of a session to one account, its ID or public ID: the session is the ID the coding
tool sends pluxy in a session header or body field (the ones [session affinity](config.md#routing)
reads), such as Claude Code's `$CLAUDE_CODE_SESSION_ID`. A request of the session for a model the account
serves goes to it alone, as if it named the account in `X-Pluxy-Account`; while the account is out of
quota, cooling down, needs a sign-in or is turned off, the request fails, and the error names the pin
and how to end it. A request for a model the account does not serve, such as a subagent's on another
provider, routes as usual, and so do all the session's requests while the account's provider is
turned off, not installed or not running. A sub-session that names the session as its parent, and is not pinned itself, follows
its pin. Pins match the session value from any client key, so clients that send one fixed value
for every conversation share a pin. Pinning the session again moves it. The pin ends with `pluxy session unpin`,
when the account is removed, when core restarts, and once the session sends no request for
`routing.session_affinity.ttl_ms` (an hour by default). An unknown account exits 5; an account that
only shows its quota exits 6 (`conflict`).

### `pluxy session unpin <session>`

Route a pinned session's requests as usual again. A session that is not pinned exits 5.

### `pluxy model list`

Every model clients can ask for, and the accounts that serve it. A virtual model a package adds
shows the package as its extension and `virtual` as where it comes from, with no accounts: its
router chooses a real model for each request.

### `pluxy model refresh`

Ask providers for their model lists again now.

| Flag | What it does |
| --- | --- |
| `--account <value>` | refresh only this account (default: every account) |

## Extensions

### `pluxy ext list`

Installed extension packages and their state: each package's ID, version, title, kinds (what it
adds, such as `provider`, `client` or `theme`, with the number of each contribution, as in `theme (2)`),
whether it is enabled, its state (with `(on trial until core stops)` for a [trial](#pluxy-ext-try-source-id)), its trust and the source it came from, such as `registry bundled`,
`github:acme/pluxy-alerts@v0.3.0` or `folder /home/you/my-extension`. Trust is `Verified by <key>`
(a key core trusts signed its registry's index), `Comes with pluxy` (from the registry this build
shipped with), `Unverified`, or `Revoked`, with why in `STATE`. `VERSION` adds `(pinned)` for a pinned package and `(update: <version>)` when the last update check offered one. `STATE` adds `rolled back from <version> on <time>, <reason>` for a package core switched back to its previous version. The last line is `Updates: checked <time>.`, or `Updates: never checked; pluxy ext update --check checks now.` before the first check.

### `pluxy ext available`

What each registry offers, with each package's trust as `pluxy ext list` shows it and its versions,
a revoked one marked with the reason.

### `pluxy ext install <source> [id]`

Install a package and enable it. `<source>` is one of:

| Source | Installs |
| --- | --- |
| `publisher/name[@version]` | the package from the configured registries |
| `https://.../index.json publisher/name[@version]` | the package from that registry index, once; the URL is not added to the config |
| `github:owner/repo[@tag]` | the package in that GitHub release's `index.json` (the latest release without a tag); give `id` when the index lists more than one |
| `git+https://...[#ref]` | a shallow clone of that repository, of the branch or tag `ref`, installed as a folder |
| a folder, such as `./<folder>` | a copy of the folder |
| a package file, such as `./<file>.tar.gz` | the file, uploaded to core, so it works with a core on another machine |

An argument is a path when it starts with `.`, `/` or `~`, when it is not of the form
`publisher/name[@version]`, or when a file or folder of that name exists in the current folder;
otherwise it is a package name. Start a path with `./` to make it plain, as in `./<folder>/<file>.tar.gz`.
A folder and a git source are read on core's machine, so core takes them only from a `pluxy` on that
machine; from another one, pack the folder with `pluxy-pack` and install the file. `[id]` is the
package's ID, needed after a registry URL; for the other sources, core then checks the manifest has
it.

| Flag | What it does |
| --- | --- |
| `--registry <value>` | the registry to install from (default: the first that has it; a registry that cannot be read stops the search) |
| `--replace` | replace the package when it is installed from another source, or with other files at the same version |
| `--sha256 <digest>` | agree to install the unverified package whose digest (sha256, in hex) core showed in its consent text or gate, for agents and scripts that run without a terminal (may be repeated) |
| `--unverified` | install it even when no key core trusts vouches for it, without asking on a terminal; with no terminal, use `--sha256` (it runs as you and can read pluxy's keys and every account's sign-in) |
| `--version <release>` | the release to install, such as 1.2.0 (default: the newest this core can run) |

A package no key core trusts vouches for is unverified: everything from a git repository, a folder or
a package file, and from a registry whose index is not signed by a trusted key. Before installing
one, `pluxy` first asks core to install it with no consent. Core answers with what the package is
(its ID, version, what it adds and asks for, its `sha256` digest, and its commit for a git
repository), and `pluxy` shows that and what an unverified program can do, then asks `Install it? [y/N]`.
It then installs exactly what was shown: if the folder, the git repository, the file or the registry's release changed
in between, core refuses and exits 6. How the consent is given:

- On a terminal, `y` at the question agrees, and so does `--unverified` (the facts are shown, and
  nothing is asked).
- `--sha256 <digest>` agrees to the package whose digest is that one, with or without a terminal.
  When core shows another digest, `pluxy` shows the facts and the digest core shows now, says the
  package may have changed since it was shown or the digest given is another package's, installs
  nothing and exits 6. When the digest matches, the facts are not shown again.
- With no terminal, or with `--json`, `pluxy` never asks. With none of those flags it shows the
  facts and exits 6. `--unverified` alone is not enough there: it exits 6 and says to run again with
  `--sha256 <digest>`.

With `--json`, `pluxy` prints nothing but the result; a refusal is the error on standard error,
`{"error": {"code", "message"}, "gate": {...}}`, whose `gate.sha256` is the digest to pass.

When the package adds a virtual model another enabled package also adds, a line on standard error says
which packages add it and which one requests for it go to; `pluxy ext enable` says the same.

Installing another version of an installed package keeps the old version as its previous version, which `pluxy ext rollback` switches back to.

#### Installing an unverified package without a terminal

An agent or a script cannot answer `Install it? [y/N]`, and `pluxy` never asks without a terminal. It
agrees to an unverified package in two runs, the second naming what the first showed:

1. Run the command as it is, with no consent flag: `pluxy ext install ./my-package`. Nothing is
   installed. It exits 6 and shows the package's facts, with its `Digest:`, and the flag to run again
   with. With `--json` the same is the error on standard error, with the digest in `gate.sha256`.
2. Read the facts, and if the package is what you meant to install, run the same command again with
   the digest: `pluxy ext install --sha256 <digest> ./my-package`.

The install is bound to that digest. If the folder, the git repository, the package file or the registry's release changed
after the first run, core now shows another digest: `pluxy` says so, installs nothing and exits 6,
and running it again with the new digest installs what core shows now. `pluxy ext try`,
`pluxy ext update`, `pluxy ext pin` and `pluxy setup apply` take `--sha256` the same way (give it more
than once to agree to several packages). `--unverified` agrees without a digest only on a terminal;
with no terminal it exits 6 and names the `--sha256` to use.

### `pluxy ext try <source> [id]`

Install a package for this run of core only: it is enabled and runs like an installed package, but
it is gone when core stops, unless `pluxy ext keep` keeps it. It takes the same sources and flags as
`pluxy ext install`, and asks the same way before trying an unverified package (`Try it until core
stops? [y/N]`). It prints that the trial lasts until core stops and that `pluxy ext keep <id>` keeps
it. Core refuses (exit 6) to try a package whose ID is installed already.

| Flag | What it does |
| --- | --- |
| `--registry <value>` | the registry to install from (default: the first that has it; a registry that cannot be read stops the search) |
| `--replace` | replace the package when it is installed from another source, or with other files at the same version |
| `--sha256 <digest>` | agree to install the unverified package whose digest (sha256, in hex) core showed in its consent text or gate, for agents and scripts that run without a terminal (may be repeated) |
| `--unverified` | install it even when no key core trusts vouches for it, without asking on a terminal; with no terminal, use `--sha256` (it runs as you and can read pluxy's keys and every account's sign-in) |
| `--version <release>` | the release to install, such as 1.2.0 (default: the newest this core can run) |

### `pluxy ext keep <id>`

Keep a package on trial: core copies it out of its trial folder and records it, so it stays
installed when core stops. A package that is not on trial stays as it is.

### `pluxy ext search <words>...`

Search every configured registry for packages whose ID, publisher (the part before `/`), title or
summary holds every word, ignoring case. It prints the same columns as `pluxy ext available`, says on
standard error which registries could not be read, and exits 5 when nothing matches.

| Flag | What it does |
| --- | --- |
| `--kind <value>` | only packages that add this kind, such as `provider` or `theme` |

### `pluxy ext new <folder>`

Write a new package into `<folder>`, which must be empty or not exist yet, and print the next steps.
It needs no core. `--kind` says what the package adds:

- `provider`: a Go module with `pluxy-extension.json` (programs under `bin/` for this platform and
  the other common ones, the protocol this core speaks), `main.go` (a provider on pluxy's SDK that
  answers its one model, `<name>-model`, with a fixed reply and calls no upstream) and `main_test.go`
  (run `go test` for pluxy's conformance kit). Its `go.mod` requires pluxy's SDK at this build's Go
  module version, the release tag or Go's pseudo-version for an untagged commit. Use `--sdk` to
  build against a checkout instead. A build without a module version requires `--sdk` (exit 2 if
  omitted). If `go mod tidy` fails, the files stay and pluxy explains how to continue.
- `theme`: a package with one theme, `themes/<name>.json`, that installs as it is.
- `hook`: a Go module like `provider`'s (the same `go.mod`, `--sdk` and `go mod tidy`), with
  `pluxy-extension.json` (one `request` `gate` hook, `blocked-word`, that asks only for the last message,
  with `budget_ms` 100 and `on_error` `pass`), `main.go` (its handler, which refuses a request whose
  last message holds the word `stopword` with status 403 and lets any other through) and `main_test.go`
  (pluxy's conformance kit and the handler's own tests; `go test` runs them).
- `router`: a Go module like `provider`'s, with a virtual model `auto` that sends every request to
  the model its settings name (`claude-sonnet-5-5` until changed) and a strategy `least-busy` that
  puts the account serving the fewest requests first, and `main_test.go` (the conformance kit and the
  routers' own tests).
- `command`: a Go module like `provider`'s, with one command named after the package (`<name>`, made a
  valid command name: lower case, digits and `-`, starting with a letter) that prints a greeting, takes
  `--json` and exits 2 on a flag it does not know, and `main_test.go` (the handler's own tests). After
  `pluxy ext dev <folder>`, `pluxy <name>` runs it. When the name is one of pluxy's own commands, the
  next steps say to run it with `pluxy ext run`.
- `rules`: a package with no program, only `pluxy-extension.json`, holding one `request` rule that
  refuses a request holding a PEM private key and installs as it is. Add or change rules in
  `contributes.rules`; `pluxy ext dev` reinstalls the package on each save.

| Flag | What it does |
| --- | --- |
| `--id <value>` | the package's ID, publisher/name (default: `local/` and the folder's name, in lower case) |
| `--kind <value>` | what the package adds: `provider`, `theme`, `rules`, `hook`, `router` or `command` |
| `--sdk <value>` | pluxy's repository root, for a provider, hook, router or command to build against instead of this build's Go module version |
| `--json` | print the package's ID, kind, folder and next steps as one JSON object on standard output; errors go to standard error as `{"error":{"code","message"}}` |

With `--json` it prints one JSON object on standard output and nothing on standard error:

| Field | What it holds |
| --- | --- |
| `id` | The package's ID. |
| `kind` | What the package adds. |
| `folder` | The package's folder, as an absolute path. |
| `next` | The next steps, as the text it prints without `--json`: first the `pluxy ext dev` command for the folder, then the lines for the kind. |
| `warnings` | Only when `go mod tidy` failed (the files stay): what failed and how to go on. |

### `pluxy ext dev <folder>`

Try a package folder in a core on this machine and reload it each time a file in it changes, the
loop for working on a package. It builds the folder first when it has a `go.mod` (`go build`, to the
manifest's program for this platform), installs it as a trial from the folder, and then looks for
changes every quarter second, leaving out `.git`, the built program and editor temporary files. A
change, once the files have been still for 300 ms, rebuilds and reinstalls only that package: other
packages keep running. A failed build prints the compiler's output, and the copy installed before
keeps running. The package's log lines (its stderr) are printed as they come, and standard error says
when it reloads and when its program fails. Ctrl-C (or `SIGTERM`) removes the trial and exits 130; a
trial kept meanwhile with `pluxy ext keep` stays. A core on another machine cannot read the folder:
the command says so, and `pluxy ext try <file>` with a package file from `pluxy-pack` works there.

### `pluxy ext keys`

The keys core trusts to vouch for packages: a registry whose index one of them signed shows its
packages as verified. `KIND` is `pluxy's own` for the key built into core, `yours` for one you
added.

### `pluxy ext keys add <name> <key>`

Trust a key to vouch for packages: give the public key line `pluxy-pack -keygen` printed, or its
`.pub` file. `<name>` is what `pluxy ext list` shows, as in `Verified by <name>`.

### `pluxy ext keys remove <name>`

Stop trusting a key. Packages already installed keep the trust they were installed with.

### `pluxy ext enable <id>`

Start routing to an installed package.

### `pluxy ext disable <id>`

Stop routing to an installed package.

### `pluxy ext remove <id>`

Remove a package's files, those of its previous version too, the settings it kept (`pluxy ext settings`) and the data it kept in core's `state/tool-data` folder; its accounts stay, and show `no_provider` in `pluxy account list` until the package is installed again (on a device, an account its home lends gets its package installed again by itself when pluxy vouches for it; see [link.md](link.md#accounts-a-home-lends)). A coding-tool add-on whose tool is still connected keeps that data, which holds the settings that `pluxy tool disconnect` puts back: the command then says so and fails; disconnect the tool, then remove the package again. The settings stay when the config runs an extension with the same ID from `extension.manifest`, which uses them, and under a `config.yaml` for the prompt-cache keeper, so core does not install it again from that file. When the package is removed but its settings are not, the command says so; run it again to remove them.

### `pluxy ext update [id...]`

Check the registries for updates now, then install every update offered, or only those of the packages named. A package is checked when it came from a registry, a registry URL or a GitHub release, and is not pinned; one installed from git, a folder or a package file never is. Core offers the first release the index lists above the installed version that runs here, is not revoked and has a higher version by [Semantic Versioning](https://semver.org/#spec-item-11) order, and nothing when the index no longer lists the installed version or a version is not of the `MAJOR.MINOR.PATCH` form. A package that was rolled back is not offered the version it was rolled back from again.

| Flag | What it does |
| --- | --- |
| `--check` | only check for updates and list them; install nothing |
| `--sha256 <digest>` | agree to install the unverified package whose digest (sha256, in hex) core showed in its consent text or gate, for agents and scripts that run without a terminal (may be repeated) |
| `--unverified` | install an update even when no key core trusts vouches for it, without asking on a terminal; with no terminal, use `--sha256` |

`--check` prints a table of `ID`, `INSTALLED`, `UPDATE` and `TRUST` and the time of the check, or `No updates`. A registry that could not be read is reported on standard error. An update whose new release is unverified goes through the same question as `pluxy ext install`: it shows what the package is and asks `Install it? [y/N]`, and when standard input is not a terminal it exits 6 unless the digest it shows is given with `--sha256`. Each update is decided on its own: one that is not agreed to is reported and the others are still installed. Naming a package with no update offered exits 5. When some updates fail the others are still installed, each failure is reported once, the last line says how many were not installed (with `--json`, an error object with the last failure's code), and the exit code is that of the last failure. With `--json` it prints `{"packages": [...]}`, the packages installed. A check you ask for never installs anything by itself; core installs updates on its own only as [`packages.auto_update`](config.md#packages) says.

### `pluxy ext rollback <id>`

Switch a package back to the version it had before its last update. When the package is enabled, the previous version must start before core switches to it; when it does not, the current version stays. For a previous version installed from a registry, a registry URL or a GitHub release, core first reads that source's index for revocations. Core refuses when there is no previous version, when it was revoked, or when its files are missing or changed since it was installed (exit 6). When the index cannot be read, core rolls back on the revocations it already knew of and the command says so on standard error. The package keeps its enabled and pinned state, and `pluxy ext list` then shows it as rolled back.

### `pluxy ext pin <id>[@<version>]`

Keep a package at its version: core never offers it an update and never installs one. With `@<version>`, core first installs that version from the package's own source, which is refused for a package installed from git, a folder or a package file.

| Flag | What it does |
| --- | --- |
| `--sha256 <digest>` | agree to install the unverified package whose digest (sha256, in hex) core showed in its consent text or gate, for agents and scripts that run without a terminal (may be repeated) |
| `--unverified` | install the version even when no key core trusts vouches for it, without asking on a terminal; with no terminal, use `--sha256` |

### `pluxy ext unpin <id>`

Let a pinned package be offered updates again.

### `pluxy ext settings <package> [name=value]...`

Show or change the settings a package's manifest declares ([`GET` and `PATCH /extensions/{id}/config`](management-api.md#core); the web panel's form for them). Core must run the package; one that does not, or has no settings, exits 5.

With no `name=value`, it prints a table of each setting's `NAME`, `TYPE`, `VALUE` and `ABOUT` (its title and description, and `(required)`). The value of a write-only setting (a key or a token) is never shown: the table says `(set)` or `(not set)`. With `--json` it prints core's reply: the schema, the `values` and, for write-only settings, only the names in `set`.

With `name=value` pairs it changes those settings, all or none, and prints the table afterwards. A value is read by the setting's type: text for a string, a whole number for an integer, a number, `true` or `false` for a boolean. `name=` with nothing after the `=` clears the setting, so it falls back to its default, if it has one. A name given twice, or a word without `=`, exits 2 and sends nothing. A name the package does not declare, or a value its setting does not take (too large, not in the list of allowed values, not a number), is refused by core with its message and exit 6, and nothing changes.

`name=-` reads that value from standard input, one line for each `-`, in the order given, so a write-only value need not appear in the command line or in the shell history. On a terminal pluxy asks for it and, for a write-only setting, does not show what you type, as `pluxy account add` does: when it cannot turn echo off it does not read the value, says so and exits 2, so pipe it in instead. Standard input with no line, an empty line or a line over 1 MiB exits 2. With `--json` on a terminal nothing is asked and it exits 2.

```
printf '%s\n' "$KEY" | pluxy ext settings pluxy/claude api_key=- timeout=30
```

## Extension commands

An installed package that is turned on can add commands. They run in the package's program on
core's machine, never in `pluxy` itself, and they have no standard input: a command never waits for
an answer, so what it would ask comes as a flag. `pluxy ext commands` lists them and
`pluxy help` shows them after pluxy's own.

### `pluxy <name> [args]...`

Run the extension command `<name>`, when `<name>` is not one of pluxy's own commands or groups
(these always win: `pluxy help` marks an extension command they hide). Every word after `<name>`
goes to the command unchanged, including `--json`, `--help`, `--` and flags that look like
pluxy's own such as `--url`; the command's flags are its own. Because no word is pluxy's, the core is
found as a command with no flags finds it: `PLUXY_URL` and `PLUXY_MANAGEMENT_KEY`, else the config in
pluxy's home, else the desktop app's core, on the same terms and with the same notice as under
[Flags every client command takes](#flags-every-client-command-takes).
To pass `--url`, `--key` or `--config` after the name, use `pluxy ext run`; before the name they are pluxy's, as for any command (`pluxy --url <address> --key <key> <name> [args]...`), and `--json` before the name is passed to the command as its first word.

If two packages have a command of this name, pluxy exits 2 and the message names the packages; run
the one you want with `pluxy ext run <package> <name>`.

What the command prints reaches the same streams as it wrote to, as it writes it, and pluxy exits with the
command's exit code. The command is told whether its output goes to a terminal (so it can use colour or
a progress line); it is not when standard output is not a terminal or `--json` is among the words
(before a `--`).

When standard output is a terminal, pluxy shows the command's text as it shows other text from
outside: a control character is shown escaped (such as `\x1b`), except newline, tab, carriage return,
the colour sequences (`ESC [` digits and `;` then `m`) and erase-line (`ESC [` digits then `K`). A
sequence that arrives in two pieces is still recognised. When standard output or standard error is not a
terminal, its bytes are the command's, unchanged.

Ctrl-C, `SIGTERM` and `SIGHUP` cancel the run on core, and pluxy exits 130 with no message.

| Exit | When |
| --- | --- |
| the command's own, 0 to 255 | the command ended with an exit code |
| 1 | the command ended with an error and no exit code (it ran past its time limit or its program crashed): `pluxy: <command>: <message>`; also core could not start it (503) or has too many runs of it going (429) |
| 2 | no enabled package has the command called by its name (`pluxy: unknown command "<name>"; pluxy help lists the commands`, with the pluxy commands whose names are close to it); the name is in more than one package; an argument is not valid UTF-8; no config or address says where core is; or core refused the request as invalid |
| 3 | no core answered: the message says no core is listening and so pluxy could not look for an extension command of that name; or the connection to core ended before the command did |
| 4 | the management key is missing or wrong (the same message as for any command) |
| 5 | `pluxy ext run <package> <command>` names a command the package does not have |
| 130 | Ctrl-C, `SIGTERM` or `SIGHUP` |

When `--json` is among the words, pluxy's own errors go to standard error as the error object
other commands print, `{"error":{"code":"...","message":"..."}}`; the command's output is still its own.
If no config or address can be found, pluxy says it could not look for an extension command and exits 2.

### `pluxy ext run <package> <command> [args]...`

Run `<command>` of the package with this ID, the way `pluxy <name>` does, but naming the package.
Use it when two packages have the same command name, when a package's command has the name of one of
pluxy's own, or to pass pluxy's flags. pluxy's own flags (`--url`, `--key`, `--config`, `--verbose`,
`--json`) go before `<package>` or before `ext run`; every word after `<command>` goes to the command unchanged, including a
`--` and flags with pluxy's names. With `--json` before the package, or among the command's words, pluxy's
own errors are JSON.

Exit codes and output are those of `pluxy <name>`. A package or command that does not exist exits 2
with core's message.

### `pluxy ext commands`

The commands of the packages that are turned on, from `GET /extensions/commands`, sorted by name:
`NAME` (the name and its usage), `PACKAGE` (its ID) and `SUMMARY`. With none, it prints
`No extension commands.`. `--json` prints core's reply.

## Usage

### `pluxy usage`

Request and token totals, broken down by model, account, key, provider or device. `--by key` names each key
as `label (id)` and adds a last row, `(no client key)`, for requests that came with no client key (the
requests packages make through core); `--by account` adds `(no account)` and `--by provider` adds
`(no provider)` for requests no account or provider took, so the rows add up to the totals; `--by
device`, on a home, names each linked device that sent usage records ([link.md](link.md#usage-a-device-sends-its-home))
and adds `(this pluxy)` for the requests this pluxy served itself; in `--json`
those requests stay in the totals and in no breakdown group. A second line gives the
cost: what requests on API keys cost, what requests on subscriptions (sign-in accounts) would have
cost at the provider's API prices (`$3.10 at API prices, covered by your subscriptions`: the subscription did not charge it), how many requests have no
known price, and the average time to first token. Money reads as in the panel: `$25.00` with two decimals, more digits only below a cent (`$0.0042`, and `<$0.0001` under that). The table has `COST`, `SUB AT API PRICES` and
`FIRST TOKEN` (the average) for each row; `COST` says `no price` when no request of the row had a
known price, and adds how many had none when only some did. Prices and how a cost is worked out:
[management-api.md](management-api.md#usage).

| Flag | What it does |
| --- | --- |
| `--account <value>` | only this account |
| `--bucket <span\|count>` | time bucket size for the series, such as `1h`, `1d`, or `auto` |
| `--buckets <n>` | target number of time buckets for the series (default: core's, 30) |
| `--by <value>` | breakdown to show: model, account, key, provider or device (default: model) |
| `--client-key <value>` | only this client key ID |
| `--device <value>` | only this device's requests, by its name or ID; this pluxy's own name or core id for the requests it served itself. A name two devices share is refused, and the command lists their core IDs |
| `--failed <true\|false>` | which requests to keep, true\|false: only failed ones (true) or only successful ones (false) |
| `--model <value>` | only this model |
| `--provider <value>` | only this provider (extension) |
| `--since <value>` | from this time (RFC 3339) or this long ago (such as 24h or 7d) |
| `--until <value>` | up to this time (RFC 3339) |

### `pluxy usage events`

Recorded requests, oldest first, or newest first with --before or --last. `--last <n>` is the newest
`n` events, newest first, and takes the filters: `pluxy usage events --failed true --last 1` is the
newest failure. It is the same as `--before 0 --limit <n>`, so it cannot be combined with `--after`,
`--before` or `--limit` (exit 2). `TRACE` is the request's trace ID, the one `pluxy log request <id>`
takes (`-` for a request recorded before core kept it for every request). The KEY column names the client key
a request came with as `label (id)` when it has a label, or `package <id>` for a request a package made through core.
On a home, when the page holds requests its devices served, a `DEVICE` column names the device of
each, and `(this pluxy)` for the home's own ([link.md](link.md#usage-a-device-sends-its-home)). `FIRST TOKEN` is
the time to first token (`-` when the request had no output). `COST` is the request's cost, with
`sub` after it for a subscription request priced at API prices; `no price` when core has no price for
the model, `-` when there is nothing to price.

When any event listed failed with a message, the table ends with `ERROR`, the message the client was
sent (one line, at most 300 characters, with secrets removed), and when any event told the client when
to try again, with `RETRY AT` before it: that time in your local time, from `Retry-After` or, when
every account is out of quota, the time quota comes back. Both are `-` for a request that has none.
`--json` prints core's reply as it is, where each event's `error` and `retry_at` are in
[`GET /usage/events`](management-api.md#usage).

| Flag | What it does |
| --- | --- |
| `--account <value>` | only this account |
| `--after <seq>` | oldest first: only events with seq above this |
| `--before <seq>` | newest first: only events with seq below this (0 or no value for the latest page) |
| `--client-key <value>` | only this client key ID |
| `--device <value>` | only this device's requests, by its name or ID; this pluxy's own name or core id for the requests it served itself. A name two devices share is refused, and the command lists their core IDs |
| `--error-code <value>` | only requests that failed with this error code, such as rate_limit (separate several with commas) |
| `--failed <true\|false>` | which requests to keep, true\|false: only failed ones (true) or only successful ones (false) |
| `--last <n>` | the newest n events, newest first (1 or greater; not with --after, --before or --limit) |
| `--limit <n>` | at most this many events (0 or greater; default: core's, 100; negative values exit 2) |
| `--model <value>` | only this model |
| `--provider <value>` | only this provider (extension) |
| `--since <value>` | from this time (RFC 3339) or this long ago (such as 24h or 7d) |
| `--until <value>` | up to this time (RFC 3339) |

### `pluxy usage export`

The recorded requests as CSV on standard output, newest first, as the panel's Export writes them.
After `Trace ID` come `First token` (milliseconds), `Cost (USD)` (requests on API keys and other
accounts that are not sign-ins) and `Subscription at API prices (USD)`; a cell is empty when the value
is unknown.

With `--format jsonl` it writes every record core keeps in its usage files (`usage.keep_days`), oldest
first, one JSON object per line, with every field (cost, price and time to first token included):
the file `pluxy usage import` reads back, for moving usage history to another core.

| Flag | What it does |
| --- | --- |
| `--account <value>` | only this account |
| `--client-key <value>` | only this client key ID |
| `--device <value>` | only this device's requests, by its name or ID; this pluxy's own name or core id for the requests it served itself. A name two devices share is refused, and the command lists their core IDs |
| `--error-code <value>` | only requests that failed with this error code, such as rate_limit (separate several with commas) |
| `--failed <true\|false>` | which requests to keep, true\|false: only failed ones (true) or only successful ones (false) |
| `--format <value>` | csv, or jsonl for every kept record as JSON lines (default: csv) |
| `--model <value>` | only this model |
| `--provider <value>` | only this provider (extension) |
| `--since <value>` | from this time (RFC 3339) or this long ago (such as 24h or 7d) |
| `--until <value>` | up to this time (RFC 3339) |

### `pluxy usage import <file>`

Adds the records of a `pluxy usage export --format jsonl` file (`-` reads standard input) to core's
usage, 500 at a time, and prints how many were imported, how many core already had, and how many were
older than `usage.keep_days` and left out. Each keeps the cost and time to first token it was recorded
with. They count in `pluxy usage` at once and are in `pluxy usage export --format jsonl`;
`pluxy usage events` and the CSV export list only requests this core and its devices served, so they do not list
imported records. A line that is not JSON stops it before that batch is sent, and a record core
refuses (no timestamp, dated ahead of core's clock, a negative count) stops it with that batch
refused, both with exit 2; batches sent before stay imported, and importing the same file again
skips them.

## Logs

### `pluxy log show`

Lines of core's log files. While core is not writing its log to a file it prints `core is not writing its log to a file. Turn it on with: pluxy settings set logs.to_file=true` on standard error and exits 1.

| Flag | What it does |
| --- | --- |
| `--after <unix-seconds>` | only lines after this time, in unix-seconds as a reply's latest-timestamp gives it |
| `--limit <n>` | at most this many lines (0 or greater; default: core's, 1000; negative values exit 2) |

### `pluxy log errors [name]`

The error logs, or one error log's text.

### `pluxy log request <id>`

The request log of the request with a trace ID.

### `pluxy log clear`

Empty main.log and delete its rotated files; request logs and error logs stay. While core is not writing its log to a file it prints the same hint as `pluxy log show` and exits 6, as it does for any change core refuses.

## Keys

### `pluxy key list`

The client keys, masked, with where each comes from: `this pluxy`, or `from home` on a device
linked to a home, whose client keys work there too ([link.md](link.md#keys-a-home-shares)). A
device refuses `pluxy key show`, `pluxy key set` and `pluxy key remove` of a key from its home
(exit 6): change it on the home.

### `pluxy key add`

Add a new client key and print it.

| Flag | What it does |
| --- | --- |
| `--label <value>` | a name for the key, such as the tool that uses it (one line, at most 64 characters) |
| `--if-match <hash>` | change the config only while its version is this hash (see [the flags above](#flags-every-client-command-takes)) |

### `pluxy key set <id> label=<name>`

Name a client key, or take its name off with `label=null`. The name shows in `pluxy key list` and in
`pluxy usage --by key`. Takes `--if-match`.

### `pluxy key show <id>`

Print a client key, to point a tool at core with it.

### `pluxy key remove <id>`

Remove a client key.

### `pluxy key quota list`

The quota keys, masked: keys that read pluxy's quota and nothing else. On a device, the home's quota
keys are listed too, `from home`, and are refused for `show`, `set` and `remove` as client keys are.

### `pluxy key quota add`

Add a key that can only read pluxy's quota, for an outside tool, and print it. Give the tool the address `pluxy outside-tool` prints with it.

| Flag | What it does |
| --- | --- |
| `--if-match <hash>` | change the config only while its version is this hash (see [the flags above](#flags-every-client-command-takes)) |
| `--label <value>` | a name for the key, such as the tool that reads with it |

### `pluxy key quota show <id>`

Print a quota key, to give it to an outside tool.

### `pluxy key quota set <id> label=<name>`

Name a quota key, or take its name off with `label=null`. Takes `--if-match`.

### `pluxy key quota remove <id>`

Remove a quota key: the tool that reads with it stops reading. Takes `--if-match`.

### `pluxy key agent list`

The agent keys, masked: keys a coding agent reaches pluxy's agent tools with over HTTP, at `/mcp`
([An agent on another computer](#an-agent-on-another-computer)). They belong to this pluxy: a home
does not share them with its devices.

### `pluxy key agent add`

Add a key that reaches pluxy's read-only agent tools over HTTP at `/mcp` and nothing else, and print
it. Its standard error names the address to give with it.

| Flag | What it does |
| --- | --- |
| `--if-match <hash>` | change the config only while its version is this hash (see [the flags above](#flags-every-client-command-takes)) |
| `--label <value>` | a name for the key, such as the agent or computer that uses it |

### `pluxy key agent show <id>`

Print an agent key, to give it to a coding agent.

### `pluxy key agent set <id> label=<name>`

Name an agent key, or take its name off with `label=null`. Takes `--if-match`.

### `pluxy key agent remove <id>`

Remove an agent key: the agent that uses it gets 401 from then on. Takes `--if-match`.

### `pluxy key management`

Where the management key the pluxy commands use comes from; --show-key prints it when they hold it.

| Flag | What it does |
| --- | --- |
| `--show-key` | print the management key on standard output, when this command holds it (rotate-management: the new key, once) |

### `pluxy key rotate-management`

Replace the management key with a new one, of which pluxy keeps only a hash; --show-key prints it once.

| Flag | What it does |
| --- | --- |
| `--show-key` | print the management key on standard output, when this command holds it (rotate-management: the new key, once) |
| `--yes` | rotate without asking |

## Themes

### `pluxy theme list`

The selected theme, the built-in themes, stored themes and the themes of enabled packages. `SOURCE` is
`built-in` for `pluxy/default`, `pluxy/atelier`, `pluxy/midnight`, `pluxy/paper` and `pluxy/terminal`, `stored` for a theme added with
`pluxy theme add` and `package` for a package's theme, whose ID is `<publisher>/<name>/<theme>`.

### `pluxy theme show <id>`

A stored or package theme's JSON.

### `pluxy theme add <file>`

Store a theme JSON file.

| Flag | What it does |
| --- | --- |
| `--id <value>` | theme ID (publisher/name) |

### `pluxy theme remove <id>`

Remove a stored theme. A package's theme is read only: disable or remove the package
(`pluxy ext disable`, `pluxy ext remove`) to take its themes away.

### `pluxy theme set <id>`

Select a theme ID. A theme core does not know, `pluxy/nonexistent` too, is exit 5 and the selection stays.

### `pluxy theme clear`

Clear the selected theme.

### `pluxy appearance`

The look every panel and app window of this core follows, from [`GET /appearance`](management-api.md#themes):
`theme`, `mode` (`system`, `light` or `dark`), `plans` (the plan badges' look: `accent`, `metal` or
`ink`), `density` and `layout.frame`, `layout.nav`, `layout.list`, `layout.detail`, `layout.width` and
`layout.tabs`, with `-` for what the theme decides. Core keeps them, so the panel and the app show the
same wherever they run; a window's own CSS stays in that window.

### `pluxy appearance set <name=value>...`

Change them: `mode=dark`, `plans=metal`, `density=0.8`, `layout.list=cards`, `theme=pluxy/paper`.
`null` puts a name back to the theme's own. A name or value core does not take is exit 2, and all the
pairs change or none. It prints the look afterwards, as `pluxy appearance` does. Windows already open
pick it up when they come to the front.

