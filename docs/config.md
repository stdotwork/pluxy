# Configuration reference

Core reads one config file. This page lists where that file is, every key core reads, every
`PLUXY_` environment variable, what a reload applies, and how a CLIProxyAPI `config.yaml` is read.
Code: the `Config` type and `ParseConfig` in `internal/server/config.go`.

Times ending in `_ms` are milliseconds. A key with no default is unset. A key written as
`a.b` is key `b` of object `a`.

## Where the config is

### pluxy's home

pluxy's home is the folder that holds `config.json` and the folders core makes beside it
(see [Folders beside the config](#folders-beside-the-config)).

| System | Folder |
| --- | --- |
| Linux and other Unix systems | `$XDG_DATA_HOME/pluxy`; `~/.local/share/pluxy` when `XDG_DATA_HOME` is unset or not an absolute path |
| macOS | `~/Library/Application Support/pluxy` |
| Windows | `%LOCALAPPDATA%\pluxy` |

`PLUXY_HOME` names another folder instead; it must be an absolute path, and a relative one is an
error. `pluxy help` prints the folder. Code: `internal/home`.

### Which `config.json` is used

Without `-config` (or `--config`), pluxy looks for `config.json` in pluxy's home first. A
`config.json` in the current folder is read only when `-config config.json` names it: a file that
merely sits in the folder you work in, such as a repository someone else controls, is never taken
in place of your own config. When that file is a regular file (not a link) of at most 1 MiB, a JSON
object holding a key of a pluxy config, `pluxy serve` logs
`config: <path>, in this folder, was not used: pluxy serve -config config.json serves it`, and
`pluxy status --verbose` says it was not read.

- `pluxy serve` serves it and logs `config: <path> (pluxy's home)`. When the file does not exist, it
  writes a first config (see [A first config](#a-first-config)).
- `pluxy init` writes a first config at the same path and never replaces a file.
- Client commands such as `pluxy status` take core's address and
  management key, each, from the first of: `--url` and `--key`; `PLUXY_URL` and
  `PLUXY_MANAGEMENT_KEY`; the config file. From the config file, the key is the config's own while it
  is still in clear (core has not loaded the file since), and otherwise core's local key,
  `state/local-management-key` beside the config, which core writes at each start
  ([management-api.md](management-api.md#where-the-key-is-kept)). Either key is sent only to a
  loopback address, `localhost` or an IP address of this computer, from `--url`, `PLUXY_URL` or the
  config's `listen`, and the local key is read only from a private regular file ([cli.md](cli.md)). `--verbose`
  prints where each came from.
- Nothing is moved or copied into pluxy's home. A core started with `-config` keeps its files
  beside that config.
- When the desktop app runs its own core, it keeps `core/config.json` in the app's data folder
  (on Linux, usually `~/.local/share/dev.pluxy.desktop/core/config.json`). If pluxy's home has
  no config and you didn't set `PLUXY_HOME`, `--config`, `--url` or `PLUXY_URL`, client commands
  such as `pluxy status` and `pluxy stop` use that core and say so on standard error.
  [The CLI reference](cli.md#flags-every-client-command-takes) lists the exceptions.
  With only the app's config present, a plain `pluxy serve` exits 1 and tells you how to
  serve that config or create a separate one with `pluxy init`.

### A first config

`pluxy serve` (when there is no config at its path) and `pluxy init [-config file] [-port n]`
write this file as JSON, mode 0600:

```json
{
  "listen": "127.0.0.1:7589",
  "client_keys": ["<a new random key>"],
  "management_key": "<a bcrypt hash of a new random key>"
}
```

The management key itself is written nowhere. `pluxy init` shows it once when its standard output is
a terminal, and `pluxy serve` shows it once, with the panel's address, when it writes the first config
and its standard error is a terminal; the log never holds it. Otherwise (the app, a service, a pipe)
nothing shows it and the log names `pluxy key rotate-management --show-key`, which makes a new key and
shows it once. The `pluxy` commands on this
computer need no key while core runs: they use core's local key.

The port is 7589, or the next free one (7590, 7591 and so on, up to 64 tries) when 7589 is taken, and a free port only when none of those is; `-port 0` always picks a free port, and `pluxy serve -port <n>` or `-listen <address>` writes the first config with that port or address. A free port
is one from 20000 to 32767 outside the range the system gives outgoing connections, so no connection
on this computer holds it when core starts again later; only when none there is free is it any free
port. `PLUXY_INIT_PORT` sets the port of the file `pluxy serve`, `pluxy setup` and `pluxy service install` write (`PLUXY_INIT_LISTEN` its address and
port, `PLUXY_INIT_PAGES_LISTEN` the address and port of its extension pages). A first config is never YAML.
A `.yaml` or `.yml` path is refused.

Before it writes, pluxy checks the folder the file goes into. A missing folder is made with mode
0700 (Windows: private access list). A folder that exists is refused, with exit 1 and nothing
written, when it is a link, is owned by another user, or (Linux and macOS) is writable by others, or by a
group that is not one of your own: a folder made under umask 0002 (group-writable, group yours)
is accepted. Only that folder is checked, not its parents. Windows gives a folder that other accounts can
open the private access list instead of refusing it. A config that already exists is used without
the check.

### Folders beside the config

Core makes these folders in the config file's folder:

| Folder | Mode | What it holds |
| --- | --- | --- |
| `credentials` | 0700, files 0600 | Accounts added by sign-in and their credentials, as plain `.json` files, not encrypted. Named by `credentials_dir`. On Linux, macOS, the BSDs and Windows, the core that uses the folder holds its `.lock` file while it runs; a second core on the same folder does not start, and names the first one's process. A home also keeps `.moves-taken` there, the moves of accounts its devices moved to it that it has since removed ([link.md](link.md#moving-a-sign-in-to-the-home)). |
| `packages` | 0755 | Installed extension packages. Named by `packages.dir`. |
| `packages/.settings` | 0700, files 0600 | Each extension's own settings, as `<publisher>/<name>.json`. They are not in `config.json`. |
| `packages/.state` | 0700, files 0600 | Each package's own state, written with its program's `state.*` host calls ([protocol.md](protocol.md#host-calls)): one file per key in `<publisher>/<name>/`, named by the SHA-256 of the key. It stays while the package is turned off and across upgrades, and is deleted when the package is removed: core first moves the package's folder aside, to `.removed-<random>` in its publisher's folder, so a package installed again never reads it, then deletes it; whatever it cannot delete then, it deletes when it next starts or removes another package. Core reads and writes no state through a symbolic link: not the folder itself, a publisher's or package's folder in it, nor a key's file. |
| `logs` | 0700, files 0600 | `main.log` and its rotations, request logs and error logs. |
| `usage` | 0700, files 0600 | The usage record's day files and summaries. |
| `state` | 0700, files 0600 | `local-management-key` (core's local key, written anew at each start and removed at a clean stop; see [management-api.md](management-api.md#where-the-key-is-kept)), `routing.json` (routing blocks), `account-key` and `key-id.key` (the keys that make account public IDs and client key IDs), `themes`, `appearance.json` (the look every panel and app window follows: light or dark, plan badges, density and layout; see [management-api.md](management-api.md#themes)), `config-history/` (one file each: the last 50 versions of the config file, without the client, quota and agent keys and the management key, and in its `settings` folder, numbered from 1000000001 on, the last 50 versions of signed-in accounts' settings and of the appearance, without any secret; see [management-api.md](management-api.md#changing-the-config)), `setup.json`, `catalogue.json` (the model catalogue), `extensions.json` (each package's check, kept while it is turned off), `updates.json` (the last check for package updates), `signedtimes.json` (the signing time and key of the newest index read from each registry signed by a trusted key, by the SHA-256 of its URL; see [protocol.md](protocol.md#signed-indexes)), `counters.json` (each package's daily counts behind its UI pieces, for 8 days), `checks.json` (account check results), `devices.json` (on a home: its linked devices, each with its link token's SHA-256; see [link.md](link.md)), `home-link.json` (on a device: its home's address and the link token), `tailscale-share.json` (while core is shared on the tailnet: the port, scheme and address of the route pluxy set up in `tailscale serve`, so it removes only its own; see [cli.md](cli.md#pluxy-network-share-method)), `home-keys.json` (on a device: the hashes, IDs, labels and masked forms of its home's client keys and quota keys; see [link.md](link.md#keys-a-home-shares)), `home-settings.json` (on a device: the routing, model names and installed extensions its home manages; see [link.md](link.md#settings-a-home-manages)), `link-ended.json` (on a pluxy that was a device or asked to be one: why its last link or link request ended, until a home accepts a new link request), `quota.json` (each account's last quota reading) and `quota-history.jsonl` (the readings kept for 30 days, at most 64 MiB; see [management-api.md](management-api.md#quota-readings)), `models.json` (each account's last model list), `bindings.json` (which account holds each file, upload, batch, stored response, video and Gemini resource core has seen, so later calls on it go there after a restart too), `turned-off.json` (the accounts set in this config that a person turned off, with `pluxy account disable`, the panel or `PATCH /accounts/{id}`; an account turned off here stays off across a reload and a restart, and `pluxy account enable` turns it on), and while pluxy has taken a CLIProxyAPI setup's place `cpa-switch.json`, with `cpa-switch-back.json` and `cpa-switch-backup/` after switching back ([management-api.md](management-api.md#switch-from-cliproxyapi)). |

### Updating pluxy

A pluxy that is updated starts on the folders the earlier one left, and nothing in them is for a person
to fix by hand. The files in `state/` that an earlier pluxy wrote in a form this one no longer writes
are read and saved in the current form when core starts, each logged as `migrate:` in `main.log`:

- `routing.json` written before it carried a version (`"v"`), whose blocks stay.
- `cpa-switch.json` of format 1. Its linked sign-ins have no fingerprint to hand back by, so switching
  back leaves those auth files as CLIProxyAPI has them.
- The record of a Claude Code or Codex connect that an earlier pluxy kept itself (`state/tools/<id>.json`
  of format 0, or one an earlier core had set aside as `<id>.earlier.json`) is given to the tool's add-on
  ([management-api.md](management-api.md#connect-and-disconnect-a-coding-tool)), so a disconnect puts the file back as it
  was. The add-on is installed from the packages that come with pluxy if it is not there.

A file written by a newer pluxy than the one that reads it (after going back to an older version) is left as
it is, and logged. `setup.json` and `turned-off.json` have had one form only.

### Secrets on disk

Core keeps only the management key as a hash. These are on disk in clear, readable by your user
only (the modes above, or an access list on Windows):

- sign-ins and API keys of accounts added by a login, in `credentials`;
- client keys, and the API keys of accounts set in the config, in the config file: pluxy shows a
  client key again when asked and writes it into the coding tools it connects;
- extensions' settings that hold a secret, in `packages/.settings`;
- the last 50 versions of the config file, in `state/config-history/`, which keep the API key of an
  account set in the config after it is taken out of the config (they never keep client, quota or
  agent keys or the management key); delete the folder to forget them. The versions of signed-in accounts' settings and of
  the appearance, in its `settings` folder, hold no secret: no sign-in, token or API key; each header
  and setting that holds a secret is kept only as a placeholder, and a proxy address with a login only
  as its scheme and host (as `GET /accounts` shows them);
- core's local key, in `state/local-management-key`, while core runs.

Core removes the keys and tokens it holds from its logs and request logs before it writes them, and
the usage record holds none.

Why they are not encrypted: core has to read them with nobody there to unlock anything (a
background service started at boot, a container, a machine you manage from elsewhere), so any key
that opened them would sit on the same disk, or in a system keyring that stays locked until you log
in. On Linux, a program running as your user can read an unlocked keyring as easily as these files.
What protects them is that only your user can read them and one core at a time uses them. Against a
stolen or copied disk, use full-disk encryption; keep pluxy's folder out of backups, synced folders
and folders you let other tools or agents read.

## Format

The file's name decides how it is read: a name ending in `.yaml` or `.yml` (any letter case) is read
with CLIProxyAPI's key names (see [config.yaml](#configyaml-with-cliproxyapi-key-names)); any other
name is read as the JSON below.

- A relative path (`credentials_dir`, `packages.dir`, `tls.cert`, `tls.key`, `extension.manifest`, a
  registry's local `url`) is relative to the config file's folder.
- A key core does not read is not an error. Each load logs one `warning:` line naming the file and
  the keys, with a suggestion when one is a typo (`routing.explian (did you mean "explain"?)`).
  Key names match in any letter case.
- A wrong type or a syntax error stops the load and names the key path, or the line and column.
- Core does not start without `listen`, at least one `client_keys` entry and `management_key`.
- A change made through the management API, the panel, the app or the `pluxy` command rewrites the
  file and keeps the order of its keys. The management API shows the file with every secret
  replaced by a placeholder ([management-api.md](management-api.md)).

Minimal config with one API-key account:

```json
{
  "listen": "127.0.0.1:7589",
  "client_keys": ["choose-a-client-key"],
  "management_key": "choose-a-management-key",
  "extensions": {
    "pluxy/openai-compatible": {
      "accounts": [
        {
          "id": "openrouter",
          "credential": {"kind": "api_key", "api_key": "<the provider's key>"},
          "settings": {"base_url": "https://openrouter.ai/api/v1"}
        }
      ]
    }
  }
}
```

## Keys

The keys below that you are likely to change while pluxy runs are also settings with the same
dotted name and unit, such as `routing.max_wait_ms` or `logs.to_file`: `pluxy settings list` prints
each with its value, default and what it does, `pluxy settings set routing.max_wait_ms=30000` changes
it, and the panel's settings pages show the name under each row. The full list, with which ones need
a restart, is in [management-api.md](management-api.md#settings).

### Top level

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `listen` | string | required | `host:port` of the client API, the management API and the web panel (at `/panel/`; a browser opening `/` is sent there). Needs a restart to change, except when the [switch from CLIProxyAPI](management-api.md#switch-from-cliproxyapi) moves it, which core applies at once. |
| `client_keys` | list of strings | at least one required | Keys clients send as a bearer token (the `Bearer` scheme in any letter case) or in `x-api-key`; Gemini clients may also use `x-goog-api-key` or the `key` query parameter. A request with a missing or wrong key gets a 401 with `X-Should-Retry: false`. Wrong client keys from another machine (not through a proxy on this machine that core cannot tell callers apart behind, other than Tailscale: a call Tailscale passes on counts at its tailnet device's address when core learns it, and on one count shared by all such calls when it does not, as [management-api.md](management-api.md#where-a-call-comes-from) says) are counted and blocked as wrong management keys are ([management-api.md](management-api.md), "Wrong keys"), on a count of their own: once blocked, every client request from that address that carries a key is 429 with a `Retry-After` header. A reload or management change that would leave the list empty is refused. On a device linked to a home, the home's client keys work as well ([link.md](link.md#keys-a-home-shares)); this list holds only the device's own. |
| `client_key_labels` | object | none | A label per client key, quota key or agent key, by key ID as `pluxy key list`, `pluxy key quota list` and `pluxy key agent list` show it. One line, at most 64 characters, not equal to any client key, quota key, agent key or the management key (checked against its hash). |
| `quota_keys` | list of strings | none | Keys that read pluxy's quota and nothing else, for outside tools such as T3 Code: core takes them only on `GET /v0/quota` ([management-api.md](management-api.md#quota-for-outside-tools)), sent as a client key is, and that route takes no client key. One that is empty, has leading or trailing whitespace, or is also a client key makes core refuse the file; one shorter than 16 characters, equal to the management key or listed more than once is a notice. `pluxy key quota add` and `pluxy outside-tool connect t3code` add one. They are left out of the config history, and a restore keeps the ones in use. |
| `agent_keys` | list of strings | none | Keys a coding agent on another computer reaches pluxy's read-only agent tools with, over MCP at `POST /mcp` ([management-api.md](management-api.md#agent-tools-over-http)), sent as `Authorization: Bearer <key>` or `x-api-key` (not as `x-goog-api-key` or `?key=`, which client keys also work as). Core takes them nowhere else, and `/mcp` takes no other key. One that is empty, has leading or trailing whitespace, or is also a client key or a quota key makes core refuse the file; one shorter than 16 characters, equal to the management key or listed more than once is a notice. `pluxy key agent add` adds one. They are left out of the config history, and a restore keeps the ones in use. A home does not share them with its devices. |
| `management_key` | string | required | A bcrypt hash of the key of the management API and the web panel. A key in clear also works: core replaces it with its hash when it loads the file (a key longer than 72 bytes stays in clear). See [management-api.md](management-api.md#where-the-key-is-kept). |
| `management_allow_remote` | bool | `false` | Serves the management API to clients on other machines. Off, a caller that is not on this machine gets a 403 `remote_disabled`. |
| `credentials_dir` | string | `credentials` | Folder of the credential store. Refused on reload when changed. |
| `extension` | object | none | One extension run from a manifest file. See [Extensions](#extensions). |
| `extensions` | object | none | Settings and accounts of installed packages, by package ID `publisher/name`. See [Extensions](#extensions). |
| `packages` | object | none | See [`packages`](#packages). |
| `models` | object | none | See [`models`](#models). |
| `update` | object | none | See [`update`](#update). |
| `routing` | object | none | See [`routing`](#routing). |
| `drop_policy` | string | `report` | When translating a request would drop part of it: `report` sends it and logs the loss; `reject` answers 400. |
| `token_count_estimate` | bool | `true` | When no account can count tokens for a model: `true` answers with core's own estimate, `false` answers with an error. |
| `extension_pages` | object | none | See [`extension_pages`](#extension_pages). |
| `cors` | object | none | See [`cors`](#cors). |
| `tools` | object | none | See [`tools`](#tools). |
| `tls` | object | none | See [`tls`](#tls). |
| `trusted_proxies` | list of strings | none | IP addresses and CIDR ranges of the proxies in front of core. |
| `proxy_url` | string | none | Outbound proxy of every account without its own: an `http`, `https`, `socks5` or `socks5h` URL, or `direct` or `none` for no proxy. Userinfo in it is kept secret. |
| `payload` | object | none | Rules that set, fill in or remove fields in JSON bodies sent upstream: lists `default`, `default-raw`, `override`, `override-raw`, `filter`. Code: `sdk/payload`. |
| `usage` | object | none | See [`usage`](#usage). |
| `logs` | object | none | See [`logs`](#logs). |
| `pprof` | object | none | See [`pprof`](#pprof). |

Client keys `your-api-key-1`, `your-api-key-2` and `your-api-key-3` are the example config's public
keys. With one in `client_keys`, core starts and logs a notice, but answers every request that
carries a configured key with a 403 (`unsafe_example_api_key`) until none is left. The management
API stays open.

Core also logs a notice (and shows it in `pluxy status` and `POST /config/validate`, without
refusing the config) for any `client_keys` entry that is shorter than 16 characters, listed more
than once, has leading or trailing whitespace (HTTP headers and `Bearer` auth trim surrounding
whitespace, so clients cannot send it in a header), or equals `management_key` (plain or hashed).
Notices identify entries by position and never include the key itself.

`trusted_proxies` finds the client address for logs. For a connection from a trusted proxy, core
reads all `X-Forwarded-For` lines as one list and takes the last address that is not a trusted
proxy, reading from the right (the first address when all are trusted). Without a usable
`X-Forwarded-For`, it takes the first `X-Real-IP`. A header with an entry that is not an IP address
is not used. Otherwise it takes the connection's address. From a connection that core sees
`tailscaled` pass on, core takes no client address from `X-Forwarded-For` or `X-Real-IP`, whatever
this list says: those headers are the tailnet device's own
([management-api.md](management-api.md#where-a-call-comes-from)).

`X-Forwarded-Proto: https` (its first entry), from any caller, makes `https://` the scheme of the
address core names in setup snippets, of the upload URL it gives a Gemini client that starts a
resumable file upload, and of the video URLs it gives back (`polling_url`, `unsigned_urls`); it
never turns `https` into `http`. For a connection from a trusted proxy, core also reads
`X-Forwarded-Host` for the host of the upload and video URLs. A core served under a path prefix
names them without the prefix: `X-Forwarded-Prefix` is not read. A proxy on this machine
that runs as root, such as Tailscale Serve, needs no entry here for wrong-key counts and setup
addresses: see [Where a call comes from](management-api.md#where-a-call-comes-from).

### `routing`

On a device linked to a home, the home's `routing` section takes the place of this one while the
link lasts, and the device keeps its own in its file for when the link ends
([link.md](link.md#settings-a-home-manages)).

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `strategy` | string | `soonest-reset` | `round-robin`, `weighted`, `fill-first`, `least-active` or `soonest-reset` (see below), or a strategy a package adds, as `<package>/<strategy>` (`pluxy strategy list` shows them). A package's strategy chooses among the free accounts of the highest priority when there are at least two; when it fails, is too slow, or its package is not installed or turned off, that request is routed with `soonest-reset`. |
| `max_attempts` | whole number | `0` | Most upstream attempts per request, counting the first. `0`: no fixed limit. |
| `max_accounts` | whole number | `0` | Most distinct accounts one request tries in a round. `0`: no limit. |
| `max_wait_ms` | whole number | `0` | Longest one request waits in total for a blocked account (with `request_retry`: before each extra round). `0`: never waits; when every account is blocked the request fails at once. 0 to 30 days. It does not cover a wait inside an extension once a reply has started: when Antigravity pauses a long reply and the request for its next part is refused with a 503 or 429 that asks for a wait of 5 seconds or less, `pluxy/antigravity` waits and asks again, up to 3 times. |
| `request_retry` | whole number | unset | Rounds after the first, each trying every eligible account again. Unset: rounds are bounded only by `max_attempts` and the wait. |
| `disable_cooling` | bool | `false` | Records no blocks after failures. An account's own value wins. |
| `pause_provider_after` | whole number | `5` | Failures in a row of one provider's upstream (a 5xx, an overload, a timeout or an unreachable upstream, on any of its accounts, each account counted once per request until the upstream answers it) after which pluxy stops sending it requests for a while (see below). `0`: never. |
| `max_provider_attempts` | whole number | `3` | Most attempts one request makes, in a round, that fail at one provider's upstream and move on to another account or pool member (an overload, a timeout or an unreachable upstream; a plain 5xx ends the request at once, except on a member of a [model pool](#model-pools), where it moves to the account's next member), counting every account that sends to it (see below); then the request moves to the next step of its fallback chain, or fails. An account's own refusal (a 401, a 429, a used-up limit) does not count. `0`: no limit. |
| `transient_error_cooldown_ms` | whole number | `0` | Block time of an upstream that failed with a 5xx or timeout (an extension that stopped answering too) and sent no `Retry-After`. `0`: back off from 1 second to 1 minute, doubling. Above `0`: block that long, up to 30 days. Below `0`: no block. |
| `nonstream_keepalive_ms` | whole number | `15000` | Keeps a request that is not streamed from looking dead while pluxy works on it: when this long passes without the answer, pluxy sends status 200 and a blank line, then another blank line each interval until the JSON answer follows (JSON allows leading whitespace). The count starts when the request arrives, with one exception: while an attempt is in flight that another account, pool member or fallback-chain step could still take over from if it fails, pluxy sends nothing. When no count is running, one starts when the request waits for a blocked account (`max_wait_ms`, or before a `request_retry` round), when the request's last attempt starts, or when an attempt's reply has begun (after which the request cannot move); a count already running goes on. An attempt is the last when, should it time out, routing would have nothing it could move the request to at once: no other account, pool member or chain step left that is free, untried and within `max_attempts`, `max_accounts`, `max_provider_attempts` and the timeouts allowed per upstream and per request, and none the failure itself would take out (a provider pause it would set off, or the same account or `endpoint` when the failure cools it: `disable_cooling` is off and `transient_error_cooldown_ms` is not below 0; a pool member's failure holds back only that member). So with one account, or while pluxy waits, the blank lines come as before; and when every attempt fails and the last one fails within this interval, the client gets the real error status and headers (such as 504 after timeouts, with `X-Pluxy-Account` and the other routing headers, and `Retry-After` where it applies). The cost: while an earlier attempt is silent the client hears nothing until that attempt's `header_ms` ends it (60 seconds by default, see `timeouts`). A client that drops a connection idle for less than that may give up before pluxy moves the request on; give such accounts a shorter `header_ms`, or give the client a longer timeout. Where routing cannot tell whether it will move on (for example when it would wait for a cooling account, or start another `request_retry` round), it counts the attempt as the last and keeps the connection alive. Once pluxy has started the reply to keep it open, an error that comes later arrives as the format's own error body (the same object the client would get with an error status, such as Anthropic's `{"type": "error", ...}`) under status 200, the request is recorded as failed with the error's code (usage events, logs, Activity), and headers decided after that point (`X-Pluxy-Account` and the other routing headers, rate-limit headers, `Retry-After`, `X-Should-Retry`) are not sent. Streamed requests, token counting and the other endpoints are not affected. `0` turns it off. 0 to 30 days. |
| `session_affinity` | object | on | Keeps each conversation on one account, so its prompt cache is reused. `{"enabled": false}` turns it off. `ttl_ms` (default `3600000`) is how long a conversation stays on its account after its last request, up to 30 days. A conversation is known by the session ID its tool sends (Claude Code, Codex, OpenCode and Kilo Code send one, and so do Pi and Roo Code on their OpenAI Responses routes and a client of xAI's API that sends `x-grok-conv-id`); a tool that sends none (Cline, and Pi and Roo Code on their other routes) gets one from the start of its system prompt, its messages up to the first reply and that reply, so requests that open with the same messages and reply share an account, while a request with no ID and no reply yet is placed by the routing strategy. A conversation cleared in Claude Code starts on the account it had, and so does one compacted by a tool that keeps the most recent turns, when that account can serve. Subagents of Claude Code, Codex and OpenCode send their parent's session ID, so they share its account for the same model; a Kilo Code subagent has its own ID and names its parent in `X-Parent-Session-Id`, so it starts on its parent's account for the same model. When the account goes out, the conversation moves once and stays where it moved. A session can also be pinned to one account, with [`pluxy session pin`](cli.md#pluxy-session-pin-session-account) or the agent tool `pin_session`: its requests for the models that account serves go to that account alone and fail while it cannot serve, instead of moving, and so do those of a sub-session that names it as its parent and has no pin of its own. The pin ends when it is unpinned, when its account is removed, when core restarts, or once the session sends no request for `ttl_ms`; it works while affinity is off too. Bindings and pins are kept in memory only. |
| `force_model_prefix` | bool | `false` | An account with a `prefix` serves its models only as `<prefix>/<model>` (a model named like the prefix is served under both names). |
| `quota_response_mode` | string | `usage-limit` | Whether the client is told when quota returns, when every account for the request is out of quota until a reset the upstream named. `usage-limit`: the error says when, as `resets_at` (Unix seconds) and `reset_seconds`; with the reset more than 5 minutes away it is the final usage-limit reply, which tells the client to stop until then (see [What client replies carry](management-api.md#what-client-replies-carry)). `retryable`: the plain 429, without the reset, that tells the client to retry: `Retry-After` (whole seconds until the reset, rounded up, at most 366 days) and `X-Should-Retry: true`, however far the reset is; a Responses WebSocket gets them in the `error` message's `headers`. Only a quota reset is told this way: other failures (an upstream error, a rate limit, a cooldown) reply over HTTP as they do in `usage-limit` mode, and on a Responses WebSocket as a `response.failed` event, even a rate limit or cooldown more than 5 minutes away, which `usage-limit` sends as an `error` message that stops the client. A wait that only a person can end (an account needs a new sign-in, or every account was closed by its provider and taken out) says `X-Should-Retry: false` in both modes. |
| `explain` | bool | `true` | `false` leaves the `X-Pluxy-*` headers and the `pluxy` member of errors out of replies. The trace ID header stays. |
| `timeouts` | object | `{"header_ms": 60000, "idle_ms": 300000, "total_ms": 600000}` | Upstream timeouts of every account: time to response headers (on an upstream WebSocket, to the first message of a turn), longest gap between body bytes, total time. `0` turns a limit off; a field left out keeps its default. With a limit off, core still ends a call on which the extension has sent nothing for the longest of the limits it waits on, an off limit counting as one hour, plus a minute ([alive frames](protocol.md#alive-frames)). Each is 0 to 30 days. An account's own `timeouts` win per field. A request that is not streamed has no `header_ms` limit on its last attempt unless you set one, because the upstream sends its headers only after the whole answer, and a slow but working answer must not be cut off (it keeps `total_ms`). While another account, pool member or fallback-chain step could still take the request over (as `nonstream_keepalive_ms` describes), its attempt gets the `header_ms` default too, so a silent account holds the request no longer than a streamed one; a slow answer cut off this way is asked of the next instead; when the provider streams its upstream request anyway (Codex always does), the default `header_ms` and `idle_ms` apply to it too. A limit that fires before the first reply byte (no headers, no body byte for `idle_ms`, or no message on an upstream WebSocket for `header_ms`) moves the request to another account, up to two timeouts per provider's upstream, and then to the next step of a fallback chain, until a fourth timeout ends the request; after the first byte it ends the reply with an error. |
| `chains` | object | none | Fallback chains by requested model name: a list of 1 to 8 steps `{"model": "...", "provider": "pluxy/claude", "kind": "api_key", "accounts": ["id"]}`; `provider`, `kind` and `accounts` are optional. A step names a model, never another chain, and no two steps are equal. `kind` is the kind of access an account has, the `kind` that [`GET /accounts`](management-api.md) shows: `oauth` for a subscription sign-in, `api_key` for an API key, or one an extension defines (Gemini's `service_account`); it is lowercase letters, digits and underscores. A step with `kind` takes only the accounts of that kind, so `"kind": "api_key"` is every API key account, those added later too; with `provider` or `accounts` as well, an account must match all of them. A `kind` step without `provider` still uses one provider's accounts, the one the model goes to, as a request without a chain does (below). A step without `kind` or `accounts` uses one provider's accounts of one kind; set `kind` or name accounts in a step to use the other kind. Setting a chain through the management API or `pluxy chain set` is refused for a `kind` no account serves; a config file that has such a step loads, and core logs the step. |
| `quota_refresh_ms` | whole number | `1800000` | How old an account's usage reading may get before core reads it from the provider while its provider runs, for each account that takes requests and under every strategy, so `soonest-reset`, quota views and packages see current windows. Replies keep the reading of an account that serves fresh, so such an account is read only when a window it showed has reset, and at least every 12 times this interval for what replies do not show (such as the plan). `0`: no readings. 0 to 30 days. |
| `ignition` | object | none | Moved out of core: starting usage windows early is now part of the package Keep the prompt cache warm. Core reads this key only to move it into that package's settings, as below. |

`soonest-reset`, the default, sends a request to the account whose usage window resets soonest, so
quota that would reset unused is spent first, and moves on as each account runs out. The window that
counts is the longest one that applies to the requested model; a window of that model's own (such
as a weekly limit for one model family) counts before a shared one of the same length, and an
account whose applicable window is used up goes last. Resets in the same hour count as equal, and
accounts with no usage reading (API keys, and providers that report none) come after those with one;
equal accounts take turns, so a pool of API keys behaves as under `round-robin`. A config that names
no strategy uses `soonest-reset`; name `round-robin` to take turns instead. Session affinity still
keeps a conversation on its account.

Any usage reading of an account (the one core takes every `quota_refresh_ms`, the check of a block, one the
panel or `pluxy account quota` asks for, or one a reply showed) ends a quota block that began before
the reading (for a reply, before its provider read the upstream's headers) when the windows that
apply to it have room, and moves the block's end to the window's reset when one is used up. A
reading with no window for the block leaves it. A quota block shorter than the check interval (15
minutes) is left to run out, and so is a rate limit, except that the check of a rate limit longer
than the interval reads usage too.

When one provider's upstream fails `pause_provider_after` times in a row, counting every account
that sends to it, pluxy stops sending it requests for a minute. An account that fails several times
in one request (every member of a [model pool](#model-pools), or a retry round) counts once, unless
the upstream answered it in between. While paused, a request for it fails at once with a 503
`provider_paused` that says when pluxy tries again (with `Retry-After`), or moves on to the next
step of a fallback chain, and its accounts show as cooling down until then. Accounts that set
the same `endpoint` send to the same upstream; accounts that set none send to the same upstream when
they have the same provider, `proxy_url` and address settings (the provider's settings whose names
hold `url`, `endpoint` or `host`, and `location` or `region`). When the minute is over, the next
request is let through alone, and the accounts stay cooling until it ends: if the upstream answers,
the pause ends; if it fails, the pause starts again for twice as long, up to 5 minutes. Any answer
from the upstream that is not such a failure (a reply, a 400, a 401, a 429) resets the count, so an
error the request caused never pauses a provider. An upstream that pluxy has not heard from for an
hour starts counting again from nothing, and a pause that ended over an hour ago no longer doubles.
Clearing an account's cooldown (`pluxy account clear`) ends its provider's pause.

One refusal of an account's sign-in or key (a 401), or of the account itself (a 402 or 403, or the
provider saying it closed or suspended the account), leaves the account serving: the request moves
on to another account, and the next request may try it again. Three refusals in a row, with no
success and no usage-limit or rate-limit reply in between, take it out. An error the request caused (a 400, or a
refusal the provider scoped to the request) counts nothing, except a closed account, which counts
whatever its scope; a refusal of one model rests only that model. Core brings back only what it took out; an account a person turned off stays off.

An account taken out because its sign-in or key was refused is tried again 30 minutes later, then
1, 2 and 4 hours after each try that fails, and every 8 hours from then on. A renewed sign-in brings
it back at once, as does a new sign-in, a new key, a changed key in the config, saving the account's settings with a change, or a test that works. An account taken
out because the provider closed or refused it is checked again an hour after, then 2, 4, 8 and 16
hours after each check that finds it still refused, and every 24 hours from then on; renewing its
sign-in does not bring it back. A try is a usage reading, or, for an account with no usage
readings, the next request that would use the account. A reading that works, or a request that
succeeds or answers with a usage limit or a rate limit, brings the account back. A provider whose
readings come only from what its replies showed (Gemini) asks the provider whether the key still
works before it answers a reading, or, when it has no way to ask without a generation (Vertex AI),
answers no reading while the account's last request was refused, so the next request tries it. Core reads usage only while the
account's provider runs; once a try is due, the next request that would use the account makes it.
A person brings an account back at any time by turning it on (`pluxy account enable`).

Without a chain, a model is served by one provider's accounts of one kind of access, never a mix:
accounts signed in to a subscription (`credential.kind` `oauth`), API keys (`api_key`), or a kind of
the extension's own. The kind is that of the highest-`priority` account serving the model (under
`weighted`, an account of `weight` 0 does not count, and a `quota_only` account never does); at equal priority a sign-in or an extension's own
kind comes before `api_key`, and an account with no credential comes last. When every account of that kind is out, the
request fails with the time quota comes back (`quota_response_mode`); it does not move to the other
kind, so a subscription running out never starts spending from an API key; the error of a failed
request lists the accounts of the other kind in `left_out` as `other_pool`.

pluxy itself never turns on paid credits or extra usage, and by default it does not spend the paid
usage an account has at its provider either: Claude's Extra Usage, Codex credits and a workspace
spend limit, and xAI's pay-as-you-go and prepaid balance. Each of these providers bills it by itself
once the plan's own limits are used up. An account whose plan limits for the model are used up while
such paid usage has room is left out until they reset, unless its `spend_paid_usage` is on. While
it is held for every model, `pluxy account list` shows it `exhausted` with the command that lets it
spend, and the panel shows it held because the next request would cost money. When every account for
a model is held, the request fails with the time the plan resets (`quota_response_mode`). The hold
rests on what each provider reports, and an account with no reading yet is not held back:

- Claude: its usage reading and the `anthropic-ratelimit-unified-*` headers of every reply. A reply
  that says a plan window is used up (its status `rejected`, or `overage-in-use` `true` with the
  window it names) while Extra Usage is allowed was itself billed to Extra Usage, so the account is
  held from the next request on; requests already under way finish. A window of one model (Opus,
  Sonnet, Fable) holds only that model.
- Codex: its usage reading, and the `x-codex-*` headers and rate-limit frames of every reply: the
  account is held from the request after the reply that shows its plan used up.
- xAI: its billing reading only, since its replies carry no usage. After an xAI account with paid
  usage left starts answering a request, core reads its billing again a minute after its last
  reading instead of waiting `quota_refresh_ms`, so requests in that minute can still be billed.
  While those reads fail, each next try waits as long as they have been failing.

To use API keys once subscriptions are out, add a chain whose last
step names the `api_key` kind (so any API key added later is picked up automatically) or specific
accounts:

```json
"chains": {"claude-sonnet-4-6": [
  {"model": "claude-sonnet-4-6"},
  {"model": "claude-sonnet-4-6", "kind": "api_key"}
]}
```

`routing.ignition` moved out of core. Starting an account's next usage window right after the last
one resets is now part of the package Keep the prompt cache warm (`pluxy/cache-keeper`), and set in
its settings ([extensions.md](extensions.md)). When core loads a config that holds the key, at start
and on each reload, it moves it:

- With `enabled` not `true`, core removes the key from a JSON config and logs that it is gone. When
  the package is installed and has no `start_windows` yet, core first sets it to `false`, so the
  old choice stays.
- With `enabled` `true` and no window settings in the package yet (no `start_windows`), core
  installs the package from the bundled registry if it is missing, turns it on, writes the key's
  values into the package's settings (table below), and removes the key from a JSON config. A
  package that core installs or turns on for this also gets `keep_chats_warm` `false` unless it
  already has a value for it, so it does only what the key did; a package that was already on
  keeps its chat warming.
- When the package already has its window settings, core removes the key from a JSON config and
  leaves the package's settings as they are.
- When `extensions` and `accounts` come to more than 4096 characters as `window_choices`, the most
  a package setting holds, core keeps the key, installs and turns on nothing, and logs that they
  are too long: shorten them, or set the package's settings by hand and remove the key.
- A `config.yaml` (CLIProxyAPI's, whose `plugins.configs.lamplighter` core reads as
  `routing.ignition`) is never edited: core writes the values into the package's settings once,
  and on later loads logs that the key is not read.
- A pluxy with no bundled registry, or one without the package, keeps the key, starts no windows,
  and logs that `pluxy ext install pluxy/cache-keeper` installs the package; the next load after
  that moves the key.

A failure is logged and does not stop core; the key then stays in the config, and a package core
turned on for the move but could not write the settings of is turned off again. When the key changes
while core moves it, core leaves it as it is now, puts back any package settings it had written
for it, logs that, and moves it on the next load; a
package setting changed while core moved the key keeps its new value. `PATCH /settings`
refuses `routing.ignition` ([management-api.md](management-api.md)).

| `routing.ignition` key | Package setting |
| --- | --- |
| `enabled` | `start_windows` |
| `start_hour`, `end_hour` | `start_hour`, `end_hour` |
| `end_grace_ms` | `end_grace_minutes` |
| `grace_ms` | `grace_seconds` |
| `retry_ms` | `retry_minutes` |
| `backoff_multiplier`, `max_failures` | `backoff_multiplier`, `max_failures` |
| `hold_ms` | `hold_seconds` |
| `extensions`, `accounts` | `window_choices`, as the JSON text `{"extensions": ..., "accounts": ...}` (`{}` when the key had neither, so the same accounts stay in scope) |

The table is `settingsMovedToPackages` in `internal/core/moved.go`.

### Extensions

`extension` runs one extension from a manifest file. `extensions` holds the settings and accounts of
installed packages, keyed by package ID `publisher/name`. Both take the same keys, except `manifest`,
which only `extension` takes: `extension.accounts` needs `extension.manifest`, and
`extensions.<id>.manifest` is refused. The extension protocol is in [protocol.md](protocol.md).

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `manifest` | string | none | `extension` only: path of the extension's manifest. |
| `accounts` | list of accounts | none | The accounts this extension serves. See [Accounts](#accounts). |
| `idle_stop_ms` | whole number | `600000` | Stops the extension's program after this long without requests; the next request starts it. Core's background work (usage readings, model list refreshes, block checks) does not count as use and does not start a stopped program; a reading in progress only holds the stop off until it ends. Two kinds of read do start a stopped program: the check of a block a request met within the last check interval, and an account's first model list read (for a request, a model list, or the fallback chains a config load checks). `0`: keeps it running. A program that takes its package's settings over the [attach connection](protocol.md#the-attach-connection) is stopped the same way, and gets the settings as they are when it starts again. |
| `drain_timeout_ms` | whole number | `600000` | Longest a replaced version may keep finishing its requests. |
| `restart.backoff_ms` | whole number | `1000` | Wait before the first restart after a crash; it doubles with each further crash within `restart.stable_ms`. |
| `restart.max_backoff_ms` | whole number | `60000` | Most that wait grows to. Also the wait before core tries to start a quarantined extension once more; that wait doubles after each such try that fails, up to `restart.stable_ms` or `restart.max_backoff_ms`, whichever is longer. |
| `restart.quarantine_after` | whole number | `5` | Crashes within `restart.stable_ms` after which the extension is quarantined: its requests fail with a 503 until core tries to start it once more after a wait (see `restart.max_backoff_ms`), or a reload starts it again at once. A start that fails counts as a crash. A crash after such a try, before the program has run for `restart.stable_ms`, quarantines it again with the wait doubled. |
| `restart.stable_ms` | whole number | `600000` | How long a crash counts toward `restart.quarantine_after`: crashes older than this are dropped from the count. A program that ran this long, up to a crash or an idle stop, starts a new count and ends the doubling of the quarantine wait. |
| `model_alias` | list | none | Renames models for every account of the extension, signed in or API key, after the account's own `model_alias`. Same entries as an account's. |
| `excluded_models` | list of strings | none | Model name patterns no account of the extension serves, unless the account has its own `excluded_models`. |

These timings are 0 to 30 days. For the `restart` keys, `0` means the default.

On a device linked to a home, the home's `model_alias` and `excluded_models` take the place of
those under `extensions` while the link lasts; its other keys stay the device's own
([link.md](link.md#settings-a-home-manages)).

### Accounts

An account is an entry of an extension's `accounts` list. Accounts added by sign-in are not in the
config: they are in the credential store. Account IDs are unique across the whole config.
`pluxy account set` changes every key below except `id`, `credential` and `endpoint`. Code:
`Account` in `internal/route/account.go`.

Model names match in any letter case: a request for `GPT-5` takes an account that serves `gpt-5`.
The same goes for `models`, `model_alias`, `excluded_models`, `prefix`, fallback chains, virtual
models, and looking one model up (`GET /v1/models/{model}`, `GET /v1beta/models/{model}`).
Upstream gets the name as the account's `models` or the provider's list writes it; an account that
serves any model gets the client's spelling. Model lists show such a name once, as the first
account writes it. Session affinity and the turns of `round-robin` and model pools count the
spellings as one name. Two fallback chains whose names differ only in case are refused.

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `id` | string | required | The account's name in the config, in `pluxy` commands and in logs. |
| `credential` | object | none | `{"kind": "api_key", "api_key": "..."}`, or `{"kind": "oauth", ...}` with `access_token`, `refresh_token`, `expires_at` (Unix seconds), `refresh_at` (Unix seconds; default 5 minutes before `expires_at`) and `data` (an object core stores and passes on). |
| `settings` | object | none | Options the account's extension takes. |
| `models` | list | any model | Models the account serves: a name, or `{"name": "<upstream name>", "alias": "<name clients use>", "display_name": "...", "force_mapping": false}`; `alias`, `display_name` and `force_mapping` are optional. `display_name` is what model lists that carry a display name (Messages, Gemini, `GET /models`) show for the entry; without one they show its `alias`, or its `name` when it has none. A `model_alias` entry that renames it and has no `display_name` of its own shows what the entry shows. Names may end in [thinking suffixes](#thinking-suffixes). Entries that give one client-facing name different upstream names make a [model pool](#model-pools); an entry repeating the same name and upstream counts once. See [`force_mapping`](#force_mapping). |
| `excluded_models` | list of strings | none | Model name patterns the account does not serve. When no account serves a model, the 404 names (by public ID, up to three) each account that would serve it but for its `excluded_models`, an alias that renames it, or its `prefix`, with the rule, as `pluxy route` does; with `routing.explain` off it names none. |
| `model_alias` | list | none | `{"name": "...", "alias": "...", "fork": false, "display_name": "...", "force_mapping": false}`; `name` and `alias` are required. With `fork` the model is served under both names. See [`force_mapping`](#force_mapping). |
| `prefix` | string | none | Clients name the account's models `<prefix>/<model>`, and also without the prefix unless `routing.force_model_prefix` is on. No `/`, no surrounding spaces. |
| `priority` | whole number | `0` | Only eligible accounts with the highest priority are used; lower ones of the same kind take over while every higher one is blocked. The highest-priority account also decides whether a model is served by sign-ins or by API keys (see `routing`). |
| `weight` | whole number | `1` | Share under the `weighted` strategy. `0` leaves the account out of weighted routing. |
| `quota_only` | bool | `false` | Only show the account's quota: pluxy reads its quota and checks it, but never sends it a request. Its models are listed only when another account serves them too, and it plays no part in which accounts serve a model. An account of a [quota reader](protocol.md#kinds) is always quota-only. |
| `spend_paid_usage` | bool | `false` | Let routing use the account after its plan limits for a model are used up, when it has paid usage with room at its provider (Claude's Extra Usage, Codex credits or spend limit, xAI's pay-as-you-go or prepaid balance): the provider then bills for it. Off: such an account is left out of routing until its plan limits reset (`pluxy route` lists it as `paid usage`, `pluxy account list` as `exhausted`; see [Routing](#routing) for what each provider reports), and a window that is used up while paid usage is off or spent is left to the provider's own refusal. |
| `disable_cooling` | bool | the `routing` value | Overrides `routing.disable_cooling`. |
| `max_concurrency` | whole number | `0` | Most requests on the account at once. `0`: no limit. Not negative. |
| `request_retry` | whole number | the `routing` value | Replaces `routing.request_retry` for this account. Not negative. |
| `endpoint` | string | the account's `id` | Accounts naming the same endpoint share endpoint-wide blocks. |
| `proxy_url` | string | the top-level `proxy_url` | The account's outbound proxy; same values as the top-level key. |
| `headers` | object | none | Extra HTTP headers on every upstream request, over the extension's own of the same name. A value `$Name` copies that header from the client's request. Core refuses `Host`, `Content-Length`, `Transfer-Encoding` and `Connection`. |
| `timeouts` | object | the `routing` value | Overrides `routing.timeouts` per field. |

#### Browser sign-ins

The browser sign-ins of `pluxy/codex` (methods `browser` and `siwc`), `pluxy/claude` (`subscription`) and
`pluxy/antigravity` (`browser`) catch the address the browser is sent back to themselves, on `127.0.0.1` of
the machine pluxy runs on, until the sign-in ends. Pasting that address into the sign-in works at the same time;
it is the way when the browser is on another machine, and the only way when no port could be used, which the
sign-in then says.

| Extension | Ports tried | `callback_port` takes |
| --- | --- | --- |
| `pluxy/codex` | 1455, then 1457 | 1455 or 1457, the only ports OpenAI sends the browser back to |
| `pluxy/claude` | 54545, then any free port | 1 to 65535 |
| `pluxy/antigravity` | 51121, then any free port | 1 to 65535 |

The optional sign-in input `callback_port` tries that port alone: when another program holds it, the sign-in
says so and asks for the pasted address. The account setting `callback_listen` (default `true`) set to
`false` leaves pasting only.

#### `pluxy/openai-compatible` account settings

The `settings` of an account of `pluxy/openai-compatible`, which serves any OpenAI-compatible host.

| Key | What it does |
| --- | --- |
| `base_url` | Required. The host's base URL, such as `https://openrouter.ai/api/v1`; requests go to the wire's path under it. |
| `wire_api` | Which API of the host pluxy speaks: `chat` (Chat Completions, the default), `responses`, `messages` (Anthropic Messages) or `gemini` (Gemini GenerateContent). |
| `quota` | Which balance API reads the account's quota: `openrouter`, `deepseek`, `moonshot`, `siliconflow` or `none`. Empty picks one from the host of `base_url` (`openrouter.ai`, `api.deepseek.com`, `api.moonshot.ai`, `api.moonshot.cn`, `api.siliconflow.cn`, `api.siliconflow.com`), and `none` for any other. Moonshot is read from [`GET /v1/users/me/balance`](https://platform.kimi.ai/docs/api/balance) (`available_balance`; USD on `api.moonshot.ai`, CNY on `api.moonshot.cn`) and SiliconFlow from [`GET /v1/user/info`](https://docs.siliconflow.com/en/api-reference/userinfo/get-user-info) (`totalBalance`; CNY on `api.siliconflow.cn`, USD on `api.siliconflow.com`); on another host the amount has no currency. |
| `developer_role` | On the `chat` wire, `developer` (the default) sends a `developer` message as it is; `system` sends it as a `system` message, for hosts that refuse the role. |
| `string_content` | On the `chat` wire, `true` sends a message whose content is only text parts as one string, for hosts that refuse a list. Default `false`. |
| `reasoning_passback` | On the `chat` wire, `true` sends each earlier assistant turn's reasoning and, when tools are in the request and thinking is not off, a blank `reasoning_content` for a turn that has none; `false` removes `reasoning` and `reasoning_content` from earlier turns. Unset: the request goes as it is. Reasoning goes upstream in the field the client sent it in, `reasoning` or `reasoning_content`; for a reply from a Chat upstream, core gives the client the reasoning in the field that upstream used (vLLM and Groq: `reasoning`; DeepSeek: `reasoning_content`; Together: whichever the model uses), so a client that sends it back unchanged sends the name the upstream reads. Groq is always sent `reasoning`, and DeepSeek, Moonshot and OpenRouter's DeepSeek models `reasoning_content`, whichever the client sent. |
| `reasoning_levels` | The reasoning efforts the host takes, from `none`, `minimal`, `low`, `medium`, `high`, `xhigh` and `max`; default `low`, `medium`, `high`. A request asking for another effort is sent the nearest listed one, and the change is reported. |
| `max_tokens_field` | On the `chat` wire, the name the reply-length limit goes out under: `max_tokens` or `max_completion_tokens`. The other name is renamed, and the request never carries both. Unset: the request goes as it was written. |

Some hosts get these by default, chosen by the host of `base_url`, and a setting you give always wins:
`api.deepseek.com` (`developer_role: system`, `string_content: true`, `reasoning_passback: true`),
`api.mistral.ai` (`developer_role: system`, `reasoning_passback: false`), `api.moonshot.ai` and
`api.moonshot.cn` (`reasoning_passback: true`), `api.openai.com` (`max_tokens_field: max_completion_tokens`),
`openrouter.ai` (`reasoning_passback: true` for DeepSeek models, whose ids start with `deepseek/`; for its
other models, while `reasoning_passback` is unset, an earlier assistant turn's `reasoning` or `reasoning_content`
is sent only with the `reasoning_details` it came with, and one without them is left out and reported as a
loss, since OpenRouter would turn it into a thinking block with no signature, which Anthropic models refuse),
and `api.z.ai` and `open.bigmodel.cn` (`developer_role: system`).

A client's video URL (Chat's `video_url`, Responses' `input_video`) goes to an account as the wire's
own video part, whatever the client's format, only where the host is known to fetch it itself:
`openrouter.ai` on the `chat` and `responses` wires. On another host a video from the other format
is a dropped loss (`drop_policy`), and a client's own video part in the wire's own format goes
through as it came. Core never fetches a client's URL.

A local server that needs no key (Ollama, LM Studio, vLLM, llama.cpp) is added by leaving the API
key blank. Its account's credential is `{"kind": "none"}`, and pluxy sends it no key header. At
equal `priority`, a keyless account's kind is picked before `api_key` for a model both serve, so
the model's API-key accounts then serve it only through a fallback chain.

#### `pluxy/codex` account settings

The `settings` of an account of `pluxy/codex`, a ChatGPT sign-in or an OpenAI API key.

| Key | What it does |
| --- | --- |
| `base_url` | Where requests go. Unset: `https://chatgpt.com/backend-api/codex` for a sign-in, the address the key was added with, else `https://api.openai.com/v1`. |
| `websockets` | `true` sends Codex turns over an upstream WebSocket, as the Codex CLI does; `false` sends each over HTTP. Unset: on when `base_url` is on `chatgpt.com` or `api.openai.com`, off for any other host, because relays that mishandle the upgrade lose turns. |
| `send_only_new_input` | `true` (experimental): a coding tool that speaks HTTP to pluxy, such as Claude Code or OpenCode, has its turns sent over an upstream WebSocket kept open per conversation, and from the second turn on only the new messages go up, with the instructions, tools and settings, instead of the whole conversation. A turn that changed anything earlier is sent whole, and one a WebSocket cannot take goes over HTTP. Default `false`: every turn is sent whole over HTTP. It needs `websockets` on, and does nothing for an account with a `proxy_url` or for the Codex CLI, which does this itself. See [Sending only new input](#sending-only-new-input). |
| `codex_identity` | Default `true`: requests go out as the Codex CLI (its `User-Agent` and `Originator`). `false` sends the client's own `Originator`, or Codex's on a sign-in when the client sends none. |
| `codex_client_version` | The Codex CLI version requests go out as, such as `0.170.0`. Unset: the version this pluxy was built with, or a newer one a connected Codex CLI has sent. |
| `model_level_cooling` | `true`: a used-up limit blocks only the model it came from; `false` (the default): a limit shared by every model blocks the account. |
| `image_generation_tool` | Default `true`: on a paid ChatGPT plan, the model is offered the `image_generation` tool (not on an API key, the "ChatGPT for other apps" sign-in, or a `*spark` model). |
| `image_generation_off_models` | Model name patterns (`*` and `?`) that never get the `image_generation` tool. |
| `images` | Default `true`. `false` refuses the Images API (`/v1/images/generations` and `/v1/images/edits`) on this account. |
| `alpha_search` | `true` lets an API-key account serve Alpha Search when it has an address (`base_url`, or the one the key was added with). A sign-in always does. |
| `prompt_cache_retention_passthrough` | `true` sends a client's `prompt_cache_retention` upstream; default `false` drops it, which the request's reported losses say. |
| `callback_listen` | See [Browser sign-ins](#browser-sign-ins). |
| `signin_with_chatgpt_identifier` | The name the sign-in with ChatGPT method gives OpenAI for pluxy. Default `pluxy`. |

#### Sending only new input

`send_only_new_input` on a `pluxy/codex` account is off by default because nobody has measured it on
a real account yet. Each open conversation holds one WebSocket to the upstream, at most 64 for the
whole extension, closed after 5 minutes without a turn. To compare the time to the first token with
it on and off, note the time, turn it on, and work for a while with a tool that uses this account:

```sh
pluxy account set <id> 'settings={"send_only_new_input":true}'
pluxy usage events --account <id> --since <time> --json
```

`pluxy account set` replaces the account's `settings` object, so name the settings it already has
too. `ttft_ms` in each event is the time to the first token; compare turns with similar
`input_tokens`, since long conversations gain the most. Then set it back to `false` and repeat. To
see what each turn sent, turn on `logs.request_log`: the upstream request of a turn that sent only
its new input has a `wss://` URL and a `previous_response_id`.

#### Thinking suffixes

A client may end a model name in a thinking suffix: `gpt-5(high)`, with `none`, `auto`, `minimal`,
`low`, `medium`, `high`, `xhigh`, `max` or a token budget such as `(8192)`. Core takes it off the
name and hands it to the extension as the thinking setting. Names in the config may carry one too:

- The name clients use (an `alias` of `models` or `model_alias`, an account's or an extension's, or
  the `name` of a `models` entry without one) may end in a suffix:
  `{"name": "gemini-2.5-pro", "alias": "pro(high)"}`. A request for `pro(high)` takes that entry
  before a `pro` entry, with and without the account's `prefix`; a request for `pro` or `pro(low)`
  does not take it. The name and its suffix match in any letter case. The
  client's suffix still sets the thinking. Model lists show the alias as written. A fallback chain
  named with a suffix is chosen the same way. Session affinity, the turns of a
  [model pool](#model-pools) and `round-robin` count `pro(high)` as a name of its own then; a
  suffix no name is written with leaves the name as it is, so a conversation keeps its account
  across thinking levels.
- An upstream name may end in a suffix: `{"name": "gemini-2.5-flash(low)", "alias": "fast"}`. The
  upstream is asked for `gemini-2.5-flash` with `low` as the thinking setting, whatever suffix or
  reasoning setting the client sent. `X-Pluxy-Model`, usage records and cooldowns name
  `gemini-2.5-flash`.
- A `model_alias` entry's `name` is matched against the names the account already has, so a suffix
  there matches nothing unless one of those names carries it. An account that serves any model takes
  it as an upstream name with a suffix.

#### `force_mapping`

A reply names the model the upstream reports, except a translated Responses reply, which repeats
the name the client asked for. With `force_mapping` on a `models` or `model_alias` entry, a reply to
a request that came by that entry's name says the `alias` as the config writes it (for a `models`
entry without one, its `name`), with surrounding spaces trimmed and without the account's `prefix`
or a thinking suffix of the request's own (a suffix the `alias` is written with stays).

- It applies to Chat Completions, Completions, Responses (over HTTP and the WebSocket), Messages,
  Gemini and provider endpoint replies, streamed or not. In the upstream's own data only `model`,
  `modelVersion`, `response.model`, `response.modelVersion` and `message.model` change, and none is
  added.
- A provider endpoint's reply changes only when it is JSON or server-sent events. From a JSON body
  or an event line over 128 MiB on, the reply is passed on as it came.
- A request by any other name of the model keeps the reply as it is: the original name a `fork`
  keeps, or the upstream name. When a `model_alias` entry renames the name a `models` entry gives,
  the `model_alias` entry's `force_mapping` alone counts for the new name.
- In a fallback chain or a model pool, or when routing moves to another account, the entry of the
  attempt that answered counts.
- Usage records and the `X-Pluxy-Model` header keep the upstream's names.

#### Model pools

Several `models` entries of one account with the same client-facing name and different upstream
names are a model pool, in config order: `[{"name": "glm-5", "alias": "fast"}, {"name": "kimi-k2.5", "alias": "fast"}]`.

- Routing picks the account as for any other model (`priority`, `strategy`, session affinity), then
  one of its members. Each request sent to the account starts one member further along the list,
  wrapping round; a request that session affinity keeps on its member does not move it on. The
  count is kept per account, chain step and requested name, in memory, and starts again when core
  restarts. There are no weights. `soonest-reset` ranks the account by the member the request would
  be sent to; when an overlapping request takes that turn first, the request takes the next turn
  instead, so overlapping requests take different turns.
- A member that is cooling down or blocked is skipped. A failure on a member cools only that
  member, unless it blocks the whole account, which moves the request on to other accounts. After a
  failure that is safe to retry (a rate limit on one model, an overload, a timeout, an unreachable
  upstream), the account's next member is tried first; when no member is left, the request moves on
  to other accounts as it would from an account without a pool. After an upstream error that is not
  safe to retry (a plain 5xx), only the account's next member is tried; when no member is left the
  error goes back to the client. Endpoint failures of members (an overload, a timeout, an unreachable
  upstream, a plain 5xx) count toward `max_provider_attempts`, a rate limit on one member does not, and a
  second timeout at one provider's upstream moves the request off that upstream, as everywhere. All the failures of an account's members in one
  request count as one toward `pause_provider_after`, so a pool pauses its provider as one account
  does. Nothing moves once the reply has started.
- A conversation that session affinity keeps on one account stays on the member that served it
  while that member can serve.
- Cooldowns, usage and the `X-Pluxy-Model` header name the member's upstream model, and
  `force_mapping` comes from the member's own entry. A `model_alias` entry that renames the
  pool's name renames every member.
- Members that differ only by a [thinking suffix](#thinking-suffixes) are one upstream model with
  different settings: they take turns, and a cooldown on that model holds for all of them.
- Model lists show the name once; `GET /accounts/{id}/models` lists each member with it, and
  `GET /route` lists the members as lines of their own.

### `packages`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `dir` | string | `packages` | Folder of installed packages. Refused on reload when changed. |
| `registries` | list | none | Registries searched in order when an install names none: `{"name": "...", "url": "..."}`. A registry that cannot be read stops the search with an error naming it; the search does not go on to the next registry. `name` is set, unique and not `bundled` (the reserved name of the registry of packages shipped with the install, which is always there). `url` is an `https://` URL or a local path to the index file; any other scheme is refused. An index is read in at most 30 s and is at most 8 MiB. |
| `trusted_keys` | list | none | Keys core trusts to vouch for packages, besides pluxy's own: `{"name": "...", "key": "..."}`, where `key` is the public key line `pluxy-pack -keygen` prints. A registry whose index one of them signed shows its `verified` packages as verified by `name` ([protocol.md](protocol.md#trust-tiers)). Names are 1 to 32 lower-case letters, digits, `.`, `_` or `-`, unique and not `pluxy`; a key listed twice, or one that does not parse, is refused. `pluxy ext keys add` writes it. |
| `update_check` | bool | `false` | Core checks once a day for package updates and for revoked packages: at its start when the last check is more than a day old, then every 24 hours. It reads every configured registry and the source index of each installed package that came from a registry URL or a GitHub release, applies revocations, and keeps the result in `state/updates.json`; `pluxy ext list` and `GET /packages/updates` show it. When it is off, core reads no registry on its own, except its bundled registry at the first start of a new build ([extensions.md](extensions.md#packages-that-come-with-pluxy)): it never fetches anything until asked. Read live, no restart. Not run in safe mode. `pluxy setup` asks about it once, and `pluxy setup apply --update-check` sets it. |
| `auto_update` | bool | `false` | After the daily check, core installs an update on its own only when the installed package is `verified`, the new release is `verified` by the same signer, and the package is not pinned. Every other update waits for a person (`pluxy ext update`). It does nothing while `update_check` is off, and a check a person asks for never installs. Read live, no restart. Not run in safe mode. |

### `models`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `catalogue_refresh` | bool | `true` | Core re-reads the models.dev catalogue (context lengths and output limits it shows for models, and the prices it records each request's cost with) in the background when the saved copy in `state/catalogue.json` is more than a day old, or when an installed extension declares a models.dev provider the saved copy was not fetched with ([protocol.md](protocol.md)). `false`: core never fetches it, and uses the copy built into it and the last saved one, so a model newer than those has no price and a price changed since is not seen. Read live, no restart. Not run in safe mode. |
| `prices` | object | none | Prices a person enters for models, keyed by a model name a request records (`pluxy usage events` shows the `model` the client asked for, the `upstream_model` its account was asked for and the `served_model` the reply named; case and a leading `models/` do not matter): `{"my-model": {"input": 2, "output": 8, "cache_read": 0.5, "cache_write": 2.5, "reasoning": 8}}`, in US dollars per million tokens. `input` and `output` are required, the others optional, each between 0 and 1000000; at most 1000 models. A price here wins over the catalogue's, whichever of those names it is entered for (the `upstream_model`'s first, then the `served_model`'s, then the `model`'s), and prices a model of any account, such as one of an OpenAI-compatible account. It applies to requests recorded after it is set; a request already recorded keeps its cost. Read live, no restart. |

### `update`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `check` | bool | `true` | Core asks once a day which pluxy release is the latest, and logs when it is newer than the one running; `pluxy update --check`, `GET /update` and the panel's Updates page show it. It installs nothing: only `pluxy update`, `POST /update` or the panel's button do ([cli.md](cli.md#pluxy-update)). The check is one request to github.com, a minute after core starts when the last one is more than a day old and then every 24 hours, and runs only when core can update itself (a release that `install.sh` installed, or a folder unpacked from a release archive), never for a source build, the desktop app's core, a core on a socket another program handed it, a container or a package manager's install. Read live, no restart. Not run in safe mode. |

### `extension_pages`

Extension pages are served on a listener of their own, never the one that serves the panel.

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `listen` | string | host of `listen`, port `0` | The pages listener's address. Port `0` is a free port picked at start. Refused on reload when changed. |
| `url` | string | derived | The pages site's origin as a browser reaches it, such as `https://pages.example.com`: `http://` or `https://`, a host, maybe a port, nothing else. Set it when the panel is reached by a name other than a loopback one. |

The pages listener stays plain HTTP whatever `tls` says.

### `cors`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `allowed_origins` | list of strings | none: no page may call | Origins that may call the client API from a browser, each `scheme://host[:port]` or `"*"`. Core adds CORS headers to client API replies and answers the preflight `OPTIONS` of an allowed origin with a 204 before it checks the client key. Never covers the panel or the management API. |

### `tools`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `env` | object of strings | none: core's own environment | Environment variables that move where a coding tool keeps its settings, and the values to use, for a core that does not see the shell the tools run in (a service, or a program that started it): `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `XDG_CONFIG_HOME` (OpenCode, Crush and Kilo CLI), `PI_CODING_AGENT_DIR`, `PI_CONFIG_DIR`, `OMP_PROFILE`, `PI_PROFILE`, `HERMES_HOME`, `GROK_HOME`, `GEMINI_CLI_HOME`, `CRUSH_GLOBAL_CONFIG` and `T3CODE_HOME`. Each is an absolute path, except `PI_CONFIG_DIR` (a folder name in the home folder) and the two profile names. A value here wins over the environment. See [the management API](management-api.md#connect-and-disconnect-a-coding-tool) for what each moves. Only a JSON config holds it. |

### `tls`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `enable` | bool | `false` | Serves `listen` over HTTPS. |
| `cert` | string | none | Certificate file (PEM, certificate first, then its chain). Required with `enable`. |
| `key` | string | none | Private key file (PEM). Required with `enable`. |

Core does not start when the files do not load. A change to `tls` while core runs is refused when
the files do not load, and otherwise saved and used at the next start; see [Reloading](#reloading).

### `usage`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `enabled` | bool | `true` | Whether core keeps the usage record. |
| `max_events` | whole number | `10000` | Most requests the record keeps; the oldest go first. At most `200000`. |
| `max_age_ms` | whole number | `86400000` (24 hours) | How long the record keeps a request. At most 30 days. |
| `keep_days` | whole number | `90` | UTC days of day files kept in the `usage` folder. `0`: keeps everything. At most `1000000`. |

### `logs`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `to_file` | bool | `false` | Also writes core's log to `logs/main.log`, rotated at 10 MiB. |
| `max_total_size_mb` | whole number | `0` | Most the `.log` files in the logs folder may take; the oldest go first, `main.log` never. `0`: no cap. At most `1048576`. |
| `request_log` | bool | `false` | Writes every client request and its reply to a file in the logs folder. Off, only failed requests are written, as `error-*.log`. A request or reply body over 1 MiB keeps its first 256 KiB and last 768 KiB (in error logs, over 128 KiB: the first 32 KiB and last 96 KiB). Each turn of a Responses WebSocket is its own log, under the trace ID of the socket's handshake. |
| `error_logs_max_files` | whole number | `10` | Error logs kept, the newest. `0`: keeps all. At most `1000000`. |

### `pprof`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `enable` | bool | `false` | Serves Go's profiling pages (`/debug/pprof/`) on `addr`. Only a build with `-tags pprof` has them; any other build logs that the setting does nothing. |
| `addr` | string | `127.0.0.1:8316` | The profiling listener's address. It must be loopback (`127.0.0.0/8`, `::1` or `localhost`), or the load fails. |

## Environment variables

Core's settings are in the config file, not the environment. `pluxy` reads these:

| Variable | Default | What it does |
| --- | --- | --- |
| `PLUXY_HOME` | the folder in [pluxy's home](#pluxys-home) | Folder of the `config.json` that `pluxy serve`, `pluxy init` and the client commands use when given no config file. Absolute path. |
| `PLUXY_URL` | read from the config file | Core's base URL for the client commands; `--url` overrides it. |
| `PLUXY_MANAGEMENT_KEY` | for a core on this computer, the config's key while it is in clear, else core's local key | Management key for the client commands; `--key` overrides it. |
| `PLUXY_INIT_PORT` | unset: 7589, or the next free port when taken | Port of the first config `pluxy serve`, `pluxy setup` and `pluxy service install` write; `0` is a free port. A value that is not a port stops core. For tests. |
| `PLUXY_INIT_LISTEN` | unset: `127.0.0.1` and the port above | IP address and port of the first config `pluxy serve`, `pluxy setup` and `pluxy service install` write, such as `0.0.0.0:8400`; it wins over `PLUXY_INIT_PORT`. An address that is not loopback also sets `"management_allow_remote": true`. A value that is not an IP address and port stops core. The container image sets it. |
| `PLUXY_INIT_PAGES_LISTEN` | unset: the host of `listen`, a free port | IP address and port the first config `pluxy serve` writes for [`extension_pages.listen`](#extension_pages), such as `0.0.0.0:8401`. A value that is not an IP address and port stops core. The container image sets it, so the pages port is one a container can publish. |
| `PLUXY_TAILSCALE` | unset: `tailscale` on `PATH`, else where Tailscale installs it (`/usr/bin`, `/usr/local/bin` or `/usr/sbin`; on macOS `/usr/local/bin`, `/opt/homebrew/bin` or the Tailscale app; on Windows `Tailscale\tailscale.exe` in `Program Files`) | The full path of the `tailscale` program core runs for the Tailscale network method ([`GET /network`](management-api.md#network)). A path that is not absolute, or not a program, reads as Tailscale not installed. |
| `PLUXY_TEST_LOGIN_HOSTS` | unset | For tests: core passes it to every extension program, and when it is exactly `1`, extensions let account settings such as `auth_base_url` or `token_url` point sign-in, token and quota endpoints at a test server. |
| `PLUXY_TEST_GITHUB_URL` | unset: `https://github.com` | For tests: the address a `github:owner/repo` install source reads releases from, so a test can serve a fake release. An `https://` URL. |
| `PLUXY_TEST_CHECK_INTERVAL_MS` | unset: 15 minutes | For tests: the milliseconds that set how often core checks blocked accounts and routes again, and how soon it asks them to be checked, in place of 15 minutes; a value that is not a positive whole number is ignored. |
| `PLUXY_TEST_GIT_FILE` | unset | For tests: when it is exactly `1`, a git install source may be a `file://` URL as well as `https://`. |
| `PLUXY_TEST_TIME_SCALE` | unset | For tests: a whole number above 1 that shortens to that fraction the minute core waits after a quiet extension's own limits before it ends the attempt, and how long core keeps the answer of a package's piece. Core passes it on to extensions, such as the cache keeper, which shorten their own waits. |

Pluxy's home also reads `XDG_DATA_HOME` and `HOME` (Linux and other Unix systems), `HOME` (macOS)
and `LOCALAPPDATA` (Windows). Package registry downloads and the model catalogue refresh (while `models.catalogue_refresh` is on)
follow `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`.

An extension program starts with a cleared environment: `PATH` (and `SYSTEMROOT` on Windows),
`TZ` and `PLUXY_TEST_LOGIN_HOSTS` when core has them, and these three, which core sets:

| Variable | What it holds |
| --- | --- |
| `PLUXY_PROTOCOL_VERSIONS` | The protocol versions core speaks, comma-separated. |
| `PLUXY_SOCKET` | Path of the socket the extension listens on. |
| `PLUXY_EXTENSION_ID` | The extension's ID from its manifest. |

## Reloading

Core reloads its config file without a restart, on:

- a change to the file: core looks at its size and modification time every second
  (`pluxy serve -watch-interval`; `0` turns the watch off) and reloads once the file looks the same
  on two looks in a row;
- `SIGHUP` (Linux and macOS);
- `pluxy reload` or `POST /v0/management/reload`;
- a change made through the management API, the panel, the app or the `pluxy` command.

A reload reads and checks the file, prepares what it needs (a new extension version is started and
must complete its handshake), then switches in one step. A reload that fails at any step leaves the
running config in place and `pluxy status` shows why, with secrets replaced by placeholders.
Requests already running finish on the config and extension version they started with. The file
watch does nothing for contents core already loaded or for an empty file; `SIGHUP`, `pluxy reload`
and `POST /v0/management/reload` read again anyway and refuse an empty file. One exception to
all-or-nothing: an enabled package that is not running and fails to start again is skipped and
shown as failed; the rest of the config loads.

Everything applies on reload except:

- `listen` and `tls`: the rest of the file applies, core keeps serving on its current address and
  with its running TLS, logs that the new one waits, and takes it at the next start (a `tls` change
  whose files do not load is refused and the running config stays);
- `credentials_dir`, `packages.dir` and `extension_pages.listen`: a reload that changes one is
  refused and the running config stays.

A renewed certificate in the same `tls.cert` and `tls.key` files needs no restart: core looks at the
files at most once a second while connections arrive and serves the new pair from the next
connection on. While the files do not make a pair, it keeps the one it has.

When an extension's manifest or program changes, the new version starts first; the old one finishes
its running requests and stops, at the latest after the `drain_timeout_ms` it was started under. A
Responses WebSocket session lives in the old version and closes when its running turn ends. Routing
state (blocks, cooldowns, session bindings, the round-robin turn) carries over for every account
whose ID, extension and `settings` stay the same; an account whose `settings` change starts fresh.

`pluxy serve -safe-mode` starts core with no extensions: client requests fail with a 503, and the
config can still be checked and reloaded through the management API.

## config.yaml with CLIProxyAPI key names

A config file named `*.yaml` or `*.yml` is read with CLIProxyAPI's key names: its current layout
(`config-version: 8`, which must be 8 when present) and its older spellings. `ParseConfig` calls
`legacy.Translate` (`internal/legacy/config.go`), which rewrites the file to the JSON form
described above; both forms then go through the same checks and the same reload. The status of each
CLIProxyAPI key (supported, not supported yet, ignored) is in the tables at the top of that file;
auth files of CLIProxyAPI's auth folder are mapped in `internal/legacy/auth.go`, and
`pluxy import cpa` brings both into a running core. `internal/legacy/testdata/config.example.yaml`
is a copy of CLIProxyAPI's example config.

Each load logs the settings the file uses that are not supported yet, the ones ignored for good, and
unknown keys; none of these stops core. Rules that differ from the JSON form:

- `management.secret-key` is `management_key`, as written: a bcrypt hash, as CLIProxyAPI writes it
  over the key, or a key in clear, which core replaces with its hash in the file. A file with no
  management key is refused.
- `access.api-keys` is `client_keys` and must hold at least one key (CLIProxyAPI serves anyone when
  it is empty).
- Session affinity is off unless the file has `routing.session-affinity: true`; in JSON it is on by
  default.
- `requests.nonstream-keepalive-interval`, in whole seconds, sets `routing.nonstream_keepalive_ms`
  when it is above `0`. At `0` or unset, CLIProxyAPI's default, pluxy keeps its own default of 15
  seconds; an import lists an explicit `0` as changed.
- A file that names no `routing.strategy` uses pluxy's default, `soonest-reset`; `round-robin`
  stays `round-robin`. An import (`pluxy import cpa`, or the switch from CLIProxyAPI) leaves
  `round-robin`, CLIProxyAPI's default, out, so the imported config uses `soonest-reset`, and lists
  the key as changed.
- Settings only pluxy has keep their JSON names: `packages`, `extensions`, `extension`,
  `extension_pages`, `drop_policy`, `token_count_estimate`, `credentials_dir`, `cors`,
  `tools`, `client_key_labels`, `quota_keys` and `agent_keys`. Provider key sections become accounts of the installed packages
  `pluxy/codex`, `pluxy/claude`, `pluxy/gemini`, `pluxy/xai` and `pluxy/openai-compatible`; those
  packages must be installed first.
- A `proxy-url` that is not an `http`, `https`, `socks5` or `socks5h` URL, `direct` or `none`
  fails the load. A header `Host`, `Content-Length`, `Transfer-Encoding` or `Connection` fails the
  load. A `payload` path outside the parts CLIProxyAPI's example config uses fails the load.
- Fallback chains cannot be written in YAML. Editing chains through the management API on a YAML
  config answers 409. Chains are made at load only for model names that several providers serve,
  at most 8 steps each; names that differ only in letter case are one name there, and the chain
  takes the spelling read first.
- `models` entries of an `openai-compatibility` group that share an `alias` are a
  [model pool](#model-pools) on each of the group's accounts, every entry kept with its `alias` and
  `force-mapping`; the load notes it, and the import's row for the group names each pool. There an
  entry without an `alias` whose name, or whose name without its [thinking suffix](#thinking-suffixes),
  another entry gives as its `alias` is left out and named, as CLIProxyAPI sends that name to the
  entries that carry it as an alias. In the other `api-keys` sections CLIProxyAPI sends a name to the
  upstream model of the first entry with both a `name` and an `alias` whose `alias` or `name`, as
  written or without its thinking suffix, is that name, case aside, and to an entry without an
  `alias` only when no such entry has it; a name with a suffix is looked for as written first, then
  without it. So the first entry for a name is brought with the upstream model CLIProxyAPI sends the
  name to and, when that is not its own, with the `force-mapping` of the first entry whose `alias` is
  the name (as written, else without its suffix); the load and the import name each entry so changed.
  An entry without an `alias` whose name ends in a thinking suffix and is found only without it is
  left out and named instead when another entry gives exactly the name without the suffix (same
  case, no space before the suffix): pluxy sends that name through that entry, at that thinking
  level, and answers with that entry's name when it forces mapping, as CLIProxyAPI does.
  A later entry for the same name is left out and named, as CLIProxyAPI serves a repeated name from
  its first entry. In every section an entry that repeats a name and upstream model already brought
  counts once and is not named. `plugins.configs.lamplighter` is read
  as `routing.ignition`, which core moves into the settings of package `pluxy/cache-keeper` once.
- Ignored for good: Claude cloaking (`cloak`, `fingerprint-profile`, `disable-claude-cloak-mode`,
  `upstream.claude.header-defaults`) and the whole `oauth.providers.devin` section (its
  `sensitive-words`). `disable-codex-cloaking` is not ignored: it sets `codex_identity: false`.
- `force-mapping` on an `oauth.model-alias` entry, on an `api-keys` model, and on an alias in an auth
  file is [`force_mapping`](#force_mapping). `display-name` on those entries is `display_name`.
- `oauth.model-alias` and `oauth.excluded-models` become the extension's `model_alias` and
  `excluded_models`, which pluxy applies to the extension's API keys too, where CLIProxyAPI applied
  them to sign-ins only.
- Where one `oauth.model-alias` channel or one auth file's aliases repeat an alias for another model,
  the first entry counts, as in CLIProxyAPI. Each entry left out is named: a channel's by the load
  and the import, an auth file's by the import.
- An xAI auth file with `using_api: true` (CLIProxyAPI's "Use official API") becomes a `pluxy/xai`
  account with the setting `official_api: true`: its Grok sign-in is sent to xAI's API
  (`https://api.x.ai/v1`, or the file's `base_url`) with plain headers, not to the Grok CLI's chat
  proxy. Its quota still comes from the chat proxy's billing; when that has nothing, from xAI's
  `/v1/me`, which says whether the account is out of credits.
- Keys match exactly (`Port:` is not `port:`). Environment variables CLIProxyAPI reads
  (`MANAGEMENT_PASSWORD`, `PGSTORE_*`, `GITSTORE_*`, `OBJECTSTORE_*`) and its `.env` file are not
  read.
- A relative path (including `oauth.auth-dir`) is relative to the config file's folder, not the
  folder pluxy was started in.

## Containers

The image (`Dockerfile`) runs core as user and group 65532 and starts
`pluxy -config /config/config.json`. It sets `PLUXY_HOME=/config` so commands such as
`docker compose exec core pluxy status` find the same config from any working folder.
Core keeps its config, credentials, packages, usage and logs in `/config`. The extensions'
sockets and scratch files go to `/tmp`.

On a first start with an empty `/config`, core writes a config that listens on `0.0.0.0:8400` with
`"management_allow_remote": true`, because requests from the host arrive through Docker's network
(the image sets `PLUXY_INIT_LISTEN=0.0.0.0:8400`), and serves extension pages on `0.0.0.0:8401`
(`PLUXY_INIT_PAGES_LISTEN`).

In the repository root, copy [compose.example.yaml](../compose.example.yaml) to `compose.yaml`.
To build locally before the first image is published, replace the `image:` line in your copy
with `build: .` at the same indentation. Start core and wait for the health check to pass.

```bash
docker compose up -d --wait
docker compose exec core pluxy status
```

For the first sign-in, make a management key and save it when it appears. Running this
command again replaces the key, so anyone using the old one must sign in again.

```bash
docker compose exec core pluxy key rotate-management --yes --show-key
```

Open `http://127.0.0.1:8400/panel/` and sign in with that key. Use
`docker compose exec core pluxy <command>` to run other commands. The example keeps
`/config` in the named volume `pluxy-config` and publishes both ports on this machine only. A
panel opened at `127.0.0.1` or `localhost` loads extension pages from port 8401 of the same
computer, so publish 8401 on the same port of the host. To open the panel by another name or
publish the pages on another port, set [`extension_pages.url`](#extension_pages).

With rootless Docker, a new named volume at `/config` inherits the folder's ownership from the
image. Reuse that volume when you recreate the container. Once `/config/config.json` exists,
core reads the saved settings and ignores `PLUXY_INIT_LISTEN` and `PLUXY_INIT_PAGES_LISTEN`.

For a bind mount, make the host folder writable by the user that runs core inside the
container (UID and GID 65532). Rootless Docker can map those IDs to different ones on the
host. Use the mapped host IDs when setting ownership, and keep `credentials/` and `state/`
private to that user.

The image's health check runs every 30 s: `wget` of `http://127.0.0.1:8400/healthz`; with another
port or `tls.enable`, override it.

`pluxy --version` in an image built without the `VERSION` build argument reports the core version
the desktop app packs (`desktop/core-release.json`) and the time of the build; the `VERSION`,
`COMMIT` and `DATE` build arguments set what it reports. The separate `MODULE_VERSION` argument
sets the Go module version for `pluxy ext new`, including the leading `v`.
