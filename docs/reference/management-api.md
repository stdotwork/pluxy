# Management API

The management API is the HTTP API that controls a running core. The `pluxy` command
([cli.md](cli.md)), the web panel and the desktop app all use it, and can do nothing it cannot. The
client API that coding tools call (`/v1/...`) is separate; this page covers it only where noted.

The Go types of every request and reply, and a Go client, are in
[`management/`](../../management/README.md).

## Reach the API

| | |
| --- | --- |
| Address | Core's `listen` address with the prefix `/v0/management`, such as `http://127.0.0.1:7589/v0/management/status`. Use `https` when `tls.enable` is on |
| Key | `Authorization: Bearer <key>` (scheme in any case): the management key, or core's local key from this machine |
| Other machines | Refused with 403 `remote_disabled` before the key is read, unless `management_allow_remote` is `true`. This applies to the management API only: the client API and the panel's page (`/panel/`) answer every machine |

```bash
curl -H "Authorization: Bearer $MANAGEMENT_KEY" http://127.0.0.1:7589/v0/management/status
```

### Get a key

Every core has a management key; a config without one is refused at start. The first start, and
`pluxy init`, write a config that listens on `127.0.0.1` with one client key and one management
key, and show the management key once on a terminal. `pluxy key rotate-management --show-key` makes
a new key and shows it once. It needs no old key, since it uses the local key.

### Where the key is kept

- **The config holds only a hash.** `management_key` (`management.secret-key` in a `config.yaml`)
  is a bcrypt hash (cost 10). A key in clear in the file still works: at start or reload core
  replaces it with its hash and leaves the rest of the file as it was. If core cannot write the
  file, it logs a warning and runs on the clear key. A key longer than 72 bytes stays in clear, with
  a warning. A value starting with `$2` is always a hash; one core cannot check (wrong length, a cost
  outside 04 to 31) is refused at load. `PUT /config` hashes a clear key the same way.
- **Checking a key.** Core checks a key with bcrypt once, then remembers a SHA-256 digest of up to 64
  matching keys until the hash changes. At most two bcrypt checks run at a time; a call that waits 2
  seconds for its turn is 503 `unavailable` and does not count as a wrong key.
- **Core's local key.** At each start core writes a new random key to `state/local-management-key`
  beside its config, readable by your user only, and removes it at a clean stop. It works only in a
  call from this machine; from another machine it is a wrong key. It is never written to the config
  or logged, and rotating the management key does not change it. The `pluxy` command uses it when
  given no key and the config holds only a hash; the desktop app uses it for the core it runs.
- **What this protects.** No lasting key sits in clear in the config or `state` folder (except the
  two cases above), so a copied, synced or shared config lets no one in. It does not stop a program
  that runs as your user, such as an unverified extension: that program can read the local key.

### Where a call comes from

A call is **from this machine** when both hold:

- It arrives from a loopback address, or from the address it arrived at (a program on this machine
  calling one of core's network addresses, including through this machine's own NAT, such as a
  Docker bridge).
- It carries no header a proxy adds, unless core took the client address from that header. Those
  are `Forwarded`, `Via`, `CDN-Loop`, any `X-Forwarded-*` or `X-Original-*`, `X-Real-IP`,
  `X-Client-IP`, `X-Cluster-Client-IP`, `True-Client-IP`, `CF-Connecting-IP`, `CF-Connecting-IPv6`,
  `Fastly-Client-IP`, `X-Azure-ClientIP`, `X-Azure-SocketIP`, `X-Envoy-External-Address` and
  `Tailscale-Funnel-Request`, in any case, with a non-empty value.

The client address is the connection's, or, for a connection from a proxy listed in
`trusted_proxies`, the client the proxy names in `X-Forwarded-For` or `X-Real-IP` (which counts as
this machine only when it is loopback).

**Proxies on this machine.** A proxy that adds a forwarding header keeps its callers from counting as
this machine. Apache, Caddy, Traefik, ngrok, Tailscale Serve and Cloudflare add one by default.
nginx, HAProxy and raw TCP forwards (`tailscale serve --tcp`, `--tls-terminated-tcp`, `ssh -L`) add
none, so every call they pass on counts as from this machine. Make such a proxy send
`X-Forwarded-For` (in nginx, `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`).

**Tailscale.** Tailscale can pass tailnet calls to `127.0.0.1` without any header: in userspace
networking (Tailscale's container image, ChromeOS, Synology without a TUN device) it forwards every
connection to this machine's tailnet addresses, and `tailscale serve --tcp` does the same in any
mode. On Linux, core looks up which program holds the other end of each loopback connection:

- A connection held by `tailscaled` counts as passed on by a proxy, not from this machine. Core then
  takes no client address from its forwarding headers, whatever `trusted_proxies` lists.
- For a `tailscaled` in userspace networking, core asks its LocalAPI `whois` which tailnet device
  the connection came from. It trusts the answer only from a `tailscaled` that runs as root or as
  core's user and listens on its socket. A named device is treated like any other machine at its
  tailnet address. Core asks one question at a time, waits at most a second, and after a failure
  asks nothing for 5 seconds; unanswered calls stay at `127.0.0.1`.
- While such a `tailscaled` runs, a loopback connection core cannot find, or any call while core
  cannot list `tailscaled`'s files, also counts as passed on.
- When core cannot see `tailscaled`'s connections (it runs as another user, or with a capability
  core lacks), it goes by user for a `tailscaled` that may use userspace networking: connections
  from that user count as passed on. If that is core's own user, the `pluxy` command and the desktop
  app are refused where only this machine may call. Run `tailscaled` as another user.

Core cannot see a `tailscaled` in another process namespace, behind `/proc`'s `hidepid`, or on macOS
and Windows. A Tailscale sidecar container that shares core's network namespace is such a case:
tailnet calls then count as from this machine, and only the management key guards the API. Keep a
long random key, keep `management_allow_remote` off, and limit access with Tailscale's rules.
Wherever core cannot tell which calls Tailscale passes on, do not list `127.0.0.1` in
`trusted_proxies`: a tailnet device could then claim any address.

**Root proxies.** A proxy on this machine running as root (Tailscale Serve and Funnel where Tailscale
runs as root: `tailscaled` on Linux, the macOS Standalone app and open-source `tailscaled`, the
Windows `Tailscale` service as LocalSystem) gets one more trust without `trusted_proxies`: core
counts its callers' wrong keys by the last address in `X-Forwarded-For`. Such calls still do not
count as from this machine, and are shown at `127.0.0.1`. `X-Forwarded-Proto: https` from any caller
makes setup snippets use `https://`.

### Wrong keys

A call with no key is 401 `unauthorized` and is never counted. A blocked caller is refused with 403
`blocked` and `Retry-After` before its key is checked, and core logs a line naming it.

| Caller | Blocked after | For | Cleared by |
| --- | --- | --- | --- |
| Another machine (IPv6 by /64; Tailscale `fd7a:115c:a1e0::/48` addresses one by one) | 5 wrong keys in a row | 30 minutes | A right key; forgotten after 2 hours without a failure |
| This machine, with core's local key | Never counted | | |
| This machine, any other key (all loopback addresses share one count) | 5 wrong keys in a row | 10 seconds | A right management key |
| All callers through a root proxy at one loopback address, and Tailscale calls with no device named, together (besides their own counts) | 50 wrong keys not yet forgotten (one forgotten every 36 seconds) | 30 minutes | Time only |

Behind a proxy on another machine that is not in `trusted_proxies`, every client shares the proxy's
address, so one client's wrong keys block all of them.

