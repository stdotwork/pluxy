# Configuration reference

Core reads one config file. This page lists where it is, every key, every `PLUXY_` environment
variable, what a reload applies, and how a CLIProxyAPI `config.yaml` is read.

Keys ending in `_ms` are milliseconds. A key with no default is unset. `a.b` is key `b` of object
`a`. Most keys you would change while pluxy runs are also settings of the same name:
`pluxy settings list` shows each with its value and default, and `pluxy settings set` changes it
(`pluxy settings list` says which need a restart).

## Where the config is

### pluxy's home

pluxy's home is the folder that holds `config.json` and the [folders](#folders-beside-the-config)
core makes beside it. `pluxy help` prints it.

| System | Folder |
| --- | --- |
| Linux and other Unix systems | `$XDG_DATA_HOME/pluxy`, or `~/.local/share/pluxy` when `XDG_DATA_HOME` is unset or not absolute |
| macOS | `~/Library/Application Support/pluxy` |
| Windows | `%LOCALAPPDATA%\pluxy` |

`PLUXY_HOME` names another folder; it must be an absolute path.

### Which config is used

- `pluxy serve` and the `pluxy` commands use `config.json` in pluxy's home unless `-config` (or
  `--config`) names another file. A core started with `-config` keeps its folders beside that file.
- A `config.json` in the current folder is read only when `-config config.json` names it. When one is
  there and looks like a pluxy config, `pluxy serve` logs that it was not used.
