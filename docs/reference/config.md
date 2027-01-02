# Configuration reference

Core reads one JSON file, `config.json`. You rarely edit it by hand: the panel, the desktop app and
`pluxy settings set` change it while core runs.

## Change settings

```bash
pluxy settings list routing                    # each setting with its value, default, type and meaning
pluxy settings list retry                      # the settings a word fits
pluxy settings set routing.max_wait_ms=30s     # change one or more, all or none; 30000 is the same
pluxy settings set routing.max_wait_ms=null    # go back to the default
```

`pluxy settings list` is the reference for defaults and units. This page gives a default only for keys
that command leaves out. Keys ending in `_ms` are milliseconds.

To replace the whole file, check it first:

```bash
pluxy config validate config.json
pluxy config apply config.json
```

Core keeps earlier versions of the config. `pluxy config history` lists them with who changed what,
and `pluxy config restore <id>` puts one back, leaving keys and sign-ins as they are now. `pluxy undo`
takes back the newest change, after saying what it was.

## Where the config is

The config, and everything core stores, is in **pluxy's home**. `pluxy help` prints the folder.

| System | pluxy's home |
| --- | --- |
| Linux | `$XDG_DATA_HOME/pluxy`, or `~/.local/share/pluxy` |
| macOS | `~/Library/Application Support/pluxy` |
| Windows | `%LOCALAPPDATA%\pluxy` |

`PLUXY_HOME` names another folder. `--config <file>` names another config, and core then keeps its
folders beside that file. A `config.json` in the current folder is read only when `--config` names it.

