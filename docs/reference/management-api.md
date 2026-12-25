# Management API

The HTTP API that controls a running core. The `pluxy` command ([cli.md](cli.md)), the web panel and
the desktop app all use it, and can do nothing it cannot. Coding tools call the
[client API](client-api.md) instead.

The Go types of every request and reply, and a Go client, are in
[`management/`](../../management/README.md).

## Reach the API

| | |
| --- | --- |
| Address | Core's `listen` address with the prefix `/v0/management`, such as `http://127.0.0.1:7589/v0/management/status` |
| Key | `Authorization: Bearer <key>`: the management key, or from this computer core's local key, which core writes to `state/local-management-key` at each start |
| Other computers | Refused with 403 `remote_disabled` before the key is read, unless `management_allow_remote` is `true` |

```bash
curl -H "Authorization: Bearer $MANAGEMENT_KEY" http://127.0.0.1:7589/v0/management/status
```

`pluxy key rotate-management --show-key` makes a new management key and shows it once; core keeps only
its hash ([config.md](config.md#top-level-keys)).

### Where a call comes from

A few calls, and core's local key, work only **from this computer**. A call counts as from this
computer when it arrives from a loopback address or from the address it arrived at, and carries no
header a proxy adds (`Forwarded`, `Via`, any `X-Forwarded-*`, `X-Real-IP`, `CF-Connecting-IP` and the
like). For a proxy listed in `trusted_proxies`, core uses the client address the proxy names.

So a proxy on core's computer that adds no such header makes every caller look local; the
[remote access guide](../user/remote-access.md#behind-a-reverse-proxy) says how to set one up. How core
tells apart the calls Tailscale passes on, and how it counts [wrong keys](../internals/security.md#wrong-keys),
is in [security.md](../internals/security.md). A blocked caller gets 403 `blocked` with `Retry-After`.

## Conventions

- **Bodies.** JSON in and out, UTF-8, read up to 1 MiB (4 MiB for `POST /accounts/import`, 16 MiB
  for `POST /usage/import`, 256 KiB for a stored theme, 512 MiB for `POST /packages/upload`); larger
  is 413. A call that takes no body ignores one.
- **Times** are RFC 3339 in UTC, except `desired.at` and `active.at` in `GET /status`, which carry
  the server's offset. Durations are whole milliseconds in fields ending `_ms`.
- **Unknown fields.** Most calls that change something refuse an unknown field, or anything after the
  JSON object, with 400. Send only the fields a call documents.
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
| `notices` | The active config's notices, and a notice while core runs a version it rolled back to after an update |
| `extensions` | One entry per running generation: `id`, `version`, `generation`, `state` (`starting`, `active`, `idle`, `crashed`, `quarantined`, `draining`, `stopped`), `current`, `pid`, `restarts`, `crashes_in_a_row`, `last_error`, `retry_at`, `active_requests` |
| `rules`, `hooks`, `routers` | Counters per package with rules, hooks, or routing strategies and virtual models, since the package was loaded: calls and their outcomes, `p50_ms` and `p99_ms` (last 512 calls), and `breaker` (`open` or `closed`). The fields are in `management/types.go` |
| `strategy` | When `routing.strategy` names a package's strategy: `name`, `installed`, `default` (the built-in that routes while it is missing) |
| `safe_mode`, `first_run` | Booleans |
| `version`, `commit`, `built` | The build |
| `management_api` | The API version |
| `core_id` | This pluxy's ID among a home and its devices |
| `listen`, `listen_after_restart` | The address core answers on, and the one waiting for a restart |
| `started_at`, `can_restart` | When core last started, and whether `POST /restart` can restart it in place |
| `link_requests` | Devices asking to link, as `GET /devices` lists them in `requests` |

A field with nothing to report is left out.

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

The [install guide](../user/install.md#update-pluxy) says when pluxy can update itself, and
[architecture.md](../internals/architecture.md#self-update) how an update is checked and undone.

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
are ready to serve writes the file and switches. A refused change leaves the file and the running
config as they were. A structured change (keys, settings, chains) keeps the file's key order, and a
`config.yaml`'s comments.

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

`GET /config` replaces each secret with a placeholder such as `pluxy-redacted-4f1c...`, and so does an
account's `settings`. Secret are: everything in a `credential` except `kind`; every value below a key
named like a secret (`api_key`, `client_keys`, `*_token`, `password`, `secret` and the like; under
`settings`, also names such as `auth`, `cookie`, `session` and `signature`); authentication headers;
and URLs with a user name, password or query.

When a document comes back through `PUT /config`, core puts each secret back from the file as it is
now:

- A placeholder goes back at the same key. In a list it goes back in the same item, matched by `id`,
  else `name`, so items can be reordered. Core refuses it anywhere else (422, naming the line).
- **A changed address drops secrets.** When the scheme, host or port of an item's `base_url` or
  `proxy_url` changes, core refuses its placeholders: write the secret itself with the new address.
  [security.md](../internals/security.md#secrets-stay-with-their-address) says why.
- A placeholder is valid only while the file still holds that secret and core has not restarted;
  otherwise the call is 409.

### Settings

A setting's name is its key in `config.json`, in the same unit. `PATCH` takes them nested as in the
file; a setting left out stays, and `null` restores its default (`null` for a group restores every
setting in it). [config.md](config.md) says what each one does, and `GET /settings/schema` gives every
setting's type, range and default, and whether it needs a restart. These do more than set a value:

| Setting | Note |
| --- | --- |
| `listen` | On an address this computer has. When core opened its own listener and the port is free, core moves at once and lists coding tools still set up for the old address in `stale_clients` (409 when the address cannot be opened). Otherwise it waits for the next restart (`listen_after_restart`). `null` is refused |
| `tls.enable`, `tls.cert`, `tls.key` | Enabling needs a loadable certificate and key. Used from the next start (`tls_after_restart`) |
| `proxy_url` | Shown with `redacted` for a login; sending it back as shown keeps the password; `""` removes it. Refused (422) while an account without its own proxy holds a secret and uses a plain `http://` address |
| `models.prices`, `tools.env`, `payload` | Replaced whole; `{}` or `null` removes them |
| `trusted_proxies`, `cors.allowed_origins` | `[]` removes them |
| `extensions.<id>.model_alias`, `extensions.<id>.excluded_models` | `GET` lists only extensions with either set. `[]` removes one list, `null` for an ID removes both |
| `routing.request_retry`, `routing.timeouts` | `GET` shows `null`, or only the fields set, while core's own rules apply |

`GET` also shows `from_this_computer`, `hash`, `listen_after_restart`, `tls_after_restart`,
`can_restart` and `stale_clients` (each `id`, `name`, `config`, `can_connect`,
`connected_by_pluxy`); `PATCH` refuses them.

A name that is not a setting is 400 with the close names (`did you mean routing.max_wait_ms?`), or
with the name that replaced a renamed one.

In a `config.yaml`, each setting is written to its CLIProxyAPI key (`yaml` in the schema). A setting
with no `yaml` key cannot be written there: 409. `routing.max_wait_ms` and
`routing.transient_error_cooldown_ms` must be whole seconds.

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

A quota key reads account quota and nothing else, at [`GET /v0/quota`](client-api.md#quota-for-outside-tools).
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

An agent key reaches pluxy's agent tools at [`POST /mcp`](client-api.md#agent-tools-over-http) and nothing else,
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
settings yet. `{tool}` is a tool ID or alias (`claude`, `oh-my-pi`, `codex-cli`, `grok`,
`hermes-agent`, `gemini`, `kilo-cli`, `kilocode`, or a setup package ID with `/` as `%2F`), in any
case.

| Field | Meaning |
| --- | --- |
| `tool`, `name` | Canonical ID and name |
| `base_url` | Core's own address for a caller on core's machine; otherwise the address the caller used (its `Host` and scheme) |
| `key` | `<client-key>`, or with `key_id` `<client-key:ID (MASKED)>`; never the value |
| `files` | Each `{"path", "content"}`, path from the home folder |
| `note` | What else the files need |
| `model` | The model the files start with; left out when core serves none (the files then hold `<model-id>`) |
| `models`, `model_groups` | Chat models the tool can use, and the same grouped by extension |

Query parameters: `key_id`, a client key ID; and `model`, a chat model core serves (422 otherwise).
For `claude-code`, `model` may also be one of Claude Code's own aliases (`opus`, `sonnet`, `haiku`,
`fable`, `best`, `opusplan`), with or without `[1m]`. For `claude-desktop`, it must be a Claude name.
Without `model`, core [picks one](../internals/coding-tools.md#the-starting-model).

400 for a caller on another machine whose `Host` core cannot use; 404 for an unknown tool or
`key_id`.

### Connect and disconnect a coding tool

`POST /setup/clients/{tool}/connect` points a tool on core's machine at core, with core's address, a
client key made for the tool, and its starting models. Core runs the tool's add-on, which writes the
files and keeps a copy to put back. What it writes for each tool is in
[coding-tools.md](../internals/coding-tools.md).

The optional body is `{"label", "model", "agent_tools"}`:

- `label` names the key (default: the tool's name).
- `model` is the starting model, checked as for paste and refused (422) before anything is written.
  Without it, a tool keeps the models it has while core serves them, else takes the best match.
- `agent_tools` says whether to add [agent tools](#agent-tools). By default a first connect of a tool
  that supports them adds them and a reconnect keeps them as they are. `true` for another tool is 422
  `unsupported`.

A reconnect keeps the client key the last connect made, while it exists. When the add-on is not
installed, core installs it from the bundled packages; disconnect removes it again.

| Status | When |
| --- | --- |
| 404 | The tool has no add-on |
| 409 | The add-on cannot be installed, is turned off, revoked or changed on disk, or cannot run with this core |
| 422 | The add-on refuses a file (`refused`), or no model is served yet ("add an account first"). Nothing is written |
| 503 `unavailable` | The add-on cannot run, or stopped after the call was sent, so whether it wrote is unknown |

**`POST /setup/clients/{tool}/disconnect`** puts back what connect changed: the file as it was when
nobody has changed it since (`restored`), else each changed setting while keeping later changes
(`merged`); a file connect created is removed. The client key goes too, unless another connected tool
uses it or it is the last one. For a tool pluxy only added agent tools to, it removes those and leaves
the rest. 409 when core did not connect the tool, or the add-on kept no copy of the files: core then
stops counting the tool as connected and changes nothing.

The reply to both:

| Member | Meaning |
| --- | --- |
| `client` | The tool as `found.clients` lists it, read again |
| `files` | Each `path` and `change`: `created`, `changed`, `unchanged` (connect); `restored`, `merged`, `removed`, `unchanged` (disconnect) |
| `key` | Connect: the client key the tool sends, `id`, `masked`, `label` |
| `key_made`, `key_removed` | Whether a client key was made or removed |
| `model` | Connect: the starting model |
| `replaced` | Claude Code: each kept model core does not serve and its replacement, as `what` (`opus`, `sonnet`, `haiku`, `fable`, `startup`, `subagent`), `from`, `to` |
| `agent_tools_problem` | Connect: why agent tools could not be added |

**`POST /setup/clients/claude-code/models`** takes `{"settings": {...}}`, the file as the
`pluxy/claude-code` add-on's `preview` reads it, and replies `{"models": {"opus", "sonnet", "haiku",
"fable"}, "startup_model", "subagent_model", "replaced", "preselected"}`: what a connect would write.
It changes nothing. 422 when the add-on's state is `refused`.

### Agent tools

A connect of `claude-code`, `codex`, `opencode`, `pi`, `gemini-cli` or `kilo` also adds
[`pluxy mcp`](cli.md#pluxy-mcp) as the tool's MCP server `pluxy`.

`POST /setup/clients/{tool}/agent-tools` with `{"on": true}` or `{"on": false}` adds or removes it,
leaving the connection as it is, and replies as connect. `on` also works for a tool core did not
connect whose settings point at this core. 400 without `on`; 404 for a tool with no add-on; 409 when
the tool neither was connected by core nor points at it; 422 `unsupported` for other tools or an
add-on too old; 422 `refused` for a file the add-on refuses.

### Test a coding tool

`POST /setup/clients/{tool}/test` sends one small, non-streamed request through core's own client
API as the tool would, with its client key, model and API format. It is a real request: routed,
counted in usage and listed in `GET /requests`. Success shows core accepts the tool's settings; only
a request from the tool itself proves the tool can reach core.

The optional body is `{"key_id", "model"}`. With neither, core reads the tool's saved key, model and
address through its add-on: 422 when the key is unknown, the model unusable, or the saved address is
not core's. The limit is 60 seconds.

Replies 200 `{"result": {...}}` whether the request worked or not:

| Member | Meaning |
| --- | --- |
| `ok` | True for a 2xx answer |
| `tool`, `api`, `model` | The tool, API format (`messages`, `responses`, `gemini` or `chat`) and model asked for |
| `served_model`, `provider`, `account`, `account_name` | What answered, when known |
| `request_id` | The trace ID |
| `key_id`, `key` | The client key's ID and masked form |
| `status`, `latency_ms` | HTTP status and round-trip time |
| `reply` | The answer's text when `ok`, at most 200 characters |
| `error` | The error message otherwise, at most 300 characters |

### Use a sign-in found on this computer

`POST /setup/sign-ins/{from}/use` (`from` is `codex`) moves a tool's sign-in into pluxy, so only one
program renews it. Core reads `~/.codex/auth.json`, adds the account as `POST /codex/import` does
(when pluxy already has it, the newer sign-in wins), and
[connects](#connect-and-disconnect-a-coding-tool) Codex.

Replies 200 `{"account", "connected", "problem"}` once the account is in pluxy; `problem` says which
later step failed. 404 for an unknown `from` or a file that is gone; 409 for one core cannot use, and
`unsupported` for `claude-code` (sign in with `pluxy account add pluxy/claude` instead).

### CLIProxyAPI import and switch

How to use these is in [switching-from-cliproxyapi.md](../user/switching-from-cliproxyapi.md).

**`POST /setup/import`** takes `{"config", "auth_dir", "dry_run"}`. `config` is absolute or starts
with `~`; `auth_dir` defaults to the config's `oauth.auth-dir`. 400 for a path that is not absolute or
cannot be read; 422 for a file core refuses or a credential store inside the auth folder; 409 for a
real import into a core running on a `config.yaml`.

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
that cannot account for an item fails. A key is named by its path (`server.port`, or
`api-keys.codex[0]` for a provider section's entry), an auth file by its path in the folder. `needs`
lists provider packages to install; import installs nothing.

**`POST /setup/switch`** takes the same body, and the config must be inside core's user's home folder.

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
core undoes the switch and replies 200 with `done` false. 409 when CLIProxyAPI runs as a system
service, several programs run the config, another program holds the address, the schemes differ, or
pluxy already took over a setup. Stopping and starting CLIProxyAPI works on Linux only; elsewhere that
step fails with how to stop it.

**`POST /setup/switch/back`** takes `{"dry_run"}` and replies the same way. 409 when pluxy has not
taken over a setup.

### Outside tools

`GET /setup/quota-source` replies `{"url", "tools"}`: the address of
[`GET /v0/quota`](client-api.md#quota-for-outside-tools) (as paste text gives addresses), and the
outside tools core can set up. The only one is T3 Code:
`{"id": "t3code", "name", "installed", "connected", "settings", "key", "problem", "agent_tools"}`.

| Field | Meaning |
| --- | --- |
| `installed` | T3 Code's state folder exists: `$T3CODE_HOME/userdata`, else `~/.t3/userdata` |
| `connected` | Its `settings.json` reads quota from this core |
| `settings` | The file's path from the home folder |
| `key` | The quota key core made for it, while it exists |
| `problem` | Why core could not read the file (T3 Code accepts comments and trailing commas; core does not) or its record |
| `agent_tools` | `on` when T3 Code runs pluxy's agent tools, else `off` |

| Call | What it does |
| --- | --- |
| `POST /setup/quota-source/t3code/connect` | Makes a quota key and writes it with core's address into T3 Code's settings as `usageLimitSources.pluxy`. Optional `{"agent_tools"}`; by default a first connect adds them. `{"tool", "change", "key_made", "agent_tools_problem"}`. 422 when T3 Code is not installed or its file is not plain JSON; 409 when `usageLimitSources.pluxy` is a source pluxy did not set up |
| `POST /setup/quota-source/t3code/disconnect` | Removes pluxy's source, its quota key and its agent tools: `{"tool", "change", "key_removed", "agent_tools_removed"}`. 409 when nothing of pluxy's is there |
| `POST /setup/quota-source/t3code/agent-tools` | `{"on"}`: adds or removes `mcpServers.pluxy`. `{"tool", "change"}`. 409 for an entry pluxy did not add; 422 as for connect |

Any other tool is 404 on these calls.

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

On a device, a package its home has installed shows `home` and refuses enable, disable, remove,
install, update, try, keep and rollback; pin and unpin stay the device's.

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
verified) and `notice`, the text to show. To install exactly what was shown, send the gate's
`version` and its `sha256` as `expect_sha256`; different files are 409 `changed`. `git`, `folder` and
uploaded packages are always unverified.

**Every source goes through the same steps.** Core resolves, fetches, checks the digest the index
pins, unpacks or copies, checks the manifest, stages the files and switches as a config change does.
A failed check installs nothing.

- **Limits.** An index arrives within 30 seconds and is at most 8 MiB. An archive arrives within 10
  minutes with exactly the listed size, at most 512 MiB and 10000 entries. A clone finishes within 5
  minutes, under 1 GiB.
- **Files.** Archives, folders and clones hold only regular files and folders inside the package;
  `.git` is skipped.
- `enable` enables it; installing another version of an enabled package keeps it enabled. A new
  package that fails to start stays installed and disabled, with 422 `refused`.
- Another version replaces the installed one: the new one starts before the old drains, and the old
  stays if the new fails. The old version becomes `previous`.
- Another source for an installed package is 409 unless `replace`. Other files under the same
  version are 422 unless `replace`. The same version with intact files changes nothing.

200 `{"package"}`, with `notice` when a virtual model clashes with another enabled package's. 400 for
a bad `source`; 404 when no registry has it; 409 for another source; 422 for a bad ID or version, no
release for this platform, no `git` program, or a failed check; 502 `fetch_failed`.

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

What each does for a person is in the [extensions guide](../user/extensions.md#updates).

- **Checking** (`POST /packages/updates/check`, or once a day with `packages.update_check`) reads
  every registry and the index of each package installed from a URL or GitHub release, applies
  revocations, and offers the first release the index lists that runs here, is listed before the
  installed version, and is higher by Semantic Versioning. Packages from git, folders or files, and
  pinned packages, are not checked.
- **`previous`** holds the version an install replaced: `version`, `source`, `registry`, `url`,
  `sha256`, `fingerprint`, `tier`, `signer`, `revoked`, `installed_at`.
- **Rollback** switches to `previous` after reading its index for revocations (if the index cannot be
  read, `notice` says so) and checking its files. The package keeps its enabled and pinned state, gets
  `rolled_back` (`{"from", "reason", "at"}`) and has no `previous` afterwards. Core rolls back by itself,
  once, when an enabled package is quarantined within 10 minutes of its install.
- **Pinning** to another `version` installs it first (422 for git, folder or file packages).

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
by each reply that shows quota (`reply`). It keeps the readings of the last 30 days, at most one per
account every 5 minutes, without `raw`. Removing an account removes its readings.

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

A pin sends every request of a session for a model the account serves to that account alone, as
`X-Pluxy-Account` would. When it applies and when it ends is in
[routing.md](../internals/routing.md#session-pins). At most 10000 are kept.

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
`cache_write_1h`, `reasoning`) and `above_tokens` when a long-context price applied. A cost the
upstream reported (OpenRouter's `usage.cost`) wins over every price, with `cost_source` `upstream`; a
price under `models.prices` comes next, then the catalogue. An OpenAI-compatible account has no price
without one of the first two. `cost_missing` is `no_price` or `no_tokens`.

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

Checks every record first: each must be one of a home's own sign-ins, with no ID twice and no ID
another account uses here (lent accounts excepted). Only then does it unlink from the old home and
add the sign-ins as its own. A record this pluxy already holds is skipped, and a move still pending
to the old home is cancelled.

Replies `{"accounts", "moves_cancelled", "unlinked", "home_told"}`. 409 when this pluxy is a home,
an ID is in use, or its own copy of a record's account is off, `reauth_required` or on hold; 400 for
an invalid record, a repeated ID or an empty list. A refused take-over changes nothing. When adding
fails after the unlink, the added sign-ins are removed and the error says the link already ended.

## Network

How other computers reach core. Each method is one way: `local`, the network this computer is on, and
`tailscale`, through the Tailscale on this computer, which core reads and changes with the
`tailscale` command (`serve`, never Funnel).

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

The share lasts until `DELETE`, including while core is stopped and after a reboot. `DELETE` removes
only core's own route, and ends the link connections of devices that came through the share.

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
`tailscale_failed`. `notes` may hold:

- `https_off`: the tailnet has no HTTPS certificates;
- `userspace_networking`: this computer's own connections to tailnet addresses do not go through
  Tailscale, so pluxy sends no plain `http` to them;
- `devices_at_loopback`: core is shared where it cannot tell the devices behind the share apart;
- the code of a failed `tailscale serve status`.

`addresses` are the share's address first, then the MagicDNS name and tailnet IPs when core listens
where the tailnet reaches. `peers` are tailnet machines, online first. `detail` is `{"program",
"version", "tailnet", "magic_dns", "https", "login_url", "self", "serve"}`; `serve` lists what
Tailscale serves, one entry per port and path: `port`, `scheme` (`http`, `https`, `tcp`,
`tls-terminated-tcp`), `host`, `path`, `target`, `funnel` and `foreground`.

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