- How the client commands find core's address and key is in
  [cli.md](cli.md#how-a-command-finds-core).
- The desktop app runs its own core with `core/config.json` in its data folder (on Linux,
  `~/.local/share/dev.pluxy.desktop/core/config.json`). When pluxy's home has no config, client
  commands use the app's core and say so. A plain `pluxy serve` with only the app's config present
  exits 1 and says how to serve it or make a separate one.

### A first config

`pluxy serve` with no file at its path, and `pluxy init`, write this file as JSON, mode 0600:

```json
{
  "listen": "127.0.0.1:7589",
  "client_keys": ["<a new random key>"],
  "management_key": "<a bcrypt hash of a new random key>"
}
```

The management key itself is written nowhere: it is shown once on a terminal, and otherwise
`pluxy key rotate-management --show-key` makes a new one. The `pluxy` commands on this computer need
no key while core runs.

The port is 7589, or the next free one up to 64 tries later. `-port 0` picks a free port from 20000
to 32767, outside the range the system uses for outgoing connections. `pluxy serve -port <n>` or
`-listen <address>` writes the first config with that port or address, and so do
[`PLUXY_INIT_PORT` and `PLUXY_INIT_LISTEN`](#environment-variables). A first config is never YAML.

The folder the file goes into is made with mode 0700 when it is missing. An existing folder is
refused, writing nothing, when it is a link, owned by another user, or writable by others or by a
group that is not yours. On Windows, a folder others can open gets a private access list instead.

### Folders beside the config

| Folder | Mode | What it holds |
| --- | --- | --- |
| `credentials` | 0700, files 0600 | Accounts added by sign-in, as plain `.json` files (`credentials_dir`). The running core holds its `.lock` file, so a second core on the same folder does not start. |
| `packages` | 0755 | Installed packages (`packages.dir`). |
| `packages/.settings` | 0700, files 0600 | Each package's settings, as `<publisher>/<name>.json`. |
| `packages/.state` | 0700, files 0600 | Each package's own state, one file per key in `<publisher>/<name>/`. Deleted with the package. |
| `logs` | 0700, files 0600 | `main.log` and its rotations, request logs and error logs. |
| `usage` | 0700, files 0600 | The usage record's day files and summaries. |
| `state` | 0700, files 0600 | Core's own state; see below. |

| File in `state` | What it holds |
| --- | --- |
| `local-management-key` | Core's local key, written at each start and removed at a clean stop. |
| `routing.json` | Routing blocks. |
| `account-key`, `key-id.key` | The keys that make account public IDs and client key IDs. |
| `themes`, `appearance.json` | Stored themes, and the look every panel and app window follows. |
| `config-history/` | The last 50 config file versions (without client, quota, agent or management keys), and in `settings/` the last 50 versions of accounts' settings and the appearance (without secrets). |
| `setup.json` | First-run setup progress. |
| `catalogue.json` | The models.dev catalogue. |
| `extensions.json`, `updates.json`, `signedtimes.json`, `counters.json` | Package checks, the last update check, the newest signed index seen per registry, and the daily counts behind packages' UI pieces. |
| `checks.json`, `quota.json`, `quota-history.jsonl`, `models.json` | Account check results, each account's last quota reading, the readings of the last 30 days (at most 64 MiB), and each account's last model list. |
| `bindings.json` | Which account holds each file, upload, batch, stored response, video and Gemini resource, so later calls go there. |
| `turned-off.json` | Accounts set in the config that a person turned off. |
| `devices.json` | On a home: its devices, link tokens and join codes, as hashes. |
| `home-link.json`, `home-keys.json`, `home-settings.json`, `link-ended.json` | On a device: its home's address and link token, the home's key hashes, the settings the home manages, and why its last link ended. |
| `tailscale-share.json` | The route pluxy set up in `tailscale serve`. |
| `cpa-switch.json`, `cpa-switch-back.json`, `cpa-switch-backup/` | The switch from CLIProxyAPI, and switching back. |
| `tool-data/` | Data packages keep through core, such as the copy of a coding tool's settings that `pluxy tool disconnect` puts back. |
| `bundled.json` | The bundled package registry core last updated its packages from. |

A home also keeps `.moves-taken`, and a device `.kept-ids`, in `credentials`
([devices](../user/devices.md)).

When core starts on files an earlier pluxy wrote in an older form, it rewrites them and logs each as
`migrate:`. A file written by a newer pluxy is left as it is and logged.

### Secrets on disk

Only the management key is kept as a hash. Sign-ins and API keys, client keys, package settings that
hold a secret and core's local key are in clear, readable only by your user. In `config-history`, the
API keys of accounts once set in the config stay too; delete the folder to forget them. Logs and the
usage record hold no key or token.

The files are not encrypted, because core must read them with nobody there to unlock them. Use
full-disk encryption against a stolen disk, and keep pluxy's folder out of backups, synced folders
and folders other tools or agents can read.

## Format

A file whose name ends in `.yaml` or `.yml` (any case) is read with
[CLIProxyAPI's key names](#configyaml-with-cliproxyapi-key-names). Any other name is read as JSON.

- Relative paths (`credentials_dir`, `packages.dir`, `tls.cert`, `tls.key`, `extension.manifest`,
  a registry's local `url`) are relative to the config file's folder.
- Key names match in any letter case. An unknown key is logged as a `warning:` with a suggestion
  for a likely typo, and is not an error.
- A wrong type or a syntax error stops the load and names the key, or the line and column.
- Core does not start without `listen`, at least one `client_keys` entry and `management_key`.
- A change through the management API, the panel, the app or `pluxy` rewrites the file and keeps
  the order of its keys.

A minimal config with one API-key account:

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

## Top-level keys

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `listen` | string | required | `host:port` of the client API, the management API and the panel (at `/panel/`). Changed with `pluxy settings set` or the panel, it applies at once, unless another program handed core its socket; changed in the file, it waits for a restart (`pluxy restart`). |
| `client_keys` | list of strings | at least one | Keys clients send as `Authorization: Bearer`, in `x-api-key`, or for Gemini clients in `x-goog-api-key` or `?key=`. A wrong key gets a 401 with `X-Should-Retry: false`. A reload that would leave the list empty is refused. |
| `client_key_labels` | object | none | A label per client, quota or agent key, by key ID. One line, at most 64 characters. |
| `quota_keys` | list of strings | none | Keys that only read quota, at `GET /v0/quota` ([client-api.md](client-api.md#quota-for-outside-tools)). |
| `agent_keys` | list of strings | none | Keys that only reach the read-only agent tools at `POST /mcp`, as `Authorization: Bearer` or `x-api-key`. A home does not share them. |
| `management_key` | string | required | A bcrypt hash of the management key. A key in clear works too: core replaces it with its hash on load (one over 72 bytes stays in clear). |
| `management_allow_remote` | bool | `false` | Serve the management API and the panel to other computers. Off, they get a 403 `remote_disabled`. |
| `credentials_dir` | string | `credentials` | Folder of the credential store. |
| `extension` | object | none | One extension run from a manifest file. See [Extensions](#extensions). |
| `extensions` | object | none | Settings and accounts of installed packages, by package ID. See [Extensions](#extensions). |
| `packages` | object | none | See [`packages`](#packages). |
| `models` | object | none | See [`models`](#models). |
| `update` | object | none | See [`update`](#update). |
| `routing` | object | none | See [`routing`](#routing). |
| `drop_policy` | string | `report` | When translating a request would drop part of it: `report` sends it and logs the loss; `reject` answers 400. |
| `token_count_estimate` | bool | `true` | When no account can count tokens for a model, answer with core's own estimate (`false`: an error). |
| `extension_pages` | object | none | See [`extension_pages`](#extension_pages). |
| `cors` | object | none | See [`cors`](#cors). |
| `tools` | object | none | See [`tools`](#tools). |
| `tls` | object | none | See [`tls`](#tls). |
| `trusted_proxies` | list of strings | none | IP addresses and CIDR ranges of proxies in front of core, whose forwarded client address core believes. |
| `proxy_url` | string | none | Outbound proxy of every account without its own: an `http`, `https`, `socks5` or `socks5h` URL, or `direct` or `none`. |
| `payload` | object | none | Rules that set, fill in or remove fields of JSON bodies sent upstream: lists `default`, `default-raw`, `override`, `override-raw` and `filter`. |
| `usage` | object | none | See [`usage`](#usage). |
| `logs` | object | none | See [`logs`](#logs). |
| `pprof` | object | none | See [`pprof`](#pprof). |

Rules for keys:

- Core refuses a file with a quota or agent key that is empty, has surrounding whitespace, or equals a
  key of another kind.
- Core logs a notice for a key shorter than 16 characters, listed twice, or equal to the management
  key. Notices name keys by position, never by value.
- The example config's keys `your-api-key-1`, `your-api-key-2` and `your-api-key-3` are public:
  while one is in `client_keys`, every client request gets a 403 `unsafe_example_api_key`.
- On a device linked to a home, the home's client keys work too; `client_keys` holds only the
  device's own.

`trusted_proxies`: for a connection from a trusted proxy, core reads `X-Forwarded-For` from the
right and takes the first address that is not a trusted proxy, else the first `X-Real-IP`.
`X-Forwarded-Proto: https`, from any caller, makes core name `https://` addresses in setup snippets
and in the URLs it gives clients; from a trusted proxy, `X-Forwarded-Host` sets their host.
`X-Forwarded-Prefix` is not read. The [remote access guide](../user/remote-access.md) shows a setup.

## `routing`

[How pluxy routes requests](../user/routing.md) explains what these change. On a device linked to a
home, the home's `routing` takes the place of this one while the link lasts.

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `strategy` | string | `soonest-reset` | `soonest-reset`, `round-robin`, `weighted`, `fill-first`, `least-active`, or a package's `<package>/<strategy>`. A package's strategy chooses among the free accounts of the highest priority; when it fails, is too slow or is not installed, the request is routed with `soonest-reset`. |
| `max_attempts` | whole number | `0` | Most upstream attempts per request, counting the first. `0`: no fixed limit. |
| `max_accounts` | whole number | `0` | Most accounts one request tries in a round. `0`: no limit. |
| `max_wait_ms` | whole number | `0` | Longest a request waits in total for a blocked account. `0`: fail at once when every account is blocked. |
| `request_retry` | whole number | unset | Extra rounds over every eligible account. Unset: bounded by `max_attempts` and the wait. |
| `disable_cooling` | bool | `false` | Record no blocks after failures. An account's own value wins. |
| `transient_error_cooldown_ms` | whole number | `0` | Block time after a 5xx or timeout with no `Retry-After`. `0`: back off from 1 second to 1 minute, doubling. Below `0`: no block. |
| `pause_provider_after` | whole number | `5` | Failures in a row at one provider's upstream after which pluxy sends it nothing for a minute, then lets one request through to test it. `0`: never. |
| `max_provider_attempts` | whole number | `3` | Most failed attempts (overloads, timeouts, unreachable) at one provider's upstream in a round before the request moves to the next chain step or fails. An account's own refusal does not count. `0`: no limit. |
| `nonstream_keepalive_ms` | whole number | `15000` | Keep-alive for a request that is not streamed (below). `0`: off. |
| `session_affinity` | object | on | Keep each [conversation on one account](../user/routing.md#conversations-stay-on-one-account). `{"enabled": false}` turns it off; `ttl_ms` (default `3600000`) is how long a quiet conversation keeps its account, and a pin its session. |
| `force_model_prefix` | bool | `false` | An account with a `prefix` serves its models only as `<prefix>/<model>`. |
| `quota_response_mode` | string | `usage-limit` | When every account is out of quota until a reset: `usage-limit` tells the client when (`resets_at`, `reset_seconds`), and with the reset over 5 minutes away tells it to stop until then; `retryable` sends a plain 429 with `Retry-After` and `X-Should-Retry: true`. A wait only a person can end says `X-Should-Retry: false` in both. |
| `explain` | bool | `true` | `false` leaves the `X-Pluxy-*` headers and the `pluxy` member of errors out of replies. The trace ID header stays. |
| `timeouts` | object | `{"header_ms": 60000, "idle_ms": 300000, "total_ms": 600000}` | Upstream timeouts (below). An account's own `timeouts` win per field. |
| `chains` | object | none | Fallback chains by requested model name (below). |
| `quota_refresh_ms` | whole number | `1800000` | How old an account's usage reading may get before core reads it again. Replies keep it fresh for accounts that serve. `0`: no readings. |
| `ignition` | object | none | CLIProxyAPI's `plugins.configs.lamplighter`. Core moves it into the settings of [`pluxy/cache-keeper`](../user/extensions.md#keep-the-prompt-cache-warm) when it loads the config, installing the package if `enabled` is `true`, and leaves settings the package already has. |

Times in `routing` are at most 30 days.

### Chains

`chains` maps a model name to 1 to 8 steps, each
`{"model": "...", "provider": "pluxy/claude", "kind": "api_key", "accounts": ["id"]}`, of which only
`model` is required. A step names a model, never another chain, and no two steps are equal. `kind`
is `oauth`, `api_key` or a kind an extension defines (Gemini's `service_account`); a step with
`kind` takes every account of that kind, including ones added later. A step without `kind` or
`accounts` uses one provider's accounts of one kind, as a request without a chain does. Setting a
chain through the management API is refused for a `kind` no account serves.

```json
"chains": {"claude-sonnet-4-6": [
  {"model": "claude-sonnet-4-6"},
  {"model": "claude-sonnet-4-6", "kind": "api_key"}
]}
```

### Timeouts

`header_ms` is the wait for response headers (on an upstream WebSocket, the first message of a
turn), `idle_ms` the longest gap between body bytes, and `total_ms` the whole answer. `0` turns one
off; a field left out keeps its default. Each is at most 30 days. With a limit off, core still ends a
call the extension has sent nothing on for the longest limit it waits on (an off limit counting as
one hour) plus a minute.

A request that is not streamed has no `header_ms` on its last attempt unless set, because its
upstream sends headers only after the whole answer. While another account, pool member or chain step
could still take over, it keeps the default `header_ms`. A timeout before the first reply byte moves
the request on: at most two timeouts per provider's upstream, then the next chain step, and a fourth
timeout ends the request. After the first byte, a timeout ends the reply with an error.

### Keep-alive for replies that are not streamed

When `nonstream_keepalive_ms` passes without the answer, pluxy sends status 200 and a blank line,
then another each interval until the JSON follows (JSON allows leading whitespace). It sends nothing
while an attempt is in flight that another account, pool member or chain step could take over from,
so a request whose attempts all fail quickly still gets the real error status and headers. Once the
reply has started, a later error arrives as the format's own error body under status 200, and headers
decided after that point (`X-Pluxy-Account` and other routing headers, rate-limit headers,
`Retry-After`, `X-Should-Retry`) are not sent. A client that drops idle connections sooner than an
account's `header_ms` may give up before pluxy moves on: shorten that account's `header_ms`, or give
the client a longer timeout. Streamed requests are not affected.

## Extensions

`extension` runs one extension from a manifest file. `extensions` holds the settings and accounts of
installed packages, keyed by package ID. Both take the keys below; only `extension` takes `manifest`.
The extension protocol is in [protocol.md](protocol.md).

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `manifest` | string | none | `extension` only: the manifest file. |
| `accounts` | list | none | The accounts this extension serves. See [Accounts](#accounts). |
| `idle_stop_ms` | whole number | `600000` | Stop the extension's program after this long without requests; the next request starts it. Background readings do not start it. `0`: keep it running. |
| `drain_timeout_ms` | whole number | `600000` | Longest a replaced version may keep finishing its requests. |
| `restart.backoff_ms` | whole number | `1000` | Wait before restarting after a crash, doubling with each crash within `restart.stable_ms`. |
| `restart.max_backoff_ms` | whole number | `60000` | Most that wait grows to. |
| `restart.quarantine_after` | whole number | `5` | Crashes within `restart.stable_ms` after which the extension is quarantined: its requests fail with a 503 until core tries again after a wait, or a reload starts it. |
| `restart.stable_ms` | whole number | `600000` | How long a crash counts. A program that runs this long starts a new count. |
| `model_alias` | list | none | Renames models for every account of the extension, after each account's own `model_alias`. |
| `excluded_models` | list of strings | none | Model name patterns no account of the extension serves, unless the account has its own. |

These times are at most 30 days; for the `restart` keys, `0` means the default. On a device, the
home's `model_alias` and `excluded_models` replace these while the link lasts.

## Accounts

An account is an entry in an extension's `accounts`. Accounts added by sign-in are in the credential
store, not the config. Account IDs are unique across the config. `pluxy account set` changes every key
except `id`, `credential` and `endpoint`.

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `id` | string | required | The account's name in the config, in `pluxy` commands and in logs. |
| `credential` | object | none | `{"kind": "api_key", "api_key": "..."}`, `{"kind": "none"}` for a server that takes no key, or `{"kind": "oauth", ...}` with `access_token`, `refresh_token`, `expires_at` and `refresh_at` (Unix seconds; default 5 minutes before expiry) and `data`. |
| `settings` | object | none | The extension's own options. |
| `models` | list | any model | Models the account serves: a name, or `{"name": "<upstream name>", "alias": "<client name>", "display_name": "...", "force_mapping": false}`. Several entries with one alias and different upstream names make a [model pool](#model-pools). |
| `excluded_models` | list of strings | none | Model name patterns the account does not serve. |
| `model_alias` | list | none | `{"name": "...", "alias": "...", "fork": false, "display_name": "...", "force_mapping": false}`. With `fork`, the model is served under both names. |
| `prefix` | string | none | Clients name the account's models `<prefix>/<model>`, and also without it unless `routing.force_model_prefix` is on. No `/` or surrounding spaces. |
| `priority` | whole number | `0` | Only eligible accounts of the highest priority are used; lower ones take over while every higher one is blocked. |
| `weight` | whole number | `1` | Share under `weighted`. `0` leaves the account out of weighted routing. |
| `quota_only` | bool | `false` | Read and show the account's quota, but send it no requests. A quota reader's accounts always are. |
| `spend_paid_usage` | bool | `false` | Let routing use the account after its plan limits are used up, when the provider would bill [paid usage](../user/accounts.md#paid-usage). |
| `disable_cooling` | bool | `routing`'s | Overrides `routing.disable_cooling`. |
| `max_concurrency` | whole number | `0` | Most requests on the account at once. `0`: no limit. |
| `request_retry` | whole number | `routing`'s | Overrides `routing.request_retry`. |
| `endpoint` | string | the `id` | Accounts naming the same endpoint share blocks and provider pauses. |
| `proxy_url` | string | the top-level one | The account's outbound proxy. |
| `headers` | object | none | Extra headers on every upstream request. A value `$Name` copies that header from the client's request. `Host`, `Content-Length`, `Transfer-Encoding` and `Connection` are refused. |
| `timeouts` | object | `routing`'s | Overrides `routing.timeouts` per field. |

Model names match in any letter case, in requests and in every key above, and in fallback chains.
The upstream gets the name as `models` or the provider's list writes it. Two chains whose names
differ only in case are refused. When no account serves a model, the 404 names up to three accounts
that would but for their `excluded_models`, alias or `prefix`.

At equal `priority`, a keyless (`none`) account's kind is picked before `api_key` for a model both
serve.

### Browser sign-ins

The browser sign-ins of `pluxy/codex` (`browser`, `siwc`), `pluxy/claude` (`subscription`) and
`pluxy/antigravity` (`browser`) listen on `127.0.0.1` of core's computer for the page the browser is
sent back to. Pasting that page's address into the sign-in works too, and is the only way when the
browser is on another computer or no port was free.

| Extension | Ports tried | `callback_port` takes |
| --- | --- | --- |
| `pluxy/codex` | 1455, then 1457 | 1455 or 1457 only |
| `pluxy/claude` | 54545, then any free port | 1 to 65535 |
| `pluxy/antigravity` | 51121, then any free port | 1 to 65535 |

The sign-in input `callback_port` tries only that port. The account setting `callback_listen: false`
turns listening off, leaving pasting only.

### `pluxy/openai-compatible` settings

| Key | What it does |
| --- | --- |
| `base_url` | Required. The service's base URL, such as `https://openrouter.ai/api/v1`. |
| `wire_api` | The API pluxy speaks to it: `chat` (default), `responses`, `messages` (Anthropic) or `gemini`. |
| `quota` | The balance API that reads quota: `openrouter`, `deepseek`, `moonshot`, `siliconflow` or `none`. Empty picks one from the host of `base_url`. Moonshot amounts are USD on `api.moonshot.ai` and CNY on `api.moonshot.cn`; SiliconFlow's CNY on `.cn` and USD on `.com`. |
| `developer_role` | `chat` wire: `developer` (default) sends a `developer` message as it is; `system` sends it as `system`. |
| `string_content` | `chat` wire: `true` sends text-only content as one string. |
| `reasoning_passback` | `chat` wire: `true` sends earlier turns' reasoning back (and a blank `reasoning_content` for a turn without one when tools are in use); `false` removes it; unset sends the request as it is. Groq always gets `reasoning`; DeepSeek, Moonshot and OpenRouter's DeepSeek models `reasoning_content`. |
| `reasoning_levels` | The reasoning efforts the host takes, from `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` (default `low`, `medium`, `high`). Another effort is sent as the nearest. |
| `max_tokens_field` | `chat` wire: the name of the length limit, `max_tokens` or `max_completion_tokens`. |

Defaults by host, which a setting you give overrides:

| Host | Defaults |
| --- | --- |
| `api.deepseek.com` | `developer_role: system`, `string_content: true`, `reasoning_passback: true` |
| `api.mistral.ai` | `developer_role: system`, `reasoning_passback: false` |
| `api.moonshot.ai`, `api.moonshot.cn` | `reasoning_passback: true` |
| `api.openai.com` | `max_tokens_field: max_completion_tokens` |
| `openrouter.ai` | `reasoning_passback: true` for `deepseek/` models; for others, earlier reasoning is sent only with its `reasoning_details` |
| `api.z.ai`, `open.bigmodel.cn` | `developer_role: system` |

A client's video URL goes upstream only to `openrouter.ai` on the `chat` and `responses` wires; on
another host a video from the other format is a dropped loss. Core never fetches a client's URL.

### `pluxy/codex` settings

| Key | What it does |
| --- | --- |
| `base_url` | Where requests go. Default: `https://chatgpt.com/backend-api/codex` for a sign-in; for a key, the address it was added with, else `https://api.openai.com/v1`. |
| `websockets` | `true` sends Codex turns over an upstream WebSocket. Default: on for `chatgpt.com` and `api.openai.com`, off elsewhere. |
| `codex_identity` | Default `true`: requests go out as the Codex CLI. `false` sends the client's own `Originator`. |
| `codex_client_version` | The Codex CLI version requests go out as. Default: this pluxy's, or a newer one a connected Codex sent. |
| `model_level_cooling` | `true`: a used-up limit blocks only its model. Default `false`. |
| `image_generation_tool` | Default `true`: on a paid ChatGPT plan, offer the `image_generation` tool. |
| `image_generation_off_models` | Model patterns (`*`, `?`) that never get that tool. |
| `images` | Default `true`. `false` refuses `/v1/images/generations` and `/v1/images/edits`. |
| `alpha_search` | `true` lets an API-key account with an address serve Alpha Search. A sign-in always does. |
| `prompt_cache_retention_passthrough` | `true` sends a client's `prompt_cache_retention` upstream; by default it is dropped and reported. |
| `callback_listen` | See [Browser sign-ins](#browser-sign-ins). |
| `signin_with_chatgpt_identifier` | The name the `siwc` sign-in gives OpenAI. Default `pluxy`. |

### Thinking suffixes

A model name may end in a thinking suffix: `none`, `auto`, `minimal`, `low`, `medium`, `high`,
`xhigh`, `max` or a token budget, as in `gpt-5(high)` or `(8192)`. Core takes it off the name and
passes it to the extension as the thinking setting.

- A client name in the config (an `alias`, or a `models` `name` without one) may carry a suffix:
  `{"name": "gemini-2.5-pro", "alias": "pro(high)"}`. A request for `pro(high)` takes that entry
  before a `pro` entry; `pro` or `pro(low)` do not take it. The client's suffix still sets the
  thinking.
- An upstream name may carry one: `{"name": "gemini-2.5-flash(low)", "alias": "fast"}` always asks
  for `gemini-2.5-flash` with `low` thinking. Headers, usage and cooldowns name `gemini-2.5-flash`.
- A `model_alias` entry's `name` matches the account's names, so a suffix there matches only a name
  that carries it.
- A suffix no name is written with leaves session affinity alone, so a conversation keeps its
  account across thinking levels.

### `force_mapping`

A reply names the model the upstream reports (a translated Responses reply repeats the name the
client asked for). With `force_mapping` on a `models` or `model_alias` entry, a reply to a request
made by that entry's name says the entry's `alias` as written, without the account's `prefix` or the
request's own thinking suffix.

- It applies to every client API format, streamed or not, changing only `model`, `modelVersion`,
  `response.model`, `response.modelVersion` and `message.model`. A provider endpoint's reply changes
  only when it is JSON or server-sent events under 128 MiB per body or event line.
- A request by another name of the model (a `fork`'s original, or the upstream name) is not changed.
- In a chain or a pool, the entry of the attempt that answered counts.
- Usage records and `X-Pluxy-Model` keep the upstream's names.

### Model pools

Several `models` entries of one account with the same client name and different upstream names make
a pool: `[{"name": "glm-5", "alias": "fast"}, {"name": "kimi-k2.5", "alias": "fast"}]`.

- Routing picks the account as for any model, then a member. Each request starts one member further
  along, wrapping round. The turn is kept in memory per account, chain step and name.
- A member that is cooling or blocked is skipped, and a failure cools only that member unless it
  blocks the whole account. After a failure safe to retry (a rate limit on one model, an overload, a
  timeout, an unreachable upstream), the next member is tried, then other accounts. After a plain
  5xx, only the next member is tried; with none left, the error goes to the client.
- All members' failures in one request count once toward `pause_provider_after`.
- Session affinity keeps a conversation on its member while it can serve.
- Members that differ only by a thinking suffix are one upstream model: they take turns and share
  cooldowns.

## `packages`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `dir` | string | `packages` | Folder of installed packages. |
| `registries` | list | none | Registries searched in order: `{"name": "...", "url": "..."}`. A registry that cannot be read stops the search. `name` is unique and not `bundled`, the registry of packages that come with pluxy. `url` is `https://` or a local path. An index is read in at most 30 s and is at most 8 MiB. |
| `trusted_keys` | list | none | Keys core trusts to vouch for packages, besides pluxy's own: `{"name": "...", "key": "<public key line from pluxy-pack -keygen>"}`. Names are 1 to 32 lower-case letters, digits, `.`, `_` or `-`, unique and not `pluxy`. `pluxy ext keys add` writes it. |
| `update_check` | bool | `false` | Check once a day for package updates and revocations, at start when the last check is over a day old and then every 24 hours. Off, core reads no registry on its own, except its bundled registry at the first start of a new build. |
| `auto_update` | bool | `false` | After the daily check, install an update only when the installed package and the new release are verified by the same signer and the package is not pinned. Needs `update_check`. |

## `models`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `catalogue_refresh` | bool | `true` | Fetch the models.dev catalogue (context lengths, output limits and prices) when the saved copy is over a day old or an extension declares a provider it lacks. `false`: use the built-in and saved copies only. |
| `prices` | object | none | Your own prices, in US dollars per million tokens, by model name: `{"my-model": {"input": 2, "output": 8, "cache_read": 0.5, "cache_write": 2.5, "reasoning": 8}}`. `input` and `output` are required; each is 0 to 1000000; at most 1000 models. A price here wins over the catalogue's, matched on the upstream model, then the served model, then the requested one. It applies to requests recorded after it is set. |

## `update`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `check` | bool | `true` | Ask github.com once a day whether a newer pluxy is out, and log it; `pluxy update --check` and the panel show it. Installs nothing. Runs only where pluxy can [update itself](../user/install.md#update-pluxy). |

`packages.update_check`, `packages.auto_update`, `models.catalogue_refresh` and `update.check` are
read live and do not run in safe mode.

## `extension_pages`

Extension pages are served on a listener of their own, always plain HTTP.

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `listen` | string | `listen`'s host, port `0` | The pages listener's address; port `0` picks a free port at start. |
| `url` | string | derived | The pages' origin as a browser reaches it, such as `https://pages.example.com`. Set it when the panel is reached by a name other than a loopback one. |

## `cors`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `allowed_origins` | list of strings | none | Origins (`scheme://host[:port]`, or `"*"`) that may call the client API from a browser. Core answers their preflight before checking the client key. Never covers the panel or the management API. |

## `tools`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `env` | object of strings | core's own environment | Values of the variables that move a coding tool's settings, for a core that does not see your shell: `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `XDG_CONFIG_HOME` (OpenCode, Crush, Kilo CLI), `PI_CODING_AGENT_DIR`, `PI_CONFIG_DIR`, `OMP_PROFILE`, `PI_PROFILE`, `HERMES_HOME`, `GROK_HOME`, `GEMINI_CLI_HOME`, `CRUSH_GLOBAL_CONFIG` and `T3CODE_HOME`. Each is an absolute path, except `PI_CONFIG_DIR` (a folder name in the home folder) and the profile names. JSON configs only. |

## `tls`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `enable` | bool | `false` | Serve `listen` over HTTPS. |
| `cert` | string | none | Certificate file (PEM, certificate then chain). Required with `enable`. |
| `key` | string | none | Private key file (PEM). Required with `enable`. |

Core does not start when the files do not load. A renewed certificate in the same files is picked up
from the next connection, without a restart.

## `usage`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `enabled` | bool | `true` | Keep the usage record. |
| `max_events` | whole number | `10000` | Most requests the record keeps in memory, at most `200000`. |
| `max_age_ms` | whole number | `86400000` | How long the record keeps a request in memory, at most 30 days. |
| `keep_days` | whole number | `90` | UTC days of day files kept in `usage`. `0`: keep everything. |

## `logs`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `to_file` | bool | `false` | Also write core's log to `logs/main.log`, rotated at 10 MiB. |
| `max_total_size_mb` | whole number | `0` | Most the `.log` files may take; the oldest go first, `main.log` never. `0`: no cap. |
| `request_log` | bool | `false` | Write every request and its reply to a file. Off, only failed requests are written, as `error-*.log`. Bodies over 1 MiB keep their first 256 KiB and last 768 KiB (in error logs, over 128 KiB: the first 32 and last 96 KiB). |
| `error_logs_max_files` | whole number | `10` | Error logs kept, newest first. `0`: keep all. |

## `pprof`

| Key | Type | Default | What it does |
| --- | --- | --- | --- |
| `enable` | bool | `false` | Serve Go's profiling pages (`/debug/pprof/`) on `addr`. Only builds with `-tags pprof` have them. |
| `addr` | string | `127.0.0.1:8316` | The profiling listener; it must be a loopback address. |

## Environment variables

Core's settings are in the config file. `pluxy` reads these variables:

| Variable | Default | What it does |
| --- | --- | --- |
| `PLUXY_HOME` | [pluxy's home](#pluxys-home) | The folder of the `config.json` used when no config file is named. Absolute path. |
| `PLUXY_URL` | the config's `listen` | Core's address for the client commands. `--url` wins. |
| `PLUXY_MANAGEMENT_KEY` | the config's key, or core's local key | The management key for the client commands. `--key` wins. |
| `PLUXY_INIT_PORT` | 7589 or the next free port | The port of a first config written by `pluxy serve`, `pluxy setup` or `pluxy service install`; `0` is a free port. |
| `PLUXY_INIT_LISTEN` | `127.0.0.1` and the port above | The address and port of such a first config, such as `0.0.0.0:8400`; wins over `PLUXY_INIT_PORT`. An address that is not loopback also sets `management_allow_remote`. The container image sets it. |
| `PLUXY_INIT_PAGES_LISTEN` | `listen`'s host, a free port | The address and port of such a first config's `extension_pages.listen`. The container image sets it. |
| `PLUXY_TAILSCALE` | `tailscale` on `PATH`, else where Tailscale installs it | The full path of the `tailscale` program. A path that is not absolute, or not a program, reads as Tailscale not installed. |
| `PLUXY_TEST_LOGIN_HOSTS` | unset | Tests only: when `1`, extensions let account settings point sign-in, token and quota endpoints at a test server. Passed to every extension. |
| `PLUXY_TEST_GITHUB_URL` | `https://github.com` | Tests only: where a `github:owner/repo` source reads releases. |
| `PLUXY_TEST_CHECK_INTERVAL_MS` | 15 minutes | Tests only: how often core checks blocked accounts again. |
| `PLUXY_TEST_GIT_FILE` | unset | Tests only: when `1`, a git source may be a `file://` URL. |
| `PLUXY_TEST_TIME_SCALE` | unset | Tests only: a whole number above 1 that shortens some of core's and extensions' waits by that factor. |

An invalid port or address in one of the three `PLUXY_INIT_PORT`, `PLUXY_INIT_LISTEN` and
`PLUXY_INIT_PAGES_LISTEN` variables stops core. pluxy's home also reads
`XDG_DATA_HOME`, `HOME` and `LOCALAPPDATA`. Registry downloads and the catalogue refresh follow
`HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`.

An extension program starts with a cleared environment: `PATH` (and `SYSTEMROOT` on Windows), `TZ`
and `PLUXY_TEST_LOGIN_HOSTS` when core has them, and these, which core sets:

| Variable | What it holds |
| --- | --- |
| `PLUXY_PROTOCOL_VERSIONS` | The protocol versions core speaks, comma-separated. |
| `PLUXY_SOCKET` | The socket the extension listens on. |
| `PLUXY_EXTENSION_ID` | The extension's ID from its manifest. |

## Reloading

Core reloads its config without a restart on:

- a change to the file (checked every second, `pluxy serve -watch-interval`; reloaded once it looks
  the same twice in a row);
- `SIGHUP` (Linux and macOS);
- `pluxy reload` or `POST /v0/management/reload`;
- a change through the management API, the panel, the app or `pluxy`.

A reload checks the file and starts any new extension version before switching, in one step. A
reload that fails leaves the running config in place, and `pluxy status` shows why. Running requests
finish on the config they started with. An empty file is refused. An enabled package that fails to
start again is skipped and shown as failed; the rest loads.

Everything applies on reload except:

- `listen` and `tls` edited in the file: core keeps its current address and TLS and takes the new
  ones at the next start or `pluxy restart`. A `tls` change whose files do not load is refused.
- `credentials_dir`, `packages.dir` and `extension_pages.listen`: a reload that changes one is
  refused.

When an extension's manifest or program changes, the new version starts first; the old one finishes
its requests and stops, within `drain_timeout_ms`. Routing state (blocks, cooldowns, bindings,
turns) carries over for every account whose ID, extension and `settings` stay the same.

`pluxy serve -safe-mode` starts core with no extensions: client requests fail with a 503, and the
config can still be checked and reloaded.

## config.yaml with CLIProxyAPI key names

A config file named `*.yaml` or `*.yml` is read with CLIProxyAPI's key names: its current layout
(`config-version: 8`) and its older spellings. It goes through the same checks and reloads as JSON.
The status of each CLIProxyAPI key (supported, not yet, ignored) is in the tables at the top of
`internal/legacy/config.go`, and auth files are mapped in `internal/legacy/auth.go`.
`pluxy import cpa` brings both into a running core. Each load logs the settings not supported yet,
those ignored for good and unknown keys; none of these stops core.

Rules that differ from JSON:

- `management.secret-key` is `management_key`: a bcrypt hash or a key in clear, which core replaces
  with its hash. A file with no management key is refused.
- `access.api-keys` is `client_keys` and must hold at least one key.
- Session affinity is off unless `routing.session-affinity: true`.
- `requests.nonstream-keepalive-interval` (seconds) sets `routing.nonstream_keepalive_ms` when above
  `0`; otherwise pluxy's default of 15 seconds stays.
- A file with no `routing.strategy` uses `soonest-reset`. An import leaves out `round-robin`,
  CLIProxyAPI's default, so the imported config uses `soonest-reset`.
- Keys only pluxy has keep their JSON names: `packages`, `extensions`, `extension`,
  `extension_pages`, `drop_policy`, `token_count_estimate`, `credentials_dir`, `cors`, `tools`,
  `client_key_labels`, `quota_keys` and `agent_keys`.
- Provider key sections become accounts of `pluxy/codex`, `pluxy/claude`, `pluxy/gemini`,
  `pluxy/xai` and `pluxy/openai-compatible`, which must be installed first.
- A `proxy-url` that is not `http`, `https`, `socks5`, `socks5h`, `direct` or `none`, a refused
  header, or a `payload` path outside those CLIProxyAPI's example config uses fails the load.
- Chains cannot be written in YAML, and editing chains on a YAML config answers 409. Chains are made
  at load for model names several providers serve, at most 8 steps each.
- `models` entries of an `openai-compatibility` group that share an `alias` become a
  [model pool](#model-pools). In the other `api-keys` sections, a name goes to the upstream model of
  the first entry whose `alias` or `name` is that name, as CLIProxyAPI sends it; later entries for
  the same name are left out. The load and the import name each entry left out or changed.
- `force-mapping` and `display-name` on `oauth.model-alias` entries, `api-keys` models and auth file
  aliases are `force_mapping` and `display_name`.
- `oauth.model-alias` and `oauth.excluded-models` become the extension's `model_alias` and
  `excluded_models`, which pluxy also applies to API keys. Where one channel repeats an alias for
  another model, the first entry counts.
- `plugins.configs.lamplighter` is read as [`routing.ignition`](#routing).
- `disable-codex-cloaking` sets `codex_identity: false`. Claude cloaking (`cloak`,
  `fingerprint-profile`, `disable-claude-cloak-mode`, `upstream.claude.header-defaults`) and
  `oauth.providers.devin` are ignored.
- An xAI auth file with `using_api: true` becomes a `pluxy/xai` account with `official_api: true`,
  sent to xAI's API (`https://api.x.ai/v1`, or the file's `base_url`).
- Keys match exactly (`Port:` is not `port:`). CLIProxyAPI's environment variables
  (`MANAGEMENT_PASSWORD`, `PGSTORE_*`, `GITSTORE_*`, `OBJECTSTORE_*`) and its `.env` file are not read.
- Relative paths, `oauth.auth-dir` included, are relative to the config file's folder.

For running pluxy in Docker, see [Run pluxy in a container](../user/containers.md).