The desktop app runs a core of its own, with its config in `dev.pluxy.desktop/core/` beside pluxy's
home. [How a command finds core](cli.md#how-a-command-finds-core) says when the `pluxy` commands use
it.

### A first config

`pluxy serve` and `pluxy init` write this file when there is none:

```json
{
  "listen": "127.0.0.1:7589",
  "client_keys": ["<a new random key>"],
  "management_key": "<a bcrypt hash of a new random key>"
}
```

When port 7589 is taken, they use the next free one. The management key is shown once, on a terminal,
and only its hash is kept. `pluxy key rotate-management --show-key` makes a new one.

### Folders beside the config

| Folder | What it holds |
| --- | --- |
| `credentials` | Accounts added by sign-in |
| `packages` | Installed packages, with their settings and state |
| `usage` | The usage record |
| `logs` | Core's log, request logs and error logs |
| `state` | Core's own state, such as quota readings, themes, device links and earlier versions of the config |

Do not edit the files in `state`.

Only the management key is stored as a hash. Sign-ins, API keys and client keys are stored in clear,
readable by your user only, because core must start with nobody there to unlock them. Use full-disk
encryption, and keep the folder out of synced folders and shared backups. Earlier config versions keep
the API keys that were in them; delete `state/config-history` to forget those.

## Format

- `listen`, `management_key` and at least one of `client_keys` are required.
- Relative paths are relative to the config file's folder.
- An unknown key is logged as a warning. A wrong type or a syntax error stops the load and names the
  place.
- A file named `*.yaml` or `*.yml` is read
  [with CLIProxyAPI's key names](#configyaml-with-cliproxyapi-key-names).

## Top-level keys

| Key | What it does |
| --- | --- |
| `listen` | The `host:port` of the client API, the management API and the panel |
| `client_keys` | Keys that coding tools and other clients send |
| `quota_keys` | Keys that only read [quota](client-api.md#quota-for-outside-tools) |
| `agent_pause` | Agent key IDs mapped to true for keys allowed to pause accounts. Set by `pluxy key agent add --allow-pause` |
| `agent_keys` | Keys that only reach the [agent tools](client-api.md#agent-tools-over-http) at `/mcp` |
| `client_key_labels` | A name for each key, by key ID |
| `client_key_limits` | By key ID, when a client key ends and [which accounts it may use](../user/accounts.md#who-may-use-an-account): `{"ends_at": "2027-01-31T18:00:00Z", "accounts": ["work"]}`. Either may be left out. After **End access**, `ended_at` records the time for display. Only `ends_at` controls expiry. pluxy adds `hashed_key`, which keeps the limits on their key when the config is copied to another computer, where key IDs differ. pluxy logs an entry that belongs to no key |
| `management_key` | The management key's bcrypt hash. Core replaces a key written in clear with its hash |
| `management_allow_remote` | `true` lets other computers use the management API and the panel |
| `credentials_dir` | The folder of signed-in accounts, `credentials` by default |
| `extensions` | Settings and accounts of installed packages ([below](#extensions)) |
| `routing` | How requests are shared between accounts ([below](#routing)) |
| `packages`, `update` | [Registries and update checks](#packages) |
| `models` | [Prices and the model catalogue](#models) |
| `usage`, `logs` | [What is recorded, and for how long](#usage-and-logs) |
| `proxy_url` | The outbound proxy of every account without its own: an `http`, `https`, `socks5` or `socks5h` URL, or `direct` |
| `trusted_proxies` | Addresses and CIDR ranges of [reverse proxies](../user/remote-access.md#behind-a-reverse-proxy) whose forwarded client address core believes |
| `tls` | [HTTPS](#tls) |
| `cors` | `allowed_origins`: the web pages that may call the client API from a browser |
| `extension_pages` | [Where extensions' pages are served](#extension_pages) |
| `tools` | [Where coding tools keep their settings](#tools) |
| `drop_policy` | When translating a request would drop part of it: `report` sends it and logs the loss, `reject` refuses it |
| `token_count_estimate` | `false` returns an error, instead of core's estimate, when no account can count tokens for a model |
| `payload` | Rules that change request bodies sent upstream: lists named `default`, `default-raw`, `override`, `override-raw` and `filter` |
| `pprof` | `enable` and `addr` (a loopback address) serve Go's profiling pages, in builds with `-tags pprof` |

On a device linked to a home, your home's `routing` and model names replace the device's own
([devices](../user/devices.md#settings-the-home-manages)).

## `routing`

[How pluxy routes requests](../user/routing.md) explains what these change.

| Key | What it does |
| --- | --- |
| `strategy` | Which free account goes first |
| `session_affinity` | `enabled` keeps each conversation on one account; `ttl_ms` is how long a quiet one keeps it |
| `chains` | Fallback chains ([below](#chains)) |
| `max_attempts`, `max_accounts` | Most tries, and most accounts, per request. Waiting for an account that is resting does not start the count again; each extra round of `request_retry` starts the count of accounts again |
| `max_provider_attempts` | Failed tries at one provider before a request moves on |
| `request_retry` | Extra rounds over every account when all of them fail |
| `max_wait_ms` | How long a request waits for an account that is resting. Unset, a new request waits only when every account rests after a server error and one is free within 3 seconds |
| `timeouts` | `header_ms` without progress while the request uploads, then until the reply starts (unset, it [fits the request](protocol.md#timeouts)); `idle_ms` between two pieces of a streamed reply (a provider sending only heartbeats gets three such intervals, 15 minutes by default), `total_ms` for a request that is not streamed, from when it is sent; an upload that still moves never runs out of it |
| `disable_cooling` | `true` gives a failed account no rest |
| `transient_error_cooldown_ms` | How long an account rests after a server error or timeout. Unset, a connection that fails at once rests it 2 seconds |
| `pause_provider_after` | Failures in a row at one provider before pluxy pauses it. Requests cut together count like one |
| `quota_refresh_ms` | How old a quota reading may get before core reads it again |
| `quota_response_mode` | What a client is told when every account is out: when quota resets, or a plain 429 to retry |
| `nonstream_keepalive_ms` | How often a reply that is not streamed gets a blank line while the client waits. The status is then already 200, so a later error arrives in the body |
| `force_model_prefix` | `true` makes a `prefix` the only way to name an account's models |
| `explain` | `false` leaves the routing headers and the `pluxy` part of errors out of replies |

### Chains

`chains` maps a model name to the steps to try, in order. Only `model` is required in a step:

```json
"chains": {
  "claude-sonnet-4-6": [
    {"model": "claude-sonnet-4-6"},
    {"model": "claude-sonnet-4-6", "kind": "api_key"},
    {"model": "gpt-5", "provider": "pluxy/codex", "accounts": ["work"]}
  ]
}
```

`pluxy chain set` writes the same thing ([fallback chains](../user/routing.md#fallback-chains)).

## Extensions

`extensions` holds each installed package's accounts and options, by package ID:

```json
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
```

| Key | What it does |
| --- | --- |
| `accounts` | [Accounts](#accounts) set in the config |
| `model_alias`, `excluded_models` | Renames and exclusions for every account of the package |
| `idle_stop_ms` | Stop the program after this long without requests: 2 minutes for programs that only supply cards and charts, 10 minutes for other programs by default, `0` for never |
| `drain_timeout_ms` | How long a replaced version may finish its requests, 10 minutes by default |
| `restart` | How core restarts a program that crashes: `backoff_ms`, `max_backoff_ms`, `stable_ms` and `quarantine_after` |

`extension`, with a `manifest` path and the same keys, runs one extension that is not installed as a
package.

## Accounts

Accounts you add by signing in are in the `credentials` folder. An account in the config is an entry
in its extension's `accounts`. The routing keys are the same for both, and `pluxy account set` changes
them.

| Key | What it does |
| --- | --- |
| `id` | Required. The account's name in the config, in commands and in logs |
| `credential` | `{"kind": "api_key", "api_key": "..."}`, or `{"kind": "none"}` for a server that takes no key |
| `settings` | The provider's own options (below) |
| `models` | The models the account serves: names, or `{"name": "<upstream name>", "alias": "<client name>"}`. Any model when unset |
| `excluded_models` | Name patterns of models the account does not serve |
| `model_alias` | Renames: `{"name": "...", "alias": "..."}`. With `"fork": true`, both names work |
| `prefix` | Clients can ask for the account's models as `<prefix>/<model>` |
| `priority` | Accounts with the highest number are used first. `0` by default |
| `weight` | The account's share under the `weighted` strategy. `1` by default |
| `max_concurrency` | Most requests at once. No limit by default |
| `quota_only` | `true` shows the account's quota and sends it no requests |
| `spend_paid_usage` | `true` allows [paid usage](../user/accounts.md#paid-usage) once the plan's limits are used up |
| `only_for`, `not_for` | [Who may use the account](../user/accounts.md#who-may-use-an-account): a list of tools (`codex`, `claude-code`) and client key IDs. An account has one or the other |
| `endpoint` | Accounts with the same value share rests and provider pauses |
| `proxy_url`, `timeouts`, `request_retry`, `disable_cooling` | Override the global setting |
| `headers` | Extra headers on every upstream request. The value `$Name` copies that header from the client's request |

### Model names

- Entries in `models` with one `alias` and different names form a pool, whose members take turns:
  `[{"name": "glm-5", "alias": "fast"}, {"name": "kimi-k2.5", "alias": "fast"}]`.
- A name or alias may end in a thinking level. `{"name": "gemini-2.5-flash(low)", "alias": "fast"}`
  always asks for low thinking.
- `display_name` in a `models` or `model_alias` entry sets the name shown in model lists.
  `"force_mapping": true` makes replies name the alias instead of the upstream's model.

### `pluxy/openai-compatible` settings

| Key | What it does |
| --- | --- |
| `base_url` | Required. The service's base URL |
| `wire_api` | The API the service speaks: `chat` (default), `responses`, `messages` (Anthropic) or `gemini` |
| `quota` | Where to read the balance: `openrouter`, `deepseek`, `moonshot`, `siliconflow` or `none`. Unset picks by host |
| `reasoning_levels` | The reasoning efforts the service takes. Another effort is sent as the nearest |
| `developer_role` | `system` sends `developer` messages as `system` messages |
| `string_content` | `true` sends text-only content as one string |
| `reasoning_passback` | `true` sends earlier turns' reasoning back, `false` removes it |
| `max_tokens_field` | `max_tokens` or `max_completion_tokens` |

The last four are for the `chat` API. pluxy sets them itself for the hosts it knows, such as
DeepSeek, Mistral, Moonshot and OpenRouter; a value you give wins.

### `pluxy/codex` settings

| Key | What it does |
| --- | --- |
| `base_url` | Where requests go |
| `websockets` | Send turns over a WebSocket. On for OpenAI's own addresses |
| `send_only_new_input` | `true` sends only a conversation's new messages after its first turn (below). Off by default |
| `codex_identity` | `false` sends the client's own `Originator` instead of the Codex CLI's |
| `codex_client_version` | The Codex CLI version to send |
| `model_level_cooling` | `true` makes a used-up limit block only its model |
| `images` | `false` refuses image generation and edits |
| `image_generation_tool` | `false` stops offering the `image_generation` tool on paid plans |
| `image_generation_off_models` | Patterns of models that never get that tool |
| `alpha_search` | `true` lets an API-key account serve Codex's search |
| `prompt_cache_retention_passthrough` | `true` sends a client's `prompt_cache_retention` upstream |
| `callback_listen` | `false` stops browser sign-ins listening for the browser, which leaves pasting the address |
| `signin_with_chatgpt_identifier` | The name the `siwc` sign-in gives OpenAI |

`send_only_new_input` is for coding tools that speak HTTP to pluxy, such as Claude Code and OpenCode,
which otherwise upload the whole conversation on every turn. It is off because nobody has measured it
on a real account yet. It keeps a WebSocket open to OpenAI for each active conversation, at most 64,
until 5 minutes pass without a turn: about 0.5 MB of memory each, and a slower first turn. A turn that
changed anything earlier is sent whole. It needs `websockets` on, and does nothing for an account with
a `proxy_url`.

### `pluxy/claude` settings

| Key | What it does |
| --- | --- |
| `cache_ttl` | How long Anthropic keeps a prompt cached: `5m` or `1h`. Unset is `1h` for Claude Code's main chat on a subscription, as Claude Code has without pluxy, and `5m` for the rest |
| `model_level_cooling` | `true` makes a used-up limit block only its model |

A 1-hour cache costs more to write. An account that is on extra usage gets `5m` while `cache_ttl` is unset.

`pluxy/claude` and `pluxy/antigravity` accounts take `callback_listen` too.

## `packages`

| Key | What it does |
| --- | --- |
| `dir` | The folder of installed packages, `packages` by default |
| `registries` | Registries to search, in order: `{"name": "...", "url": "..."}` with an `https://` address or a local path |
| `trusted_keys` | Keys trusted to vouch for packages. `pluxy ext keys add` writes them |
| `update_check` | `true` checks once a day for package updates and revoked packages |
| `auto_update` | `true` also installs updates of verified packages |

`update.check` is the same daily check for pluxy itself. It only tells you, and is on by default.

## `models`

`prices` sets your own prices in US dollars per million tokens. Each rate must be between
0 and 1,000,000 inclusive. Only `input` and `output` are required. For one-hour cache writes,
pluxy uses `cache_write_1h` if set, then `cache_write`, then `input`.

```json
"models": {
  "prices": {"my-model": {"input": 2, "output": 8, "cache_read": 0.5, "cache_write": 2.5, "cache_write_1h": 4, "reasoning": 8}}
}
```

A price above zero also makes a server without a key count as
[paid](../internals/routing.md#when-a-request-moves-to-another-account) after a timeout or a lost connection.

`catalogue_refresh: false` stops the download of the models.dev catalogue, which has context sizes and
prices. pluxy downloads it once a day, and every hour while a model in use has no price there yet.

## `extension_pages`

Extensions' pages are served over plain HTTP on a port of their own, a free one unless `listen` names
it. When you open the panel by a name other than `localhost`, set `url` to the address at which the
browser reaches the pages, such as `https://pages.example.com`.

## `tools`

`env` gives core the environment variables that move a coding tool's settings, for a core that does
not see your shell: `{"CODEX_HOME": "/home/you/.codex-work"}`. Core reads `CLAUDE_CONFIG_DIR`,
`CODEX_HOME`, `XDG_CONFIG_HOME`, `PI_CODING_AGENT_DIR`, `PI_CONFIG_DIR`, `OMP_PROFILE`, `PI_PROFILE`,
`HERMES_HOME`, `GROK_HOME`, `GEMINI_CLI_HOME`, `CRUSH_GLOBAL_CONFIG` and `T3CODE_HOME`. Folders are
absolute paths, except `PI_CONFIG_DIR`, a folder name in your home folder.
[Files and folders](../internals/coding-tools.md#files-and-folders) says which tool uses which.

## `tls`

`enable: true` serves `listen` over HTTPS with the PEM files `cert` (the certificate, then its chain)
and `key`. Core does not start when they do not load, and picks up a renewed certificate in the same
files by itself.

## `usage` and `logs`

`usage` has `enabled`, `keep_days`, `max_events` and `max_age_ms`. `logs` has `to_file`,
`request_log`, `error_logs_max_files` and `max_total_size_mb`.
[How long records are kept](../user/usage.md#how-long-records-are-kept) says what each does.

## Environment variables

| Variable | What it does |
| --- | --- |
| `PLUXY_HOME` | The folder of the config and core's data. An absolute path |
| `PLUXY_URL` | Core's address for the `pluxy` commands |
| `PLUXY_MANAGEMENT_KEY` | The management key for the `pluxy` commands |
| `PLUXY_INIT_PORT` | The port written to a first config. `0` picks a free one |
| `PLUXY_INIT_LISTEN` | The whole `listen` address written to a first config. One that is not loopback also turns on `management_allow_remote` |
| `PLUXY_INIT_PAGES_LISTEN` | The `extension_pages.listen` written to a first config |
| `PLUXY_TAILSCALE` | The full path of the `tailscale` program, when pluxy does not find it |

The variables for a first config apply when `pluxy serve`, `pluxy setup` or `pluxy service install`
writes it. `pluxy init` takes `--port` instead.

Downloads by core follow `HTTP_PROXY`, `HTTPS_PROXY` and `NO_PROXY`. Core starts extensions with a
cleared environment and sets `PLUXY_SOCKET`, `PLUXY_EXTENSION_ID` and `PLUXY_PROTOCOL_VERSIONS` for
them ([protocol.md](protocol.md)).

pluxy's own tests set `PLUXY_TEST_LOGIN_HOSTS`, `PLUXY_TEST_GITHUB_URL`, `PLUXY_TEST_GIT_FILE`,
`PLUXY_TEST_CHECK_INTERVAL_MS` and `PLUXY_TEST_TIME_SCALE`. Leave them unset.

## Reloading

Core reloads the config when the file changes, on `pluxy reload`, on `SIGHUP` (Linux and macOS), and
after each change from the panel, the app or a command. Running requests finish on the config they
started with. If the new config is not valid, core keeps the running one, and `pluxy status` says why.

Everything applies at once except:

- `listen` and `tls` edited in the file, which wait for `pluxy restart`. To move core at once, use
  `pluxy settings set listen=<address>`. After a change of `tls.enable`, commands on core's computer
  still reach it over the old scheme until then;
- `credentials_dir`, `packages.dir` and `extension_pages.listen`, which cannot change while core runs.
  Stop core first.

`pluxy serve -safe-mode` starts core without extensions, so you can repair a config or a package that
stops core from working. To leave safe mode, stop core with Ctrl-C in its terminal and run the same
command without `-safe-mode`. Keep any other options, such as `-config`. If a service starts core with
`-safe-mode`, remove the flag from its startup command and restart the service. `pluxy restart` keeps
safe mode on.

## config.yaml with CLIProxyAPI key names

Core reads a config named `*.yaml` or `*.yml` with
[CLIProxyAPI](../user/switching-from-cliproxyapi.md#run-pluxy-on-cliproxyapis-configyaml)'s key names.
At each load it logs the settings pluxy does not use; the tables at the top of
`internal/legacy/config.go` give the status of every key. What differs from JSON:

- `management.secret-key` is `management_key`, and `access.api-keys` is `client_keys`. Both are
  required.
- Keys that only pluxy has keep their JSON names, such as `packages`, `extensions` and `agent_keys`.
- Provider key sections become accounts of the matching pluxy extensions, which must be installed.
- A conversation stays on one account only with `routing.session-affinity: true`.
- Fallback chains cannot be written. Core makes them for model names that several providers serve.
- Key names match only in the letter case CLIProxyAPI uses, and its environment variables and `.env`
  file are not read.
