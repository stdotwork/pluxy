# Management API

The HTTP API that controls a running core. The [`pluxy` command](cli.md), the web panel and the
desktop app are all clients of it and can do nothing it cannot. Coding tools call the
[client API](client-api.md) instead.

This page has what every call shares and an index of the routes. The fields of each request and
reply are the Go types in [`management/`](../../management/README.md), which core's handlers write
and the package's client reads.

## Reach it

| | |
| --- | --- |
| Address | Core's `listen` address with the prefix `/v0/management`, such as `http://127.0.0.1:7589/v0/management/status` |
| Key | `Authorization: Bearer <key>`, with the management key, or from core's own computer the local key core writes to `state/local-management-key` at each start |
| Other computers | Refused with 403 `remote_disabled` before the key is read, unless `management_allow_remote` is `true` |

```bash
curl -H "Authorization: Bearer $MANAGEMENT_KEY" http://127.0.0.1:7589/v0/management/status
```

`pluxy key rotate-management --show-key` makes a new management key and shows it once.

Core's local key and a few calls work only from core's own computer. A proxy on that computer that
adds no `Forwarded` or `X-Forwarded-*` header makes every caller look local, so set one up as the
[remote access guide](../user/remote-access.md#behind-a-reverse-proxy) says.
[Security](../internals/security.md#who-counts-as-this-computer) has the rule, and how
[wrong keys](../internals/security.md#wrong-keys) block a caller.

## Conventions

- **JSON** in and out, in UTF-8. A body is at most 1 MiB, more only for uploads and imports.
- **Unknown fields.** Most calls that change something refuse a field they do not know, so a typo is
  a 400 and not a silent no-op.
- **`PATCH`** changes only the fields the body names. `null` puts a field back to its default.
- **Times** are RFC 3339 strings, or Unix seconds where the field is a number. Durations are whole
  milliseconds in fields that end in `_ms`.
- **Time ranges** (`since`, `until`) take an RFC 3339 time or a duration back from now, such as
  `24h` or `7d`.
- **Package IDs** are `publisher/name`, two segments in a path.
- **Accounts** have an `id` and a `public_id` (`acc_` and 8 hex digits). Replies to clients name an
  account only by its public ID.
- **Secrets.** No reply holds a credential or a key, except the calls whose purpose is to hand one
  over: making, revealing and rotating keys, and signing the panel in.
- **Managed by your home.** On a [linked device](../user/devices.md), a change to a key, setting,
  account or package your home manages is a 409 that names your home.
- **Compression.** A JSON reply of 1 KiB or more is sent as gzip when `Accept-Encoding` allows it. Its
  `ETag` is the same either way. Streams and log files are never compressed.
- **`X-Pluxy-Client`** may say which program calls (`cli`, `panel` or `app`); config history records
  it.

### Versions

`GET /status` has `management_api`, a number that goes up when a call changes in a way an older
client would misread. Between such changes fields, routes and event types are only added, so ignore
those you do not know. Every reply that passed the key check carries the number in
`X-Pluxy-Management-API` and core's version in `X-Pluxy-Version`.

In safe mode those replies also carry `X-Pluxy-Safe-Mode: true`. Account health and route previews
still describe the configured accounts, but no provider can answer requests. Older cores omit this
header even in safe mode. Check `safe_mode` in `GET /status` to confirm.

`GET /v0/management/` lists every route this core serves. There is no OpenAPI document.

### Work that outlasts the call

These calls answer as soon as the work has started:

| Call | How to follow it |
| --- | --- |
| `POST /accounts`, `POST /accounts/{id}/login` | 202 with a `login`. Read `GET /logins/{id}` until its `state` is no longer `pending` ([Sign-ins](#sign-ins)) |
| `POST /link` with a home's address | 202 `waiting`. The `link.changed` event says when `GET /link` changed |
| `POST /setup/scan` | `GET /setup` has `scanning: true` until the scan is done |
| `POST /update`, `POST /update/rollback` | 202. `GET /update` has the `task` and how it ended |
| `POST /restart`, `POST /stop` | 202. Core first lets running requests finish |

## Errors

Every failure is `{"error": {"code": "...", "message": "..."}}` with a fitting status. `code` is
stable and `message` is for people. An account call that failed at the provider may add members of
the extension's [error](protocol.md#errors), such as `retryable` and `retry_after_ms`.

| Status | Codes | Meaning |
| --- | --- | --- |
| 400 | `invalid_request` | The request does not parse, lacks a member, or has a field or value the call does not take |
| 400 | `invalid_check` | The reference for confirming a remote sign-in is not 16 hexadecimal digits |
| 400 | `file_required` | `POST /vertex/import` got no file. A file the provider refuses has the provider's own code |
| 401 | `unauthorized` | No key, or a wrong one |
| 403 | `remote_disabled` | From another computer while `management_allow_remote` is off |
| 403 | `local_only` | A call only core's own computer may make |
| 403 | `management_key_required` | A call that takes the management key, not a panel sign-in |
| 403 | `remote_session_required` | A remote sign-in is confirmed from a signed-in browser on another device |
| 403 | `local_key_only` | `POST /panel/codes` with a management key instead of core's local key |
| 403 | `blocked` | Too many different wrong keys or sign-in codes from this caller; `Retry-After` says how long |
| 404 | `not_found` | No such route or thing |
| 405 | `method_not_allowed` | The route takes other methods; `Allow` lists them |
| 409 | `conflict` | The thing changed since it was read, or the change is not possible now; `message` says why |
| 409 | `settings_changed` | Another edit changed this account. Fetch the latest settings and review your changes before saving again. |
| 409 | `changed` | An install whose files are no longer those the person agreed to |
| 409 | `busy` | The account is already spending a reset, or pluxy is already updating itself |
| 409 | `restored`, `disabled` | An update the home asked for: this version was rolled back here, or permission to update was withdrawn |
| 409 | `source_build`, `package_manager`, `desktop_app`, `container`, `supervised`, `layout` | This pluxy does not update itself; `message` says what updates it |
| 409 | `release_refused`, `no_build`, `no_previous` | The release's checksums are not signed by pluxy's key, it has nothing for this system, or there is no earlier version to go back to |
| 409 | `in_config` | The account is set in the config file, so it changes only there |
| 409 | `login_running` | A sign-in for the account is already running; `error.login` is its ID |
| 409 | `same_account` | The import is for an account core already has under another ID |
| 409 | `link_closed`, `code_ended` | Your home takes no link requests now, or the join code is used up, expired or revoked |
| 409 | `not_reachable` | No other computer can reach this pluxy, so a join code would be of no use |
| 409 | `logging_off` | Logging to a file is off |
| 412 | `conflict` | `If-Match` names no version the file or thing has now, or `only_if` does not hold |
| 413 | `invalid_request`, `log_too_large` | The body, or a log asked for as JSON, is too large |
| 422 | `invalid_config` | Settings fail their schema, or the config file does not parse |
| 422 | `refused` | Core checked the change and will not apply it; nothing changed |
| 422 | `no_model`, `no_claude_model` | No account serves a model the coding tool can start with; Claude Desktop needs one with a Claude name |
| 422 | `invalid_request` | An account or coding-tool test finds no key or model to use |
| 422 | `unserved` | A fallback chain step, or the model a coding tool starts with, names something nothing can serve |
| 422 | `needs_connect` | A coding tool's saved key, model or address is not one this pluxy made; connecting it again fixes that |
| 422 | `unsupported` | The extension or network method cannot do this |
| 429 | `rate_limit` | Too many commands or package uploads are running |
| 500 | `internal` | Core's own error |
| 502 | `fetch_failed`, `check_failed` | A registry, an archive or pluxy's release site could not be read |
| 502 | `home_unreachable`, `home_refused` | Nothing answered at your home's address, or your home refused |
| 502 | `home_not_running`, `home_blocked`, `home_off`, `home_elsewhere` | Why nothing answered, where core can tell: the computer is there and its port is closed, something such as a firewall keeps it from answering, it does not answer on this network, or its addresses are on networks this computer is not on |
| 502 | `move_pending` | A sign-in was sent to your home, which did not confirm; the move finishes on the next connect |
| 502 | `account_closed`, `auth`, `cancelled`, `extension_crashed`, `extension_protocol`, `extension_timeout`, `extension_unavailable`, `permission`, `quota`, `upstream` | An account call ended with this error from the extension or the provider. `invalid_request`, `not_found`, `rate_limit`, `unavailable` and `unsupported` come this way too |
| 503, 504 | `unavailable`, `extension_unavailable` | Try again: core or the extension that would answer is not ready, or did not answer in time |

`POST` and `DELETE /network/{method}/share` answer with the network method's own problem code, and
`error.fix` says what fixes it.

## Change the config

`PUT /config`, `PATCH /settings` and every call that writes the config file work the same way: core
prepares the new contents, and only when they are ready to serve does it write the file and switch.
A refused change leaves the file and the running config as they were, and requests already running
finish on the config they started with.

**Two writers at once.** The calls that read the config, settings, keys, chains and trusted keys
send an `ETag`. Send it back in `If-Match` on the change: when someone else changed the file
meanwhile, the call is a 412 and writes nothing. Without the header the change goes onto whatever
the file holds. `PUT /config` and `PATCH /settings` also take the hash as `base_hash` in the body,
with 409 in place of 412.

**Secrets stay out of `GET /config`.** Each is replaced by a placeholder, `pluxy-redacted-...`, and
so are the secrets in an account's `settings`. When the document comes back, core puts each secret
back:

- A placeholder is valid only at the key it was read from. List items are matched by `id`, else
  `name`, so they can be reordered.
- When an item's `base_url` or `proxy_url` changes scheme, host or port, core refuses its
  placeholders: write the secrets out again for the new address. `PATCH /accounts/{id}` has the same
  rule. [Security](../internals/security.md#secrets-stay-with-their-address) says why.
- After a restart, or once the file no longer holds the secret, a placeholder is a 409: read the
  config again.

**Settings** are named by their key in `config.json` and nested the same way. For an extension loaded
with `extension.manifest`, read and change its model aliases and exclusions through `extensions.<id>`.
Core uses the rules in `extension` for that ID. `GET /settings/schema`
gives every setting's type, range, default and meaning, and whether it needs a restart, so a client
can build its form from it. [config.md](config.md) describes them for people.

**History.** Core keeps the last versions of the config, and the last changes to accounts' settings
and the appearance. Restoring one is a new change through the same steps. Keys and credentials are
never kept or restored: they stay as they are now.

## Accounts

On a [linked device](../user/devices.md#accounts-you-add-on-a-device), an account of its own has
`only_here`: `false` when it goes to your home by itself, with `not_moved` for why it has not. Set it
with `"only_here"` in `POST /accounts`, an import, `POST /setup/sign-ins/{from}/use` or
`PATCH /accounts/{id}`. The patch is a 409 for an account your home has or may have. To send only the
very sign-in a person chose, add `"only_if": {"sign_in", "home"}`, with the account's `sign_in` and the
home's core ID.

### Protect an account edit

When editing a label, API key, routing rule or provider setting, send the account's
`settings_revision` from `GET /accounts` or `GET /accounts/{id}` alongside the changes in
`PATCH /accounts/{id}`. If the account, its sign-in or its settings have changed, core returns
409 `settings_changed` and writes nothing. A config change during the write can also return
409 `conflict`. Read the account again and review the changes before saving.

Changing a setting back to its previous value still invalidates an earlier revision. Read a new
revision after core restarts. For accounts in the config file, compare `settings_identity` before
carrying a draft over to a newer revision. If the identity changed, start a fresh edit. Core gives
the account a new identity when its credential changes or it sees the account removed and added again.

Quota, health and pause updates leave the settings revision alone. Send tags, pauses and
`only_here` separately. Omitting `settings_revision` makes a settings edit unconditional.
Older cores omit the field and accept only unconditional settings edits.

### Protect a pause or resume

Send the account's `pause_revision` from `GET /accounts` or `GET /accounts/{id}` with `disabled`
and an optional `disabled_until` in `PATCH /accounts/{id}`. Send no other fields in that patch.
To undo a pause, send `disabled: false` with the revision returned by the pause request.
A later read could give you someone else's pause revision.

If the account or its pause changed, core returns 409 `conflict` and leaves the account alone.
Resuming and pausing again invalidates the original revision even at the same deadline.
Repeating an unchanged pause or editing priority leaves the revision intact. Read a new
revision after core restarts. Older cores omit `pause_revision`. Without it, a pause or
resume is unconditional.

### Account tags

`GET /accounts` and `GET /accounts/{id}` include `tags`, an array of strings, on tagged accounts.
`GET /accounts?tag=Work` matches the exact, case-sensitive name and combines with `extension`,
`kind` and `health`.

Send `{"add_tag":"Work"}` or `{"remove_tag":"Work"}` alone in `PATCH /accounts/{id}`.
Each operation leaves other tags in place and can be repeated. A tag takes one line of up to
32 characters after trimming spaces. Tags stay local to this core and have no effect on routing,
sharing or access.

### Who may use an account

`only_for` and `not_for` in `PATCH /accounts/{id}` each take a list of tool IDs (`codex`) and client key
IDs, or `null`. An account has one or the other, so a patch that changes one for the other sends `null`
for the first. An empty list, or a name that is neither a connectable tool nor a client key, is a 400.
`gone_keys` lists the names in an account's `not_for` that are no tool or client key of this pluxy, such as
a key you removed, or any key ID in a config that came from another computer. They keep nobody out, so
`GET /glance` has a notice for the account until its `not_for` no longer names them.

### Limits on a client key

`POST /client-keys` and `PATCH /client-keys/{id}` take `ends_at`, an RFC 3339 time, and `accounts`, a list
of account IDs. `null` takes either off. A new key's end cannot be in the past; to end a key now, patch
`ends_at` to the present time. The key stays listed with `ended: true` and can be given a new end.
**End access** sets `ends_at` to `1970-01-01T00:00:00Z` to stop the key even on a computer whose clock
is behind. For that value, use the optional `ended_at` in the key view for display. If it is absent,
the end time is unknown. `tools` on a key names the connected tools that send it.

### Account health

`health` on an account says whether it can serve. The same words are the `state` in a
[client's error](client-api.md#reply-headers-and-errors) and in the `account.changed` event.

| `state` | Meaning | Comes back |
| --- | --- | --- |
| `ok` | Serving | |
| `cooling` | A short block after a rate limit or a failing endpoint | At `until`, or when a request succeeds |
| `exhausted` | A usage window is used up, or only paid usage is left and `spend_paid_usage` is off | At the reset, or when a quota reading finds room |
| `needs_login` | The provider refuses the sign-in or key | After a new sign-in or key, or when a retry at `next_check` works |
| `banned` | The provider closed, suspended or refused the account | When a check at `next_check` works, or a person turns it on again |
| `disabled` | Turned off by a person | When turned on, or at `disabled_until` if it was turned off until a time |
| `waiting_for_home` | A lent account whose token ended before your home sent a new one | When your home sends one |
| `no_provider` | Its extension is not installed, is off or did not start | When the extension runs |
| `broken` | Its credential file cannot be read | When the file is fixed and core restarts |

An `ok` account has `why` and `until` too, and still serves, when its provider does not have one model,
when one model's own limit is used up, or when a request to it timed out and other accounts go first.

`why` is for people, and `action` is the one thing that fixes it: `sign_in`, `new_key`,
`edit_config`, `check_provider`, `wait`, `turn_on`, `check_home`, `install_extension`,
`enable_extension`, `check_extension` or `allow_paid_usage`. `wait` on `no_provider` means core is
installing the extension by itself. `source` is `unverified` when the
provider gave a reset time too far away to believe; core then looks again sooner.

### Sign-ins

`GET /login-methods` lists each provider's methods and the inputs they take. `POST /accounts` starts
one, and `prompt` in the `login` it returns says what the person does next: open an address, enter a
code, or fill in fields. Send what they enter to `POST /logins/{id}/input`, and read
`GET /logins/{id}` until `state` is `done`, `failed` or `cancelled`.

- When `from_this_computer` is false, the browser's redirect to core's computer will not arrive: ask
  the person to paste the address their browser ended on.
- A sign-in for an account core already has ends `failed` with `same_account` and names it in
  `same_as`. `POST /logins/{id}/update-account` puts the new sign-in on that account.
- Signing in again (`POST /accounts/{id}/login`) must reach the same upstream account, or it ends
  `failed` with `different_account` and the old credential stays.

### Spend limits

`GET /spending` returns `revision` and `limits`. Each rule has a target (`by` is `key` or
`account`, with its `id`), `period` (`day` or `month`), `usd` and `action` (`warn` or `stop`).
`spent` is the recorded cost so far, `reserved` is the sum of pending estimates (omitted at
zero), and `reset` is the next UTC boundary.

`PUT /spending` takes the current `revision` and a replacement list of rules without `spent`,
`reserved` or `reset`. A stale revision gets 409. Send an empty list to clear the limits.

### Alerts

`GET /alerts` returns `revision`, `connected`, the last delivery `failure` and `rules`. The address
is never returned. `PUT /alerts` takes the current `revision`, replacement `rules` and optionally
`url`. Omit the address to keep it or send an empty string to disconnect. A stale revision gets
409. `POST /alerts/test` sends a test to the supplied `url` or the saved address.

In `rules`, `low` is a percentage left, `spend` is US dollars per hour and `requests` counts
requests per key in five minutes. Zero turns each off. `login`, `back` and `outage` are switches.
`offline` lists device IDs. `GET /glance` includes active alert messages in `alerts`.

### Quota and resets

In `GET /accounts`, the optional `quota.estimated_depletion` maps limit IDs to Unix seconds.
A time before the limit’s `resets_at` means it may run out early. A later time means it should
last until reset at the recent pace. Missing entries mean there is no reliable estimate.

`GET /accounts/{id}/quota` asks the provider each time. `max_age=120s` takes the reading core holds
when it is no older than that; use it for anything that polls.

In `GET /accounts`, the optional `quota.fresh_for_ms` gives the milliseconds left before that
reading reaches the two-minute age limit or a quota window resets and settles. Subtract the time
since you requested the list. If the field is missing or no time remains, use
`GET /accounts/{id}/quota?max_age=120s` to check the account.

`POST /accounts/{id}/resets/use` spends a banked reset and cannot be undone. Send a `request_id` of
your own: it is the provider's idempotency key. A 502 means nobody knows whether the reset was
spent, and the same `request_id` can be sent again safely.

## Unverified packages

An install of an [unverified](packages.md#trust-tiers) package without consent is a 409 `unverified`
that installs nothing and has a `gate` beside `error`: what the package is, what it asks for, and
its `sha256`. Show the person the gate, then send the same call with `"allow_unverified": true`, the
gate's `version`, and its `sha256` as `expect_sha256`, so exactly what they saw is installed. This
holds for `POST /packages`, `POST /packages/upload`, an update and a pin. `POST /setup/apply`
installs several packages in one call, so it takes the consent for each in `consents` and answers
`unverified` for each.

## Events

`GET /events` is a stream of
[server-sent events](https://html.spec.whatwg.org/multipage/server-sent-events.html) that says what
changed, so a client need not poll. `types` (comma-separated) and `package` narrow it.

```
id: 7
event: package.changed
data: {"id":7,"type":"package.changed","at":"2026-12-01T10:00:02.5Z","data":{"id":"acme/sunset","version":"1.0.0","old_state":"not_installed","state":"active"}}

```

- The first event is `ready`: read the state you show after it, and no change is missed.
- Core drops events for a reader that falls behind, and `lost` in the next one counts them. On
  `lost`, and after reconnecting, read the state again.
- Reconnect with a growing pause. The stream ends when core stops or the management key is replaced, and
  for another computer also when `management_allow_remote` is turned off.

| `type` | Sent when |
| --- | --- |
| `package.changed` | A package's state, version or error changed |
| `package.log` | A package on trial wrote a log line |
| `request.started`, `request.finished` | A client request was accepted, or ended with its usage record |
| `account.changed` | An account was added or removed, or its health, label, turned-off state or `quota_only` setting changed. `turned_back_on` is `true` when core turned it on at its `disabled_until` |
| `outage.changed` | A provider started failing, a model started or stopped standing in for it, or the outage is over (`over`), with `answered` when the provider replied again |
| `quota.updated` | Core read an account's quota, or a reply showed it |
| `config.changed` | A new config revision changed the listed `sections` |
| `core.started` | Core started or reloaded |
| `notification` | A package raised a notification |
| `ext.<package>.<event>` | A package sent [an event of its own](protocol.md#host-calls) |
| `pieces.changed` | The pieces in the listed `slots` changed |
| `client.changed` | A coding tool was connected or disconnected, its agent tools changed, an update of its settings was made or offered, or an edit of its settings file changed whether it uses pluxy |
| `device.asked`, `devices.changed` | A device asked to link or the home's `GET /devices` reply changed. When the home saves usage from a device, it sends `devices.changed` with `usage: true`. One event can cover several requests. |
| `computers.running` | The requests running on this core, or on one of its devices, changed. Holds them whole |
| `link.changed` | On a device: what `GET /link` shows changed |

The data of each is a type in `management/events.go`. For the `.changed` types, read the thing again
rather than patching what you hold.

## Routes

All paths are under `/v0/management`. The files that serve them are in `internal/core` unless a path
says otherwise.

### Core

Served by `internal/manage/manage.go`, `managestop.go`, `manageglance.go` and `selfupdate.go`.

| Route | What it does |
| --- | --- |
| `GET /status` | Core's live state: config revisions, extensions, versions, link requests, and whether it starts with the computer (`starts_with_computer`, left out when core cannot tell; `service_command` turns it on, and `can_start_with_computer` says `PUT /start-with-computer` can). `trouble` lists what keeps core from working well now, such as a full disk; `notices` has those and what the config file needs. `memory_bytes`, on core and on each running extension, is the memory its process holds |
| `GET /glance` | What needs the person, and what is left of each provider's quota |
| `PUT /start-with-computer` | `{"on":true}` or `{"on":false}`: whether pluxy's background service starts with the computer. It starts and stops nothing now. 422 `refused` says why it could not |
| `POST /reload`, `/restart`, `/stop` | Reload the config, restart in place, stop. `/stop` only from core's computer |
| `GET /events`, `GET /notifications` | The [event stream](#events), and the last notifications packages raised |
| `GET /update`, `POST /update/check`, `POST /update`, `POST /update/rollback` | [Update pluxy](../user/install.md#update-pluxy) itself |

In `GET /glance`, each pool’s `accounts` counts accounts with a reading for any limit. Each
limit’s `reporting_accounts` counts those with a reading for that limit. Their percentages count
equally in `left_percent`. The first upcoming reset that restores any quota gives `resets_at`.
When an account reports only model-specific limits, pluxy uses the group with the least quota left
for each window. `model_group_accounts` counts those accounts for that limit and is omitted when
zero. Older cores omit both counts, so the number of contributors and their model groups are unknown.

### Config and keys

Served by `manageconfig.go`, `confighistory.go`, `managelistedkeys.go` and `trust.go`, and by
`internal/server/manage.go` for the panel's sign-in.

| Route | What it does |
| --- | --- |
| `GET`, `PUT /config`; `POST /config/validate` | The whole config file; check one without writing it |
| `GET /config/history`, `/config/history/{id}`; `POST /config/history/{id}/restore` | Earlier versions |
| `GET`, `PATCH /settings`; `GET /settings/schema` | Single settings |
| `GET`, `POST /client-keys`; `PATCH`, `DELETE /client-keys/{id}`; `POST /client-keys/{id}/reveal` | Client keys, with `ends_at` and `accounts` ([below](#limits-on-a-client-key)). `/quota-keys` and `/agent-keys` work the same way, without those two. Only `POST /agent-keys` accepts `allow_pause: true` to let the key pause accounts. The key view omits it when false |
| `POST /management-key/rotate/stage`, then `…/commit` | A new management key. The old one works until the commit, so a lost reply locks nobody out; `POST /management-key/rotate` does both at once |
| `POST /panel/sessions` | With the management key and `{"remember":false}`, issue a browser session and return its bearer token in `key` |
| `GET /panel/sessions` | Active [browser sessions](../internals/security.md#browser-sessions) and recent failed sign-ins |
| `POST /panel/sessions/current/confirm` | From a remote browser session, record the QR link’s 16-digit hexadecimal `check` string on that session. The reference grants no access |
| `DELETE /panel/sessions/{id}` | Revoke a session by ID, or use `current` for this session |
| `POST /panel/codes`, `/panel/sign-in` | [Open the panel signed in](../internals/security.md#opening-the-panel-signed-in) |
| `GET`, `POST /trusted-keys`; `DELETE /trusted-keys/{name}` | Keys trusted to vouch for packages |

### Accounts and sign-ins

Served by `internal/server/manage.go`, `manageaccounts.go` and `move.go`.

| Route | What it does |
| --- | --- |
| `GET`, `POST /accounts`; `GET`, `PATCH`, `DELETE /accounts/{id}` | List, add, change and remove |
| `GET /login-methods`; `POST /accounts/{id}/login`; `GET`, `DELETE /logins/{id}`; `POST /logins/{id}/input`, `…/update-account` | [Sign-ins](#sign-ins) |
| `POST /accounts/{id}/refresh`, `…/test`, `…/cooldown/reset` | Renew the credential, send one small request, let it serve again now |
| `GET /accounts/{id}/quota`, `…/quota/history`; `POST /accounts/{id}/resets/use` | [Quota and resets](#quota-and-resets) |
| `GET /accounts/{id}/models` | The account's models, with the names clients use |
| `POST /accounts/import`, `/codex/import`, `/vertex/import` | Add an account from a CLIProxyAPI, Codex or Google service account file |
| `POST /accounts/{id}/move-to-home` | Move a device's own sign-in to its home |

### Models, routing and usage

Served by `manageroute.go`, `managechains.go`, `manageusage.go`, `managelogs.go`,
`managerequests.go` and `internal/manage/manage.go`.

| Route | What it does |
| --- | --- |
| `GET /models`, `POST /models/refresh` | The models clients can ask for |
| `GET /route?model=<name>` | The accounts a request would try now, in order, and why each other one is left out. `key=<tool or key ID>` answers for that tool or client key, and `key` in the reply says which it was and whether it ended. Without it no account is left out for [who may use it](../user/accounts.md#who-may-use-an-account). Sends nothing |
| `GET /routing/strategies` | Built-in and package strategies |
| `GET /chains`; `PUT`, `DELETE /chains/{name}` | Fallback chains |
| `GET /outages`; `PUT`, `DELETE /outages/{publisher}/{name}/stand-in` | The providers pluxy holds back because they failed several requests in a row, for a reason other than a limit or a sign-in: since when, how many requests failed, whether other providers answered since, and models that can stand in, with `costs_per_use` on those whose accounts are API keys of a paid service. `PUT` with a `model` sends the provider's requests to it until the provider recovers, and only to the kind of account that serves that model now; `DELETE` ends that sooner. A stand-in is not kept over a restart |
| `GET /session-pins`; `PUT`, `DELETE /session-pins/{session}` | Session pins |
| `GET /requests`, `POST /requests/{trace}/cancel` | Requests being served now. `progress_at` is when the current attempt last uploaded something or heard from the upstream, to within 10 seconds, and `replying` says whether its reply has started. `state` is `uploading`, `waiting` or `replying`; while uploading, `upload` has the bytes `sent` and the `size`. `upload_link` is there while the upload link is full, with the `requests` that wait on it, its `bytes_per_second` and a `notice` to show |
| `GET /usage`, `/usage/events`, `/usage/export`; `POST /usage/import` | Totals, single requests, and moving usage between cores |
| `GET /usage?groups=false` | Keep totals and the time series, returning empty arrays for models, providers, accounts, keys and devices. Omit `by` and `split` with this option. Older cores ignore `groups` and return the full breakdowns |
| `GET /usage?split=<dimension>&flows=true` | The totals with two details for charts. `split` (`model`, `account`, `key`, `provider` or `device`) adds the series of each of the 24 busiest names, leaving out buckets without requests. `flows` adds the requests of every device, key and provider that worked together; no `device` means this pluxy, no `key` an extension |
| `GET /usage?zone=<IANA name>&clock=true` | `zone` (such as `Europe/Berlin`) makes the days of `bucket=24h` with `since` or `until` start at that place's midnight. `clock` adds requests, failures, tokens and costs by day of the week (0 is Sunday) and hour, leaving out hours without requests. With `clock_basis` set to `utc_hour` in the reply, core groups each whole UTC hour by its start time in `zone` or UTC. `oldest` is the first request the read counted, `kept_since` the first day core has any record of |
| `GET /usage?day_basis=local&bucket=24h&zone=Asia/Kolkata&since=7d` | Group `series` and `split` by the local date of each request. Include `since`, omit `buckets` and request up to 1,440 local dates. The range includes `since` and excludes `until`. Either can fall within a day. Omit `until` to include the latest requests. The reply sets `day_basis` to `local`, or to `approximate` if a matching hour crosses a date or range boundary and only the hourly total remains. Core counts that hour once, on the date of its start or the first date in range. Without `day_basis`, older clients keep the whole-hour grouping. The clock still uses `utc_hour` |
| `GET /usage/events?weekday=5&hour=0&hour_basis=utc_hour&zone=Australia/Lord_Howe` | To open a clock cell, pass its `weekday` and `hour`, the same zone and filters, and the reply's `clock_basis` as `hour_basis`. This matches the start of each request's UTC hour in that zone. Omit `hour_basis` to match the request's own local time |
| `GET /usage/events?trace=<id>&before=0` | Find requests with this full trace ID in retained history. A Responses WebSocket can have several turns with the same ID. The reply includes `trace` even when no request matches. Check that it equals the ID you sent, since older cores ignore this filter. Other filters still apply. With `trace`, omitting both cursors means `before=0`. Use `after` to search only the events in memory, oldest first. |
| `GET /usage/events?before=<seq>` | Single requests, newest first, from memory and then from the day files, back to `usage.keep_days`. `before=0` starts at the newest; `next` is the `before` of the next page while `more` is true. Requests brought in by an import are counted in `/usage` and left out here. `weekday` (0 is Sunday) and `hour`, in `zone` or UTC, keep the requests of that hour of the week. `min_wait_ms` keeps the requests that waited at least that long for their first word, or for the whole reply when core does not know when that came. An attempt in `tried` has `start_ms`, how long after the request arrived it began, and `took_ms` |
| `GET`, `DELETE /logs`; `GET /request-error-logs`, `/request-error-logs/{name}`, `/request-log-by-id/{id}` | Core's log, and the logs of requests that [failed at an account](../user/usage.md#find-a-request) |

In `GET /usage`, `unpriced_requests` counts requests with `cost_missing: "no_price"`.
`unpriced_subscription_requests` counts the subset covered by a subscription, excluding
requests marked `paid_extra`. A known cost of zero contributes to neither count.
Buckets in `series` and `split[].series` and hours in `clock` omit each count when it is zero.
Older cores omit both counts from buckets and hours even when the totals include them.

In a usage event, `chain_step` counts from 1. The optional `chain_model` names the model on
that step when it differs from the requested name. `upstream_model` is the name selected for
the provider and `served_model` is the name the provider reported, when available.

On a failed request, `pinned_account` gives the public ID of the account the pin restricted
routing to. If the account was already out of quota, the event can have `pinned_account`
with no `account` or `tried` because pluxy sent nothing upstream.

For a recorded `cost_usd`, `cost_source: "upstream"` means the provider reported the amount.
When pluxy calculated it, a local record includes `price` and a linked device sends
`cost_estimated: true` without the rates. Older records can omit all three fields. In that
case the source is unknown.

For a successful native Chat Completions reply, `reply_note` can be `empty` or `reasoning_only`.
An absent note makes no claim about the contents of the reply.

### Packages

Served by `internal/manage/manage.go`, `updates.go`, `ui.go`, `managepieces.go`, `managethemes.go`
and `appearance.go`.

| Route | What it does |
| --- | --- |
| `GET /packages`, `/registries` | What is installed, and what the registries offer |
| `POST /packages`, `/packages/upload` | Install from a registry, URL, GitHub release, git repository or folder, or a file in the body. Folders and git repositories only from core's computer |
| `POST /packages/{id}/enable`, `…/disable`, `…/keep`, `…/update`, `…/rollback`, `…/pin`, `…/unpin`; `DELETE /packages/{id}` | Manage one package |
| `GET /packages/updates`, `POST /packages/updates/check` | Updates offered |
| `GET`, `PATCH /extensions/{id}/config` | A package's settings |
| `GET /extensions/commands`, `POST /extensions/commands/run` | [Commands](protocol.md#commands). With `"stream": true` the reply is one JSON object a line; one that ends without `exit` or `error` was cut off |
| `GET /ui`, `/pieces?slot=<slot>`, `/extensions/{id}/pieces/{piece}` | Extension pages and [UI pieces](packages.md#ui-pieces) |
| `GET /themes`; `GET`, `PUT`, `DELETE /themes/{publisher}/{name}`; `GET /themes/{publisher}/{name}/{theme}`; `PUT /theme` | Themes: stored ones, a package's (read only), and which is in use |
| `GET`, `PATCH /appearance` | The look every panel and app window of this core follows |

### Setup

Served by the files named `setup*.go`. How a tool's files are changed is in
[coding-tools.md](../internals/coding-tools.md).

| Route | What it does |
| --- | --- |
| `GET /setup`, `POST /setup/scan`, `/setup/apply`, `/setup/skip`, `/setup/done` | What core found on its computer, and first-run setup, which linking to a home also ends |
| `POST /setup/clients/{tool}/connect`, `…/disconnect`, `…/agent-tools`, `…/test`, `…/models`; `GET /setup/clients/{tool}/paste`, `GET /setup/clients/codex/models` | Point a coding tool at core and back, or get the text to paste. `agent_tools_problem` in the reply says why the agent tools could not be added or taken out when the rest was done. Codex's models are those core connects Codex with, each with the entry the ChatGPT account gives it. In `found.clients` of `GET /setup`, a connected tool has the `key_id` it uses and the `model` it starts with. `settings_left` marks a tool that still holds settings from a connect that stopped partway: it reads `not-configured`, and disconnecting takes them out |
| `GET /setup/clients/{tool}/update`; `POST …/update`, `…/update/keep`, `…/update/undo`, `…/update/seen` | What a newer pluxy would change in a connected tool's settings (`offered`, with a `plan`), or changed (`applied`). `summary` says it in plain lines, `changes` lists each setting. `…/seen` marks an update pluxy made by itself as shown to the person (`seen`). `POST` takes that `plan` and answers 409 when the settings changed since. A tool in `GET /setup` carries the same `update` |
| `POST /setup/sign-ins/{from}/use` | Move a sign-in found on this computer into pluxy |
| `GET /setup/quota-source`; `POST /setup/quota-source/{tool}/connect`, `…/disconnect`, `…/agent-tools` | Outside tools that show quota |
| `POST /setup/import`, `/setup/switch`, `/setup/switch/back` | Bring over a CLIProxyAPI setup. With `"dry_run": true` they only report |

### Devices and network

Served by `link.go`, `move.go` and `network.go`. How the link works is in
[home-link.md](../internals/home-link.md).

| Route | What it does |
| --- | --- |
| `GET /devices`; `PATCH`, `DELETE /devices/{id}`; `POST`, `DELETE /devices/linking`; `POST /devices/codes`; `DELETE /devices/codes/{id}`; `POST /devices/requests/{id}/approve`, `…/decline` | On a home: its devices, join codes and link requests. `name` in a patch renames the device, `limited_to` in a patch or an approval lists the only [accounts the device gets](../user/devices.md#choose-what-a-device-gets); `null` is all. Each pending request reports the `limited_to` that applies if you approve without a choice. An empty list means no accounts. If a request omits the field, update the home before choosing accounts. On a join code, `limited_to` applies to each computer that joins. Omitting it preserves the choice for a returning computer |
| `PATCH /devices/{id}` with `limited_to` | An individual edit removes the device from its group and keeps its tool key choices. To protect a newer edit, send the device's `access_revision` from `GET /devices` alongside `limited_to`. If the device linked again or its name, group, accounts or tool key choices differ, the home returns 409 `conflict` and changes nothing. Reload the device and review its access before saving again. Omitting the revision makes the edit unconditional. Older homes omit `access_revision` and accept only unconditional edits |
| `POST /devices/requests/{id}/approve` with a group | While requests wait, `GET /devices` lists available groups in `approval_groups`. Show the group's `name`, `limited_to` (account IDs) and `client_key_ids` (tool key IDs). For each list, `null` includes all current and future additions, and `[]` allows none. Send `{"group_revision":"…"}` with that group's `revision` alone. The device joins the group with both choices before its first sync. A changed membership, changed choice or missing group returns 409 and leaves the request pending. Fetch and review the choices again. If the home omits `approval_groups`, offer individual approval only |
| `PUT /devices/group` | Replace a group's membership and account choices together. Send `name`, `devices` (device IDs) and `limited_to` (account IDs or null for all). Send `client_key_ids` (an array of client key IDs, empty for none) or `all_client_keys: true` to choose the home client keys the group accepts. Omitting both keeps the group's choice, initially all. An empty device list dissolves the group. Removed members keep their choices. Returns `changed` with each affected device and any keys that may still work |
| `PUT /devices/group` with revisions | Send `group_revision` from the entry for this name in `group_revisions` in `GET /devices`. Send an empty string to create a group only if the name is free. If the same reply sets `group_access_revisions` to `true`, also send `access_revisions`, an object mapping every ID in `devices` to its `access_revision` from that reply. This protects individual choices on computers joining the group. If the group changed or a selected device changed access, linked again, was renamed or disappeared, the home returns 409 `conflict` and changes nothing. Reload and review the choices before saving again. Homes without `group_access_revisions` cannot check individual revisions on group saves. Homes without `group_revisions` accept only unconditional edits |
| `POST /devices/{id}/update` | Ask an online device to install the latest signed pluxy release. 202 means sent. Follow `update.state` and `version` in `GET /devices`. 409 if offline, unsupported, busy or not allowed |
| `PUT /link/updates` | On a device, set `{"home_id":"…","allow":true}` for the current home. Defaults to false. Returns the link including `update.allowed` and `update.state` |
| `POST /devices/{id}/providers` | On a home: ask a connected device to install the providers it lacks now. 202 with the device; `providers` in `GET /devices` says how it gets on |
| `GET /devices/traffic` | What this core and each device sent in the last 24 hours, by tool, account and provider, hour by hour, and the requests running on each now |
| `GET`, `POST`, `DELETE /link`; `DELETE /link/requests/{match}`; `GET /link/homes` | On a device: its link, one waiting link request by its match phrase, and homes the network shows |
| `POST /link/reconnect/{revision}` | Ask a linked computer to retry its saved home. Offer this only when `GET /link` reports `offline` and supplies `reconnect_revision`. Send that revision in the path, with no body. 202 accepts the request and may combine it with a recent or ongoing try. Follow `link.changed` and read `GET /link` for the actual connection state. A replaced, removed or reconnected link returns 409 `conflict` |
| `POST /link/switch/{revision}` | Replace a disconnected home using a join code. Require `switch_with_code: true` and `switch_revision` from `GET /link`. After the user confirms, send the revision in the path and `{"address":"pxj_..."}` in the body. An optional `name` sets the computer name. Returns 200 with the new link. A reconnect or changed link returns 409. A rejected code or an unreachable destination leaves the old link intact. Read `GET /link` after an uncertain result. |
| `DELETE /link/switch/{revision}` | Older clients use this to unlink a disconnected home before trying a code. If the code fails, the computer is left unlinked. Keep the existing link and recommend updating the local core if it lacks `switch_with_code`. Never fall back to a DELETE request after a failed switch. |
| `POST /link/providers` | On a device: install the providers its home's accounts need and it lacks. `providers` in the answer and in `GET /link` lists them with their state; one in state `needs_ok` carries a `gate` with what to show a person, and installs once `allow` in the body, `[{"id", "sha256"}]`, repeats the `gate`'s checksum. 202; 409 when that is not the package it last showed |
| `GET /link/computers` | On a device: its home and your home's other devices, with the last 24 hours' requests by tool and provider and the requests running now, but no account, key or model. `why` is `away` (the last list), `limited` (your home gives this device only chosen accounts, and says nothing) or `older_home` |
| `POST /home/move` | On your home: `{"join": "pxj_...", "check": false}` moves your home to the core that made the join code. This core links to it first, then hands over its sign-ins and lets go of its devices, so a move that fails changes nothing. `check` only looks: `sign_ins_travel` is false when the two reach each other only without encryption |
| `POST /home/take-over` | Restore your old home's sign-ins. If a single record fails validation, the 400 response includes its zero-based `backup_index` in `accounts` alongside `error`. `home_told` means the old home acknowledged the pause. `renewal_pause` here and in `GET /devices` explains when sign-ins are waiting for confirmation |
| `POST /home/keep` | Confirm this is the only home that should renew the paused sign-ins. Returns 409 when there is no paused home to keep |
| `GET /network`; `POST`, `DELETE /network/{method}/share` | How other computers reach core, and sharing it over Tailscale |

On a home, `GET /devices` includes each device's last `status` report, if available. The home
records when it received the report in `status.reported_at`.

- In `status.accounts`, `id` identifies the account on the device. For an account with
  `source: "home"`, use `home_account_id` to match the account on the home when the IDs differ.
  Otherwise use `id`. Older versions omit `home_account_id` even when the IDs differ.
- Each account’s `quota_only` records whether the device used it only to show quota when it
  sent the report. A change at home can take time to reach the device. Older versions omit
  this field. In that case, `state: "ok"` confirms only the account’s health.
- `status.current` is true if the report arrived on the current connection and false if the
  device is offline or has reconnected without reporting yet. Older homes omit this field.
  Connection and report times can match even when a report came from a previous connection.
- On the current connection, `status.routing_current` says whether the device's routing report
  covers the latest settings the home shared with it. When false, wait for a new report.
  When true, check `status.routing_state` for the result. Only `applied` confirms that the
  device applied the latest routing. This does not confirm that a provider is installed.
- `status.routing_state` uses the `routing_sync.state` values below. Treat a missing result as
  unknown. If either computer is too old to report `routing_current`, the field is absent.
  In that case even an `applied` report can refer to an earlier change.

On a linked device, `GET /link` reports two optional fields independently of `connection`.
Treat a missing field as unknown, including on older cores.

- `usage_pending` counts usage records held on this device awaiting home confirmation, including
  records in flight. Zero means none are pending here. Confirmation does not guarantee a complete
  history at home.
- `routing_sync.state` is `unknown`, `applying`, `applied`, `rejected`, `incompatible` (unsupported
  format) or `failed` (could not apply). The optional `routing_sync.last_applied_at` records the
  last time this device successfully applied home routing on this link since startup. It excludes
  settings restored from disk and can remain present after a later failure. After a restart,
  `applied` without a timestamp means the device confirmed that its active routing matched the
  settings it received from home.