Wrong client keys on the client API are counted the same way, on separate counts: a client blocked
for wrong client keys can still manage core, and the other way round. A blocked client's requests
are 429 in the client's own error format, with `Retry-After`. Wrong client keys through a proxy on
this machine that core cannot tell callers apart behind are not counted, except calls Tailscale
passes on, which are counted as in the table. Wrong link tokens and panel
sign-in codes have counts of their own ([home-link.md](../internals/home-link.md),
[Opening the panel signed in](#opening-the-panel-signed-in)).

## Conventions

- **Bodies.** JSON in and out, UTF-8, read up to 1 MiB (4 MiB for `POST /accounts/import`, 16 MiB
  for `POST /usage/import`, 256 KiB for a stored theme, 512 MiB for `POST /packages/upload`); larger
  is 413. A call that takes no body ignores one.
- **Times** are RFC 3339 in UTC, except `desired.at` and `active.at` in `GET /status`, which carry
  the server's offset. Durations are whole milliseconds in fields ending `_ms`.
- **Unknown fields.** These calls refuse an unknown field, or anything after the JSON object, with
  400: `POST /models/refresh`, `POST /config/validate`, `PUT /config`, `PATCH /settings`,
  `POST /setup/apply`, `POST /setup/skip`, `POST /setup/import`, `POST /setup/switch`,
  `POST /setup/switch/back`, `PUT /chains/{name}`, `PUT /theme`, `POST` and `PATCH` on
  `/client-keys`, `/quota-keys` and `/agent-keys`, the `POST /setup/quota-source/{tool}/...` calls,
  `POST /management-key/rotate/commit` and `PATCH /accounts/{id}`. Other calls ignore unknown
  fields. `PUT /themes/{publisher}/{name}` stores any JSON object.
- **Secrets.** No reply holds a credential, client key, management key or local key, except
  `POST /client-keys` and the other key-making calls, the `reveal` calls, the management key
  rotation calls and `POST /panel/sign-in`.
- **Changes are whole.** A change to the config is applied completely or not at all, through the
  same steps as a reload; requests already running finish on what they started with.
- **Package IDs** in paths are `publisher/name`, two path segments.
- **`X-Pluxy-Client`.** A call may send `cli`, `panel` or `app`; config history records it.
- **Version.** `GET /status` has `management_api`, a number that goes up when a call changes in a
  way an older client would misread; between such changes fields are only added. Every reply that
  passed the key check carries `X-Pluxy-Management-API` and `X-Pluxy-Version`. The `pluxy` command
  warns when the number is outside `OldestAPIVersion` to `APIVersion` in `management/`, and the
  panel and app show a notice naming the older side.

### Errors

Every failure is `{"error": {"code": "...", "message": "..."}}` with a fitting HTTP status. `code` is
stable; `message` is for people. An account call that failed at the extension may add `status`,
`provider_code`, `retryable`, `retry_after_ms` and other members of the extension's error.

| Status | Codes | Meaning |
| --- | --- | --- |
| 400 | `invalid_request` | The request does not parse, lacks a required member, or has a field or value the call does not take |
| 400 | `file_required` | `POST /vertex/import`: no file, or a file the provider refuses (with its code, such as `invalid_json`, `invalid_service_account` or `project_id_missing`) |
| 401 | `unauthorized` | No key, or a wrong key |
| 403 | `remote_disabled` | From another machine while `management_allow_remote` is off |
| 403 | `local_only` | A call only this machine may make: a package source read from core's disk, `POST /stop`, or a panel sign-in not from this computer |
| 403 | `local_key_only` | `POST /panel/codes` with a management key instead of core's local key |
| 403 | `blocked` | Too many wrong keys or sign-in codes from this caller; `Retry-After` says how long |
| 404 | `not_found` | No such route or thing; for `POST /vertex/import`, no installed provider takes the file |
| 405 | `method_not_allowed` | A management route, but not this method; `Allow` lists the methods |
| 409 | `conflict` | The thing changed since it was read, or the change would leave core unusable, or is otherwise not possible now; `message` says why |
| 409 | `changed` | An install with `expect_sha256` whose files are no longer those the gate showed; nothing was installed |
| 409 | `busy` | A reset is already being used on the account; or pluxy is already updating itself, or waits for a manual restart after an update |
| 409 | `source_build`, `package_manager`, `desktop_app`, `container`, `supervised`, `layout` | This pluxy does not update itself; `message` says what updates it ([Updating pluxy](#updating-pluxy)) |
| 409 | `release_refused` | `POST /update`: the release's `SHA256SUMS` is unsigned, signed by another key, or lists this computer's archive twice |
| 409 | `no_build` | `POST /update`: the release has no archive for this system and processor |
| 409 | `no_previous` | `POST /update/rollback`: no earlier version is kept |
| 409 | `in_config` | The account is set in the config file, so it changes only there |
| 409 | `login_running` | A sign-in for that account is already running; `error.login` is its ID |
| 409 | `same_account` | A file or key import is for an account core already stores under another ID |
| 409 | `link_closed` | `POST /link`: the home takes no link requests now |
| 409 | `code_ended` | `POST /link`: the join code is used up, expired or revoked |
| 409 | `not_reachable` | `POST /devices/codes`: no other computer can reach this pluxy |
| 409 | `logging_off` | `GET /logs` or `DELETE /logs` while logging to file is off |
| 412 | `conflict` | `If-Match` names no version the file or thing has now |
| 413 | `invalid_request` | The body is larger than core reads |
| 413 | `log_too_large` | A log over 2 MiB asked for with `format=json` |
| 422 | `invalid_config` | Extension settings fail their schema, or `GET /config` found the file does not parse |
| 422 | `invalid_request` | An account test names no model and the account lists none; a tool test finds no usable key or model |
| 422 | `refused` | Core checked the change and will not apply it; nothing changed |
| 422 | `unserved` | A fallback chain step names a model or account nothing can serve |
| 422 | `unsupported` | The extension does not take that account call, or the network method does not share |
| 429 | `rate_limit` | A package already runs 8 commands; two unverified uploads or two git consent clones are already being read |
| 409, 502, 504 | the method's problem code | `POST` or `DELETE /network/{method}/share`: the method cannot change now; `error.fix` says what fixes it ([Network](#network)) |
| 500 | `internal` | Core's own error |
| 502 | `fetch_failed` | A registry, archive or repository could not be fetched |
| 502 | `check_failed` | `POST /update`: the release site or its `SHA256SUMS` could not be fetched |
| 502 | `home_unreachable` | `POST /link` or a move: nothing answered at the home's address |
| 502 | `home_refused` | `POST /link` or a move: the home refused for another reason, or did not answer as a pluxy home |
| 502 | `move_pending` | `POST /accounts/{id}/move-to-home`: sent, but the home did not confirm; the move finishes on the next connect |
| 502 | `account_closed`, `auth`, `cancelled`, `extension_crashed`, `extension_protocol`, `extension_timeout`, `extension_unavailable`, `internal`, `invalid_request`, `not_found`, `permission`, `quota`, `rate_limit`, `unavailable`, `unsupported`, `upstream` | An account call ended on the extension's or provider's error, with its code |
| 503 | `unavailable` | Try again: a command's program cannot start, a home cannot read `state/devices.json`, key checks are busy, or request logs are still being written |
| 503 | `extension_unavailable` | The extension that would answer an account's models, quota or test is not running |
| 504 | `unavailable` | The service account login of `POST /vertex/import` did not finish in time |

## Core

### The index

`GET /v0/management/` replies `{"management_api", "routes": [{"method", "path"}, ...]}`: every
route this core serves, sorted by path then method, built from the routes it registers. There is no
OpenAPI document.

| Call | What it does |
| --- | --- |
| `GET /` | The index |
| `GET /status` | Core's live state ([below](#get-status)) |
| `GET /glance` | A summary for the tray: `{"needs_you", "pools", "link_requests"}` ([below](#get-glance)) |
| `POST /stop` | Finishes running requests and stops core: 202 `{"stopping": true}`. Core does not start again by itself unless a service manager does; stop a service with `pluxy stop`. From another machine 403 `local_only` |
| `POST /restart` | Restarts core in its own process, applying a pending address or TLS change: 202 `{"restarting": true, "listen"}`. It waits up to 2 minutes for client requests to finish; new connections wait meanwhile. 409 when core runs on a socket another program handed it; 422 `refused` when the config, its TLS or the new address cannot be loaded, and core keeps running |
| `POST /reload` | Reloads the config file. 200 with the status when the new revision is active; 422 with the status when it was refused (`desired.error`) |
| `GET /ui` | Extension pages and settings for the panel: `{"pages_origin", "pages_error", "extensions"}` ([below](#get-ui)) |
| `GET /extensions/{id}/config` | An extension's settings: its manifest's schema and the stored values. Secret text settings (marked `writeOnly`, or named like a secret with no `enum`) are never returned: their names are in `set`. 404 when the extension is not running or has no settings |
| `PATCH /extensions/{id}/config` | `{"values": {...}}`: changes settings; replies as `GET`. 422 `invalid_config` when a value fails the schema, or a `writeOnly` text is under 8 bytes (`null` clears one) |

#### GET /status

| Field | Meaning |
| --- | --- |
| `desired`, `active` | The newest config version seen (with `error` when refused) and the one serving, each `{"revision", "hash", "at"}` |
| `notices` | The active config's notices, and a notice while core runs a version it rolled back to after an update; left out when none |
| `extensions` | One entry per running generation: `id`, `version`, `generation`, `state` (`starting`, `active`, `idle`, `crashed`, `quarantined`, `draining`, `stopped`), `current`, `pid`, `restarts`, `crashes_in_a_row`, `last_error`, `retry_at`, `active_requests` |
| `rules` | Per package with [rules](protocol.md): `package`, `budget_ms`, `breaker` (`open` or `closed`), `breaker_opened`, and per rule `rule`, `phase`, `on_error`, `runs`, `matches`, `refused`, `overruns`, `time_ms`. Left out when none |
| `hooks` | Per package with hooks: `package`, `connections`, `idle`, `waiting`, and per hook `hook`, `phase`, `mode`, `on_error`, `budget_ms`, `calls`, `passed`, `replaced`, `refused`, `timeouts`, `overloads`, `errors`, `skipped`, `dropped`, `p50_ms`, `p99_ms` (last 512 calls), `breaker`, `breaker_opened`. Left out when none |
| `routers` | Per package with routing strategies or virtual models: `package`, `connections`, `idle`, `waiting`, and per router `router`, `kind` (`strategy` or `model`), `title`, `budget_ms`, `fallback`, `reads_prompt`, `in_use`, `shadowed`, `calls`, `decided`, `fallbacks`, `timeouts`, `overloads`, `errors`, `skipped`, `p50_ms`, `p99_ms`, `breaker`, `breaker_opened`, `last_error`. Left out when none |
| `strategy` | When `routing.strategy` names a package's strategy: `name`, `installed`, `default` (the built-in that routes while it is missing) |
| `safe_mode`, `first_run` | Booleans |
| `version`, `commit`, `built` | The build |
| `management_api` | The API version |
| `core_id` | This pluxy's ID among a home and its devices |
| `listen`, `listen_after_restart` | The address core answers on, and the one waiting for a restart (left out when none) |
| `started_at`, `can_restart` | When core last started, and whether `POST /restart` can restart it in place |
| `link_requests` | Devices asking to link, as `GET /devices` lists them in `requests`; left out when none |

Counters in `rules`, `hooks` and `routers` count from when the package was loaded.

#### GET /glance

`needs_you` counts accounts that are not turned off and need attention: `health.state` `needs_login`,
`banned` or `broken`, `state` `reauth_required` or `on_hold`, or an extension that is not running.
`pools` lists each provider with accounts in its serving pool and a quota reading, sorted by
`title`: `extension`, `title`, `accounts` and `limits`. The serving pool is the credential kind
routing tries first; it leaves out API keys kept beside subscriptions, turned-off and quota-only
accounts, and those counted in `needs_you`. Each limit is `{"id", "label", "left_percent",
"resets_at"}`: the mean share left (rounded, at least 1 while any remains) and the soonest future
reset among accounts that used part of it, in Unix seconds. Feature limits and paid usage are left
out; when every limit names models, the tightest model group per window is shown.
`link_requests` is as in `GET /status`.

#### GET /ui

`extensions` lists each running extension that declares pages or settings, sorted by `id`: `id`,
`version`, `permissions` (those its pages declare), `pages` (each `id`, `title`, `short`, `url`) and
`config` (true when it has settings). Extension pages are served on a separate listener whose origin
is `pages_origin`: `extension_pages.url` when set (refused when on the same site as the call's
`Host`), else `http://localhost:<port>` for a call to `127.0.0.1` or `::1` and
`http://127.0.0.1:<port>` for a call to `localhost`. For any other `Host` without
`extension_pages.url`, `pages_origin` is left out, page `url`s are empty and `pages_error` says why.

### Updating pluxy

Core updates itself from pluxy's GitHub releases when it runs from an install it owns: one
`install.sh` placed (with `install.json` beside the program), or an unpacked release folder (with
`bundled/` beside the program). `pluxy update` makes these calls ([cli.md](cli.md)).

| Call | What it does |
| --- | --- |
| `GET /update` | The update state ([below](#get-update)) |
| `POST /update/check` | Checks for the latest release now, even with `update.check` off, and replies as `GET /update`. Installs nothing. 409 `source_build` for a source build |
| `POST /update` | When the latest release is newer, starts installing it: 202 as `GET /update`, with `task`. Otherwise 200. Core downloads, checks, swaps the files and restarts. 409 with a reason code, `release_refused`, `no_build` or `busy`; 502 `check_failed` |
| `POST /update/rollback` | Restores the version the last update replaced, keeping the current one as `previous`, and restarts: 202 with `task`. 409 `no_previous`, a reason code, or `busy` |

#### GET /update

| Field | Meaning |
| --- | --- |
| `version` | The version running |
| `install` | `updatable`, then either `kind` (`installer` or `folder`), `dir` and `program`, or `reason` (a 409 code) and `why` |
| `check` | The `update.check` setting |
| `latest`, `newer`, `checked_at`, `check_error` | The last check's newest release, whether it is newer than what is installed, when it ran, and why it failed |
| `previous` | The version kept for rollback |
| `installed` | The version on disk when it is not the one running (after an update with `restart` `manual`) |
| `restart` | `in_place`, `service` (Windows: the service starts the new version) or `manual` (Windows without the service) |
| `task` | The update or rollback under way or last ended since start: `action`, `from`, `to`, `state` (`installing`, `restarting`, `installed`, `failed`), `error`, `started_at` |
| `last` | The last update or rollback installed, kept across restarts: `action`, `from`, `to`, `at`, and `reason` when core rolled back by itself |

An update downloads only the archive `SHA256SUMS` names for this computer, after checking the file's
signature against the release key built into pluxy, and changes no file before both checks pass. A
swap cut off part way is finished or undone at the next start. An update stays pending until the new
core has answered `/healthz` for a minute; if it stops before that (not by request), the next start
restores the earlier version, logs why, records it in `last` with a `reason`, and shows a notice in
`GET /status`. With `update.check` on (the default), core also checks once a day, starting a minute
after start, when `install.updatable` is true and not in safe mode, keeping the result in
`state/self-update.json`. It never installs on its own.

## Config

These calls read and change the config file core runs on: pluxy's JSON config
([config.md](config.md)) or a CLIProxyAPI `config.yaml`.

| Call | What it does |
| --- | --- |
| `GET /config` | `{"format", "hash", "content"}`: `json` or `yaml`, the file's `sha256:<hex>`, and the file with each secret replaced by a [placeholder](#placeholders). 422 `invalid_config` when the file does not parse |
| `POST /config/validate` | `{"content"}`: checks a document as a reload would, writing nothing and starting nothing. 200 `{"valid": true, "notices"}` or `{"valid": false, "error"}`. 409 only for a placeholder that matches no secret in the file now |
| `PUT /config` | `{"content", "base_hash"}`: replaces the file and applies it. 200 as `GET /config`. 409 when `base_hash` no longer matches or a placeholder's secret is gone; 422 `refused`, naming the line where it can |
| `GET /config/history` | `{"entries"}`, newest first ([Config history](#config-history)) |
| `GET /config/history/{id}` | One entry with `format`, `content`, `now` (what is in use now, shown the same way) and `now_hash`. For an account or appearance entry, `gone` is true when the account was removed or is now set in the config file. 404 when not kept |
| `POST /config/history/{id}/restore` | Puts a version back as a new change: 200 `{"restored", "kind", "account", "changed", "notes"}` |
| `GET /settings` | Every [setting](#settings) with its value in effect, and `hash`, the file as core last loaded it |
| `GET /settings/schema` | `{"settings"}`: each setting's `name`, `type`, `unit`, `values`, `min`, `max`, `default`, `restart`, `about` and `yaml` (its `config.yaml` key), and on a device `home` when the home manages it |
| `PATCH /settings` | Changes the named settings, nested as in `config.json`, such as `{"routing": {"strategy": "fill-first"}}`; replies as `GET` |
| `GET /routing/strategies` | `{"strategies", "selected", "in_use"}`: built-in strategies, then those of packages turned on, each `id`, `title`, `summary`, `built_in` or `package`, `selected`. `in_use` is core's default while the selected package strategy is missing or off |

### Changing the config

A change goes through the same steps as a reload: core prepares the new contents and only when they
are ready to serve writes the file and switches. The file is replaced in one step (through a symbolic
link if the path is one) and keeps its mode, and on Windows its access list. A refused change leaves
the file and the running config as they were. When another program writes the file while a change is
being prepared, the change is dropped with 409.

Structured changes (keys, settings, chains) write the file out again. A `config.yaml` keeps its
comments and key order and is written with two-space indents and no blank lines; a JSON config keeps
its key order and indent. New client keys go to `access.api-keys` in a `config.yaml` (or the root
`api-keys` list when only that exists); a new management key goes to `management.secret-key` (or
`remote-management.secret-key` when only that exists).

**Concurrent writers.** `GET /config`, `GET /settings`, `GET /client-keys`, `GET /quota-keys`,
`GET /agent-keys`, `GET /chains` and `GET /trusted-keys` send an `ETag`, `"sha256:<hex>"` (the file
on disk for `GET /config`, the file as last loaded for the others). These calls take `If-Match` with
one or more of those values:

- `PUT /config`, `PATCH /settings`
- `POST`, `PATCH` and `DELETE` on `/client-keys`, `/quota-keys`, `/agent-keys`
- `POST /management-key/rotate`, `POST /management-key/rotate/commit`
- `PUT` and `DELETE /chains/{name}`, `POST` and `DELETE /trusted-keys`
- `POST /setup/apply`, `POST /setup/import`, `POST /setup/switch` (checked before they start; a dry
  run does not check)

When the file is no longer a version `If-Match` names, the call is 412 `conflict` and writes nothing.
An empty `If-Match` is 412 too; `If-Match: *` or no header writes whatever the file holds. The replies
of `PUT /config` and `PATCH /settings` carry the new `ETag`. `base_hash` in the bodies of
`PUT /config` and `PATCH /settings` does the same with 409.

### Config history

Core keeps the last 50 versions of the config file it ran, and separately the last 50 changes to
signed-in accounts' settings (`PATCH /accounts/{id}`) and to the appearance (`PATCH /appearance`,
`PUT /theme`), in `state/config-history/`. A refused change, or one that leaves the file as it was,
is not kept. Client, quota and agent keys and the management key are never kept; other secrets are
kept only as placeholders, and a `proxy_url` with a login as its scheme and host with `redacted@`.

Each entry is `{"id", "kind", "account", "at", "by", "why", "hash", "sections", "current"}`:

| Field | Meaning |
| --- | --- |
| `id` | A number that never changes. Account and appearance entries start at 1000000001 |
| `kind` | `config`, `account` (with `account`, its ID) or `appearance` |
| `by` | `cli`, `panel`, `app` (from `X-Pluxy-Client`), `api`, `file` (a hand edit), `start` (a file found at start) or `core` |
| `why` | What changed, in words, such as `changed routing.strategy, usage.keep_days` |
| `sections` | Top-level keys that changed (for accounts and the appearance, the settings) |
| `current` | Marks the version in use now |

An account entry keeps `extension`, `added`, `label`, `disabled`, `priority`, `weight`,
`quota_only`, `spend_paid_usage`, `disable_cooling`, `max_concurrency`, `request_retry`, `prefix`,
`models`, `excluded_models`, `model_alias`, `proxy_url`, `proxy_login`, `headers`, `timeouts` and
`settings`. The first change to an account or the appearance also keeps how it was before, by `core`.

**Restore** puts a version back as a new change:

- A config version goes through the same steps as `PUT /config`. Client keys, labels, quota and agent
  keys and the management key stay as they are now. 409 for a version of the other file format; 412
  or 409 as for `PUT /config`; 422 `refused` when core refuses the file now.
- An account version puts back its settings, never its credential or secrets: secret headers,
  settings and proxy passwords stay as they are now (`notes` lists any that stay out). An account
  lent by a home gets back only whether it is turned off. 409 when the account was removed since
  (one added again under the same ID is another account), is now set in the config file, or the
  version has another `base_url` or `proxy_url` while the account holds a key, sign-in or secret.
- An appearance version puts back theme, mode, plan badges, density and layout; a theme no longer
  installed stays as it is.
- For account and appearance versions, `If-Match` takes `now_hash` from `GET /config/history/{id}`;
  412 when the account or appearance changed since.

### Placeholders

`GET /config` replaces each secret with a placeholder such as `pluxy-redacted-4f1c...`. The same
rules apply in a JSON config, a `config.yaml` and an account's `settings`:

- **Secret names.** Names are compared in lower case with separators removed (`accessToken`,
  `access_token` and `accesstoken` are one name), after dropping a trailing number or one of `value`,
  `pem`, `der`, `data`, `raw`, `b64`, `base64`, `hex`, `str`, `string`, `text`, `bytes`. A name is a
  secret when it is `apikeys`, `managementkey`, `clientkeys`, `quotakeys` or `agentkeys`, or ends in
  `token`, `secret`, `secrets`, `password`, `passwords`, `apikey`, `secretkey`, `privatekey`,
  `secretaccesskey` or `passphrase`. Under any key named `settings`, these are secret too:
  `authorization`, `auth`, `bearer`, `cookie`, `cookies`, `key`, `credentials`, `session`,
  `signature`, `jwt`, `sig`, `sas`, `pwd`, `passcode`, `code`, `codeverifier`, `pass`,
  `clientassertion`, and names ending in `passwd`, `authorization`, `cookie`, `cookies`, `signature`
  or `jwt`. `max_tokens`, `key_id` and `secret_name` are never secret.
- **Below a secret name**, every value is a secret, however deep, including through a YAML alias.
- **Credentials**: everything in an account's `credential` except `kind`.
- **Headers**: in a mapping whose name contains `header`, values of authentication headers
  (`Authorization`, `X-Api-Key`, cookies) or headers named like a secret.
- **URLs** with a user name, password or query, or a secret-named parameter in the fragment.
- **Copies**: a string secret of 8 bytes or more repeated as a whole value elsewhere.
- **`config.yaml` provider sections** follow these rules; any other key of the v8 `api-keys`
  mapping is a secret name.
- **Never secret**: `true`, `false`, `null`, the empty string, and comments.

A non-string secret has its type in its placeholder, so `1234` and `"1234"` differ. Messages never
show a secret.

When a document comes back through `PUT /config`, core puts each placeholder's secret back from the
file as it is now, and refuses (422, naming the line) a placeholder that would land anywhere its own
secret is not:

- A placeholder goes back at the same key. In a list it goes back in the same item, matched by `id`,
  else `name`, else the secrets it holds, so items can be reordered; a plain value may move within
  its own list only.
- A copy goes back only where the file holds that copy now, while the document still holds the
  secret it copies.
- An alias, a merge key (`<<`) or a mapping key that reads a placeholder where its secret is not is
  refused.
- A secret written with an explicit YAML tag goes back with its tag. A placeholder with an anchor
  makes core write the document out again, so quoting and spacing may change.
- **A changed address drops secrets.** When an item's address (scheme, host and port of `base_url`,
  any key ending in `base_url`, or `proxy_url`; `base-url` and `proxy-url` in a `config.yaml`)
  differs from the file's, or a placeholder moves into an item with another address, every
  placeholder in that item is refused. Write the secret itself with the new address. Another path,
  host case, or an explicit default port is not a change.

A placeholder is valid only while the file still holds that secret and core has not restarted
(placeholders are keyed hashes); otherwise the call is 409.

### Settings

A setting's name is its key in `config.json`, in the same unit. `PATCH` takes them nested as in the
file; a setting left out stays, and `null` restores its default (`null` for a group restores every
setting in it). What each one does is in [config.md](config.md).

| Setting | Values |
| --- | --- |
| `routing.strategy` | `round-robin`, `weighted`, `fill-first`, `least-active`, `soonest-reset` (default), or `<package>/<strategy>` while a package turned on offers it. A `config.yaml` stores `weighted` as `weighted-round-robin` |
| `routing.session_affinity.enabled` | `true` (default) or `false` |
| `routing.session_affinity.ttl_ms` | 1000 to 30 days (default `3600000`). In a JSON config, refused while affinity is off |
| `routing.force_model_prefix` | `true`: an account with a `prefix` serves its models only under it |
| `routing.max_attempts` | Upstream tries per request, counting the first; `0` (default) is no fixed limit |
| `routing.max_accounts` | Accounts per round; `0` (default) is no limit |
| `routing.max_wait_ms` | 0 to 30 days (default `0`) |
| `routing.request_retry` | 0 to 1000 extra rounds. `GET` shows `null` while core's own rules apply |
| `routing.disable_cooling` | `true`: failures leave no cooldown |
| `routing.transient_error_cooldown_ms` | `0` (default, core's backoff), `-1` (none), up to 30 days |
| `routing.quota_response_mode` | `usage-limit` (default) or `retryable` |
| `routing.nonstream_keepalive_ms` | `0` (off) up to 30 days (default `15000`) |
| `routing.pause_provider_after` | Failures in a row before pausing a provider; `0` never (default `5`) |
| `routing.max_provider_attempts` | Failed attempts at one provider per round; `0` is no limit (default `3`) |
| `routing.quota_refresh_ms` | Maximum age of a usage reading; `0` never reads, up to 30 days (default `1800000`) |
| `routing.explain` | `true` (default): replies carry `X-Pluxy-*` headers and the `pluxy` error member |
| `routing.timeouts.header_ms`, `.idle_ms`, `.total_ms` | Default upstream timeouts, up to 30 days; `0` turns one off. `GET` shows only those set (core's own are `60000`, `300000` and `600000`) |
| `logs.to_file` | `true` or `false` (default) |
| `logs.max_total_size_mb` | `0` (default, no cap) to `1048576` |
| `logs.request_log` | `true` or `false` (default) |
| `logs.error_logs_max_files` | `0` keeps all, up to `1000000` (default `10`) |
| `usage.enabled` | `true` (default) or `false` |
| `usage.max_events` | 1 to `200000` (default `10000`) |
| `usage.max_age_ms` | Up to 30 days (default `86400000`) |
| `usage.keep_days` | `0` keeps all, up to `1000000` (default `90`) |
| `models.catalogue_refresh` | `true` (default) or `false` |
| `models.prices` | Object keyed by model, each `{"input", "output"}` with optional `cache_read`, `cache_write`, `reasoning`, in US dollars per million tokens. Replaced whole; `{}` or `null` removes it. Rates 0 to 1000000, at most 1000 models, no name twice |
| `update.check` | `true` (default) or `false` |
| `packages.update_check` | `true` or `false` (default) |
| `packages.auto_update` | `true` or `false` (default) |
| `tools.env` | Folder variables for coding tools ([below](#tool-folders)): an object of `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `XDG_CONFIG_HOME`, `PI_CODING_AGENT_DIR`, `PI_CONFIG_DIR`, `OMP_PROFILE`, `PI_PROFILE`, `HERMES_HOME`, `GROK_HOME`, `GEMINI_CLI_HOME`, `CRUSH_GLOBAL_CONFIG`, `T3CODE_HOME`. Values are absolute paths (`~/` allowed for `PI_CODING_AGENT_DIR` and `T3CODE_HOME`), except `PI_CONFIG_DIR` (a folder name in the home folder) and the profile names. Replaced whole. JSON config only |
| `drop_policy` | `report` (default) or `reject` |
| `token_count_estimate` | `true` (default) or `false` |
| `proxy_url` | Outbound proxy for accounts without their own, shown with `redacted` for a login; sending it back as shown keeps the password; `""` removes it. Refused (422) while an account without its own proxy holds a secret and uses a plain `http://` address |
| `trusted_proxies` | IPs and CIDR ranges of proxies in front of core ([Where a call comes from](#where-a-call-comes-from)); list only proxies you run. `[]` removes it |
| `cors.allowed_origins` | `scheme://host[:port]` or `"*"`; `[]` removes it |
| `extensions.<id>.model_alias`, `extensions.<id>.excluded_models` | Per extension: alias entries (`name`, `alias`, optional `fork`, `display_name`, `force_mapping`) and model name patterns. `GET` lists only extensions with either set. `[]` removes one list, `null` for an ID removes both |
| `payload` | The payload rules, all five lists at once; `null` or `{}` removes them |
| `management_allow_remote` | `true` or `false` (default); applies at once |
| `listen` | `host:port` on an address this computer has. When core opened its own listener and the port is free, core moves at once and lists coding tools still set up for the old address in `stale_clients` (409 when the address cannot be opened). Otherwise it is written for the next restart (`listen_after_restart`). No default, so `null` is refused |
| `tls.enable`, `tls.cert`, `tls.key` | HTTPS; enabling needs a loadable certificate and key (relative to the config's folder). Used from the next start (`tls_after_restart`) |

`GET` also shows `from_this_computer`, `hash`, `listen_after_restart`, `tls_after_restart`,
`can_restart` and `stale_clients` (each `id`, `name`, `config`, `can_connect`,
`connected_by_pluxy`); `PATCH` refuses them.

A name that is not a setting is 400 with the close names (`did you mean routing.max_wait_ms?`), or
with the name that replaced a renamed one and its new unit. `routing.ignition` is refused with the
name of the package that holds it now (`pluxy/cache-keeper`; change it through
`PATCH /extensions/{id}/config`).

In a `config.yaml`, each setting is written to its CLIProxyAPI key (`yaml` in the schema); where the
file has only an older top-level spelling, that is changed. `routing.max_wait_ms` and
`routing.transient_error_cooldown_ms` are written in whole seconds (a value that is not is 409) and
`routing.session_affinity.ttl_ms` as a duration such as `2h`. A setting with no `yaml` key cannot be
written there: 409, and `null` for it changes nothing.

On a device, a `routing.` or `extensions.<id>.` setting is managed by the home: `PATCH` is 409 with a
message naming the home ([devices.md](../user/devices.md#settings-the-home-manages)).

## Keys

### Client keys

A client key is what a coding tool sends to the client API. Each has an `id` (a keyed hash, stable
across restarts, keyed by `state/key-id.key`), a `masked` form (first and last two characters; a key
under 8 characters is hidden whole) and an optional `label`.

| Call | What it does |
| --- | --- |
| `GET /client-keys` | `{"keys": [{"id", "masked", "label", "source"}]}`. On a device, the home's keys follow with `source` `home` |
| `POST /client-keys` | Adds a random key (`sk-` and 26 characters); optional `{"label"}`. 201 `{"key", "value"}` |
| `POST /client-keys/{id}/reveal` | 200 `{"key", "value"}`. Core logs the ID and caller's address, never the key |
| `PATCH /client-keys/{id}` | `{"label"}`; `""` or `null` removes it. 422 when a `config.yaml` sets the label through an alias or merge key |
| `DELETE /client-keys/{id}` | Removes the key and its label: 204. 409 for the last key |

A label is trimmed, one line, at most 64 characters, and never a key's value (400 otherwise). Labels
are kept in `client_key_labels` by key ID, shown by `GET /config`, and recorded with each usage
event. On a device, `reveal`, `PATCH` and `DELETE` of a client or quota key from its home are 409,
naming the home.

### Quota keys

A quota key reads account quota and nothing else, at [`GET /v0/quota`](#quota-for-outside-tools).
Every other client route answers it as a wrong client key, and the management API as a wrong
management key. Quota keys are kept in `quota_keys`, with labels in `client_key_labels`.

| Call | What it does |
| --- | --- |
| `GET /quota-keys` | As `GET /client-keys`, with the home's keys on a device |
| `POST /quota-keys` | Adds `pq-` and 26 characters; optional `{"label"}`. 201 `{"key", "value"}` |
| `POST /quota-keys/{id}/reveal` | 200 `{"key", "value"}`; logged without the key |
| `PATCH /quota-keys/{id}` | `{"label"}` |
| `DELETE /quota-keys/{id}` | 204. The last one can go |

### Agent keys

An agent key reaches pluxy's agent tools at [`POST /mcp`](#agent-tools-over-http) and nothing else,
for an agent that cannot run `pluxy mcp` on core's computer. Agent keys are kept in `agent_keys`,
are never shared with devices, and are left out of config history.

| Call | What it does |
| --- | --- |
| `GET /agent-keys` | `{"keys": [{"id", "masked", "label"}]}` |
| `POST /agent-keys` | Adds `pa-` and 26 characters; optional `{"label"}`. 201 `{"key", "value"}` |
| `POST /agent-keys/{id}/reveal` | 200 `{"key", "value"}`; logged without the key |
| `PATCH /agent-keys/{id}` | `{"label"}` |
| `DELETE /agent-keys/{id}` | 204. The last one can go |

### Management key

| Call | What it does |
| --- | --- |
| `POST /management-key/rotate/stage` | Makes a new key and holds it in memory only, one at a time, for 10 minutes; the old key keeps working. `{"value", "config"}` (the config file's absolute path). The only place the key is shown |
| `POST /management-key/rotate/commit` | `{"value"}`: writes the staged key's hash and puts it in use; the old key stops. 204, also for the key already in use, so a retry is safe. Any other value is 409 |
| `POST /management-key/rotate` | One step: `{"value"}`, the old key stops as the reply is sent. A lost reply leaves the caller with no key, so prefer stage and commit |

### Opening the panel signed in

The desktop app opens the panel of the core it runs already signed in. It asks for a one-minute
code, opens `http://127.0.0.1:<port>/panel/#sign-in=<code>`, and the panel trades the code for core's
local key before drawing anything. The code is after `#`, so the browser never sends it in a
request. The panel keeps the key for that tab only.

| Call | What it does |
| --- | --- |
| `POST /panel/codes` | `{"code", "expires_at"}`. Takes only core's local key (403 `local_key_only` with a management key, since the local key outlives a rotation), from this machine (403 `local_only`). Core keeps up to 16 code digests in memory |
| `POST /panel/sign-in` | `{"code"}`, no key: `{"key"}` with `Cache-Control: no-store`; the code is spent. The call must come from loopback and this machine, name a loopback address or `localhost` as `Host`, carry an `Origin` of this core's own address, and come from a socket owned by core's user; otherwise 403 `local_only`. A wrong, spent or expired code is 401; five in a row block sign-in codes from this machine for 10 seconds (403 `blocked`). Wrong codes and wrong keys do not block each other |

## Setup

Core scans its machine and proposes what to install; nothing is installed until asked. `first_run`
starts true on a core with no `state/setup.json`, no packages, no accounts and no credential files,
and stays true until `POST /setup/done`. Core scans by itself only at a first run's start.

| Call | What it does |
| --- | --- |
| `GET /setup` | The last scan ([below](#scan-results)), kept on disk |
| `POST /setup/scan` | Scans again; returns at once with `scanning: true`. Each probe has 4 seconds |
| `POST /setup/apply` | Installs and enables picks ([below](#apply-picks)) |
| `POST /setup/skip` | `{"step"}`, one of `switch`, `install`, `accounts`, `tools`: records a skipped step. Replies as `GET /setup` |
| `POST /setup/done` | Ends first run: `{"first_run": false}` |
| `POST /setup/import` | Imports a CLIProxyAPI setup ([below](#cliproxyapi-import-and-switch)) |
| `POST /setup/switch`, `POST /setup/switch/back` | Switches from CLIProxyAPI and back ([below](#cliproxyapi-import-and-switch)) |
| `GET /setup/clients/{tool}/paste` | Text to paste into a tool's config ([below](#client-paste-text)) |
| `POST /setup/clients/{tool}/connect` | Points a coding tool at core ([below](#connect-and-disconnect-a-coding-tool)) |
| `POST /setup/clients/{tool}/disconnect` | Undoes `connect` |
| `POST /setup/clients/claude-code/models` | The models a connect would write for given Claude Code settings |
| `POST /setup/clients/{tool}/agent-tools` | `{"on"}`: adds or removes pluxy's agent tools ([below](#agent-tools)) |
| `POST /setup/clients/{tool}/test` | Sends one request as the tool would ([below](#test-a-coding-tool)) |
| `POST /setup/sign-ins/{from}/use` | Moves a sign-in found on this computer into pluxy ([below](#use-a-sign-in-found-on-this-computer)) |
| `GET /setup/quota-source` | Outside tools that can read quota ([below](#outside-tools)) |
| `POST /setup/quota-source/{tool}/connect`, `.../disconnect`, `.../agent-tools` | Sets up T3 Code ([below](#outside-tools)) |

### Scan results

`GET /setup` replies:

| Field | Meaning |
| --- | --- |
| `first_run`, `scanning`, `scanned_at` | State of setup and the last scan |
| `found` | `clients`, `sign_ins`, `imports` and `core` (below) |
| `picks` | Packages to offer, in display order (below) |
| `pools` | How accounts in service are grouped for routing: `[{"provider", "kind", "accounts"}]`, sorted by provider then kind; accounts highest `priority` first |
| `registries` | How many registries core reads |
| `update_check`, `update_check_asked` | `packages.update_check`, and whether setup has recorded an answer |
| `skipped` | Skipped steps, in the order `switch`, `install`, `accounts`, `tools` |

```json
{
  "clients": [
    {"id": "claude-code", "name": "Claude Code", "installed": true, "version": "2.4.1",
     "config": "~/.claude/settings.json", "state": "not-configured",
     "can_connect": true, "agent_tools": "off"}
  ],
  "sign_ins": [
    {"provider": "pluxy/codex", "from": "codex", "label": "Codex is signed in on this computer", "movable": true}
  ],
  "imports": [
    {"kind": "cliproxyapi", "config": "~/cliproxyapi/config.yaml", "auth_dir": "~/.cli-proxy-api",
     "accounts": 7, "address": "127.0.0.1:8317", "running": {"pid": 4242, "unit": "cliproxyapi.service"},
     "last_import": {"at": "2026-11-20T08:30:05Z", "brought": 31, "changed": 3, "not_brought": 6}}
  ],
  "core": {"listen": "127.0.0.1:7589", "reachable_from_network": false, "os": "linux"}
}
```

**`clients`** lists twelve coding tools: `claude-code`, `codex`, `opencode`, `pi`, `omp`,
`claude-desktop`, `grok-build`, `hermes`, `gemini-cli`, `aider`, `crush` and `kilo`. Paths start with
`~/`, or `%USERPROFILE%\` when `core.os` is `windows`. A CLI tool counts as installed when its program
is on core's `PATH` or in `~/.local/bin` (on macOS also `/opt/homebrew/bin` and `/usr/local/bin`).
Claude Desktop counts when its app or data folder is found. `can_connect` and `connected_by_pluxy`
are left out when false. `agent_tools` is `on`, `off` or `unsupported` (all but `claude-code`,
`codex`, `opencode`, `pi`, `gemini-cli` and `kilo`). `state` is:

| `state` | Meaning |
| --- | --- |
| `not-configured` | Not set up for this core; also every tool until its add-on is installed, and a tool that has never run |
| `configured` | Points at this core's address, scheme and port. For a core on every interface, a loopback or own address on that port counts too |
| `needs-update` | Holds pluxy's setup, but it is incomplete or out of date. Includes a Pi connected under older file names, and an OpenCode file with `providers.pluxy`, which must be removed before `connect` writes |
| `refused` | A file the tool's add-on would refuse to change; its pick is not suggested |
| `unchecked` | The add-on cannot run (turned off, revoked, changed on disk, failing), so the state is unknown |

**`sign_ins`** says only that a sign-in exists; core reads no token until asked. `movable` is true
for one core can take over (Codex's `~/.codex/auth.json`). On macOS, Claude Code keeps its sign-in
in the Keychain, which core does not read; core counts Claude Code as signed in when its config names
an `oauthAccount`, and says so in the label.

**`imports`** lists the CLIProxyAPI setups of core's user, inside the home folder: those a running
CLIProxyAPI uses, those a systemd user service or a launch agent starts, EasyCLIProxyAPI's, and
`~/cliproxyapi`, `~/CLIProxyAPI` and `~/.cli-proxy-api`. `accounts` counts what an import would
bring. `running` (while it runs) has `pid` and `unit` (`system` for a system service, a launch agent
label on macOS) or `app`. `switched` (while pluxy holds its place) has `at`, `address` and `before`.
`last_import` counts the rows of each list of the last import's report.

**`picks`**:

```json
[{"id": "pluxy/claude", "kind": "provider", "title": "Claude", "summary": "Claude subscriptions and API keys",
  "installed": false, "suggested": true, "because": "Claude Code is installed on this computer"}]
```

A provider pick is `suggested` when its tool is installed or a sign-in for it was found; a tool's
add-on pick when the tool is installed and its config is not `refused`. A provider pick the person
passed over has `declined: true`, `suggested: false` and keeps its place. It is passed over when
`POST /setup/apply` names another provider pick while it was suggested and not installed.

### Apply picks

`POST /setup/apply` takes `{"picks", "allow_unverified", "consents", "update_check"}` and needs at
least one pick or `update_check`.

- Each pick installs and enables as [`POST /packages`](#install-a-package) does with `enable`. Picks
  that come with pluxy need no consent.
- `consents` agrees to single unverified picks, each `{"id", "version", "expect_sha256"}` from the
  gate it showed, so only that release installs; a changed package makes that pick's result `error`.
  An invalid consent makes the whole call 400 before anything installs. `allow_unverified` without a
  consent is not tied to a digest.
- `update_check` writes `packages.update_check` first and records that setup asked.

Replies `{"results": [{"id", "status", "package", "error", "gate"}], "update_check"}`, `status`
`done`, `error` or `unverified` (with the gate). One failure does not undo the others.

### Client paste text

`GET /setup/clients/{tool}/paste` returns what a first `connect` would write, for a tool with no
settings yet; merge it into existing settings. `{tool}` is a tool ID or alias (`claude`, `oh-my-pi`,
`codex-cli`, `grok`, `hermes-agent`, `gemini`, `kilo-cli`, `kilocode`, or a setup package ID with `/`
as `%2F`), in any case.

| Field | Meaning |
| --- | --- |
| `tool`, `name` | Canonical ID and name |
| `base_url` | Core's own address for a caller on core's machine; otherwise the address the caller used (its `Host` and scheme) |
| `key` | `<client-key>`, or with `key_id` `<client-key:ID (MASKED)>`; never the value |
| `files` | Each `{"path", "content"}`, path from the home folder |
| `note` | What else the files need |
| `model` | The model the files start with; left out when core serves none (the files then hold `<model-id>`) |
| `models`, `model_groups` | Chat models the tool can use, and the same grouped by extension |

Query parameters: `key_id`, a client key ID; `model`, trimmed, at most 240 characters, no control
characters (400 otherwise), and a chat model core serves (422 otherwise). For `claude-code`, `model`
may also be one of Claude Code's own aliases (`opus`, `sonnet`, `haiku`, `fable`, `best`,
`opusplan`), with or without `[1m]`. For `claude-desktop`, it must be a Claude name.

**Choosing a model.** Without `model`, core picks the best match among served chat models:

1. A model made for the tool (Claude Code: a name with `claude-opus`, `claude-sonnet` or `claude`;
   Codex: `codex` or `gpt-`), from the tool's own provider first (Claude Code and Claude Desktop
   `pluxy/claude`, Codex `pluxy/codex`, Grok Build `pluxy/xai`, Gemini CLI `pluxy/gemini`).
2. Otherwise the most capable chat model: a top-tier word (`fable`, `opus`, `pro`, `max`, `ultra`,
   `large`) before none, before a small-tier word (`mini`, `nano`, `lite`, `flash`, `fast`, `haiku`,
   `small`, `tiny`, `micro`, `air`), then the highest version.
3. Tools without their own provider prefer the provider whose chat models the most accounts serve
   (on a tie: Claude, Codex, xAI, Antigravity, then by extension ID).

400 for a caller on another machine whose `Host` core cannot use; 404 for an unknown tool or
`key_id`.

### Connect and disconnect a coding tool

`POST /setup/clients/{tool}/connect` points a tool on core's machine at core, with core's address, a
client key made for the tool, and its starting models. `pluxy tool connect` and the Connect buttons
make this call. Core runs the tool's add-on, as core's user, which writes the files and keeps a copy
to put back:

| Tool | Add-on | Files |
| --- | --- | --- |
| `claude-code` | `pluxy/claude-code` | `~/.claude/settings.json` |
| `codex` | `pluxy/codex-setup` | `~/.codex/config.toml`, `~/.codex/auth.json` |
| `opencode` | `pluxy/opencode` | `~/.config/opencode/opencode.jsonc` (or `.json`) |
| `pi` | `pluxy/pi-setup` | `~/.pi/agent/`: `pluxy.json`, `settings.json`, `pluxy-models.json`, `pluxy-provider/` |
| `omp` | `pluxy/omp-setup` | `~/.omp/agent/`: `models.yml`, `config.yml` |
| `claude-desktop` | `pluxy/claude-desktop` | `claude_desktop_config.json` and a gateway profile (`~/.config/Claude-3p` on Linux) |
| `grok-build` | `pluxy/grok-setup` | `~/.grok/config.toml` |
| `hermes` | `pluxy/hermes-setup` | `~/.hermes/config.yaml`, or the active profile's |
| `gemini-cli` | `pluxy/gemini-setup` | `~/.gemini/.env` (`GOOGLE_GEMINI_BASE_URL`, `GEMINI_API_KEY`, `GEMINI_MODEL`), `~/.gemini/settings.json` |
| `aider` | `pluxy/aider-setup` | `~/.aider.conf.yml` (`openai-api-base`, `openai-api-key`, `model: openai/<model>`) |
| `crush` | `pluxy/crush-setup` | `~/.config/crush/crush.json` |
| `kilo` | `pluxy/kilo-setup` | `~/.config/kilo/kilo.jsonc` (or `.json`) |

The optional body is `{"label", "model", "agent_tools"}`. `label` names the key (default: the tool's
name). `model` is checked as for paste, and refused (422) before anything is written when core does
not serve it. `agent_tools` says whether to add [agent tools](#agent-tools); by default a first
connect of a tool that supports them adds them and a reconnect keeps them as they are; `true` for
another tool is 422 `unsupported`.

**What connect writes:**

- Every other setting stays as written; settings that would send another credential are removed.
  Files it writes are readable by their owner only, and disconnect restores the earlier mode. A
  missing tool folder is created, private to the user. A file or folder that is a symbolic link is
  followed and kept as a link (refused on Windows).
- **Models.** `model` sets the starting model. Without it, a tool keeps the models it has while core
  serves them, else takes the best match. First connects with no model served are 422 ("add an
  account first"), except for Codex.
- **Claude Code.** `model` sets only its `model` setting. A file not yet pointed at pluxy gets Claude
  Code's own models, each replaced by the nearest served tier (Fable, Opus, Sonnet, Haiku) or the
  best match. On a reconnect, a role's unserved model takes a served one by tier, and an unserved
  start or subagent model becomes its tier's alias; each change is in `replaced`. Every connect lists
  served models whose names hold neither `claude` nor `anthropic` in the `/model` picker
  (`modelPicker`, Claude Code 2.1.242 and later), replacing rows an earlier connect wrote and keeping
  the person's own.
- **Codex** keeps its built-in provider, so earlier conversations stay listed: connect sets
  `openai_base_url` and the model in `config.toml`, and switches `auth.json` to API-key mode with the
  client key, keeping the ChatGPT sign-in in it. It refuses a `config.toml` with
  `cli_auth_credentials_store = "keyring"` (422). The model catalog file lists every served chat
  model, with display name, context window, reasoning levels up to `xhigh` and image input where
  known.
- **OpenCode, Kilo and Grok Build** also list every served model (at most 256) with what core knows:
  window and reasoning levels, attachments, `limit`, `reasoning`, and `variants` per reasoning level.
- **Claude Desktop** keeps its rows, or with none lists up to 16 served Claude models, best first; it
  takes only Claude names (422 when none is served: give a model a Claude name with an alias).
- **Pi, Oh My Pi, Hermes, Gemini CLI, Aider and Crush** start with one model. Crush finds the others
  from core's `/v1/models`. Gemini CLI prefers a Gemini model, takes only names its `.env` can hold,
  and gets `modelConfigs.customOverrides` that send its helpers' fixed models (classifier, web search,
  compression) to a served model, keeping the person's own overrides.
- A reconnect keeps the client key the last connect made, while it exists.

**The add-on.** When it is not installed, core installs it from the bundled packages and turns it on.
409 when it cannot, when the add-on is turned off (connect only), revoked, changed on disk since
install, or cannot run with this core. On a device whose home manages the add-on, the message says
what to do on the home. An add-on that connect installed is removed again by disconnect.

**Errors.** 404 for a tool with no add-on. 422 `refused` for a file the add-on refuses; nothing is
written and the key made for the connect is removed. 503 `unavailable` when the add-on cannot run
(the key is removed), or stops or answers unreadably after the call was sent (whether it wrote is
unknown, and the key stays).

**Disconnect** runs the add-on to put back what connect changed: the file as it was when nobody has
changed it since (`restored`), else each changed setting while keeping later changes (`merged`); a
file connect created is removed. The client key goes too, unless another connected tool uses it or it
is the last one. For a tool pluxy only added agent tools to, disconnect removes those and leaves the
rest. 409 when core did not connect the tool (the message says which file to edit for a tool set up
by hand), or when the add-on kept no copy of the files: core then stops counting the tool as
connected and changes nothing.

The reply to both:

| Member | Meaning |
| --- | --- |
| `client` | The tool as `found.clients` lists it, read again |
| `files` | Each `path` and `change`: `created`, `changed`, `unchanged` (connect; `removed` or `restored` for Pi's old file names); `restored`, `merged`, `removed`, `unchanged` (disconnect) |
| `key` | Connect: the client key the tool sends, `id`, `masked`, `label` |
| `key_made`, `key_removed` | Whether a client key was made or removed |
| `model` | Connect: the starting model |
| `replaced` | Claude Code: each kept model core does not serve and its replacement, as `what` (`opus`, `sonnet`, `haiku`, `fable`, `startup`, `subagent`), `from`, `to` |
| `agent_tools_problem` | Connect: why agent tools could not be added |

Core keeps a record of each connect in `state/tools/<id>.json`, readable by core's user only; the
add-on keeps the original files in `state/tool-data/<add-on ID>/`. Core logs which files changed,
never a key. A Pi connected under older file names (`cliproxyapi.json`) is moved to the current names
at start or at its next connect.

**`POST /setup/clients/claude-code/models`** takes `{"settings": {...}}`, the file as the
`pluxy/claude-code` add-on's `preview` reads it, and replies `{"models": {"opus", "sonnet", "haiku",
"fable"}, "startup_model", "subagent_model", "replaced", "preselected"}`: what a connect would write.
It changes nothing. 422 when the add-on's state is `refused`.

#### Tool folders

Each tool's folder is where the tool itself looks, so a moved folder is found:

| Tool | Variable | Folder |
| --- | --- | --- |
| `claude-code` | `CLAUDE_CONFIG_DIR` | That folder, else `~/.claude` |
| `codex` | `CODEX_HOME` | That folder, else `~/.codex` |
| `opencode` | `XDG_CONFIG_HOME` | `opencode` inside it, else `~/.config/opencode` (Windows too) |
| `pi` | `PI_CODING_AGENT_DIR` | That folder, else `~/.pi/agent` |
| `omp` | `OMP_PROFILE` (else `PI_PROFILE`), `PI_CODING_AGENT_DIR`, `PI_CONFIG_DIR` | `<home>/<PI_CONFIG_DIR or .omp>/profiles/<profile>/agent` with a profile, else `PI_CODING_AGENT_DIR`, else `<home>/<PI_CONFIG_DIR or .omp>/agent` |
| `hermes` | `HERMES_HOME` | That folder, else `~/.hermes` (`%LOCALAPPDATA%\hermes` on Windows) and its active profile |
| `grok-build` | `GROK_HOME` | That folder, else `~/.grok` |
| `gemini-cli` | `GEMINI_CLI_HOME` | `.gemini` inside it, else `~/.gemini` |
| `crush` | `CRUSH_GLOBAL_CONFIG`, `XDG_CONFIG_HOME` | The first, else `crush` inside the second, else `~/.config/crush` |
| `kilo` | `XDG_CONFIG_HOME` | `kilo` inside it, else `~/.config/kilo` |

Core reads these from its own environment, which a service often lacks; the setting `tools.env`
gives the values and wins. A value must be an absolute path (422 otherwise). Core passes only these
variables to add-ons. Claude Desktop and Aider have fixed locations.

Gemini CLI reads `~/.gemini/.env` only in folders it trusts, and asks for a sign-in elsewhere.

### Agent tools

A connect of `claude-code`, `codex`, `opencode`, `pi`, `gemini-cli` or `kilo` also adds
[`pluxy mcp`](cli.md) as the tool's MCP server `pluxy`, so its agent can ask pluxy about quota,
models, routes and failed requests. The entry is a command only, never a secret: the absolute path
of core's program with `mcp --config <core's config file>` (plus `--url` when the config's port is
`0`), and it reaches core with the local key. Read-only tools are allowed to run without asking;
`set_client_model`, `pin_session` and `unpin_session` are not.

| Tool | Where the server goes | Allowed without asking |
| --- | --- | --- |
| Claude Code | `mcpServers` in `~/.claude.json` (or `$CLAUDE_CONFIG_DIR/.claude.json`), as `{"type": "stdio", ...}`. The add-on takes Claude Code's `<file>.lock` and waits up to 10 seconds (503 after) | `permissions.allow` entries `mcp__pluxy__<tool>` |
| Codex | `[mcp_servers.pluxy]` in `config.toml`, with `default_tools_approval_mode = "prompt"` | `approval_mode = "approve"` per tool |
| OpenCode | `mcp.pluxy` as `{"type": "local", "command", "enabled": true, "codemode": false}`, or in OpenCode 2's `mcp.servers` | `permission`: `pluxy_*` `ask`, then `pluxy_<tool>` `allow` (or OpenCode 2's `permissions` list). A one-word `permission` is left alone |
| Kilo CLI | `mcp.pluxy` in `kilo.jsonc`, as OpenCode 1 | As OpenCode |
| Pi | `mcpServers.pluxy` in `mcp.json`, with `"exposure": "direct"` | Pi cannot ask, so every tool runs |
| Gemini CLI | `mcpServers.pluxy` in `settings.json` | Rules in `policies/pluxy-agent-tools.toml` |

An existing `pluxy` entry is replaced and comes back when the agent tools are removed. Removing them
takes out only what was added. When core starts from another path (the desktop app's core moves with
each update), it runs each tool's add-on again to point the entry at the new program, logged as
`migrate:`.

`POST /setup/clients/{tool}/agent-tools` with `{"on": true}` or `{"on": false}` adds or removes them,
leaving the connection as it is, and replies as connect. `on` also works for a tool core did not
connect whose settings point at this core: core installs the add-on if needed and keeps a record of
the agent tools alone (`agent_tools_only`). `off` runs the add-on even while it is turned off. 400
without `on`; 404 for a tool with no add-on; 409 when the tool neither was connected by core nor
points at it, or its add-on is gone; 422 `unsupported` for other tools or an add-on too old; 422
`refused` for a file the add-on refuses. When a connect cannot add them (old add-on, refused file, a
pluxy program in Go's build cache), the tool is still connected and `agent_tools_problem` says why.

### Test a coding tool

`POST /setup/clients/{tool}/test` sends one small, non-streamed request through core's own client
API as the tool would, with its client key, model and API shape, and reports the result. It is a
real request: routed, counted in usage and listed in `GET /requests`. Core never sends it to the
address in the tool's file. Success shows core accepts the tool's settings; only a request from the
tool itself proves the tool can reach core.

- Optional body `{"key_id", "model"}`.
- With neither, the add-on must report a configured tool with an address, a current client key and
  a served starting model. While core has a record of connecting the tool, a saved local address that
  is not core's listener is 422 before anything is sent.
- **Key.** `key_id` picks a client key (404 for an unknown one). Otherwise the saved key must match a
  current client key (422 when missing or unknown).
- **Model.** `model` is checked for form only; an unserved model is sent and its 404 reported.
  Otherwise core reads the tool's model through its add-on (Claude Code's aliases resolve through
  `ANTHROPIC_DEFAULT_*_MODEL`; `[1m]` is dropped). Only a call with `key_id` falls back to the best
  match. No usable model is 422.
- **Request.** `claude-code` and `claude-desktop` call `POST /v1/messages` (`api` `messages`);
  `codex`, `pi`, `omp` and `grok-build` call `POST /v1/responses` (`responses`); `gemini-cli` calls
  `POST /v1beta/models/{model}:generateContent` (`gemini`); the others call
  `POST /v1/chat/completions` (`chat`). The limit is 60 seconds.

Replies 200 `{"result": {...}}` whether the request worked or not:

| Member | Meaning |
| --- | --- |
| `ok` | True for a 2xx answer |
| `tool`, `api`, `model` | The tool, API shape and model asked for |
| `served_model`, `provider`, `account`, `account_name` | What answered, when known |
| `request_id` | The trace ID (`X-CPA-TRACE-ID`) |
| `key_id`, `key` | The client key's ID and masked form |
| `status`, `latency_ms` | HTTP status and round-trip time |
| `reply` | The answer's text when `ok`, at most 200 characters |
| `error` | The error message otherwise, at most 300 characters |

### Use a sign-in found on this computer

`POST /setup/sign-ins/{from}/use` (`from` is `codex`) moves a tool's sign-in into pluxy, so only one
program renews it: two programs renewing one single-use refresh token sign each other out. Core:

1. reads `~/.codex/auth.json` (a regular file of at most 1 MiB; 409 otherwise, 404 when gone or
   already converted by a connect);
2. adds the account as `POST /codex/import` does. When pluxy already has it, the newer sign-in wins;
3. reads the file again and takes a renewal made meanwhile;
4. [connects](#connect-and-disconnect-a-coding-tool) Codex, which leaves the ChatGPT sign-in in the
   file unused.

Replies 200 `{"account", "connected", "problem"}` once the account is in pluxy; `problem` says which
later step failed. 404 for an unknown `from`; 409 `unsupported` for `claude-code` (sign in with
`pluxy account add pluxy/claude` instead); 500 when the home folder is unknown.

### CLIProxyAPI import and switch

How to use these is in [switching-from-cliproxyapi.md](../user/switching-from-cliproxyapi.md).

**`POST /setup/import`** takes `{"config", "auth_dir", "dry_run"}`. `config` is absolute or starts
with `~`; `auth_dir` defaults to the config's `oauth.auth-dir`. Settings, client keys, API-key
accounts, aliases and chains go into core's config in one change, and auth files into its credential
store. `listen` and the management key stay as they are; `server.tls` comes across only when its
files load; `management.allow-remote: true` becomes `management_allow_remote`. Accounts and chains
core already has stay. 400 for a path that is not absolute or cannot be read; 422 for a file core
refuses or a credential store inside the auth folder; 409 for a real import into a core running on a
`config.yaml`.

```json
{
  "dry_run": true,
  "brought": [{"what": "auth file", "name": "codex-work@example.com.json", "as": "pluxy/codex account codex-work-example.com"},
              {"what": "routing.strategy"}],
  "changed": [{"what": "server.host", "from": "(not set: every interface)", "to": "127.0.0.1:8317",
               "why": "core keeps listening on 127.0.0.1:8317: listen cannot change while core runs",
               "keep_with": "\"listen\": \"0.0.0.0:8317\" in pluxy's config file, then restart core"}],
  "not_brought": [{"what": "auth file", "name": "gemini-user.json", "why": "..."}],
  "needs": [{"pick": "pluxy/codex", "why": "3 accounts need it"}]
}
```

Every config key and auth file is in exactly one of `brought`, `changed` and `not_brought`; an import
that cannot account for an item fails. A key is named by its path (`server.port`); a list is one
key; a provider section entry is one key (`api-keys.codex[0]`). Auth files in subfolders are read
too, named by path (`team/work.json`); links to files are followed. An auth file becomes an account
named after the file; files at the top are named first, and a clash gets a suffix from the file's
path. A file whose sign-in pluxy already holds, or whose account a switch back turned off under
another name, is not brought. `needs` lists provider packages to install; import installs nothing.

**`POST /setup/switch`** takes the same body. The config must be inside core's user's home folder.
Core checks the setup, installs the needed providers, stops CLIProxyAPI (a user service is stopped
and disabled; another process gets `SIGTERM`, then `SIGKILL` after 10 seconds, after checking its PID
is still the program found), imports, answers at its address at once and writes it to `listen`, then
turns on accounts a switch back turned off.

```json
{
  "dry_run": false,
  "done": true,
  "address": "127.0.0.1:8317",
  "import": {"dry_run": false, "brought": [], "changed": [], "not_brought": [], "needs": []},
  "steps": [{"what": "stop CLIProxyAPI", "status": "done", "detail": "the user service cliproxyapi.service (PID 4242), which is also kept from starting at login"},
            {"what": "import", "status": "done", "detail": "13 brought, 2 set differently, 3 left out"},
            {"what": "answer on 127.0.0.1:8317", "status": "done", "detail": "where CLIProxyAPI answered, so tools set up for it reach pluxy"}],
  "advice": ["pluxy stops when this computer restarts. To keep it running, ... or run: pluxy service install"]
}
```

A step's `status` is `done`, `would` (dry run), `skipped`, `failed` or `undone`. When a step fails,
core undoes the switch (restarts CLIProxyAPI, leaves its address, turns off imported accounts that
share a sign-in with it), and replies 200 with `done` false. A dry run reports the same plan. An
account shares a sign-in with CLIProxyAPI when it holds the same tokens as an auth file, or a switch
back turned it off. 409 when CLIProxyAPI runs as a system service, several programs run the config,
another program holds the address, the schemes differ (HTTPS against plain HTTP), or pluxy already
took over a setup; 400 for a path that is not absolute, not a file, or outside the home folder.
Stopping and starting CLIProxyAPI works on Linux only; elsewhere that step fails with how to stop it.

**`POST /setup/switch/back`** takes `{"dry_run"}` and replies the same way. Core reads the auth files
it will write (and stops if one cannot be read), answers on its old address (or a free port on the
same host) and leaves CLIProxyAPI's, turns off accounts that share a sign-in with CLIProxyAPI and
waits for renewals under way, writes the sign-ins it renewed since the switch into the auth files
(backing each up to `state/cpa-switch-backup/`, skipping files changed since the switch), and starts
CLIProxyAPI as it ran, waiting up to 15 seconds. A user service starts through systemd; a process
starts with its old environment in its own systemd scope when a user manager runs. When writing an
auth file fails, core takes the address back and turns the accounts on again. 409 when pluxy has not
taken over a setup. The switch is kept in `state/cpa-switch.json`, accounts turned off by a switch
back in `state/cpa-switch-back.json`.

### Outside tools

`GET /setup/quota-source` replies `{"url", "tools"}`: the address of [`GET /v0/quota`](#quota-for-outside-tools)
(as paste text gives addresses), and the outside tools core can set up. Today that is T3 Code:
`{"id": "t3code", "name", "installed", "connected", "settings", "key", "problem", "agent_tools"}`.

| Field | Meaning |
| --- | --- |
| `installed` | T3 Code's state folder exists: `$T3CODE_HOME/userdata`, else `~/.t3/userdata` |
| `connected` | Its `settings.json` has `usageLimitSources.pluxy` of kind `http` at core's `/v0/quota`, not turned off |
| `settings` | The file's path from the home folder |
| `key` | The quota key core made for it, while it exists |
| `problem` | Why core could not read the file (T3 Code accepts comments and trailing commas; core does not) or its record |
| `agent_tools` | `on` when `mcpServers.pluxy` is pluxy's entry and not switched off, else `off` |

**`POST /setup/quota-source/t3code/connect`** (also `t3-code`) makes a quota key labelled `T3 Code`
and writes `usageLimitSources.pluxy` as `{"kind": "http", "label": "pluxy", "url", "managementKey",
"enabled": true}`, keeping every other setting. T3 Code moves the key into its secret store and
starts reading quota. A reconnect keeps the key and turns a disabled source back on. Optional
`{"agent_tools"}`; by default a first connect adds them. Replies `{"tool", "change", "key_made",
"agent_tools_problem"}`. 422 when T3 Code is not installed or its file is not plain JSON; 409 when
`usageLimitSources.pluxy` is a source pluxy did not set up or takes its key from a secret provider.
No key is left behind on a refusal. The record is `state/quota-sources/t3code.json`.

**`POST /setup/quota-source/t3code/disconnect`** removes pluxy's source and its quota key, and
pluxy's agent tools entry: `{"tool", "change", "key_removed", "agent_tools_removed"}`. 409 when
nothing of pluxy's is there.

**`POST /setup/quota-source/t3code/agent-tools`** with `{"on"}` adds or removes `mcpServers.pluxy`,
written as T3 Code writes its servers: `{"enabled": true, "transport": {"type": "stdio", "command",
"args": ["mcp", "--config", ...], "env": []}}`. T3 Code passes it to every agent it runs and its
permission mode decides what runs. An entry in the flat form, or rewritten by T3 Code, still counts
as pluxy's when it starts the same program with the same arguments (or those in
`state/agent-tools/t3code.json`). Replies `{"tool", "change"}`. 409 for an entry pluxy did not add,
or a pluxy program in Go's build cache; 422 as for connect. When core moves to another program path,
it updates the entry, leaving one switched off or removed as the person left it.

Files are written in the folder a link leads to, keep their permissions (new files are private), and
are re-read and retried once when they change meanwhile. Any other tool is 404 on these calls.

## Client API routes for outside tools

These are on the client API, beside `/v1/...`, so they answer other machines whatever
`management_allow_remote` says. Each takes its own kind of key, sent as a client key is
(`Authorization: Bearer <key>` or `x-api-key`). Wrong keys are counted as wrong client keys, on
counts of their own.

### Quota for outside tools

`GET /v0/quota` takes only a quota key; a client key is told to make one with
`pluxy key quota add`. Other methods are 405 with `Allow: GET, HEAD`. It answers from readings core
already holds, never asking a provider, with `Cache-Control: no-store`, in T3 Code's
[HTTP quota source format](https://github.com/pingdotgg/t3code/blob/main/docs/user/usage.md#connect-an-http-quota-source):

```json
{
  "version": 1,
  "accounts": [
    {
      "id": "acc_4e26e0c2",
      "label": "Codex · work@example.com (Plus)",
      "windows": [
        {"id": "primary", "kind": "session", "label": "5 hours", "usedPercent": 41.3, "resetsAt": "2026-12-13T13:00:00Z"},
        {"id": "secondary", "kind": "weekly", "label": "Week", "usedPercent": 12, "resetsAt": "2026-12-18T09:00:00Z"}
      ]
    }
  ]
}
```

- `accounts`: each account turned on whose last reading has a limit with a share used, sorted by
  `label` (provider title, account label or name, and plan in brackets).
- `windows`: at most 32 per account. `usedPercent` 0 to 100 to one decimal; `kind` `session` (a
  day or less), `weekly` (6 to 8 days), `monthly` (28 to 31 days) or `other`; `resetsAt` when in the
  future. A limit whose reset has passed shows 0 and no `resetsAt`. Unlimited limits and limits with
  no share are left out.
- The reply stays under 1 MiB; accounts past that are left out.

### Agent tools over HTTP

`POST /mcp` serves the tools of [`pluxy mcp`](cli.md) over MCP's Streamable HTTP transport. It takes
only an [agent key](#agent-keys); a missing or wrong key is 401 with `WWW-Authenticate: Bearer
realm="pluxy"` and a JSON-RPC error, and a blocked address gets 429 with `Retry-After`. There is no
OAuth server; the person gives the agent the key.

An agent key reaches only the read-only tools: `status`, `quota`, `refresh_quota`, `models`,
`route`, `recent_requests` and `request_detail`. `set_client_model`, `clients`, `pin_session` and
`unpin_session` are left out of `tools/list` and answer as unknown (`-32602`).

- `request_detail` shows sections and status lines but replaces each body with its size, and leaves
  out `Client IP:` and the headers. It has no `include_bodies`.
- `refresh_quota` asks the provider only when the reading is over a minute old.
- Core answers each tool with `GET` calls to its own management routes in-process, as a `pluxy`
  command run where the agent is would.

Transport rules:

- Each message is its own `POST` of one JSON-RPC request or notification, at most 1 MiB. A
  notification or response gets 202; a request gets 200 JSON, never a stream. No session: core sends
  no `Mcp-Session-Id` and ignores one. Other methods are 405 with `Allow: POST`.
- A request with an `Origin` header is 403, and there is no CORS preflight: browser pages always send
  `Origin`, MCP clients do not. The agent key is still what guards the tools.
- Invalid JSON is 400 `-32700`; a batch or non-object is 400 `-32600`.
- The version is `MCP-Protocol-Version`, default `2025-03-26`; an unsupported one is 400 `-32022`
  with `data.supported`.
- Under `2026-07-28`, `MCP-Protocol-Version`, `Mcp-Method` and (for `tools/call`) `Mcp-Name` must
  match the body (`=?base64?...?=` allowed); a mismatch is 400 `-32020`. An unknown method is 404
  `-32601` there, and that error with 200 under older versions.

## Packages and registries

A package is an extension (a provider, a quota reader, a coding-tool add-on) or a set of
contributions such as themes. A package without a program runs no process. A first start installs
nothing.

| Call | What it does |
| --- | --- |
| `GET /packages` | `{"packages"}`: the installed packages ([Package fields](#package-fields)) |
| `GET /registries` | `{"registries"}`: each registry and what it offers ([Registry fields](#registry-fields)). Reading a registry applies its revocations |
| `GET /trusted-keys` | `{"keys"}`: keys trusted to vouch for packages, each `name`, `key`, `key_id`, `official` |
| `POST /trusted-keys` | `{"name", "key"}` (the line `pluxy-pack -keygen` prints): writes `packages.trusted_keys`. 200 `{"key"}`; 400 for a bad key or a name that is not 1 to 32 of `a-z0-9._-`, or is `pluxy`; 409 when already trusted |
| `DELETE /trusted-keys/{name}` | Stops trusting a key and forgets its signing times. Installed packages keep their tier. 204 |
| `POST /packages` | Installs a package ([below](#install-a-package)) |
| `POST /packages/upload` | Installs a package file sent as the body ([below](#upload-a-package-file)) |
| `POST /packages/{id}/enable` | Starts it and routes to its accounts. 200 `{"package"}`; 409 when revoked; 422 `refused` when it did not start |
| `POST /packages/{id}/disable` | Stops routing to it; running requests finish within its drain timeout. Files stay |
| `POST /packages/{id}/keep` | Makes a [trial](#trials) a normal install. 200, also when not on trial; 422 when the copy does not start |
| `GET /packages/updates` | The last update check: `{"checked_at", "updates": [{"id", "installed", "version", "tier", "signer"}], "errors"}` |
| `POST /packages/updates/check` | Checks now; replies as `GET`. Installs nothing |
| `POST /packages/{id}/update` | Installs the offered version, from the package's own source. Optional `{"allow_unverified", "expect_sha256"}`. 409 when pinned or nothing is offered, `changed`, or `unverified` with a gate |
| `POST /packages/{id}/rollback` | Switches back to `previous`. 409 when there is none or it is revoked; 422 when its files changed or it does not start |
| `POST /packages/{id}/pin` | Optional `{"version", "allow_unverified", "expect_sha256"}`: installs that version first when it differs, then pins |
| `POST /packages/{id}/unpin` | Removes the pin |
| `DELETE /packages/{id}` | Disables it and, once its requests finish, removes its files, its `previous` files, its settings and its `state/tool-data` data. Accounts stay. 204. `?trial=true` removes only a trial (409 once kept) |

A package's settings stay when the config runs an extension with the same ID from
`extension.manifest` (and for the prompt-cache keeper under a `config.yaml`). When the files are
removed but its settings or tool data cannot be (a coding-tool add-on keeps its data while its tool
is connected), the call fails saying so, and a second `DELETE` removes the rest.

On a device, a package its home has installed shows `home` and refuses enable, disable, remove,
install, update, try, keep and rollback; pin and unpin stay the device's, except pinning a version
other than the one it runs.

### Package fields

| Field | Meaning |
| --- | --- |
| `id`, `version`, `enabled`, `installed_at` | |
| `source` | Where it came from (`kind` `file` for an upload, `commit` for a git clone); URL logins and queries hidden |
| `registry`, `url`, `sha256`, `fingerprint` | Registry and archive URL for a registry install; digest of the archive or copied folder |
| `state` | `disabled`; the program's `active`, `idle`, `starting`, `crashed`, `quarantined`; `active` for a package with no program; `failed` (with `error`); `stopped` in safe mode |
| `trial` | `true` on [trial](#trials) |
| `tier`, `signer`, `revoked` | `verified`, `bundled` or `unverified` as installed ([protocol.md](protocol.md)); the key that vouched; why a registry revoked it (it is then disabled) |
| `title`, `summary`, `kinds`, `contributions` | From the manifest. `kinds`: `provider`, `quota_reader`, `command`, `theme`, `client`. `quota_reader` comes from running the program's `describe` once at install, update, enable or change |
| `permissions` | Manifest permissions and those its pages declare, sorted |
| `settings`, `reads_prompt` | `true` when it has settings, or a virtual model that reads each request's text |
| `pinned`, `previous`, `rolled_back`, `update` | See [Updates, pins and rollback](#updates-pins-and-rollback) |
| `home` | On a device, the home that manages it |

### Registry fields

Each registry has `name`, `url`, `signer`, `official`, `key_id`, `bundled`, and `packages` or
`error` (unreadable, a bad signature, or an older or unsigned copy of an index read signed before).
Each package has `id`, `title`, `summary`, `kind`, `kinds`, `tier`, `signer`, `suggest` (`setup`),
`slots`, `permissions`, `reads_prompt`, `categories` and `releases`. Each release has `version`,
`protocol`, `platforms` (`["any"]` with no program), `requires_core`, `revoked`, `runs_here` and,
when false, `why_not`: revoked, needs a newer core, unknown protocol, no archive for this computer,
an archive address core will not use (only `https://`, or inside a local registry's folder), or an
app-only package. `runs_here` is not a promise: the archive is checked only when downloaded.

### Install a package

`POST /packages` takes `{"source", "version", "enable", "replace", "allow_unverified",
"expect_sha256", "trial"}`:

| `source.kind` | Members | Where core gets it |
| --- | --- | --- |
| `registry` | `id` (required), `registry` | The named registry, else the first that lists `id` |
| `url` | `url`, `id` (both required) | The registry index at an `https://` URL or an absolute path, once |
| `github` | `repo` (`owner/name`, required), `tag`, `id` | The `index.json` asset of the release (latest without `tag`), as `pluxy-pack` writes it; no GitHub API |
| `git` | `url` (`https://`, required), `ref`, `id` | A shallow clone of the branch or tag, installed as a folder |
| `folder` | `path` (required), `id` | An absolute path on core's machine, copied |

The older form `{"id", "version", "registry", "enable"}` is a `registry` source; give `source` or
`id`, not both. Without `version`, core takes the first listed release that runs here; for `git`,
`folder` and uploads, a given `version` must match the manifest. `folder`, path `url` and `git`
sources are taken only from this machine (403 `local_only` otherwise; upload a package file instead).

**The consent gate.** An `unverified` package installs only with `"allow_unverified": true`, which a
client sets after showing the person what the package is. Without it the call is 409
`{"error": {"code": "unverified"}, "gate": {...}}` and nothing is installed. The gate has `id`,
`version`, `source`, `title`, `summary`, `kinds`, `permissions`, `reads_prompt`, `sha256`, `size`,
`tier`, `key_id` (a signing key core does not trust), `signed_by` (a trusted key that did not mark it
verified) and `notice`, the text to show: the program runs as the person, can read every account's
sign-in and pluxy's local key. To install exactly what was shown, send the gate's `version` and its
`sha256` as `expect_sha256`; different files are 409 `changed`.

- `git`, `folder` and uploaded packages are always unverified. For a folder, core reads its manifest
  and digests its files (path, mode and bytes, `.git` left out); for git, it clones to a temporary
  folder and sets `gate.source.commit`; for an upload, it unpacks to its working folder. None
  installs anything before consent.
- A folder or file core cannot install (no manifest at its top, over 10000 entries or 512 MiB, a link
  that leaves it, special entries, a broken archive) gets no gate: 422 `refused`.
- Core refuses a package whose manifest adds kinds or permissions its version 1 registry entry does
  not list, or reads prompts when the entry does not say `reads_prompt`.

**Every source goes through the same steps.** Core resolves, fetches, checks the digest the index
pins, unpacks or copies, checks the manifest, stages the files and switches as a config change does.
A failed check installs nothing.

- **Limits.** An index arrives within 30 seconds and is at most 8 MiB. An archive arrives within 10
  minutes with exactly the listed size, at most 512 MiB. A download idle for 30 seconds stops. A
  clone finishes within 5 minutes, under 1 GiB and 40000 entries.
- **Archives** refuse absolute paths, `..`, backslashes, links, special entries, folder entries with
  data, over 10000 entries or 512 MiB unpacked (plus 40 MiB of headers).
- **Folders and clones** follow a link only when it points at a file inside; `.git` is skipped.
- `enable` enables it; installing another version of an enabled package keeps it enabled. A new
  package that fails to start stays installed and disabled, with 422 `refused`.
- Another version replaces the installed one: the new one starts before the old drains, and the old
  stays if the new fails. The old version becomes `previous`.
- Another source for an installed package is 409 unless `replace`. Other files under the same
  version are 422 unless `replace`. The same version with intact files changes nothing.

200 `{"package"}`, with `notice` when a virtual model clashes with another enabled package's (the
package whose ID sorts first wins); upload, enable and update give the same `notice`. 400 for a bad
`source`; 404 when no registry has it; 409 for another source; 422 for a bad ID or version, no
release for this platform, no `git` program, or a failed check; 502 `fetch_failed`.

One package change runs at a time, through the same steps as a config change, so a config that does
not load refuses it too. Replaced files are set aside with a journal in the packages folder's
`.staging` folder; a change cut off part way is repaired at the next start.

### Upload a package file

`POST /packages/upload` takes the `.tar.gz` (as `pluxy-pack` writes it, at most 512 MiB) as the body,
and `id`, `version`, `enable`, `replace`, `allow_unverified`, `trial` (`true` or `false`) and
`expect_sha256` as query parameters. With `expect_sha256`, a different file is 409 before anything is
unpacked. Without `allow_unverified=true` it answers the gate; at most two such uploads are read at
once (429 `rate_limit` otherwise). An unknown parameter or a value other than `true` or `false` is
400.

### Trials

With `"trial": true` (`trial=true` for an upload) the package is installed for this run of core only:
it goes through every check, shows `trial: true`, lives in the packages folder's `.trial` folder, and
is never written to `packages.json`. Leftovers are deleted at start. `POST /packages/{id}/keep` makes
it permanent; `DELETE` removes it at once. A trial over an installed package of the same ID is 409.
A trial's log lines are sent as `package.log` [events](#events).

### Updates, pins and rollback

**Checking.** `POST /packages/updates/check` reads every registry and the index of each package
installed from a URL or GitHub release (the latest release's), applies revocations, and records the
result in `state/updates.json`. The update offered is the first release the index lists, newest
first, that runs here, is listed before the installed version, and is higher by Semantic Versioning
(`2.0.0-rc.1` is lower than `2.0.0`). When the installed version is not listed or either version is
not `MAJOR.MINOR.PATCH`, nothing is offered. Packages from git, folders or files, and pinned
packages, are not checked. An offer is listed (and is the package's `update`) only while the package
is still at `installed`, not pinned, and not offering the version it was rolled back from.

**Daily check.** With `packages.update_check` on, core checks at start when the last check is a day
old, then every 24 hours. With `packages.auto_update` also on, after a daily check it installs
updates only for `verified` packages whose new release is `verified` by the same signer and not
pinned, and only the archive digest that check offered. Core reads both switches before each install.
Neither runs in safe mode. Without the switch, core reads only its bundled registry, once per new
build. A check a person asks for never installs.

**Installing an update** goes through `POST /packages` for the offered version, consent gate
included.

**Previous version.** After installing another version, `previous` holds the one replaced:
`version`, `source`, `registry`, `url`, `sha256`, `fingerprint`, `tier`, `signer`, `revoked`,
`installed_at`.

**Rollback** switches to `previous` through the same steps, after reading its index for revocations
(if the index cannot be read, it goes ahead on known revocations and says so in `notice`) and
checking its files against the recorded fingerprint. The package keeps its enabled and pinned
state, gets `rolled_back` (`{"from", "reason", "at"}`) and has no `previous` afterwards.

**Automatic rollback.** When an enabled package is quarantined after repeated crashes within 10
minutes of `installed_at`, and has a `previous` no known revocation covers, core rolls back by itself
and records the reason. It never rolls back twice.

**Pins.** A pinned package is offered no update and none installs. `POST /packages/{id}/pin` with
another `version` installs it first (422 for git, folder or file packages, which hold one version).

## Accounts

An account is one way into a provider: a sign-in or an API key.

| Call | What it does |
| --- | --- |
| `GET /accounts` | `{"accounts"}` ([Account fields](#account-fields)). Filters: `extension`, `health`, `kind` (`oauth`, `api_key` or an extension's own; `subscription` and `key` are aliases) |
| `GET /accounts/{id}` | `{"account"}` |
| `GET /login-methods` | `{"extensions": [{"extension", "methods"}]}`: each method's `method`, `kind` (`browser`, `device`, `api_key`), `access` (`subscription` or `key`), `label`, `about`, `more` (rarely needed) and `inputs` (`name`, `label`, `secret`, `optional`) |
| `POST /accounts` | Starts a sign-in that adds an account: 202 `{"login"}` ([Sign-ins](#sign-ins)) |
| `POST /accounts/{id}/login` | `{"method", "input", "login_proxy_url"}`: signs in again; must be the same upstream account. 409 `in_config`, `conflict` (lent by the home) or `login_running` |
| `PATCH /accounts/{id}` | Changes an account ([below](#change-an-account)) |
| `DELETE /accounts/{id}` | Removes an account added by sign-in: 204. 409 `in_config`, or `conflict` when lent by the home |
| `POST /accounts/{id}/refresh` | Renews the credential now: `{"account"}`. 409 for an API key, a lent account or a disabled one; 404 for a broken one |
| `POST /accounts/{id}/cooldown/reset` | Forgets routing's cooldowns (a ban stays): `{"account", "cleared"}` |
| `POST /accounts/{id}/resets/use` | Spends a banked reset ([below](#banked-resets)) |
| `POST /accounts/{id}/test` | Sends one small request, or reads quota ([below](#test-an-account)) |
| `GET /accounts/{id}/quota` | Plan and usage windows from the provider ([below](#quota)) |
| `GET /accounts/{id}/quota/history` | Kept readings, oldest first: `{"account", "readings": [{"fetched_at", "source", "quota"}]}` without `raw`. `since` (RFC 3339 or a duration such as `7d`) and `until`; at most 5000 |
| `GET /accounts/{id}/models` | `{"models", "from"}`: each model's `names` (what clients use after exclusions, aliases and prefix) and `excluded`. `from` is `account`, `extension`, or absent when the config lists them. A turned-off account gives its last list, or 409 |
| `POST /accounts/{id}/move-to-home` | On a device, moves its own sign-in to the home ([below](#move-to-home)) |
| `POST /codex/import` | Multipart field `file`: a Codex `auth.json` becomes a Codex account through an installed provider's `codex_cli` method (404 when none). ID: `codex-`, email and the first 8 characters of the ChatGPT account ID. 400 `invalid_json` or `invalid_codex_sign_in`. `{"status", "account", "email"}`. Codex keeps renewing its own copy; prefer [`POST /setup/sign-ins/codex/use`](#use-a-sign-in-found-on-this-computer) |
| `POST /accounts/import` | `{"name": "<file>.json", "content"}`: the accounts of one CLIProxyAPI credential file. `{"imported": [{"id", "extension", "ignored"}], "skipped"}`. 400 when nothing could be added; 409 when every account exists already; 413 over 1 MiB. Neither reply nor log holds a token |
| `POST /vertex/import` | Multipart field `file` with a Google service account key, optional `location` (default `global`): a Vertex account through an installed provider's `service_account` method. An existing `vertex-<project>` keeps its location (another is 409). `{"status", "account", "project_id", "email", "location"}` |

**Accounts set in the config** are signed in to and removed only there: `DELETE`, `login` and
`refresh` are 409 `in_config`. `PATCH` writes the change into the account's entry, leaving the rest
of the file byte for byte, and reloads. `disabled` turns one off or on without touching the file,
kept in `state/turned-off.json`. Calls that change nothing about the account work on any account.

**Accounts lent by the home** change only on the home: `DELETE`, `login` and any `PATCH` but
`disabled` are 409.

An account's credential goes only to the extension that created it.

### Change an account

`PATCH /accounts/{id}` takes any of these; a member left out stays. An unknown member is 400. The
change is checked whole first.

| Member | Meaning |
| --- | --- |
| `disabled` | `true` or `false` |
| `label` | Trimmed, one line, at most 64 characters. `""` or `null` falls back to the provider's label. 409 for a config account |
| `api_key` | A new key for an API-key account. 400 for other accounts and config accounts. 409 while a move to the home is pending |
| `settings` | The extension's settings, replaced whole; `null` removes them. Placeholders follow the [rules](#placeholders) |
| `priority`, `weight`, `quota_only`, `spend_paid_usage`, `disable_cooling`, `max_concurrency`, `request_retry`, `prefix`, `models`, `excluded_models`, `model_alias`, `proxy_url`, `headers`, `timeouts` | Routing fields by their config names ([config.md](config.md)); `null` restores the default. `quota_only: false` on a quota reader's account is 400 |

**A change of address.** When the scheme, host or port of `proxy_url` or a `base_url` in `settings`
changes, the account's secrets do not follow. The call must carry each again, written out: `api_key`,
and `headers` and `settings` with no placeholders. Keys bound to their address by the provider
(Claude, Codex) cannot move: remove and add the account. OAuth accounts and config accounts cannot
carry their key in a `PATCH` either: sign in again, or edit the config.

For a config account, an unchanged value is not written, and `null` or a default removes the field.
`id`, `endpoint` and `credential` change only in the file. 409 `in_config` on a `config.yaml`; 409
when the file holds an unloaded change, core reloaded meanwhile, or the account is gone from it; 422
when the edited file would not load.

### Account fields

| Field | Meaning |
| --- | --- |
| `id` | The account's ID |
| `name` | Always set: the `label`; else the provider's email; else `API key …` and the key's last 4 characters (keys of 20 or more); else `id` |
| `public_id` | `acc_` and 8 hex digits, a keyed digest of the ID (key in `state/account-key`). Client replies and `X-Pluxy-Account` use it. An ID of that shape is its own public ID |
| `source` | `config`, `login` or `home` |
| `edit_in_file` | Why a config account's fields cannot be patched (core runs on a `config.yaml`) |
| `extension`, `kind`, `label` | Provider extension, credential kind (`oauth`, `api_key`, ...) and label |
| `state` | `active`; `on_hold` (the provider put the account on hold; core stops renewing until a manual refresh or new sign-in works); `reauth_required` (the provider refused the grant: no more automatic renewals; it serves with its access token until `expires_at` unless that token was refused) |
| `disabled`, `reason` | Turned off by a person; why it needs a new sign-in |
| `health` | One-word state ([below](#health)) |
| Routing fields | As in `PATCH`, plus `endpoint`. Secrets show as placeholders |
| `settings`, `settings_inexact` | Settings with secrets as placeholders; `settings_inexact` when a number would change through float64 |
| `cooldowns`, `cooldown_until`, `last_error`, `last_error_at`, `active_requests` | What routing holds against it ([below](#cooldowns)) |
| `check` | The last account check: `state` (`checking`, `ok`, `failed`, `not_checked`), `detail`, `error`, `at` |
| `quota` | The last [quota reading](#quota-readings): `{"fetched_at", "source", "quota"}` |
| `no_quota` | Why the provider says there is no quota to read; skip `GET .../quota` for it |
| `created_at`, `updated_at`, `version`, `expires_at`, `refreshable`, `renewal_error` | The credential record of a signed-in account |
| `serves_until` | For a `reauth_required` account still serving: when its token expires |
| `moving` | A pending move to the home: `{"home", "since"}`; refresh is paused |

A `broken` account's credential file cannot be read: only the file name is known, `PATCH` is 404 and
`DELETE` removes the file.

#### Health

```json
{"state": "exhausted", "until": "2026-11-19T17:00:00Z", "why": "usage window used up",
 "source": "provider", "next_check": "2026-11-19T12:15:00Z"}
```

| `state` | Meaning | Comes back |
| --- | --- | --- |
| `ok` | Serving | |
| `cooling` | A short block: rate limit or failing endpoint | When `until` passes, or a request succeeds |
| `exhausted` | A usage window ran out, or plan limits are used up and paid usage is held back by `spend_paid_usage` off | At the reset, or when a reading finds room; or when `spend_paid_usage` is turned on |
| `needs_login` | The provider refused to renew the sign-in, or refused requests 3 times in a row | After a new sign-in or key; or when it renews, its settings change, a test works, or a try at `next_check` works |
| `banned` | The provider closed, suspended or held the account, or refused it (no credit, no access) 3 times | When a check at `next_check` works, or a person enables it or signs in again |
| `disabled` | Turned off by a person | When enabled |
| `waiting_for_home` | A lent account whose token expired or was refused before the home sent a new one | When the home sends one; after a refusal, also 5 minutes later |
| `no_provider` | Its extension is not installed, turned off or failed to start. Shown before any other state | When the extension runs |
| `broken` | Its credential file cannot be read | When fixed and core restarts, or the account is removed |

- `source` is `provider` (the provider's own time), `backoff` (core chose it) or `unverified` (a time
  more than 8 days away, or over an hour past a named window; held 30 minutes and checked within 15).
- When several blocks hold the account, `exhausted` decides, then the latest end.
- `next_check` is when core next reads usage. For `banned`: 1 hour, then 2, 4, 8, 16 and 24 hours
  after each failed check. For `needs_login`: 30 minutes, then 1, 2, 4 and 8 hours.
- `failures` records refusals in a row: `count`, `since`, `last`, `code`, `status` and `said` (the
  provider's words, secrets redacted). Three take the account out.
- `action` is the one fix: `sign_in`, `new_key`, `edit_config`, `check_provider`, `wait`, `turn_on`,
  `check_home`, `install_extension`, `enable_extension`, `check_extension` or `allow_paid_usage`.

```json
{"state": "needs_login", "why": "Invalid API key", "source": "provider", "next_check": "2026-11-19T12:30:00Z",
 "failures": {"count": 3, "since": "2026-11-19T11:58:10Z", "last": "2026-11-19T12:00:00Z", "code": "auth",
              "status": 401, "said": "Invalid API key"}, "action": "new_key"}
```

#### Cooldowns

Each `cooldowns` entry is one live block, latest end first: `scope` (`credential`, `model` with its
`model`, `endpoint` for every account on that endpoint, or `provider` for a paused provider),
`kind` (`rate_limit`, `quota`, `cooldown`), `until`, `backoff_level` and `error`. `cooldown_until` is
the end of the latest block covering the whole account (not one model). `last_error` and
`last_error_at` are the failure of the latest-started attempt that set a block; a success from a
later-started attempt clears them.

### Quota

`GET /accounts/{id}/quota` replies `{"fetched_at", "quota"}` and asks the provider each time, unless
`max_age` (such as `120s`) allows the held reading (when no window it showed has reset since). With
`max_age`, an account the provider said has no quota is not asked again while `no_quota` shows. The
panel uses `max_age=120s`.

`quota` has `plan`, `plan_tier` (`500`, `200`, `api`, `100`, `80`, `50`, `30`, `20`, `15`, `10`,
`8`, `5`, `3` or `free`; Claude Pro is `20`, Max `100`, Ultra `200`), `plan_ends_at` (Unix seconds),
`limits`, `resets` and `raw` (the provider's replies). Each limit has `id`, `label` and what the
provider gives of `used_percent`, `used`, `limit`, `remaining`, `unit`, `unlimited`, `resets_at`
(Unix seconds), `window_seconds`, `models` and `feature` (a feature limit, which never holds the
account back).

422 `unsupported` for an account with no plan or balance, or an extension that reads no quota. A
turned-off account is not asked: the last reading, or 409 when none. 502 with the provider's code on
a refusal.

#### Quota readings

Core holds one reading per account: the last one read from the provider (`source` `check`), updated
by each reply that shows quota (`reply`; Claude and Codex read rate-limit headers and stream events).
A reply replaces only the limits it showed. Core reads quota itself only when it has no reading, a
window has reset, the reading is older than `routing.quota_refresh_ms`, or now and then for what
replies do not show.

Readings are kept in `state/quota.json`, and history in `state/quota-history.jsonl` for 30 days and
64 MiB: at most one per account every 5 minutes, plus each one where the plan, the set of limits, a
reset or whether a limit is used up changed. Past 64 MiB, the oldest go down to 56 MiB. History has
no `raw`. Removing an account removes its readings.

Every UI shows the share left: 100 minus the share used, whole percent, `0%` only when used up and
at least `1%` while any remains. Pooled views count only the provider's serving pool.

#### Banked resets

`POST /accounts/{id}/resets/use` spends one banked reset from `quota.resets` (each `{"id", "label",
"left", "expires_at", "usable", "reason", "clears"}`). It cannot be undone, and routing never spends
one. Body `{"reset", "request_id"}`; `request_id` (8 to 64 of letters, digits and `-`; made when
absent) is the provider's idempotency key. Replies `{"outcome", "message", "request_id", "quota"}`,
`outcome` `used`, `already_used`, `not_needed` or `unavailable`. After `used` or `already_used`, core
clears the cooldowns and reads quota again (`quota` is `null` if that fails). 400 without `reset`;
422 `unsupported`; 409 for a lent account; 409 `busy` while another call for the account runs; 503
when the extension cannot run. 502 means the outcome is unknown: send the same `request_id` again.

#### Test an account

`POST /accounts/{id}/test` with optional `{"model"}` (the upstream name, as `GET .../models` shows
it) sends `Hi` with at most 16 output tokens, straight to the extension, leaving routing as it is,
except that success ends a `needs_login` ban. Without a model, the first model it serves (422 when it
lists none). A `quota_only` account is 400. For a Claude subscription without a model, it reads quota
instead (`quota_check: true`, `limits`; 409 if turned off). Replies `{"result": {"ok", "model",
"served_model", "latency_ms", "reply", "finish_reason", "usage", "error"}}`.

#### Move to home

`POST /accounts/{id}/move-to-home` on a device moves its own sign-in to the home, which lends it back
([devices.md](../user/devices.md#move-a-sign-in-to-the-home)). Replies `{"account", "account_here",
"home"}`: the ID on the home and on this pluxy.

| Status | When |
| --- | --- |
| 409 `conflict` | Lent, turned off, `reauth_required`, on hold, renewing or already moving; a setting names this computer; not linked; cancelled before or during sending; or the home refused with 409 (another account has the ID, it has the account off, or it lacks the extension) |
| 400 `invalid_request` | The home's address is plain `http` off this computer and not encrypted by a network method; or the home answered 400 |
| 502 `home_refused` | Another 4xx from the home; nothing was kept there |
| 502 `home_unreachable` | The home is not online; nothing moved |
| 502 `move_pending` | Sent but not confirmed; it finishes on the next connect |
| 500 `internal` | The home took it but this pluxy could not record that |
| 404 `not_found` | No such account |

### Sign-ins

A sign-in is a login in progress.

- `POST /accounts` takes `{"id", "extension", "method", "input", "label", "login_proxy_url"}`,
  `settings` and routing fields. `method` comes from `GET /login-methods`; an input the method does
  not list is 400 and nothing is sent. Without `id`, core makes `acc_` and 8 hex digits. An ID (or
  public ID) another account has is 409; a config account's is `in_config`; one being signed in is
  `login_running`. `extension` may be left out while only one runs. The call waits up to 10 seconds
  for the first prompt.
- `login_proxy_url` is a proxy for this sign-in only: `http`, `https`, `socks5`, `socks5h`, or
  `direct`/`none`. It is not stored; send it as `proxy_url` too to keep it.
- A sign-in's result may carry non-secret settings (at most 8192 bytes) as defaults; body `settings`
  win. A sign-in to an existing account adds only settings it lacks.
- A sign-in to an existing account must reach the same upstream account (every stored identity field
  matches, case aside, or the provider's last label when there is no identity); otherwise it ends
  `failed` with `different_account` and the account keeps its credential.
- A new sign-in for an account core already stores for that extension ends `failed` with
  `same_account`, and `same_as` names it. `POST /logins/{id}/update-account` then puts the sign-in
  on that account. On a device, the same for a working lent account, without `same_as`.

A `login` is `{"id", "account", "name", "extension", "method", "state", "prompt", "error", "same_as",
"move_cancelled", "from_this_computer"}`. `state` is `pending`, `done`, `failed` or `cancelled`;
`prompt` is what it needs now (an address to open, a code, fields). `move_cancelled` means the
sign-in cancelled a pending move to the home. `from_this_computer` is about the reading call: a client
on another computer should say that a browser redirect to core's computer will not arrive, and ask
for the address to be pasted. Every method works from another computer.

| Call | What it does |
| --- | --- |
| `GET /logins/{id}` | `{"login"}`; poll until `state` is not `pending` |
| `POST /logins/{id}/input` | `{"input": {"name": "value"}}`. 204 |
| `DELETE /logins/{id}` | Cancels. 204 |
| `POST /logins/{id}/update-account` | Puts a `same_account` sign-in on the account `same_as` names: `{"login"}`, now `done`. 404 after 10 minutes or for a removed account; 409 when there is nothing to put |

## Models

| Call | What it does |
| --- | --- |
| `GET /models` | `{"models"}`, as `GET /v1/models` lists them: `id`, `owned_by`, `display_name`, `context_length`, `max_output_tokens`, `capabilities`, `from`, `chat`, `upstream`, `extension` and `accounts` (in routing order, step by step for a chain). Names whose accounts all wait for a sign-in or are off are left out; `weight` 0 accounts under `weighted` are in none. A virtual model has `virtual: true`, its package as `extension`, `from` `virtual`, and no `upstream` or `accounts` |
| `POST /models/refresh` | Asks providers for their lists now; optional `{"account"}`. `{"models", "accounts": [{"account", "models", "kept", "error"}]}`. A failed or empty read keeps the last good list |

Core also refreshes every 30 minutes plus up to 3 minutes, with 15 seconds per read. In safe mode,
refresh reads nothing.

## Routing

| Call | What it does |
| --- | --- |
| `GET /chains` | `{"chains": [{"name", "steps"}]}`, sorted. On a device, the home's, with `home` |
| `PUT /chains/{name}` | `{"steps": [{"model", "provider", "kind", "accounts"}]}`: sets a model name's fallback chain; all but `model` optional. Replies the chain. 422 `unserved` for a step nothing can serve or an unknown, quota-only or non-serving account; 422 `refused` for a bad `kind` or `provider`, over 8 steps, a step naming a chain, or a repeated step; 409 on a `config.yaml` or a device |
| `DELETE /chains/{name}` | 204; the name goes back to one provider. 404; 409 on a device |
| `GET /route` | What a request would do now ([below](#get-route)); sends nothing |
| `GET /session-pins` | `{"pins": [{"session", "id", "name", "account", "expires"}]}` |
| `PUT /session-pins/{session}` | `{"account"}` (ID or public ID): pins the session, escaped in the path. Replies the pin. 400 without `account` or for an empty session; 404 unknown account; 409 for a quota-only one |
| `DELETE /session-pins/{session}` | 204; 404 when not pinned |

`kind` in a chain step is the account's credential kind (`oauth`, `api_key`, or an extension's own
such as `service_account`), lower case letters, digits and underscores. Chains are kept in the JSON
config.

### GET /route

`GET /route?model=<name>[&account=<id>][&session=<key>]` replies `{"model", "order", "left_out"}` and
more. A thinking suffix counts as on a request. 400 without `model` or with control characters in
`session`; 404 for an unknown `account`.

Each `order` entry is an account in try order: `id`, `name`, `account` (public ID), `provider`,
`model`, `priority`, and:

| Member | Meaning |
| --- | --- |
| `pick` | Why it is there: `pinned`, `only`, `first`, `only-free`, `backup`, `session`, a built-in strategy name, or `<package>/<id>` |
| `via` | How the name reaches `model`: `alias`, `prefix`, `unlisted` |
| `step` | Chain step, from 1 |
| `rank` | Under `soonest-reset`: `reset`, `window_seconds`, `full_until` |
| `check` | Taken out, but due for a check, so the next request tries it once |
| `quota` | Tightest window for this model: `label`, `left_percent`, `resets_at`, `read_at` |
| `extension` | `state`, `until`, `why` when its program cannot take requests now |

Each `left_out` entry has `name`, `state`, `until`, `reason`, `why` and `rule`, with `provider` and
`model` in a chain. `reason` is `cooling`, `exhausted`, `paid_usage`, `paused`, `busy`, `banned`,
`needs_login`, `disabled`, `waiting_for_home`, `quota_only`, `not_offered`, `excluded`, `alias`,
`prefix`, `other_pool` (another provider or access kind serves it; pluxy never mixes them by
default), `not_in_step`, `weight_zero` or `not_pinned`.

| Reply member | Meaning |
| --- | --- |
| `chain` | The chain's steps |
| `strategy` | The built-in strategy in use |
| `decided_by` | The package strategy that orders the first group; core asks it for a preview |
| `virtual` | A virtual model's router; its preview is planned as a chain. When the router fails or its breaker is open, the fallback model is a one-step chain with `fallback` `true`; without one, `order` is empty |
| `affinity` | Session affinity is on |
| `session`, `bound` | The normalised session key (over 256 bytes becomes `sha256:<hex>`) and its affinity binding: `id`, `name`, `account`, `model`, `expires`. A bound free account comes first with `pick` `session` |
| `session_pin` | `{"id", "name", "account", "expires", "applies"}` when the session is pinned |
| `tries_at_most` | When `routing.max_attempts` stops a request |
| `providers_off` | `[{"provider", "state", "accounts"}]` for providers `turned_off`, `not_installed` or `not_running` |

With `account`, the reply is for a request pinned to it: that account alone in `order` with `pick`
`pinned`, every other `not_pinned`.

### Session pins

A pin sends every request of a session (the key [session affinity](config.md) reads) for a model the
account serves to that account alone, as `X-Pluxy-Account` would. A request whose session is not
pinned follows its parent's (`X-Parent-Session-Id`, or Claude Code's `parent_session_id`). Requests
for other models route as usual. While the account cannot take the request, it fails with the
error a pinned request gets and a message naming the pin and how to remove it (`unpin_session`, or
`pluxy session unpin <session>`). While its provider is off, the pin does not apply.

Pins are keyed by the session value alone, across client keys and models. Each request extends the
pin by `routing.session_affinity.ttl_ms`. A pin ends when removed, when the account goes, when core
restarts (pins live in memory), or after that long without requests. At most 10000 are kept. Pins
work with affinity on or off.

## Usage

The read calls take `since` (RFC 3339, or a duration back from now such as `24h` or `7d`), `until`,
`model`, `provider`, `account`, `key` (or `key_id`), `failed` and `device` (a device's core id or
name, or this pluxy's own for its own requests; a name two devices share is 400). A bad value is
400. `since=7d` is the 168 hours before now, everywhere.

| Call | What it does |
| --- | --- |
| `GET /usage` | Totals, breakdowns and a time series ([below](#get-usage)). No `error_code` |
| `GET /usage/events` | `{"enabled", "events", "next", "more", "lost"}`. Also `error_code` (comma-separated). `after=<seq>` reads oldest first, `before=<seq>` newest first (not both), `limit` 1 to 1000 (default 100). `lost` means events after `after` were pushed out |
| `GET /usage/export` | Every kept record, oldest day first, as JSON lines (`format=jsonl`, the default) or `{"events"}` (`format=json`). Filters apply; paging does not |
| `POST /usage/import` | `{"events"}`, at most 1000 records as export writes them, body at most 16 MiB. Adds each to its day's file with its cost as recorded. Skips duplicates and records older than `usage.keep_days`. `{"imported", "duplicates", "too_old"}`. 400 for a record with no time, over 5 minutes ahead, no model or endpoint, or negative numbers; 409 `unsupported` with usage in memory only; 503 while stopping. Imported records have `seq` 0 and are not in `GET /usage/events` |

Usage reaches back over the files kept on disk. Closed UTC days come from hourly summaries in
`usage/summary/YYYY-MM-DD.json`, so a range inside an hour of a closed day counts the whole hour; the
current day comes from memory and `usage/YYYY-MM-DD.jsonl`.

### GET /usage

| Member | Meaning |
| --- | --- |
| `total_requests`, `success_count`, `failure_count`, `success_rate` | Counts |
| `average_latency_ms` | Mean over requests that reached an account |
| `average_ttft_ms`, `ttft_requests` | Mean time to first token, and how many requests have one |
| `tokens` | Token totals |
| `cost_usd` | Cost of requests on API keys and other non-subscription accounts |
| `subscription_cost_usd` | What requests on subscription accounts would cost at API prices |
| `unpriced_requests`, `unpriced_subscription_requests` | Requests with tokens but no known price |
| `models`, `providers`, `accounts`, `keys`, `devices` | Breakdowns by `name`; `accounts`, `keys` and `devices` entries add `label` |
| `series`, `bucket_seconds` | Buckets of `start`, `requests`, `failure_count`, `total_tokens`, `cost_usd`, `subscription_cost_usd` |
| `oldest`, `evicted`, `dropped`, `write_errors` | The usage record itself |
| `by`, `breakdown` | With `by=model\|account\|key\|provider\|device`, one breakdown copied |

`bucket` (`1s` to `24h`) and `buckets` (1 to 1440) size the series. By default buckets are an hour up
to 2 days, a day beyond, and 60 one-minute steps with no range.

### Usage events

| Field | Meaning |
| --- | --- |
| `seq`, `id`, `timestamp` | Sequence number, trace ID, time |
| `endpoint`, `stream` | Client API path; `package` with `endpoint` `package` for a package's `generate` host call |
| `model`, `upstream_model`, `served_model` | Asked for (with thinking suffix), sent upstream, named in the reply |
| `provider`, `account`, `account_name`, `account_kind` | The account; on a home, a device's own account is its public ID |
| `key_id`, `label`, `client_ip` | The client key and caller |
| `failed`, `status`, `error_code`, `error`, `retry_at` | The outcome. `error_code` `provider_paused` when the provider was paused. `error` is the client's message, one cleaned line of at most 300 characters. `retry_at` is when the reply told the client to retry |
| `latency_ms`, `ttft_ms` | Total time, and time to the first output, retries included; absent with no output and for non-generation endpoints |
| `tokens`, `cost_usd`, `price`, `cost_source`, `cost_missing` | See below |
| `device`, `device_name` | On a home, a request a device served |
| `chain_step`, `attempts`, `tried`, `left_out` | Routing: `tried` lists attempts (`account`, `provider`, `model`, `result`), the first 15 and the last; a failed request's `left_out` lists the first 8 accounts left out |

**Cost.** `cost_usd` is the cost at the provider's list price when the request was recorded; later
price changes do not alter it. `price` holds what was used: `model`, `source` (`models.dev` or
`config`), rates per million tokens (`input`, `output`, `cache_read`, `cache_write`,
`cache_write_1h`, `reasoning`) and `above_tokens` when a long-context price applied. Cache reads are
priced at `cache_read`, cache writes at `cache_write` (one-hour writes at `cache_write_1h`; core adds
Anthropic's, twice the input price), reasoning at `reasoning` when listed. An upstream-reported cost
(OpenRouter's `usage.cost`) wins over every price, with `cost_source` `upstream`. A price under
`models.prices` comes before the catalogue and prices any account. Core looks a model up by the name
asked, then the name answered, also without a date suffix, `[1m]`, a trailing effort or `-thinking`;
it never guesses from a similar name. OpenAI-compatible accounts have no price without a configured
one or an upstream cost. `cost_missing` is `no_price` or `no_tokens`.

## Logs

`GET /logs` and `DELETE /logs` are 409 `logging_off` while `logs.to_file` is off. The error and
request log calls work either way.

| Call | What it does |
| --- | --- |
| `GET /logs` | `{"lines", "line-count", "latest-timestamp"}`. `after` (Unix seconds; pass back `latest-timestamp`) and `limit` (1 to 10000, default 1000). Without `after`, the newest lines; with it, the oldest after that time. Lines written together stay together, so a page can exceed `limit` slightly |
| `DELETE /logs` | Empties `main.log` and deletes rotated files: `{"removed"}`. 500 when a file cannot be removed |
| `GET /request-error-logs` | `{"files": [{"name", "size", "modified"}]}`, newest first |
| `GET /request-error-logs/{name}` | An `error-<...>.log` as plain text, or `{"name", "size", "content"}` with `format=json` (413 `log_too_large` over 2 MiB). 404 for a link |
| `GET /request-log-by-id/{id}` | The request log for a trace ID, the newest when several share it, in the same two forms |

The last three wait for request logs being written; 503 after 5 seconds.

## Requests

| Call | What it does |
| --- | --- |
| `GET /requests` | `{"requests"}`, the client requests being served, oldest first: `id` (trace ID), `started_at`, `endpoint`, `format`, `stream`, `model`, `key_id`, `client_ip`, and once routed `account`, `account_name`, `provider`, `upstream_model`, `attempts`. A Responses WebSocket is listed while a turn runs |
| `POST /requests/{trace}/cancel` | Ends a request as if its client left: the client gets `cancelled`, usage records it, and the log says an operator cancelled it. `{"request"}`. Best effort. 404 when not running |

## Devices and home link

How linking works for users is in [devices.md](../user/devices.md); the wire protocol and the
home's link routes (`/v0/link/...`) are in [home-link.md](../internals/home-link.md).

On the home:

| Call | What it does |
| --- | --- |
| `GET /devices` | Devices, requests, join codes, lent accounts and addresses ([below](#get-devices)). 503 when `state/devices.json` cannot be read, as for the calls below that change it |
| `POST /devices/linking` | `{"seconds"}` (default 600, at most 3600): takes link requests until then. Replies `linking` with `addresses`, `reachable`, `why`. 409 while this pluxy is linked or waiting |
| `DELETE /devices/linking` | Stops taking requests, declines waiting ones, revokes every join code. Replies `linking` with `codes_revoked` |
| `POST /devices/codes` | `{"computers", "seconds", "address"}`, all optional: a join code for `computers` (default 1, at most 1000) within `seconds` (default 600, or 3600 for several; at most 30 days), with `address` added first. `{"code", "join"}`; `join` is shown only here. 409 `not_reachable` with no reachable address and no `address`; 409 while linked or waiting, or at 100 codes; 400 past a limit or for an unusable address |
| `DELETE /devices/codes/{id}` | Revokes a code; computers it linked stay. 204 |
| `POST /devices/requests/{id}/approve` | Links the device: `{"device"}`. 404 for an unknown or expired request; 409 when answered, or while linked |
| `POST /devices/requests/{id}/decline` | 204; errors as approve |
| `DELETE /devices/{id}` | Unlinks the device; an online one is told at once. `{"device", "keys"}`: `keys` lists lent credentials that outlive the link (`{"id", "extension", "name", "why"}`), also for a device removed while offline |

On a device:

| Call | What it does |
| --- | --- |
| `GET /link/homes` | Homes the network methods can see ([below](#get-linkhomes)); up to about 25 seconds |
| `GET /link` | This pluxy's link ([below](#get-link)) |
| `POST /link` | `{"address", "name"}` (`name` default: host name). A join code links at once: 200 `linked`; 409 `code_ended`; 400 for a partial or unknown code; 502 `home_unreachable`. A home's address asks to link: 202 `waiting` with `match`, and core waits for the answer. On a linked pluxy, a new address for the same home: 200, kept; 409 when another pluxy answers. 400 for a bad address or unencrypted plain `http`; 409 while waiting, while a home, or for this pluxy's own address; 409 `link_closed`; 502 `home_unreachable`, `home_refused`; 503 when `state/devices.json` cannot be read |
| `POST /home/take-over` | `{"accounts"}`: records of the old home's credentials folder. Makes this pluxy the home ([below](#post-hometake-over)) |
| `DELETE /link` | Unlinks, or withdraws a waiting request: the status with `home_told`. 409 while a `POST /link` is under way; closing that call's connection ends it |

### GET /devices

| Member | Meaning |
| --- | --- |
| `linking` | `{"open", "until"}` |
| `devices` | Each `id` (core id), `name`, `os`, `version`, `match` (empty for a join code), `code` (the join code's ID), `linked_at`, `online`, `since`, `last_seen`, `address`, `missing_providers`, `missing_reported_at`, `status` (its last report: `reported_at`, `accounts`, `more_accounts`, `packages`, `more_packages`; in memory only) and `requests` (`last_hour`, `today` since local midnight) |
| `requests` | Waiting requests, oldest first: `id`, `core_id`, `name`, `os`, `version`, `match`, `address`, `replaces` (a linked device with that core id), `asked_at`, `expires_at` |
| `codes` | Valid join codes: `id`, `created_at`, `expires_at`, `computers`, `joined`; never the code |
| `accounts` | While a device is linked, this pluxy's turned-on sign-ins: `{"id", "lent", "why"}` |
| `addresses` | Addresses for `pluxy link`, best first, each `{"url", "kind"}` (`tailnet`, `home`, `other`) |
| `reachable`, `why` | Whether any address exists; otherwise `loopback`, `needs_https` or `no_address` |
| `note` | With `needs_https`, Tailscale's `userspace_networking` note while it applies |

A device's `address` is the client address core sees, so devices through `tailscale serve` or another
proxy on the home show `127.0.0.1` unless the proxy is in `trusted_proxies`.

### GET /link/homes

Replies `{"homes", "online", "checked", "unanswered", "complete", "note"}`. Each home is
`{"core_id", "name", "machine", "os", "address", "link", "method", "method_label", "duplicate_id"}`,
one per core id and machine, those taking requests first. `link` is `open` or `closed`;
`duplicate_id` marks two machines answering with one core id. `note` is `{"code", "message", "fix"}`:
`no_network` (no method sees other machines), `no_machines` (none online) or `https_only` (no home
found, and plain `http` was not tried). 409 on a home or a pluxy linked or waiting; 503 when
`state/devices.json` cannot be read.

### GET /link

| Member | Meaning |
| --- | --- |
| `state` | `none`, `waiting` or `linked` |
| `core_id`, `name` | This pluxy's |
| `home` | `core_id`, `name`, `address` (last used), `version` once connected |
| `match`, `expires_at` | While waiting |
| `linked_at`, `connection`, `since`, `last_error` | While linked; `connection` is `online`, `connecting` or `offline` |
| `addresses` | While linked: known home addresses in preference order, each `{"url", "kind", "given", "in_use", "error"}` |
| `ended` | The last link or request that ended, kept until a new link: `why` (`unlinked_by_home`, `unlinked`, `declined`, `expired`, `failed`), `at`, `home`, `message` |
| `attempt` | While `none`: the last `POST /link` not yet linked: `started_at`, `join_code` (true when one was given), `address` (only an IP address), and once failed `ended_at`, `error`, `code` (or `asker_left`). Without `ended_at` it is under way, and `POST /link`, linking and join codes are 409. Gone after a restart |

### POST /home/take-over

Checks every record first: each must be one of a home's own sign-ins with a valid ID, extension,
labels, identity, routing fields and secret, with no ID twice and no ID another account uses here
(lent accounts excepted). Only then does it unlink from the old home and add the sign-ins as its own.

A record that shows the home took an account this pluxy is still moving to it (it names the move,
or holds the same refresh token) replaces the paused copy, unless it needs a new sign-in or is on
hold while the paused copy has another refresh token. Every other pending move is cancelled. A record
this pluxy already holds (same extension and credential, or same identity while its copy works) is
skipped.

Replies `{"accounts", "moves_cancelled", "unlinked", "home_told"}`. 409 when this pluxy is a home,
an ID is in use, or its own copy of a record's account is off, `reauth_required` or on hold; 400 for
an invalid record, a repeated ID or an empty list. A refused take-over changes nothing. When adding
fails after the unlink, the added sign-ins are removed and the error says the link already ended.

## Network

How other computers reach core. Each method is one way: `local`, the network this computer is on, and
`tailscale`, through the Tailscale on this computer. Core reads Tailscale with
`tailscale status --json` and `tailscale serve status --json` (never Funnel), one read at a time,
waiting at most 10 seconds (`no_answer` after). Sharing runs `tailscale serve --bg` and
`tailscale serve ... off`, waiting at most 20 seconds. Which `tailscale` program core runs is in
[config.md](config.md).

| Call | What it does |
| --- | --- |
| `GET /network` | Always 200: `{"methods"}`, `local` first, then `tailscale` ([below](#network-methods)) |
| `POST /network/{method}/share` | Shares core through the method and replies that method. `tailscale` takes no options. Sharing again changes nothing |
| `DELETE /network/{method}/share` | Stops sharing and replies like `POST`; 200 when not shared |

`POST` errors: 404 for an unknown method, 422 `unsupported` for one that does not share, 400 for a
body that is not a JSON object or has unknown options. For `tailscale`, 409 with a problem code
(`not_installed`, `not_running`, `no_access`, `logged_out`, `needs_approval`, `stopped`, `starting`,
`other_user`, `magic_dns_off`), `needs_operator` (core's user may not change what Tailscale serves),
`port_taken`, `funnel_on` or `unshareable` (Tailscale forwards only to `127.0.0.1` or `localhost`);
504 `no_answer`; 502 `tailscale_failed`. Each error carries `fix`. A 400 or 409 changes nothing; a
504, or a 502 after Tailscale took the change, may leave core shared, which `GET /network` shows as
`trouble` until core finishes it, and `DELETE` removes. The port and scheme are in [cli.md](cli.md).

The share is recorded in `state/tailscale-share.json` and lasts until `DELETE`, including while core
is stopped and after a reboot. `DELETE` removes only core's own route (path `/` of its port, while it
forwards to core). With no `tailscale` program at all it removes only the record; a `PLUXY_TAILSCALE`
naming a missing program is 409 `not_installed`. Unsharing ends the link connections of devices that
came through the share.

### Network methods

Each method is `{"id", "label", "state", "problem", "notes", "addresses", "peers", "detail"}`, and
`share` on `tailscale`:

| Member | Meaning |
| --- | --- |
| `problem` | What must change before other computers reach core this way: `{"code", "message", "fix"}` |
| `notes` | Problems of the same shape that do not stop it |
| `addresses` | Core's addresses through the method, best first, `{"url", "kind"}` |
| `peers` | Other machines the method sees: `{"name", "addresses", "online", "os"}` |
| `share` | `state` (`off`, `on`, `trouble`), `checked_at`, and while not off `url`, `target`, `since`; with `trouble` a `problem` (including `https_off`) |
| `detail` | Method-specific, below |

**`local`.** `state` is `reachable`, `loopback` (listens only on this computer; the fix is
`pluxy settings set listen=0.0.0.0:<port>`), `needs_https` (every address is outside a home network
and nothing encrypts it) or `no_address`. `peers` is empty. `detail` is `{"listen", "scheme"}`.

**`tailscale`.** `state` is `running`, `not_installed`, `not_running` (on a Mac, also a disabled
network extension), `no_access`, `logged_out`, `needs_approval`, `stopped`, `starting`, `other_user`
(Windows) or `unknown`. `problem.code` is the state's name, `magic_dns_off`, `no_answer` or
`tailscale_failed`. `notes` may hold `https_off`, a failed `tailscale serve status` code,
`userspace_networking` (this computer's own connections to tailnet addresses do not go through
Tailscale, so pluxy sends no plain `http` to them; tailnet machines still reach a core listening on
`127.0.0.1` or every address) and `devices_at_loopback` (core is shared where it cannot tell
devices behind the share apart: on Windows when the service is not LocalSystem, on macOS unless it
can tell Tailscale runs as root, which the Standalone app and open-source `tailscaled` do and the Mac
App Store app does not). `addresses` are the share's address first, then the MagicDNS name and
tailnet IPs with core's port when core listens where the tailnet reaches. `peers` are tailnet
machines, online first, without Mullvad exit nodes. `detail` is `{"program", "version", "tailnet",
"magic_dns", "https", "login_url", "self", "serve"}`; `serve` lists what Tailscale serves, one entry
per port and path: `port`, `scheme` (`http`, `https`, `tcp`, `tls-terminated-tcp`), `host`, `path`,
`target`, `funnel` and `foreground`.

## Events

`GET /events` is a stream of [server-sent events](https://html.spec.whatwg.org/multipage/server-sent-events.html):
200 with `Content-Type: text/event-stream`. `types` (comma-separated) sends only those types; an
unknown type is accepted and never arrives. `package` (a `publisher/name`) keeps to that package's
events.

```
id: 7
event: package.changed
data: {"id":7,"type":"package.changed","at":"2026-12-01T10:00:02.5Z","data":{"id":"acme/sunset","version":"1.0.0","old_state":"not_installed","state":"active"}}

```

`data` is one line: `id` (counting up from 1 while core runs, shared by all streams), `type`, `at`,
`lost` (when not 0) and `data`.

- The first frame is always `ready`, `id` 0: every event after it reaches this stream.
- After 30 seconds of quiet, core sends `: keep-alive`.
- A slow reader drops events beyond 1024 waiting; the next event's `lost` counts them. On `lost`, or
  after reconnecting, read the state again.
- The stream ends when the client leaves or core stops. Reconnect with a growing pause.

| `type` | `data` |
| --- | --- |
| `package.changed` | A package's state, version or error changed: `id`, `version`, `old_state`, `state`, `error`. States as in `GET /packages`, plus `not_installed` |
| `request.started` | A client request was accepted, before routing: `id`, `started_at`, `endpoint`, `stream`, `model`, `key_id`, `label`. Never the key, prompt or account. At most one `request.finished` follows |
| `request.finished` | A request ended: its usage event, with `seq` 0 when usage is off. Also for packages' `generate` calls and requests that never reached an account |
| `account.changed` | Health, label or turned-off state changed: `id`, `public_id`, `name`, `label`, `provider`, `old_state`, `state`, `until`, `reason`. States as `health.state`, plus `none` for added or removed. A cooldown's end arrives within a second of `until` |
| `quota.updated` | A quota reading succeeded or a reply changed it: `account`, `public_id`, `name`, `label`, `provider`, `fetched_at`, `source`, `quota` |
| `config.changed` | A new revision changed a top-level section: `revision`, `sections`, `reason` (`management API`, `SIGHUP`, `settings from the home`, ...). Never a value |
| `core.started` | `version`, `revision`, `reason`: `start` or `reload` |
| `notification` | A package's [notification](#notifications) |
| `ext.<package>.<event>` | A package's own event from `events.emit`, with its secrets removed |
| `pieces.changed` | `slots` to read again with `GET /pieces` (at most every 2 seconds for counters and quota) |
| `client.changed` | A coding tool connected, disconnected, or its agent tools changed: `id`, `name`, `state`, `connected_by_pluxy`, `agent_tools` |
| `device.asked` | On a home, a device asked to link: the request as `GET /devices` lists it, without its secret |
| `devices.changed` | On a home, what `GET /devices` shows changed. `data` is `{}` |
| `link.changed` | On a device, what `GET /link` shows changed, or the keys, settings or addresses from the home. `data` is `{}` |
| `package.log` | A trial package's stderr line or core's line about its program: `id`, `version`, `line` |

On `package.changed`, `account.changed`, `config.changed`, `pieces.changed`, `devices.changed`,
`link.changed` or `client.changed`, read the state again rather than patching it. Ignore unknown
types; more will be added.

## Notifications

A package with the `notify` permission raises notifications with the `notify` host call
([protocol.md](protocol.md)). Core keeps the last 100 in memory and publishes each as a
`notification` event.

| Call | What it does |
| --- | --- |
| `GET /notifications` | `{"notifications"}`, newest first: `id` (`n-` and a number), `package`, `package_title`, `title` (one line, at most 120 characters), `body` (at most 1000), `tone` (`info`, `good`, `warn`, `bad`), `account`, `at`. Package secrets are removed |

## Pieces

A package can declare UI pieces (`contributes.pieces`): cards, meters, lists, charts or annotations
that the panel and the app draw in named slots: `home.card`, `account.detail`, `usage.chart`,
`request.detail`, `extension.detail`, `tools.connection` and `tray` (a `stat` line in the desktop
tray). `routing.strategy` shows only suggestions. Only enabled, started packages show pieces.

| Call | What it does |
| --- | --- |
| `GET /pieces?slot=<slot>` | `{"slot", "pieces", "suggestions", "more", "suggestions_error", "registries_read"}`. `account` is required for `account.detail`, `request` (a trace ID) for `request.detail`; `package` filters. Any other or repeated parameter is 400; an unknown `account` is 404 |
| `GET /extensions/{publisher}/{name}/pieces/{piece}` | One piece, for an extension page's `data.get`; takes `account` and `request` as its slot does |

Each piece has `package`, `package_title`, `id`, `title`, `summary`, `shape` (`stat`, `meters`,
`list`, `chart`, `annotations`), `source`, `refresh_seconds`, `fetched_at`, and one of `data` (passed
core's shape check), `bad` (why the program's data does not fit, logged once per version) or `error`
(`{"code", "message"}`; the last good `data` may come with `"stale": true`). Core asks a program at
most once per `refresh_seconds` per account or request, waits 10 seconds, and keeps an error 5
seconds.

Core computes some sources itself, at each read:

| `source` | Piece |
| --- | --- |
| `program` (default) | Whatever the package's program returns |
| `counter` | A `stat` of today's count, or a 7-day `bar` chart, from `rule_matches`, `rule_refusals`, `hook_refusals`, `hook_timeouts` or `hook_overloads` (8 days kept in `state/counters.json`, local days) |
| `quota.account` | `meters`, one per limit of the account's last reading |
| `quota.pool` | `meters` per provider and limit across turned-on accounts: mean share left, soonest reset |
| `quota.history` | `account.detail` only: a `line` chart in `%`, up to 4 series over 30 days, at most 500 points (12-minute slots for a day, 2-hour for a week, 12-hour beyond, keeping each slot's low and high) |

`suggestions` lists uninstalled packages a registry suggests for the slot (its index's `slots`):
`id`, `title`, `summary`, `registry`, `version`, `sha256`, `tier`, `signer`, `kinds`, `permissions`,
and `notice` for an unverified one. Install one by sending `version` and `sha256` (as
`expect_sha256`) to `POST /packages`. Verified and bundled packages come first; at most 3 are listed
and `more` counts the rest. Registries are cached 10 minutes (1 after a failure) and read for at most
5 seconds; `registries_read` 0 means nothing could be looked up.

## Commands

A package can declare [commands](protocol.md) that run on core's machine. A command takes no input
while it runs; everything comes in its arguments.

| Call | What it does |
| --- | --- |
| `GET /extensions/commands` | `{"commands"}`, by `name` then `package`: `name`, `summary`, `usage`, `package`, `package_title`, `timeout_seconds` (default 600) |
| `POST /extensions/commands/run` | `{"package", "command", "args", "tty", "stream"}` |

`package` may be left out when one enabled package declares the command. `args` passes unchanged, at
most 256 of 16 KiB each and 64 KiB in all, valid UTF-8. `tty` tells the command a terminal reads the
output. Errors before the run: 400; 404 (no package declares it); 409 (several do; name one); 429
`rate_limit` (8 running); 503 (the program cannot start, with `Retry-After`, or safe mode). Closing
the request cancels the run.

With `stream` true, the reply is `application/x-ndjson`: `{"type": "start", "package", "command"}`,
then `{"type": "out", "text"}` and `{"type": "err", "text"}` in order, then
`{"type": "exit", "code"}` (`code` absent for 0) or `{"type": "error", "error": {"code",
"message"}}` (`extension_timeout`, `extension_crashed`, `extension_protocol`, `cancelled`, or the
program's own). A line is at most 1 MiB; a reply without a last `exit` or `error` was cut off.
Otherwise the reply is `{"package", "command", "out", "err", "truncated", "exit_code"}` (each stream
up to 1 MiB), or `failed` with `code` and `message`.

Core removes the secrets it gave the program from the output, and logs one line per run without the
arguments' values.

## Themes

A theme is a JSON object. Core lists five built-in themes (`pluxy/default`, `pluxy/atelier`,
`pluxy/midnight`, `pluxy/paper`, `pluxy/terminal`), stores themes users add (at most 64), and lists
themes of enabled packages as `<publisher>/<name>/<theme>`, read-only. A selected package theme that
disappears is cleared at the next config revision.

| Call | What it does |
| --- | --- |
| `GET /themes` | `{"current", "themes": [{"id", "name", "bytes", "source", "package"}]}`; `source` `built-in`, `stored` or `package` |
| `GET /themes/{publisher}/{name}` | A stored theme. 404 when none |
| `PUT /themes/{publisher}/{name}` | Stores a theme (up to 256 KiB): `{"id", "name", "bytes", "source"}`. 422 for a built-in ID or past 64 |
| `DELETE /themes/{publisher}/{name}` | Removes it and clears `current` if selected. 204 |
| `GET /themes/{publisher}/{name}/{theme}` | A package theme |
| `PUT`, `DELETE /themes/{publisher}/{name}/{theme}` | 422 `refused`: package themes are read-only |
| `PUT /theme` | `{"id"}` selects a stored, package or built-in theme; `""` clears. 404 for any other |
| `GET /appearance` | `{"theme", "mode", "plans", "density", "layout", "saved"}` |
| `PATCH /appearance` | Changes what the body names; `""` or `null` restores the theme's own. 400 for an unknown value, 404 for an unknown theme |

The appearance is what every panel and app window of this core follows, kept in
`state/appearance.json`: `mode` `system`, `light` or `dark`; `plans` (plan badges) `accent`, `metal`
or `ink`; `density` 0.5 to 2; `layout` options `frame` (`inset`, `flat`), `nav` (`sidebar`, `rail`,
`top`), `list` (`table`, `cards`), `detail` (`side`, `below`), `width` (`wide`, `full`, `narrow`) and
`tabs` (`top`, `side`). Empty values mean the theme's own. Windows read it again when they come to
the front.

## What client replies carry

The client API's replies use the same names as `GET /route` and usage events (except that
`GET /route` reports a paused provider's account as `cooling` with reason `paused`).

- **Trace ID.** Every reply that passed the client key check has `X-CPA-TRACE-ID`: UTC time
  (`YYYYMMDDhhmmss`), a hyphen and 16 hex digits, such as `20261109061500-3f9a0c2e5b7d4e18`. A reply
  refused for its key (401, 403) has none. A Responses WebSocket's handshake has one, shared by all
  its turns.
- **Size.** A request body is at most 24 MiB (413). On a Responses WebSocket a larger message closes
  the socket (1009); a turn whose merged conversation is larger gets an `error` message with 413.
- **Routing headers.** Once a request reached an account, its reply (or error) has `X-Pluxy-Account`
  (public ID), `X-Pluxy-Provider`, `X-Pluxy-Model` and `X-Pluxy-Attempts`, for the last account
  tried. `routing.explain: false` removes these and the `pluxy` member (the trace ID stays).
- **The `pluxy` error member.** A request that fails before a reply starts gets its usual error with
  a `pluxy` member:

```json
{"error": {"code": "model_cooldown", "message": "...", "type": "rate_limit_error",
  "pluxy": {"trace": "20261119120000-9f2c0a5b7d4e1830",
    "tried": [{"account": "acc_4e26e0c2", "provider": "pluxy/codex", "model": "gpt-6.1-sol", "result": "quota"}],
    "left_out": [{"account": "acc_306dcbdb", "state": "exhausted", "until": "2026-11-19T17:00:00Z"},
                 {"account": "acc_0702c008", "state": "needs_login"}]}}}
```

`result` is one of core's error codes, or `error`. `state` is the account's health state, or
`paused`, `busy`, `skipped` (cut off by `max_attempts` or `max_accounts`), `quota_only`,
`paid_usage` or `other_pool`. It holds codes and times, never an upstream's words. A turned-off or
signed-out account appears only when it serves the model at the model's provider. Core logs the same
lists. A request pinned to a quota-only account fails with 404 `account_quota_only`; to an unknown
account, 404 `account_not_found`.

- **Stop or retry.** When no account can take the request for more than 5 minutes, or until a person
  acts, the error has `X-Should-Retry: false` and no `Retry-After`. A shorter wait keeps
  `Retry-After`. With `routing.quota_response_mode: retryable`, a quota out until a known reset keeps
  `Retry-After` (at most 366 days) and `X-Should-Retry: true`.
- **Paused provider.** When the only accounts left wait because their provider was paused
  (`routing.pause_provider_after`), the error is 503 `provider_paused` with `Retry-After` at the next
  try.
- **Quota resets.** When every account is out of quota until a reset the upstream named (and the mode
  is not `retryable`), the error carries `resets_at` (Unix seconds) and `reset_seconds`. A reset is
  told only when no rate limit or cooldown ends at the same time or later. More than 5 minutes away,
  it is the usage-limit reply: 429, `X-Should-Retry: false`, code `model_cooldown`, type
  `usage_limit_reached`, `reset_time` (`2h0m0s`); Anthropic clients get `rate_limit_error` with
  `(reset after 2h0m0s)` in the message. With the window known, Codex clients also get
  `X-Codex-Primary-*` (under a day) or `X-Codex-Secondary-*` headers.
- **Anthropic rate-limit headers.** Anthropic clients (Messages and `count_tokens`) get
  `anthropic-ratelimit-unified-*` headers on that reply: `status` and `overage-status` `rejected`,
  `reset`, and with a known window `representative-claim` (`five_hour` or `seven_day`) with its
  `5h-` or `7d-` `status` and `reset`. A success carries the serving account's own headers, and so
  does a refusal when only one account could take the request. Claude Code shows them when it treats
  pluxy as a Claude gateway (its `ANTHROPIC_AUTH_TOKEN` is a JWT with `aud` `claude-gateway`).
- **Responses WebSocket.** A turn that fails without an `error` message gets a `response.failed`
  event (`status` `failed`, `error` with `code`, `message` and `pluxy`), then the socket closes with
  1011. `code` is `rate_limit_exceeded` or `server_error`, which Codex retries. The usage-limit reply
  and other stopping 429s come as an `error` message with `Retry-After` or `X-Should-Retry` in its
  `headers`.
