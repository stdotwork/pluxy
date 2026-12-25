# pluxy extension protocol

Version 0.72.

This document specifies the contract between pluxy core and the programs that packages bring, and
the formats of packages and the registries that list them. Everything pluxy can do beyond its core
comes through it: providers, rules, hooks, listeners, routing strategies, virtual models, UI
pieces, commands and themes.

The [Go SDK](../../sdk) (`github.com/stdotwork/pluxy/sdk`) implements the extension side, and the
conformance kit (`github.com/stdotwork/pluxy/sdk/conformance`) checks a program against this
document. [extensions.md](../develop/extensions.md) is the guide to writing a package; this page is
the reference.

## Overview

```
client ──HTTP──▶ core ──one local socket connection per call──▶ extension ──▶ upstream
                      ◀── stream of typed frames, ending in finish or error ──
```

- Core starts the program. The program says which protocol version it speaks and where it
  listens, and core connects to it.
- Each call opens a new connection. Core writes one call frame; the program answers with a stream
  of frames and closes the connection. There are no per-token round trips.
- Closing the connection cancels the call.
- A call has exactly one terminal outcome: a `finish` or an `error`. A connection that ends without
  one is an error, never a success.
- Three kinds of connection stay open longer: a [session](#sessions) carries one request (turn)
  after another; the [attach connection](#the-attach-connection) is open while the program runs and
  carries settings, events and host calls; [hook connections](#hook-connections) carry hook and
  route calls one after another.

### Terms

| Term | Meaning |
| --- | --- |
| core | The pluxy proxy process. |
| package | A folder with a manifest, `pluxy-extension.json`, and the files it names. |
| program, extension | The executable a package runs, if any. |
| provider | A program that serves model requests by calling an upstream service, and may sign in to accounts. |
| upstream | The service a provider calls, such as a model vendor's API. |
| account | One credential and its settings, owned by one provider. |
| client | The coding tool or other HTTP client that sends requests to core. |

### Conventions

- The key words MUST, MUST NOT, SHOULD and MAY are used as in
  [RFC 2119](https://www.rfc-editor.org/rfc/rfc2119).
- JSON fields are optional unless marked required. Readers MUST ignore fields they do not know.
- Times are Unix seconds unless the field name ends in `_ms` or the text says otherwise. Durations
  ending in `_ms` are milliseconds.
- "(0.N)" after a field, value or operation means minor version N added it. Unless a section says
  otherwise, core sends it only to a program whose `describe` reports `protocol_minor` N or more,
  and ignores it from a program that reports less. See [Versioning](#versioning).
- Sizes: KiB is 1024 bytes, MiB is 1024 KiB.
- "Removes secrets" means core redacts as described under [Secrets](#secrets).

## Packages

### Package manifest

A package is a folder with a manifest named `pluxy-extension.json` at its top:

```json
{
  "manifest_version": 2,
  "id": "acme/openai-gateway",
  "version": "0.1.0",
  "title": "Acme gateway",
  "summary": "Models behind Acme's OpenAI-compatible gateway.",
  "requires": {"core": "0.40.0"},
  "protocol": [0],
  "programs": {
    "linux/amd64": "bin/gateway-linux-amd64",
    "darwin/arm64": "bin/gateway-darwin-arm64"
  }
}
```

| Field | Meaning |
| --- | --- |
| `manifest_version` | Required. The manifest format: `0`; `1`, which adds app contributions; or `2`, which adds `requires`, `permissions` and `contributes`. Core reads all three. A core that does not know a package's version refuses it, so a package never installs on a core that would drop what it adds. |
| `id` | Required. `publisher/name`: lower-case letters, digits, `-` and `.`. |
| `version` | Required. Chosen by the publisher: 1 to 64 letters, digits, `.`, `+`, `_` and `-`, starting with a letter or digit. Core compares versions only for equality. |
| `protocol` | The protocol major versions the program speaks; core picks one it also speaks. Required when the package has a program. |
| `programs` | The program to run per platform, keyed by Go's `GOOS/GOARCH`. Paths are relative to the manifest's folder and MUST NOT leave it. Required when the package has a program. |
| `title` | (0.21) The package's name for people, a few words such as `Claude`. One line, at most 80 characters. Required in version 2. `pluxy-pack` refuses to pack a provider, or an app tool that sets `summary` or `"kind": "client"`, without it. |
| `summary` | (0.21) One sentence saying what the package adds, for someone who does not know the provider. One line, at most 300 characters. Required as `title` is. |
| `kind` | (0.21) Versions 0 and 1 only: `provider` (the default for a manifest with `protocol`) or `client`, an app tool that points a coding client at core. Version 2 has no `kind`: core works out a package's [kinds](#kinds) from what it declares. |
| `requires` | Version 2. What the package needs of core. `core` is the oldest core version it runs on, as `1.2.3`; an older core refuses to install it. A build with no release version, such as a source build, does not check. Core refuses a key it does not know. |
| `permissions` | Version 2. What the program may read and do through [host calls](#host-calls) and [events](#events-and-host-calls): any of `accounts.read`, `quota.read`, `usage.read`, `notify`, `generate` and `routing.write`. Core refuses any other name, shows them before an install, and refuses a call or event the package did not list the permission for. |
| `contributes` | Version 2. What the package adds, by kind ([Contributions](#manifest-version-2)). |
| `ui` | Pages the panel shows for the package, with their own `version`. Core serves them on a separate origin (`internal/pages/pages.go`); `ui/kit/extensions/channel.ts` defines the page channel. Needs a program. |
| `config` | The schema of the package's settings, with its own `version`; the panel draws a form from it, and `internal/extconfig/schema.go` defines what it may hold. A program that lists `attach` gets the values over its [attach connection](#the-attach-connection). Needs a program. |

The package version, manifest version, protocol version and the versions of `ui` and `config` are
independent.

In versions 0 and 1, core ignores `contributes`, `requires` and `permissions`. Version 1's app
contributions (the `app` section) are checked by the desktop app (`desktop/src-tauri/src`) and
change no operation or frame. Core installs a coding-tool add-on (`"kind": "client"` with a native
`app` section, programs and operations, and no `protocol`, `programs`, `ui` or `config` at the top
or in `app`), verifies its platform archive and app program, and does not start it as an extension
program. Core refuses every other app-only package (such as a `web` tier, or a native tool without
`"kind": "client"`), and uses only the provider part of a mixed package.

### Manifest version 2

A version 2 package declares what it adds under `contributes`, so core can check and show it before
anything runs. A package may contribute and have a program, or contribute alone with neither
`protocol` nor `programs`; core then starts no process for it, and the package MUST contribute
something and MUST NOT have `ui` or `config`.

```json
{
  "manifest_version": 2,
  "id": "acme/themes",
  "version": "1.0.0",
  "title": "Acme themes",
  "summary": "Two dark themes.",
  "contributes": {"themes": ["themes/*.json"]}
}
```

| Contribution | Kind | Needs a program | Content |
| --- | --- | --- | --- |
| `themes` | `theme` | no | At most 32 file patterns ([Themes](#themes)). |
| `rules` | `rules` | no | (0.40) At most 64 [rules](#rules). |
| `rules_budget_ms` | | no | (0.40) The time a request may spend in the package's rules, 1 to 2000 (default 50). Only with `rules`. |
| `hooks` | `hook` | yes | (0.41) At most 32 [hooks](#hooks). |
| `events` | `listener` | yes | (0.42) At most 32 [event types](#listening-to-events), each a string, each with its permission listed. |
| `routing` | `strategy`, `virtual_model` | yes | (0.43) `strategies` and `models`, at most 16 [routers](#routing-strategies-and-virtual-models) each. |
| `pieces` | `piece` | for source `program` | (0.44) At most 32 [UI pieces](#ui-pieces). |
| `pieces_version` | | | (0.44) The pieces' format; `0` is the only one. Only with `pieces`. |
| `commands` | `command` | yes | (0.45) At most 32 [commands](#commands). |

Core refuses a key under `contributes` it does not know, so a misspelled or newer kind is never
ignored: `contributes.widgets: this core does not know this kind of contribution (it reads:
commands, events, hooks, pieces, routing, rules, themes)`.

### Kinds

A package's kinds say what it adds. Core works them out from the manifest, never from a field that
names them, and `GET /packages` lists them
([management-api.md](management-api.md)).

| Kind | Declared by | What runs |
| --- | --- | --- |
| `provider` | `protocol` and `programs` (or `"kind": "provider"` in version 0 or 1) | The program, which core [starts](#starting-and-the-handshake) and sends calls. |
| `quota_reader` | A `provider` whose `describe` lists `quota` and not `generate` | As a provider, but core sends it no requests: it signs in to accounts and reads their [quota](#quota), and every account of it is `quota_only` ([config.md](config.md)). Core works this out from the `describe` reply it keeps, so a registry index and the manifest still say `provider`. |
| `theme` | `contributes.themes` | Nothing: core reads the files. |
| `rules` | `contributes.rules` | Nothing: core runs the [rules](#rules). |
| `hook` | `contributes.hooks` | The program, kept running, sent [hook calls](#hooks). |
| `listener` | `contributes.events` | The program, kept running, sent [events](#events-and-host-calls) on its attach connection. |
| `strategy` | `contributes.routing.strategies` | The program, kept running, sent [route calls](#route-calls). |
| `virtual_model` | `contributes.routing.models` | As `strategy`. |
| `piece` | `contributes.pieces` | For core-sourced pieces, nothing. For program-sourced pieces, the program, started on the first [`ui.data`](#uidata) call and stopped when idle. |
| `command` | `contributes.commands` | The program, started when a [command](#commands) runs and stopped when idle. |
| `client` | `"kind": "client"` with a native `app` section (version 1) | Nothing in core: it installs the package and verifies its app program for this platform. |

A package that declares hooks, events, routing, program-sourced pieces or commands is not a
`provider`, even with a program. `config` and `ui` belong to the package rather than to one kind.

### When a program runs

Core starts a package's program once when the package is installed, upgraded, turned on, or its
files change, to check its handshake and read its `describe` reply; then it stops it and keeps
that reply. After that, core starts the program on the first call that needs it, also after a
restart of core, and checks that its `describe` reply is the one it kept. It stops a program that
has had no call for the package's `idle_stop_ms` (10 minutes by default,
[config.md](config.md)), closing its attach connection with it; a later call starts it
again with the current settings.

The kinds that must answer the moment a request or event arrives keep their program running while
the package is enabled: hooks, listeners, routing strategies and virtual models. A package that
only contributes data runs no program.

## Transport

### Framing

Every frame is a 4-byte big-endian unsigned length followed by that many bytes of UTF-8 JSON. A
frame MUST NOT exceed 64 MiB; a reader that sees a larger length treats the connection as broken.
Every JSON frame has a `type`.

A *raw frame*, used only by [hooks](#hook-connections), is a 4-byte big-endian length and that many
bytes with no JSON around them, under the same limit.

An extension bounds what it adds beside an upstream body it passes on in `raw`, and what it
collects over a reply (citations, sources, code runs, media). When the body or the text of one
event would make a frame too long:

- A `text.delta`, `reasoning.delta` or `tool_input.delta` event that would take more than the limit
  less 1 MiB MAY go as several events of the same type and `index`, each `delta` at most 4 MiB and
  cut only between characters. The first keeps every other field of the event, `raw` included; the
  others carry only `type`, `index` and `delta`.
- On a call or turn with `raw_parts` (0.49), an event that still would not fit and whose `raw` is
  longer than 4 MiB sends that `raw` first, in [`raw.part`](#events) events, and then goes without
  it.
- A piece of an [endpoint](#endpoint) body longer than 4 MiB goes as several pieces.

An extension MUST NOT send a frame that would still overflow, such as an event with a long `raw` on
a call without `raw_parts`. It sends a small `error` in its place. That `error` ends the reply, the
login or the call; the connection stays usable, so a session goes on to its next turn.

The Go SDK does all of this. It replaces an overflowing frame with an `error` of code `internal`
whose message names the frame's type and size, for every frame of a reply (an event, the `native`
piece of a body held back until `finish`, a `diagnostic`), for `login.prompt` and `login.done`, and
for the results of `refresh`, `lease`, `models`, `check` and `quota`. A handler whose own write
overflowed gets the same error back, and later writes of that reply or login fail; a frame the SDK
writes after the handler returned (`login.done`, a result) is replaced by the `error` alone. An
`alive` frame cannot overflow.

### Starting and the handshake

Core starts the program with a cleared environment. It sets only `PATH` (and `SYSTEMROOT` on
Windows) and these variables:

| Variable | Value |
| --- | --- |
| `PLUXY_PROTOCOL_VERSIONS` | The protocol major versions core speaks, comma-separated, such as `0`. |
| `PLUXY_SOCKET` | The path of the Unix socket the program MUST listen on. Its folder is private to this process. The path is at most 107 bytes: core makes the folder in the temporary folder, or in `/tmp` (`%PUBLIC%` on Windows) when the temporary folder's path is too long. |
| `PLUXY_EXTENSION_ID` | The manifest's `id`, for logs. |
| `TZ` | Only when core's own environment holds it (empty included), so the program reads local time in core's time zone. |
| `PLUXY_TEST_LOGIN_HOSTS` | Only when core's environment holds it; only tests set it. With `1`, an extension MAY take the address of its provider's login or token endpoint from an account's settings, so a test can point it at a fake provider. Without it, the extension MUST use the provider's own hosts: an account's settings must not decide where a login's codes or a refresh token are sent. `sdk.TestLoginHost` applies the rule. |
| `PLUXY_TEST_TIME_SCALE` | Only when core's environment holds it; only tests set it. A whole number above 1 that divides the waits of extensions that wait minutes (the cache keeper's tick, warm-up interval and the hold after a window-starting request). |

The program then:

1. Picks the highest version that is in `PLUXY_PROTOCOL_VERSIONS` and that it speaks. If there is
   none, it writes the reason to stderr and exits with a non-zero status, without a handshake line.
2. Listens on `PLUXY_SOCKET`.
3. Writes one handshake line to stdout and keeps running:

   ```
   pluxy|0|unix|/path/from/PLUXY_SOCKET
   ```

   The fields are a fixed marker, the chosen version, the network type and the address.

A program started without `PLUXY_PROTOCOL_VERSIONS` was not started by pluxy: it SHOULD say so on
stderr and exit with a non-zero status.

Core waits 10 seconds for the handshake line, counted from when the program is running. It then
sends [`describe`](#describe), under the same deadline, and checks that the reply's `id` matches the
manifest. A program that lists `attach` then gets its [attach connection](#the-attach-connection),
also under that deadline. These are the only limits on starting; the work itself is bounded by an
account's [timeouts](#timeouts), by [alive frames](#alive-frames), and by core's limits on calls
that are not streamed.

### Program output

Core logs what the program writes to stderr, and anything it writes to stdout after the handshake
line, prefixed with the extension ID. A program MUST NOT write credentials there. Core removes the
secrets it knows of from these lines:

- While a `refresh`, `lease` or `login` runs, core holds each line that arrives and logs it once
  every such call that was running when the line arrived has ended, so the new credential is
  removed too. A line that arrives when none runs is logged at once.
- When such a call ends without a credential (it fails, times out, or the program stops), the lines
  held for it are left out, with a note saying so.
- At most 1 MiB is held, counting 64 bytes per line besides its text; past that, the rest is left
  out with notes. When more than 256 credentials are replaced while lines are held, all held lines
  are left out, with notes. No line is held longer than 15 minutes, the longest a login may run.
- Core never logs settings, and removes secret settings from these lines
  ([The attach connection](#the-attach-connection)).

### Shutdown

Core closes the program's stdin to ask it to stop. The program stops accepting calls, ends the
calls it is running and exits. Stdin also closes when core dies, so a program that follows this
rule never outlives its core.

Core starts each program in a process group of its own (on Windows, a job object) and kills the
whole group if the program is still running 5 seconds later. Once the program has exited, for any
reason, core kills what is left in its group. On Unix a process that moves itself to another
process group or session (`setsid`, `setpgid`) escapes this; on Windows the job still holds it.

Core removes the folder of `PLUXY_SOCKET` when the program exits. When core is killed first, the
folder stays. On Unix, the first time core starts an extension, it removes such folders from the
temporary folder (and from `/tmp` when it put sockets there): those named `pluxy-ext-` and digits,
owned by the same user, last changed more than an hour ago, and holding no socket or a socket that
refuses a connection. On Windows it removes none, since it cannot check a folder's owner.

### Restarts

A program MUST NOT count on a long life. Each program sees one start, its calls and one stop.

- Core stops a program that has had no calls for a while and starts it again for the next call
  ([When a program runs](#when-a-program-runs)).
- When a new version of a package is installed, core starts the new program beside the old one,
  sends new calls to the new one, and asks the old one to stop once its calls have ended (or at a
  deadline).
- A program that exits on its own is restarted after a backoff. One that keeps crashing is
  quarantined; core then tries one start after a wait that doubles with each try that fails
  (`restart` in [config.md](config.md)).

## Calls

Core opens a connection and writes one call frame:

```json
{"type": "call", "id": "c-17", "op": "generate", "account": {...}, "request": {...}}
```

| Field | Meaning |
| --- | --- |
| `id` | The call's ID, for logs and traces. Unique among the frames and calls core sends one program. |
| `op` | The operation (below). |
| `account` | The [account](#accounts) to use. For `login`: the account being signed in to, with `id`, `settings`, `proxy_url` and `headers` but no `credential`. |
| `request` | For `generate`, `count_tokens` and `endpoint`: the [request](#the-request). |
| `login` | For `login` and `login_file`: what to sign in with ([Login and refresh](#login-and-refresh)). |
| `session` | For `session`: what kind of session to open ([Sessions](#sessions)). |
| `capture` | (0.13) For `generate`, `count_tokens` and `endpoint`: true when core asks for [upstream capture](#upstream-capture). |
| `payload` | (0.14) For `generate`, `count_tokens` and `endpoint`: the [payload rules](#payload-rules) that apply. |
| `alive` | (0.23) For `generate`, `count_tokens` and `endpoint`: true when core takes [alive frames](#alive-frames). |
| `native_only` | (0.27) For `generate`: true when the request comes without its parsed form ([Native-only calls](#native-only-calls)). |
| `raw_parts` | (0.49) For `generate`: true when core takes [`raw.part`](#events) events. |
| `settings`, `generation` | (0.39) For `attach`: the package's settings and the config revision ([The attach connection](#the-attach-connection)). |
| `command` | (0.45) For `command`: the command to run ([Commands](#commands)). |
| `refresh_reason` | (0.56) For `refresh`: why core renews the credential ([`refresh`](#refresh)). |
| `reset` | (0.57) For `use_reset`: the reset to spend ([Banked resets](#banked-resets)). |

Boolean fields that are absent are false.

### Operations

Core sends an operation only to a program whose `describe` lists it in `operations` and reports at
least the operation's minor version. A program that gets an `op` it does not know answers an `error`
with code `unsupported`.

| `op` | Minor | Reply |
| --- | --- | --- |
| [`describe`](#describe) | 0 | `describe.result` |
| [`generate`](#generate) | 0 | [Events](#events), ending in `finish` or `error` |
| [`login`](#login) | 0 | `login.prompt` frames, then `login.done` or `error` |
| [`refresh`](#refresh) | 0 | `refresh.done` or `error` |
| [`session`](#sessions) | 0.1 | `session.ready` or `error`, then turns |
| [`count_tokens`](#count_tokens) | 0.2 | Events |
| [`models`](#models) | 0.3 | `models.result` or `error` |
| [`check`](#check) | 0.4 | `check.result` or `error` |
| [`quota`](#quota) | 0.5 | `quota.result` or `error` |
| [`endpoint`](#endpoint) | 0.7 | Events carrying a body |
| [`attach`](#the-attach-connection) | 0.39 | `attach.ready` or `error`; the connection stays open |
| [`hook`](#hook-connections) | 0.41 | None; `hook.call` and `route.call` frames follow |
| [`command`](#commands) | 0.45 | `command.out`, `command.err`, then `command.exit` or `error` |
| [`login_file`](#login_file) | 0.47 | `login_file.result` or `error` |
| [`lease`](#lease) | 0.52 | `lease.done` or `error` |
| [`use_reset`](#banked-resets) | 0.57 | `reset.result` or `error` |

A program that makes [routing decisions](#routing-strategies-and-virtual-models) also lists `route`
(0.43); route calls travel on hook connections and have no `op` of their own.

A reply of one frame (a `*.result`, `*.done` or `error`) is followed by the program closing the
connection.

### `describe`

```json
{"type": "describe.result", "info": {"id": "acme/openai-gateway", "version": "0.1.0", "protocol": 0, "protocol_minor": 72, "operations": ["generate", "models"]}}
```

| `info` field | Meaning |
| --- | --- |
| `id` | Required. MUST equal the manifest's `id`. |
| `version` | The program's version. |
| `protocol` | Required. The major version from the handshake. |
| `protocol_minor` | (0.1) The minor version the program implements. Absent means 0. |
| `operations` | Required. The operations the program serves (table above). A provider whose operations include `quota` and not `generate` is a [quota reader](#kinds). |
| `login_methods` | With `login`: the program's ways of signing in ([Login and refresh](#login-and-refresh)). |
| `commands` | (0.45) With `command`: the names of the commands the program runs. |
| `native_parser` | (0.27) Above 0: the program takes [native-only calls](#native-only-calls), and parses them with this version of core's parsers. |
| `catalogue`, `payload_channel`, `model_lists`, `keeps_lite_output` | (0.47) [What a provider declares](#what-a-provider-declares). |
| `credential` | (0.54) What the provider declares about its credentials. |
| `endpoint_formats` | (0.59) The endpoint formats the provider serves. |

#### What a provider declares

A provider tells core in `describe` what core would otherwise have to know about it by its ID:

```json
"catalogue": {"providers": ["google"], "when": [{"setting": "vertex", "providers": ["google-vertex"]}]},
"payload_channel": "gemini",
"model_lists": ["codex.models"],
"keeps_lite_output": true,
"credential": {"public": ["account_id", "base_url"], "key_prefixes": ["sk-proj-", "sk-"]},
"endpoint_formats": ["openai.images.generations", "gemini.rest"]
```

| Field | Meaning |
| --- | --- |
| `catalogue` | (0.47) Where core's model catalogue, a copy of [models.dev](https://models.dev/api.json), finds the context lengths, output limits and prices of the provider's models. `providers` are models.dev provider keys, searched in order. `when` replaces them for an account whose settings hold a member: the first entry whose `setting` is a top-level member of the account's settings, other than `null`, gives the `providers`. `any: true` says the accounts may serve any provider's models: core searches every provider its catalogue keeps (only those pluxy's own extensions name) and prices none of them. Without `catalogue`, core finds nothing. The copy built into core holds the providers pluxy's own extensions name; when an installed extension names another key, core refreshes its catalogue at once and keeps that key too (`models.catalogue_refresh`). |
| `payload_channel` | (0.47) The name a [payload rule](#payload-rules)'s `protocol` matches the provider's calls by, such as `openai`. Default: the part of the ID after its last `/`. Core sends `gemini.rest` and `gemini.interactions` calls, and Gemini requests that use a cache, file or interaction, only to providers whose channel is `gemini` ([Gemini interactions and resources](#gemini-interactions-and-resources)). |
| `model_lists` | (0.47) The native formats of client model lists the provider writes, such as [`codex.models`](#codexmodels). Core sends a client's request for one to the first account of a provider that lists its format. |
| `keeps_lite_output` | (0.47) A turn of a Responses-lite client (the request's `x-openai-internal-codex-responses-lite` header, or its `client_metadata` member `ws_request_header_x_openai_internal_codex_responses_lite`, is `true`) on a [Responses WebSocket](#openairesponses-sessions) gets the output of its final event as the provider sent it. Otherwise core fills an empty `output` of a lite turn's final event from the turn's finished items. |
| `credential` | (0.54) What the provider declares about its credentials (below). Without it, every value is secret and no key has a public prefix. |
| `endpoint_formats` | (0.59) The `native.format` names of the [endpoint](#endpoint) calls the provider serves. Core sends an endpoint call only to accounts of providers that list its format, so a call on a resource core does not know (a video poll, a file) asks only providers that could have it; when none has an account for it, the client gets 404. A provider that lists none is sent every endpoint call. |

`credential` has three lists. In each, an entry that is empty, longer than its limit, or (for
prefixes) holds a byte other than an ASCII letter, digit, `-`, `_` or `.` declares nothing.

| `credential` field | Meaning |
| --- | --- |
| `public` | Top-level members of a credential's `data` whose values are not secret, such as an account ID, a project ID or a base URL; core and the Go SDK leave them in what a call sends back. Only a string, number, boolean or `null` value becomes public: an object or array stays secret, and so does a value whose name `protocol.SecretName` counts as a secret's (such as `id_token` or `private_key`) unless it is an absolute URL. An absolute URL keeps its user name, password and secret parameter values of 8 bytes or more secret. A name longer than 64 bytes, or `api_key`, `access_token` or `refresh_token`, declares nothing, and a credential's own fields stay secret. Never name a member that holds a token, a key, a private key or a JWT. |
| `key_prefixes` | Public prefixes (at most 32 bytes) of the keys and tokens the upstream issues, such as `sk-proj-`. Core uses them only for the secrets of this provider's own accounts ([Secrets](#pieces-of-secrets-in-error-text)). |
| `token_prefixes` | (0.68) Public prefixes (at most 32 bytes) of sign-in tokens a person may have stored as an `api_key` credential, such as Claude's `sk-ant-oat` setup tokens. Core reads a stored `api_key` credential with no `data` whose key starts with one as the `oauth` credential a login would have stored for that token (the token as `access_token`, nothing to renew), so it lists and routes as a subscription and is sent to the provider that way. The stored credential is not changed. |

A [login method](#login-and-refresh) may also take a credential file (`file`), which core reads with
[`login_file`](#login_file).

## Accounts

```json
{
  "id": "openai-main",
  "settings": {"base_url": "https://api.openai.com/v1"},
  "credential": {"kind": "api_key", "api_key": "sk-..."}
}
```

| Field | Meaning |
| --- | --- |
| `id` | The account's ID in core's configuration. |
| `settings` | Provider-specific settings, passed through as configured. |
| `credential` | The credential for this call (below). |
| `proxy_url` | (0.11) The proxy every upstream request of this call goes through ([Proxy](#proxy)). Absent: no proxy. |
| `headers` | (0.12) Extra HTTP headers every upstream request of this call carries ([Headers](#headers)). |
| `timeouts` | (0.22) Upstream request limits ([Timeouts](#timeouts)). Absent: the extension's defaults. |

A program only ever receives its own accounts: core stores each credential with the ID of the
extension that created it and never sends it to another.

| Credential field | Meaning |
| --- | --- |
| `kind` | Required. `api_key`, `oauth`, or a kind of the provider's own. Core routes by it: without a fallback chain, a request moves only between accounts of one provider and one kind, so give a subscription's credential `oauth` (or a kind of your own) and a pay-per-use key `api_key`, however the person signed in. |
| `api_key` | For `api_key`: the key. |
| `access_token`, `refresh_token` | For `oauth`: the tokens. |
| `expires_at` | When the access token stops working. Absent when it does not expire or is not known. |
| `refresh_at` | When core should renew the credential. Absent: 5 minutes before `expires_at`. A provider whose tokens are best renewed well ahead (days, for some) sets it. |
| `data` | A JSON object of anything else the provider needs (an ID token, a service-account key, an account ID). Core stores it and passes it on without reading it. Every value in it is secret except the members the provider declares public ([`credential`](#what-a-provider-declares)). |

A call may carry a [lease](#lease) in place of the stored credential: an access token or key and the
`data` calls need, with no refresh token. Make calls with it as with any other credential. Core never
sends a lease to `refresh`.

### Proxy

`proxy_url` is an `http://`, `https://`, `socks5://` or `socks5h://` URL:
`scheme://[user:password@]host[:port]`. The extension MUST send every upstream request and connection
of the call through it: model requests, WebSocket handshakes, token renewals in `refresh`, and
everything a `login` sends (token exchange, device polling).

- An `http` or `https` proxy gets plain HTTP requests in absolute form and a `CONNECT` tunnel for
  TLS. A SOCKS5 proxy gets a `CONNECT` to the target; with `socks5h` the proxy resolves the target's
  host name (Go's `net/http` lets it resolve the name for `socks5` too).
- The user name and password authenticate to the proxy (HTTP Basic in `Proxy-Authorization`, or
  SOCKS5 user/password) and are secret: never log or show them.
- An extension that cannot use the proxy fails the call rather than send it without one.

Core decides the proxy; the extension never chooses one. Core sends the account's own `proxy_url`
setting, else core's global `proxy_url`; an account set to `direct` or `none` gets none. A `login`
that adds a new account carries the `proxy_url` the request to add it named, else the global one. The
request that starts a sign-in may name a proxy for that sign-in alone (`login_proxy_url` in the
[management API](management-api.md)); the `login` call then carries it instead (absent for
`direct` or `none`), and later calls do not.

Older extensions: core fails a call that has a proxy itself, with `unsupported` and scope
`credential`, when the program reports below 0.11, so routing moves on and the traffic never leaves
without the proxy.

In Go, `sdk.Upstream` sends requests made with the handler's context through the call's proxy. Only
clients wrapped in `sdk.Upstream` honour it; a client that is not, such as `http.DefaultClient`,
sends direct, so wrap them all. The SDK answers a call that carries a proxy with `unsupported` (scope
`credential`, retryable), without running the handler, when the process has created no
`sdk.Upstream` transport.

### Headers

`headers` is an object of header name to value, such as `{"X-Gateway-Key": "..."}` for a gateway in
front of the provider. The extension MUST send each of them on every upstream request and connection
of the call, the same set `proxy_url` covers.

- A configured header replaces the extension's own value for that name, letter case aside; the
  extension's other headers stay.
- (0.40) An empty value means the extension sends no header of that name, letter case aside,
  including one it would set itself. Such entries come only from an `attempt` [rule](#rules), never
  from an account's config; core leaves them out for a program below 0.40.
- A request to a URL an upstream reply names on another host, such as a finished video's download
  URL, goes through the account's proxy but without these headers (`sdk.WithoutAccountHeaders`), so
  a gateway key is not handed to that host.
- Core never sends `Host`, `Content-Length`, `Transfer-Encoding` or `Connection`, two names that
  differ only in letter case, an empty value from config, or a value with a line break or another
  control character: its config load refuses them.
- An account header that copies a header from the client's request (`$` and its name) is filled in
  by core before each call: a `generate`, `count_tokens`, `endpoint` or `session` call made for a
  client's request carries the client's value, and a header the client did not send is left out, as
  is every such header on any other call. The headers of one account can differ from call to call,
  so read them from each call.
- The value of a header whose name is about authentication is secret: never log or show it. A name
  is about authentication when it holds `auth`, `key`, `token`, `secret`, `cookie`, `session`,
  `password`, `passwd`, `passphrase`, `signature`, `credentials`, `jwt` or `bearer` (letter case
  aside), when one of its words is `sig`, `sas`, `pwd` or `passcode`, or when it names a secret field
  such as `code` or `code_verifier` (`protocol.SecretName`). Core
  removes it from what a call sends back; a value shorter than 8 bytes only where it stands next to
  its name, as text shows a header (`Name: value`, `Name:value`, `Name=value`, JSON's
  `"Name":"value"`, with the name as configured, in canonical form, in lower or upper case). A value
  made of parts, such as `Bearer <token>` or a cookie list, is also removed part by part
  ([Secrets](#parts-of-a-secret)). Other values are not removed.

A `login` that adds a new account carries the `headers` the request to add it named.

Older extensions: core fails a call that has headers itself, with `unsupported` and scope
`credential`, when the program reports below 0.12.

In Go, `sdk.Upstream` sets the headers on each request made with the handler's context. On a
redirect to another host, or from `https` to `http`, it removes the headers whose names are secret,
including values the extension set itself under such names, as `net/http` does for `Authorization`
and `Cookie`. The SDK refuses a call that carries headers when the process has created no
`sdk.Upstream` transport, as it does a call with a proxy.

### Timeouts

`timeouts` holds `header_ms`, `idle_ms` and `total_ms`. Each is optional; `0` turns that limit off.
Core resolves each from the account's override and `routing.timeouts`
([config.md](config.md)).

| Limit | Default | Bounds |
| --- | --- | --- |
| `header_ms` | 60000 | The wait for HTTP response headers. On a turn on an upstream WebSocket that is already open, which has no headers, the wait for its first message (`idle_ms` when `header_ms` is 0). |
| `idle_ms` | 300000 | On a streamed upstream request: the gap between raw body bytes, or between messages on an upstream WebSocket turn. |
| `total_ms` | 600000 | On a request that is not streamed: the whole request, start to finish. `header_ms` still bounds its headers. |

A session turn gets its limits as a streamed request does. For a request that is not streamed whose
`header_ms` neither the account nor `routing.timeouts` sets, core sends the default `header_ms` on an
attempt routing could still move to another account, and leaves `header_ms` out on the last attempt
routing has (0.70; to a program below 0.70 it sends the resolved `total_ms` as `header_ms`). An
upstream request that is not streamed sends its headers only after the whole answer, so the default
would end a slow but healthy request with nowhere left to go. An upstream request the extension
streams anyway (as Codex's always is) keeps the default. The Go SDK tells the two apart by the
upstream request itself (`Accept: text/event-stream`, a `streamGenerateContent` path, or a Connect
stream); `sdk.HeaderTimeout` reads the limit and `sdk.SilentBeforeReply` makes the retry-safe
timeout.

**Before the first response byte.** A timeout that fires before any upstream response byte arrives
(no headers; for `idle_ms`, no body byte; no message on a WebSocket turn) is retry-safe, so core can
move the request to another account. The extension reports it with code `extension_timeout`, status
504, scope `endpoint` and `retryable` true: core recognises a timeout only by that code, never by
message text. After a second timeout at one upstream (accounts that send to the same upstream, as
`routing.pause_provider_after` counts them) the request tries no more accounts of that upstream and
moves to the next step of its fallback chain, or fails. A fourth timeout in one request, across
upstreams, ends it. `sdk.Retryable` reports whether an error is retry-safe.

The Go SDK records when the timer of any of the three limits cut an attempt that way (`total_ms`
only before the response headers). Whatever error the handler then returns is sent as code
`extension_timeout`, status 504, scope `endpoint`, retryable, unless the handler has sent an event or
made a later upstream request. A request sent through `sdk.TrackSend` is the exception once any of
it may have been written: the handler's own error stands, so a request the upstream may have run
(such as an xAI video create) is not moved to another account.

**Calls that create something upstream.** Core keeps to that rule for every call that makes
something upstream, whatever the extension marks: an `openai.rest` or `gemini.rest` call whose client
method is `POST` or `PATCH`, an `xai.videos.generations`, `xai.videos.edits` or
`xai.videos.extensions` call, and a `gemini.interactions` request with `"background": true`. Core
sends such a call to another account, or to the same one again, only after an error that shows the
upstream did not run it:

- an upstream status from 400 to 499;
- code `invalid_request`, `auth`, `permission`, `account_closed`, `not_found`, `rate_limit`, `quota`,
  `unsupported` or `extension_unavailable`;
- an error the extension marks retryable (it may only when the upstream certainly did not run the
  call, such as a refused connection), unless its code is `extension_timeout`, `extension_crashed`,
  `extension_protocol` or `internal`, or its upstream status is 500 or above (503 and 529 included:
  a gateway may answer one after it made the job).

Any other error, a timeout included, reaches the client: none of these providers takes an
idempotency key on such a call, and a second attempt could make the file, batch or job twice.

**After the first response byte.** A timeout ends the stream or request with an error. A
`total_ms` that fires after the response headers is not retry-safe either.

**Core's own limits.** Core bounds the calls that are not streamed itself, for every extension and
whatever the account's `timeouts` say (`0` does not turn these off): it ends a `refresh`, `lease`,
`use_reset`, `models`, `check` or `quota` call that has not finished after 1 minute, and a `login`
after 15 minutes. It closes the call's connection, logs a line that names the call and the account,
and fails the call with `extension_timeout`. A caller in core may give a call less time, as it does a
`check` (30 seconds): a `refresh`, `models`, `check` or `quota` call that runs out of that time fails
with `cancelled`, while a `login` whose deadline runs out, core's or its caller's, fails with
`extension_timeout` and logs the line.

## The request

A request is an ordered list of typed items plus options, modelled on the prompt types of Vercel's
AI SDK Language Model Specification and on the items of Open Responses.

```json
{
  "model": "gpt-4.1-mini",
  "stream": true,
  "items": [
    {"type": "message", "role": "system", "content": [{"type": "text", "text": "Be brief."}]},
    {"type": "message", "role": "user", "content": [{"type": "text", "text": "Weather in Oslo?"}]},
    {"type": "tool_call", "call_id": "call_1", "name": "get_weather", "arguments": "{\"city\":\"Oslo\"}"},
    {"type": "tool_result", "call_id": "call_1", "output": "4°C, rain"}
  ],
  "tools": [
    {"name": "get_weather", "description": "Current weather", "parameters": {"type": "object"}}
  ],
  "options": {"max_output_tokens": 200, "temperature": 0.2, "top_p": 1, "stop": ["\n\n"]},
  "native": {"format": "openai.chat", "body": {...}}
}
```

| Field | Meaning |
| --- | --- |
| `model` | The model name the client asked for (core may have renamed it for the account). |
| `stream` | Whether the client asked for a streamed reply. Core always receives events; this tells the extension how the client is served, in case the upstream call should match. |
| `items` | The conversation, in order. Absent in a [native-only call](#native-only-calls), as are `tools` and `origin`. |
| `tools` | Tools the model may call ([Tools](#tools)). |
| `options` | Generation options ([Options](#options)). |
| `native` | The client's original body and its format, when core received one: `format`, `body` and `headers` ([Native passthrough](#native-passthrough)). |
| `origin` | The request's top-level fields that have no place in the model ([Origin](#origin)). |
| `drop_policy` | What to do when building a request would drop part of this one, whether core is building it for a program below a minor version it needs or the extension is building the upstream request: `report` (default: send what can be sent and report the losses) or `reject` (refuse with `unsupported`; (0.16) the error's `dropped` names what could not be carried). |
| `caller` | (0.8, sent to every extension) A value that stands for the client key the request came with: the same for every request with that key to this extension, different for another key or another extension, and not derivable from the key (core derives it with a secret it makes at each start, so it changes when core restarts). Absent when the client sent no key. Sent with `generate`, `count_tokens` and `endpoint`. An extension that keeps state from replies across requests, such as reasoning to put back into a later turn, MUST key that state by `caller`, so one client never gets another's. |

### Items

| Type | Fields |
| --- | --- |
| `message` | `role` (`system`, `developer`, `user`, `assistant`); `content`, a list of [parts](#content-parts); `text_content`, true when the client gave the content as a plain string. |
| `tool_call` | `call_id`, `name`, `arguments` (the raw argument string, not parsed); `custom` (default false) marks a call to a custom (freeform) tool, whose `arguments` is the tool's raw input rather than JSON. |
| `tool_result` | `call_id`, `output` (string). (0.25) `content`: a list of parts, when the result holds more than text (images, files, parts core could not interpret), with `output` still holding its text parts joined; `is_error`, true when the tool reported a failure. |
| `reasoning` | `text`: reasoning text or summary the client replayed. Opaque reasoning data (an OpenAI encrypted blob, an Anthropic thinking signature) stays in `origin.raw`. |
| `native` | An item core could not interpret (a hosted tool call, Anthropic redacted thinking); `origin.raw` holds it whole, in its place in the conversation. |

Every item may also carry `id` (its identifier in the client's format) and `origin`.

Older extensions: to a program below 0.25, core sends a tool result's text only, lists the `content`
parts and `is_error` it left out as dropped losses, and refuses the request when its `drop_policy`
is `reject`.

### Content parts

| Type | Fields |
| --- | --- |
| `text` | `text`. |
| `image` | `url` (an `https:` or `data:` URL) and optional `detail`; or `file_id`. |
| `file` | One of `file_id`, `file_data` (inline) or `url`; optional `filename`. |
| `native` | `format` and `data`: a part core could not interpret, as the client sent it. |

### Tools

| Field | Meaning |
| --- | --- |
| `type` | `function` (the default), `web_search` (0.29), `code_execution` (0.30), or `native` for any other tool core could not interpret, held whole in `origin.raw`. |
| `name`, `description` | The tool's name and description. |
| `parameters` | For a function: its JSON Schema. |
| `strict` | For a function: strict schema adherence. |
| `web_search` | (0.29) For `web_search`: its settings (below). |
| `origin` | The client's tool as it came ([Origin](#origin)). |

**Web search** (0.29). A canonical provider-hosted web search tool, read from Responses
(`web_search`, `web_search_preview*`), Messages (`web_search_*`), Chat Completions
(`web_search_options`, at `origin.path: "web_search_options"`) and Gemini GenerateContent
(`googleSearch`). The client's tool stays whole in `origin`; `tool.web_search` holds the settings
more than one format can say:

| `tool.web_search` field | Meaning |
| --- | --- |
| `max_uses` | Integer: the most searches the model may make. |
| `allowed_domains` | Domains results are limited to. |
| `blocked_domains` | Domains excluded from results. |
| `user_location` | Approximate location: `type`, `country`, `city`, `region`, `timezone`. |
| `search_context_size` | Such as `low`, `medium`, `high`; carried between Chat Completions and Responses. |
| `disabled` | True when the client asked for no live web search (such as Responses `external_web_access: false`). |

**Code execution** (0.30). A canonical provider-hosted code execution tool, read from Responses
(`code_interpreter`), Messages (`code_execution_*`) and Gemini GenerateContent (`codeExecution`,
`code_execution`); Chat Completions has none. The client's tool stays whole in `origin`. No settings
(containers, file IDs, memory limits, network policies, cache control, defer loading, strict,
allowed callers) are shared across formats, so an encoder carries only the tool itself and reports
every setting its target lacks as a dropped loss.

Older extensions:

- Below 0.29, core converts every `web_search` tool to `type: "native"` with its `origin` unchanged,
  except an `openai.chat` `web_search_options` tool, which core removes from `tools` and restores
  into the request's top-level `origin.raw` under `"web_search_options"`.
- Below 0.30, core converts every `code_execution` tool to `type: "native"` with its `origin`
  unchanged; restores a Responses `tool_choice` into the top-level `origin.raw` as
  `"tool_choice": {"type":"code_interpreter"}`, clearing `options.tool_choice`; and restores a
  Messages `tool_choice` to `mode: "tool"` with its `name` (default `"code_execution"`).

### Options

Any option may be absent; absent means the client named none and the upstream's default applies.

| Option | Meaning |
| --- | --- |
| `max_output_tokens`, `temperature`, `top_p`, `stop` | As their names say. |
| `tool_choice` | `mode`: `auto`, `none`, `required`, `tool` (with `name`) or `code_execution` (0.30). `allowed` (0.26): the tool names the model may choose from, with `mode` `auto` or `required`. |
| `parallel_tool_calls` | Whether the model may call tools in parallel. |
| `response_format` | `type`: `text`, `json_object`, or `json_schema` with `name`, `description`, `schema` and `strict`. |
| `reasoning_effort` | As the client named it. |
| `thinking_suffix` | (0.2) A thinking setting from the model name (below). |
| `service_tier`, `verbosity` | (0.28) Below. |
| `candidate_count` | (0.35) Below. |
| `top_k`, `response_modalities` | (0.69) Below. |

**Tool choice code execution** (0.30). `mode: "code_execution"` is read from Responses
`{"type": "code_interpreter"}` and Messages `{"type": "tool", "name": "code_execution"}` when the
request defines a matching code execution tool. An encoder maps it where its target can force the
code tool and the code tool is sent, and drops it with a loss otherwise.

**Allowed tools.** Older extensions: a program below 0.26 cannot read `tool_choice.allowed`. Core
sends the choice without the list and keeps in `tools` only the function tools the list names, so
the model can still call only those, and refuses the request as invalid when the list names none of
them.

**Thinking suffix** (0.2). A client may name a thinking setting after the model, in brackets:
`gpt-5(high)`, `claude-sonnet-4-5(16000)`. Core takes the suffix off `model` (and off the model in
`native.body`) and puts it in `thinking_suffix`: a level (`minimal`, `low`, `medium`, `high`,
`xhigh`, `max`), `none`, `auto`, or a token budget (a whole number; `0` is `none`). The extension
applies it to its upstream request in place of any reasoning or thinking settings the request has,
also to a native body it sends unchanged: as the upstream's own effort or thinking settings for the
model, and a budget as a budget where the upstream takes one, otherwise as the level it falls in (up
to 512 tokens `minimal`, 1024 `low`, 8192 `medium`, 24576 `high`, more `xhigh`). An extension that
ignores it serves the model without the setting.

**Service tier and verbosity** (0.28). `service_tier` is the tier the client asked for: `auto`,
`default`, `flex`, `priority`, `scale`, `ultrafast`, or another value as the client wrote it. Core
reads each client format's word into it: OpenAI's `fast` stays `fast` and is the same tier as
`priority`; Messages' `standard_only` is `default`, its `auto` is `auto` and its `speed: "fast"` is
`priority`; Gemini's `standard` is `default`. `verbosity` is `low`, `medium` or `high`, from Chat
Completions' `verbosity` and Responses' `text.verbosity`. When core reads them, `origin.raw` no
longer holds `service_tier`, `verbosity`, `text.verbosity`, Messages' `speed` or Gemini's
`serviceTier`.

**Candidate count** (0.35). How many candidate replies the client asked for, from Chat Completions'
`n` or Gemini's `generationConfig.candidateCount`, set only for a whole number of 1 or more (any
other value stays in `origin.raw`). It leaves `origin.raw` when core reads it. Later candidates reach
the client as [`candidate`](#events) events. A count of 1 is the default and needs no report.

**Top-k and response modalities** (0.69). `top_k` is the number of most likely tokens to sample
from, and `response_modalities` the kinds of output asked for, from Gemini's
`generationConfig.topK` and `generationConfig.responseModalities`. `top_k` is set only for an
integer literal of 1 or more, and `response_modalities` only for a list of non-blank strings as the
client wrote them (Google spells them `TEXT`, `IMAGE` and `AUDIO`); anything else stays in
`origin.raw`. Both leave `origin.raw` when core reads them. An extension whose upstream names
modalities in its own spelling converts them itself and reports the ones it cannot send.

For each of the last three, an extension builds its upstream request from the option only where it
knows its upstream takes the same setting (a third-party upstream may refuse a field it does not
list), and otherwise reports it as a dropped loss at the client's field:

| Option | Upstream settings that take it | Loss path when dropped |
| --- | --- | --- |
| `service_tier`, `verbosity` | The upstream's own tier and verbosity fields | The client's field |
| `candidate_count` | Chat `n` and Gemini `generationConfig.candidateCount`, on models that take them | `n` or `generationConfig.candidateCount`, only for a count above 1 |
| `top_k`, `response_modalities` | `top_k` and `modalities` on a Chat Completions upstream whose API reference documents them; `topK` and `responseModalities` on Gemini | `generationConfig.topK`, `generationConfig.responseModalities` |

An extension never raises what the client pays: a paid tier is sent only when the client asked for
that tier or its equivalent, and `auto`, `default`, an absent tier and any value the upstream's
format does not name are never sent as `priority` or as a faster mode. A body sent as the client
wrote it (`native.body`) already holds all of these; `origin.raw` does not, since they leave it when
core reads them.

Older extensions:

- Below 0.28, core leaves `service_tier` and `verbosity` out, lists each as a dropped loss in the
  reply's translation report, and refuses the request when its `drop_policy` is `reject`.
- Below 0.35 (`candidate_count`) and 0.69 (`top_k`, `response_modalities`), core puts the values back
  where the client wrote them in `origin.raw` (in a Gemini `origin.raw`, for the last two), so a
  same-format body still carries them and an encoder for another format reports them as dropped
  itself. Only when it cannot put them back does core list them as dropped losses in the
  translation report, and refuse the request under `reject`.

### Native passthrough

When `native.format` is the format the extension's upstream speaks, the extension SHOULD send
`native.body` upstream unchanged instead of rebuilding a body from `items`, which keeps fields core
does not model, and send `native.headers` with it (for `anthropic.messages`, at least
`anthropic-version` and `anthropic-beta`; the client's identification headers when the upstream
should see the real client).

| `native.format` | Body |
| --- | --- |
| `openai.chat` | An OpenAI Chat Completions request. |
| `openai.responses` | An OpenAI Responses request. |
| `anthropic.messages` | An Anthropic Messages request. |
| `gemini.generate_content` | A Gemini GenerateContent request. Its model and whether it streams come from the request path, so they are in the request's `model` and `stream`. |

`native.headers` holds the client's headers that belong to the format, by lower-case name:

| Format | Headers |
| --- | --- |
| `anthropic.messages` | `anthropic-version`, `anthropic-beta`; the headers the client names itself with: `user-agent`, `x-app`, `anthropic-dangerous-direct-browser-access`, `x-claude-code-session-id`, `x-client-request-id`, the `x-stainless-*` headers of Anthropic's SDKs, `x-client-app` and `x-anthropic-additional-protection`; and Claude Code's subagent, request and remote-session headers: `x-claude-code-agent-id`, `x-claude-code-parent-agent-id`, `x-claude-code-agent-type`, `x-claude-code-request-class`, `x-claude-code-prev-tool-durations`, `x-claude-code-compaction`, `x-claude-code-context-compacted`, `x-claude-remote-container-id`, `x-claude-remote-session-id`. Send the Claude Code ones upstream only for a request that names itself as Claude Code (`anthropicmessages.IsClaudeCode`: `x-app: cli`, a `claude-cli/` User-Agent and the `claude-code-20250219` beta). |
| `openai.responses` | The headers the Codex CLI sends: `session-id`, `thread-id`, `x-codex-window-id`, `x-codex-turn-metadata`, `x-codex-turn-state`, `x-codex-beta-features`, `x-client-request-id`, `version`, `originator`, `user-agent`, `x-openai-internal-codex-responses-lite`, `x-openai-subagent` and `x-codex-parent-thread-id` (both sent in sub-agent sessions), and `x-codex-exclude` and `x-codex-exclude-stream-fields` (fields the client asks the upstream to leave out of its reply). |
| `openai.chat` | `user-agent`. |

### Origin

The request, every item, part and tool may carry `origin`: `format` (the format it came from),
`path` (where it was in the client's body, such as `messages[2]` or `input[0]`) and `raw` (a JSON
object of its fields that have no place in the model, such as a message's `name` in Chat
Completions). An encoder for `format` writes `raw` back, so those fields survive a round trip; an
encoder for another format cannot, and reports each as dropped.

### Translation report

The extension reports how it built its upstream request in the reply's `response.start`:
`response.translation` with `from`, `to`, `passthrough` (true when the client's body went upstream
rather than a body rebuilt from `items`) and `losses`. Each loss has `kind` (`approximated`: carried
in a different form; `dropped`: left out), `path` (in the client's body) and `detail`. A passthrough
body can still lose something: an extension that repairs it for its endpoint, as Codex does with a
response's history, reports what the repair changed. Everything not listed was preserved. Core logs
the losses, with what the reply had that the client's format cannot hold.

### Native-only calls

(0.27) The parsed request (`items`, `tools`, `origin`) repeats the content of `native.body`, so an
extension that sends `native.body` upstream needs only the body. Such an extension MAY declare in
`describe` that it parses the body itself, and with which version of core's parsers:
`native_parser`, an integer (`format.ParserVersion` in `format`, which the format packages raise
whenever a parser makes something else of a body it already read). Core sends a `generate` call with
`native_only: true` and no `items`, `tools` or `origin` when all of these hold:

- `native_parser` equals core's parser version. A program whose version differs, older or newer,
  gets full calls; 0 or absent means it does not parse.
- `native.format` is `openai.chat`, `openai.responses`, `anthropic.messages` or
  `gemini.generate_content`.
- `native.body` is the body core parsed the request from, or that body with its top-level `model`
  renamed for the account (except in `gemini.generate_content`, where a `model` member of the body is
  part of the request's `origin`). A body core changed in any other way, such as taking a thinking
  suffix off its model, goes in a full call.
- `native.body` is valid UTF-8 (a frame's JSON would replace an invalid byte in the parsed form's
  text, so the extension's parse could differ).

The request's other fields are core's, not the body's: `model` (which core may have renamed),
`stream`, `options`, `native`, `drop_policy` and `caller`. On `native_only`, the extension parses
`native.body` with core's parser for its format (the `format` packages; for
`gemini.generate_content`, with the request's `model` and `stream`), takes `items`, `tools` and
`origin` from the result, and keeps the call's other fields.

The Go SDK does this before the handler runs (`nativeonly.Parse` in `sdk/protocol/nativeonly`), so a
handler gets the same request as from a full call, except that when `sdk.Extension.SendsNative`
lists the call's `native.format`, the SDK does not parse and the handler gets no `items`, `tools` or
`origin`. `count_tokens` and `endpoint` calls and session turns always carry the full request.

## Events

A reply to `generate`, `count_tokens`, `endpoint` or a session turn is a stream of event frames,
modelled on the stream parts of Vercel's Language Model Specification and the streaming events of
Open Responses: a sequence of output items, each opened, filled with deltas and closed, then one
terminal event.

| Type | Fields | Meaning |
| --- | --- | --- |
| `response.start` | `response`: `id`, `model`, `created`; optional `format`, `raw`, `translation`, `headers` (0.34) | First event. `model` is the model that served the request. `format` names the upstream format the reply came from, such as `openai.chat`. `raw` is a JSON object of the upstream's reply-level fields that have no place in the model, such as `system_fingerprint`. `translation` is the [translation report](#translation-report). `headers`: [rate-limit headers](#rate-limit-headers). |
| `item.start` | `index`; `item`: `kind` (`message`, `reasoning`, `tool_call`), for tool calls `call_id` and `name`, and `reasoning_field` (0.65) | Opens output item `index`. `reasoning_field`, only for a `reasoning` item of an `openai.chat` reply, is `reasoning` or `reasoning_content`: the field the upstream carried the reasoning in. Leave it out when the reasoning came another way (think tags, `reasoning_details`). Core gives a Chat client the reasoning under that field, so the client sends it back under the name the upstream reads, and under `reasoning_content` when it is absent. |
| `text.delta` | `index`, `delta` | Text for an open `message` item. |
| `reasoning.delta` | `index`, `delta` | Reasoning text for an open `reasoning` item. |
| `tool_input.delta` | `index`, `delta` | A fragment of the argument string for an open `tool_call` item. |
| `item.end` | `index`; for a reasoning item, `opaque`: `format` and `data`; for a message item, `citations` (0.31) | Closes item `index`. [Opaque reasoning](#opaque-reasoning) and [citations](#citations-sources-and-code-runs) below. |
| `media` | `media` (0.33): `kind`, `media_type`, `data` | One image or audio part the model generated ([Media](#media)). |
| `candidate` | `candidate` (0.35): `index`, `kind`, `item`, `delta`, `call_id`, `name`, `media`, `finish` | One step of a candidate reply after candidate 0 (`index` 1 or more). `kind` is `text.delta`, `reasoning.delta`, `tool_call.start`, `tool_input.delta`, `tool_call.end`, `media` or `finish`. Candidate 0 stays on the top-level events, so a consumer that shows one candidate never mixes in the others. Usage is only on the terminal `finish`. |
| `native` | `raw` | Upstream data that has no place in the model, in the reply's `format`. For `openai.chat`: `{"choices": [...]}`, the choices after the first as the upstream sent them, or `{"audio": ...}` for audio metadata chunks. For `openai.responses` and `anthropic.messages`: an upstream stream event the model has no event for (`response.in_progress`; `ping`, `message_delta`, a thinking block's `signature_delta`). For `gemini.generate_content`: a stream chunk that produced no other event. |
| `raw.part` | `delta` (0.49) | A piece of the `raw` of the next event that is not a `raw.part` ([Large raw fields](#large-raw-fields)). |
| `finish` | `finish`: `reason`, `raw_reason`; optional `usage`, `sources` (0.31), `code_executions` (0.32), `search_queries` (0.48) | Terminal: success. |
| `error` | `error` ([Errors](#errors)) | Terminal: failure. |

`response.start`, `finish` and `error` may also carry `account_quota` (0.51) and
`account_quota_at`: the serving account's quota as the reply showed it ([Quota from
replies](#quota-from-replies)).

Older extensions: core ignores `media` and `candidate` from a program below 0.33 and 0.35, turning
such an event that has `raw` into a `native` event.

### Ordering

Core enforces these rules, and the conformance kit checks them:

- The first event is `response.start` or `error`.
- Item indexes start at 0 and go up by one with each `item.start`.
- A delta's `index` names an open item of the matching kind.
- A `native` event carries `raw`, and may come anywhere between the first and the terminal event.
- Every opened item is closed before `finish`. Items may interleave (parallel tool calls).
- Nothing follows the terminal event.
- `raw.part` events do not count: each run of them belongs to the event that follows it, which may be
  `response.start` or the terminal event.

A program that breaks a rule fails the call: core ends it with `extension_protocol`.

An `error` may come after other events, such as when the upstream stream breaks halfway. Core then
reports it to the client in the client's stream format; it never retries once bytes have reached the
client.

### Finish

Finish reasons: `stop`, `length`, `tool_calls`, `content_filter`, `other`. `raw_reason` keeps the
upstream's own value.

`finish.usage`; an absent field was not reported, which is different from zero:

| Field | Meaning |
| --- | --- |
| `input_tokens` | All input tokens, cached ones included. Anthropic counts cache reads and writes apart from its `input_tokens`; this is their sum. Gemini's `promptTokenCount` already includes cached tokens; its tool-use prompt tokens count here too. |
| `output_tokens` | All output tokens, reasoning included. Gemini counts `thoughtsTokenCount` apart from `candidatesTokenCount`; this is their sum. |
| `cached_input_tokens` | Input tokens read from a cache. |
| `cache_write_input_tokens` | Input tokens written to a cache. |
| `cache_write_1h_input_tokens` | (0.62) The part of `cache_write_input_tokens` written to a one-hour cache, which Anthropic prices at twice its input price (a five-minute write at 1.25 times); the rest are five-minute writes. Anthropic reports it as `cache_creation.ephemeral_1h_input_tokens`. Absent when the upstream does not split writes by duration. |
| `reasoning_tokens` | Output tokens spent on reasoning. |
| `cost_usd` | (0.64) What the upstream itself says the request cost, in US dollars. Report it only when the upstream states a cost in dollars. Core records it as the request's cost instead of working one out from a price, and ignores a negative, unreadable or implausibly large value. |
| `raw` | The upstream's usage object, unchanged. |

`finish.raw` carries the whole upstream body when the reply is not streamed or the upstream sent it
in one event. pluxy's provider extensions read a whole (not streamed) upstream reply up to 128 MiB,
for a `generate` call, a token count and an endpoint call alike, and answer a larger one, or one
whose `Content-Length` says so, with an `upstream` error rather than passing on part of it.

### Citations, sources and code runs

- `item.end.citations` (0.31): web citations attached to a message item's text. Each has an `http`
  or `https` `url`, optional `title`, and an optional half-open `[start_index, end_index)` range in
  Unicode code points from the start of the item's text.
- `finish.sources` (0.31): the `http` or `https` web sources (`url`, `title`) the upstream's hosted
  web searches returned in this reply.
- `finish.search_queries` (0.48): the queries those searches ran, in order, each trimmed, not empty,
  without repeats.
- `finish.code_executions` (0.32): the completed server-side code runs, each with `code` (code or
  command), `language`, `output` (text), `failed`, and `files_omitted` (non-text outputs such as
  files or images were left out). A last record with only `files_omitted` set is not a run: it
  stands for runs the reply had that are not in the list, because they passed a limit or had no
  result the extension could read (no result, an unknown shape, a run still in progress, an outcome
  the upstream left unspecified). `llm.CodeRuns` adds it once, and a client format reports it as a
  dropped loss.

| Limit | Size |
| --- | --- |
| Citations per reply, on its `item.end` events together (`llm.MaxCitationBytes`) | 4 MiB, counting each entry's `url`, `title` and 64 bytes |
| Sources and search queries per reply, on `finish` | 4 MiB, each counting its bytes and 64 bytes |
| Code runs per reply (`llm.MaxCodeExecutionBytes`) | 4 MiB |
| One run's code (`llm.MaxCodeExecutionCodeBytes`) | 1 MiB |

An extension leaves out what passes a limit and reports it as a dropped loss. When `finish.raw`,
`sources` and `code_executions` together would pass the frame limit less 1 MiB, it leaves out the
runs first (keeping the one `files_omitted` record), then the sources and search queries, with a
loss; it leaves out neither when `raw` alone passes that limit, since `raw` then goes in `raw.part`
events. `raw` already holds the sources and runs.

### Media

`media.kind` is `image` or `audio`. `media_type` is one well-formed image or audio type from core's
list (`image/png`, `image/jpeg`, `audio/wav` and the like; never `image/svg+xml`, and no parameters
after the subtype). `data` is non-empty valid base64, at most 24 MiB per part and 96 MiB per reply.
Parts beyond those limits, or with unsafe or invalid data, are dropped with a loss rather than failing
the reply. An event whose `raw` also holds the part, and so would not fit one frame, is sent as
`native` instead, with a loss. A part of a streamed upstream reply must also fit one server-sent
event (128 MiB), or the stream ends with an error. When core collects a reply to send whole to a
Gemini client and it passes 128 MiB, core leaves out the last media parts, with a loss, until it
fits.

### Opaque reasoning

`item.end.opaque` on a reasoning item is the provider's opaque record of the reasoning, which it
needs back to continue from it: for `anthropic.messages`, the thinking block's signature; for
`openai.responses`, the reasoning item's `encrypted_content`.

- A client format with a place for it carries it: a Responses client gets a thinking signature as the
  reasoning item's `encrypted_content`, and a Messages client gets a Responses reasoning item's
  encrypted content as the thinking block's signature when it is OpenAI's (a `gAAAA` blob) or tagged.
- An extension whose upstream speaks Responses but is not OpenAI tags its `openai.responses` data
  `<tag>#<blob>`, the tag being 1 to 32 lower-case letters, digits or hyphens (the xAI extension tags
  Grok's `grok`). A Messages client gets the tagged signature, which Anthropic and Gemini do not take
  for their own, and which an extension sending a Messages thinking block to any other upstream
  (Claude, Devin, Kimi, openai-compatible) drops and reports as a loss. A Responses client gets the
  blob untagged.
- An `openai.chat` opaque is tagged the same way, its blob the unpadded base64url of the reply's
  `reasoning_details` entries as a JSON array. The openai-compatible extension keeps OpenRouter's
  (tag `openrouter`) and no other host's. A Messages client gets it as the thinking block's
  signature; a Responses client does not get it.
- When the client replays the item or block, the request builder for the provider's format turns it
  back into the provider's own. A Responses request built for a tag sends only signatures with that
  tag, without it; a Chat request built for a tag joins the signatures with that tag in an assistant
  turn back into its message's `reasoning_details`.

### Upstream data in `raw`

Any event may carry `raw`: the upstream data it came from. `raw` MUST be valid JSON; upstream bytes
that are not JSON go in as a JSON string. Core writes upstream data back only to a client that speaks
the reply's `format`: the `response.start` fields, `native` events and the usage `raw` (so fields
such as a vendor's cost survive). Other clients do not get it.

| Format | What `raw` carries |
| --- | --- |
| `openai.responses`, `anthropic.messages` | Every event of a streamed reply carries the upstream stream event it came from (an `error` in `error.raw`), and the `finish` of a non-streamed reply carries the whole Response or Message. A client in that format gets them unchanged; events the extension adds itself (such as closing an item the upstream left open) carry no `raw` and are not written. When an `anthropic.messages` upstream sends its reply whole on a call the client streams, each event before `finish` carries in `raw` the stream event it stands for, so a Messages client gets the stream of that Message; on a call the client does not stream, the delta events carry no `raw`, so the reply's text crosses once, beside the Message on `finish`. |
| `openai.chat` | A `tool_call`'s `item.start` carries the call's `extra_content` as `{"extra_content": ...}` when the upstream sent one with the call's first delta (its `item.end` carries one sent later). Gemini's OpenAI-compatible API puts a call's thought signature there (`extra_content.google.thought_signature`), and a Gemini client gets it back as the call part's `thoughtSignature`. |
| `gemini.generate_content` | Each upstream chunk (a whole GenerateContentResponse) rides in the `raw` of the first event it produces, or of a `native` event when it produces none; a non-streamed reply's body rides on `response.start`. A Gemini client gets those chunks unchanged, thought signatures included. Gemini streams end when the upstream closes them, so `finish` carries no `raw`; `finish.raw_reason` keeps Gemini's finish reason (`SAFETY`, `RECITATION`, `MAX_TOKENS` and the rest stay distinct), and a blocked prompt finishes with reason `content_filter` and the block reason as `raw_reason`. |

### Large raw fields

(0.49) On a call or turn with `raw_parts`, an event whose `raw` would not fit one frame sends it
first as `raw.part` events. Each `delta` is a JSON string holding the next piece of that `raw`'s JSON
text, at most 4 MiB. Core joins the pieces in order and gives the text to the next event that is not
a `raw.part` as its `raw`, before anything else reads the event, removing secrets from the whole; no
client sees a `raw.part`. That event MUST have no `raw` of its own, and the joined text MUST be valid
JSON.

Core ends the call with `extension_protocol` when a `raw.part` comes on a call without `raw_parts`,
the event after the pieces has its own `raw`, the joined text is not valid JSON, or the connection
ends after pieces with no event to take them; and with `upstream` when the joined text passes
128 MiB, the most core collects for a reply it sends whole. Core sets `raw_parts` only for a program
that reports 0.49 or more.

### Rate-limit headers

(0.34) `response.headers`, and `error.headers` on an error reply such as a 429, hold the upstream's
documented rate-limit response headers by lower-case name: at most 32 entries, each value at most
256 bytes with no control characters. Only headers a vendor documents as rate-limit headers are
carried, and only values of a shape the vendors document: a non-negative integer (OpenRouter's reset
is milliseconds since the Unix epoch) or exactly `-1`, an RFC 3339 time, or a duration such as `1s`,
`6m0s` or `17ms`; never cookies, tokens or other text. An all-digit ID cannot be told from a number,
so it is carried.

Two families are also carried, each only on its own format's replies, forwarded only to that format's
clients, and dropped from a program below its minor version:

| Family | Format | Headers and values |
| --- | --- | --- |
| Codex usage limits (0.50) | `openai.responses` | Each limit family's window headers: `x-codex`, then up to 8 parts of lower-case letters and digits each after a `-`, then `-primary-` or `-secondary-` and `used-percent`, `window-minutes` or `reset-at`, at most 96 bytes in all (such as `x-codex-primary-used-percent`, `x-codex-bengalfox-secondary-reset-at`); and `x-codex-credits-has-credits`, `x-codex-credits-unlimited`, `x-codex-credits-balance`, `x-codex-rate-limit-reached-type`. A used percent is a non-negative decimal of at most 4 digits and 4 decimals; window minutes and reset times (Unix seconds) are non-negative integers that fit a signed 64-bit integer; the credit flags are `true` or `false` in any ASCII case, `1` or `0`; the balance is a non-negative decimal of at most 10 digits and 4 decimals; the reached type is one of `rate_limit_reached`, `workspace_owner_credits_depleted`, `workspace_member_credits_depleted`, `workspace_owner_usage_limit_reached`, `workspace_member_usage_limit_reached`. Core drops a window header in which a piece of the account's secrets overlaps the family name. Free-text Codex headers, such as a limit's name or a promotion message, are never carried. |
| Anthropic plan limits (0.60) | `anthropic.messages` | `anthropic-ratelimit-unified-` then `status`, `reset`, `representative-claim` or `fallback`; `5h-`, `7d-` or `7d_oi-` then `status`, `reset`, `utilization` or `surpassed-threshold`; or `overage-` then `status`, `reset`, `utilization`, `surpassed-threshold`, `disabled-reason` or `in-use`. A reset is a Unix time in seconds or an RFC 3339 time; a utilization or surpassed threshold is a non-negative decimal of at most 4 digits and 10 decimals; every other value is a lower-case word of at most 64 letters, digits and underscores (such as `allowed`, `allowed_warning`, `rejected`, `five_hour`, `org_level_disabled`). Other `anthropic-ratelimit-unified-` headers, such as `upgrade-paths`, are not carried. When the cap of 32 applies, these come before the per-minute ones. |

Core forwards to a client only headers documented for that client's format, with a value of those
shapes, and drops any other value. It removes the account's secrets and their pieces from them. The
conformance kit refuses a program that sends any other header or value.

## Provider operations

### `generate`

The reply is a stream of [events](#events), ending with exactly one `finish` or `error`, after which
the extension closes the connection.

- While it streams, the extension MUST keep reading the connection. When the read ends, core has
  cancelled the call: stop the upstream request and stop sending. Core may cancel at any time, also
  before the first event.
- Write each event as soon as it is ready, and do not queue events without limit. When core cannot
  write to its client, it stops reading the connection; the extension's writes then block, and that
  SHOULD reach its upstream read, so a slow client slows the upstream instead of filling memory.
- Extensions do not retry on their own: report what happened with a structured error and let core
  decide.

Two built-in extensions resend once, before any content has been sent to core, unless `drop_policy`
is `reject`:

- Codex drops encrypted reasoning items and resends on an upstream HTTP 400 that refuses foreign
  encrypted reasoning (`invalid_encrypted_content`, or a message that the encrypted content could not
  be verified or decrypted).
- Claude removes the web search calls, results and citations with encrypted content and resends on an
  upstream HTTP 400 whose message is one of Anthropic's three for search content it cannot decrypt
  (`Invalid encrypted_content in search_result block`, `Invalid encrypted_index in text block`,
  `Failed to decrypt web search result content`). A `generate` call reports the removed blocks as
  dropped losses; `count_tokens` resends the same way.

### `count_tokens`

(0.2) Counts the input tokens a request would use on the account, as Anthropic's
`/v1/messages/count_tokens` and Gemini's `countTokens` do, without generating. The call carries
`account` and `request` as `generate` does (`stream` is false; the request's items, tools and options
are what to count). The reply is `response.start`, then `finish` whose `usage` holds `input_tokens`,
the count, and `raw`, the upstream's count reply as it came, in `response.format`:

```json
{"type": "response.start", "response": {"id": "", "model": "claude-sonnet-4-5", "format": "anthropic.messages"}}
{"type": "finish", "finish": {"reason": "stop"}, "usage": {"input_tokens": 42, "raw": {"input_tokens": 42}}}
```

Core answers a client in that format with `raw` as it is, and any other client with the count in its
own shape. Count with the upstream's own count endpoint; an extension does not estimate. An account
that cannot count (its upstream has no such endpoint, or not for this format) answers with code
`unsupported`, scope `credential` and `retryable` true, so core tries another account. Core routes a
count like a request: the same accounts, blocks and retries.

When no account answers the count and one that was tried answered `unsupported` with a scope other
than `request` and without `dropped` (one that cannot count, or a drop refusal from a program below
0.16, which sends no `dropped`), core answers the client with its own estimate, or with the last
error when `token_count_estimate` is off. Otherwise the last error reaches the client as it is: an
upstream's 400 or 429, a refusal under `drop_policy` `reject` (an `unsupported` error with
`dropped`), or an `unsupported` error with scope `request`. Without `count_tokens`, core treats every
account of the program as one that cannot count.

### `models`

(0.3) Which models an account serves, for the model lists clients ask core for (`GET /v1/models`,
Gemini's `GET /v1beta/models`). Without it, core lists only the models the account's config names.

```json
{"type": "call", "id": "c-21", "op": "models", "account": {"id": "work", "settings": {...}, "credential": {...}}}
```

```json
{"type": "models.result", "models": {"owned_by": "openai", "from": "account", "models": [
  {"id": "gpt-6.1-sol", "display_name": "GPT-6.1 Sol", "created": 1794268800, "context_length": 400000, "max_completion_tokens": 128000,
   "capabilities": {"tools": true, "structured_output": true, "vision": true, "pdf": false, "reasoning": true, "reasoning_levels": ["low", "medium", "high", "xhigh", "max"]}}
]}}
```

| Field | Meaning |
| --- | --- |
| `models` | The models the account serves, by the names its upstream knows them by. At most 10000. Empty when the extension has no list for the account. |
| `owned_by` | Who provides the account's models, shown for models without their own and for the models the account's config names. Default: the extension's ID (never the account's, which can be an e-mail address). |
| `from` | (0.18) Where the list came from: `account` (read from the provider with the account's credential) or `extension` (the extension's built-in catalog). |
| `native_format` | (0.53) `anthropic.models` when Anthropic Messages requests reach the account's upstream untranslated (the Claude extension, an OpenAI-compatible account whose `wire_api` is `messages`, Kimi). Core then builds nothing in Anthropic's shape for these models: it answers an Anthropic client's model list from each model's `native` entry, and gives a model without one `capabilities: null` and no `deprecated_at`, `retires_at` or `line`, since only the upstream knows which features each model takes. Core drops any other value. |
| model `id` | Required. The model's name upstream, as requests name it; unique in the list (core keeps the first of repeats). |
| model `name` | Its resource name in Gemini's list, such as `models/gemini-2.5-pro`. Default `id`. |
| model `display_name`, `description`, `version` | For people. |
| model `created` | When the model was released. |
| model `owned_by` | Who provides this model, when it differs from the list's. |
| model `context_length`, `max_completion_tokens` | Its context window and longest reply, in tokens. |
| model `input_token_limit`, `output_token_limit` | Gemini's names for the same limits, where the provider gives them apart. Default: the two above. |
| model `generation_methods`, `input_modalities`, `output_modalities` | Gemini's `supportedGenerationMethods`, `supportedInputModalities` and `supportedOutputModalities`. |
| model `capabilities` | (0.24) `tools`, `structured_output`, `vision`, `pdf`, `reasoning` (booleans); `reasoning_levels` (from `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, when `reasoning` is true); `deprecated_at`. For a program below 0.24, core fills capabilities from its catalog only. |
| model `native` | (0.53) The model's entry as the upstream's own list gives it, `{"format": ..., "entry": {...}}` (below). |

Every field but `id` is optional and shown only where a client's list has a place for it. Core
renames, leaves out and prefixes the listed models by the account's naming rules (`models`,
`excluded_models`, `model_alias`, `prefix`), and asks again when the account's settings change or it
signs in again. List the models the account can use, from the upstream's own list when it has one or
from a catalog the extension carries, and leave out models the account's requests cannot reach
through this extension.

**Routing by the list.** An account whose config names no `models` gets only requests for the models
its list names (after its naming rules); a request for any other model is refused without a
`generate` call. An empty list, or an `error` when core has no earlier list for the account, leaves
the account serving any model, so reply with an empty list when the upstream has no model list for
the account (a gateway whose list endpoint answers 404, say). An `error` after a good list keeps that
list. Core reads a failed list again a minute later. Until an account's first read ends, it serves no
model by guess; a request never waits for a read while an account it can use serves its model.

**Native entries.** `native.format` is one of:

- `anthropic.models` (0.53): `entry` is one item of the `data` of Anthropic's `GET /v1/models`, as it
  came, at most 16 KiB. Core answers an Anthropic client's model list with the entry's
  `capabilities` (marking `batch` unsupported, since core serves no Message Batches API; `null` when
  the entry has none), `created_at`, `lifecycle`, `deprecated_at`, `retires_at` and `line`, and the
  other fields from the model as above.
- `codex.models` (0.66): `entry` is one item of the `models` of the Codex backend's
  `GET /models?client_version=...`, as it came (a ChatGPT subscription's own list), at most 256 KiB,
  since it carries the model's system prompt. Core answers the Codex CLI's catalog from it
  ([`codex.models`](#codexmodels)).

Core drops an entry in another format, one that is not a JSON object, one over its limit, and an
entry from a program below the format's minor version. A model with neither an `anthropic.models`
entry nor a list `native_format`, from an account whose list core has read, gets capabilities core
builds from its `capabilities`, with what they cannot say marked unsupported, or `null` without
them. While core has no list for the account, it cannot tell whether the model's requests are
translated, and answers `null`. An account whose config names its models gets the entries of the
models its list also has.

### `check`

(0.4) Whether an account works, without generating. Core checks when it starts, when a reload adds
or changes an account (its settings, credential or extension), and when a login adds an account or
one comes back after a new login. It shows the result in the management API's account listing and
its log, never waits for a check before serving requests, and gives a check 30 seconds. Without
`check`, the program's accounts show as not checked.

```json
{"type": "call", "id": "c-22", "op": "check", "account": {"id": "work", "settings": {...}, "credential": {...}}}
{"type": "check.result", "check": {"detail": "the upstream lists 42 models"}}
```

`detail` says what was checked, for people; it is optional and not secret. A failing account answers
an `error`:

- Make at most one upstream call, and only one that costs the account nothing: its model list, or the
  provider's own call that tells whether a token is valid. Never generate, and do not renew the
  credential.
- A refused credential is `auth`, an upstream that cannot be reached `unavailable`, an upstream
  failure `upstream`.
- When the account cannot be checked without generating, answer `unsupported`: core shows it as not
  checked, not as failing.

### `quota`

(0.5) What an account's plan allows and how much of it is used, for the management API's quota view
(`GET /v0/management/accounts/{id}/quota`). Core asks when someone asks; to check an account routing
keeps out after a refusal (at most once every 15 minutes for each such account); and when an
account's reading is due under any routing strategy: none yet, one older than
`routing.quota_refresh_ms`, or one with a window that has reset since. Replies that carry
[quota](#quota-from-replies) keep an account's reading fresh, so core then reads it only when a
window resets and now and then for what replies do not show, such as the plan.

```json
{"type": "call", "id": "c-22", "op": "quota", "account": {"id": "work", "settings": {...}, "credential": {...}}}
```

```json
{"type": "quota.result", "quota": {"plan": "plus", "plan_tier": "20", "limits": [
  {"id": "five_hour", "label": "5-hour limit", "used_percent": 42, "resets_at": 1794268800, "window_seconds": 18000},
  {"id": "credits", "label": "Credit balance", "remaining": 120, "unit": "credits", "paid": true}
], "raw": {"usage": {...}}}}
```

| Field | Meaning |
| --- | --- |
| `plan` | The account's plan, as the provider names it, for people. |
| `plan_tier` | (0.37) Where the plan sits on a fixed ladder, highest first: `500`, `200`, `api`, `100`, `80`, `50`, `30`, `20`, `15`, `10`, `8`, `5`, `3`, `free`. A subscription is placed by its monthly price in US dollars; `api` is a pay-per-use key; `free` a free plan. Core drops any other value. Values may be added within a minor version, so a reader treats a value it does not know as absent. |
| `plan_ends_at` | (0.10) When the subscription ends. |
| `limits` | The plan's limits: usage windows, allowances and balances. At most 1000. |
| `resets` | (0.57) The [banked resets](#banked-resets) the account holds. At most 100. |
| `raw` | The provider's replies the quota was read from, as one JSON object, for what `limits` has no place for. |

| Limit field | Meaning |
| --- | --- |
| `id` | Required, unique in the list. Names the limit within the extension, the same on every call (`five_hour`, `weekly`). |
| `label` | For people, in English (`5-hour limit`, `Weekly limit`). |
| `used_percent` | The share used, 0 to 100. |
| `used`, `limit`, `remaining` | Amounts, in `unit`. |
| `unit` | `requests`, `tokens`, `credits`, `usd`, or the provider's own word. |
| `unlimited` | True when the limit does not run out. |
| `resets_at` | When it resets. |
| `window_seconds` | The length of its usage window. |
| `models` | The models it applies to, when not all of the account's. |
| `feature` | (0.19) True when the limit counts a feature of the plan (code review, another app's allowance, a credit pool for one product) rather than the account's requests to its models. A feature's limit lists no `models`. |
| `paid` | (0.63) True when the limit counts paid use past the plan's own limits, such as Claude's Extra Usage, a Codex credit balance or an xAI prepaid balance (below). |
| `note` | (0.63) A short sentence for people about the limit, such as why a paid limit is off. At most 200 bytes; core drops a longer one. |

Report what the provider gives; every limit field but `id` is optional.

**Blocks.** Core's routing reads `limits` to check a block it keeps on an account after a refusal: a
limit with a `resets_at` to come that is used up (`used_percent` 100, or `remaining` 0) keeps the
block until it resets, if it covers the block. A limit covers the whole account unless it says
otherwise: one with `models` covers only blocks on those models, and one with `feature` covers none.
A limit that counts only some of the account's requests MUST say so, with `models` or `feature`, or
core may keep the whole account out until it resets.

**Paid limits.** A `paid` limit is never a plan limit: used up, it holds nothing back, and
`soonest-reset` does not rank by it. It has room when it shows `used_percent` below 100, `remaining`
above 0 or `unlimited`; one with none of these, such as one switched off, has none. Core leaves an
account out of a model's routing while that model's plan limits are used up and a `paid` limit has
room, until the plan limits reset, unless the account's `spend_paid_usage` is on. A limit that is not
a plan limit of the model (`feature`, `unlimited`, one with another model's `models`, or with no
future `resets_at`) does not count as used up.

Read the quota from the provider's own usage endpoint for the account's subscription, with the same
client identity (user agent and the like) the extension uses for the account's requests, and never
with a request that spends from the plan. An account with no plan or balance to report (an API key
on a provider with no usage endpoint) answers `unsupported` with scope `credential`.

### Quota from replies

(0.51) Many upstreams say in every reply how much of the plan is used, in rate-limit headers or a
stream event. An extension that reads them puts what the reply showed in `account_quota` on that
reply's `response.start`, `finish` or `error`, in the shape of a `quota.result`'s `quota` without
`raw`:

```json
{"type": "response.start", "response": {"id": "msg_1", "model": "claude-sonnet-4-5"},
 "account_quota": {"limits": [{"id": "five_hour", "label": "5-hour limit", "used_percent": 43, "resets_at": 1794268800, "window_seconds": 18000}]},
 "account_quota_at": 1794250800123}
```

- `account_quota_at` is when the extension read what `account_quota` shows, such as when the
  upstream's headers arrived, in Unix milliseconds; the earliest such time when the report joins
  several reads. A reply's event can come long after its headers, and a refusal can put the account
  in a quota block meanwhile: core keeps a block that started after `account_quota_at`, and ends or
  moves only one that started before it. Core ignores the report when its last reading of the
  account is newer, and gives a reading it takes that time as its `fetched_at`. Without
  `account_quota_at`, or with a time after core takes the event, core uses the time it takes the
  event.
- The report may hold only some limits: core replaces each limit of the same `id` in its last reading
  and keeps the rest, and keeps `plan`, `plan_tier` and `plan_ends_at` unless the report sets them.
  A limit sent here MUST have the `id`, `label`, units and window the `quota` operation gives the
  same limit, and a window its `resets_at`: core replaces the whole limit, so leave out a window the
  reply showed without a reset.
- Core checks it as a `quota.result` (an entry without `id`, or an amount that is not a number, drops
  the whole report, not the reply), removes secrets, takes it out of the event before anything else
  reads the event, and uses it as any other reading: it shows in the account list and in
  `quota.get`, ends a quota block it shows room for, publishes `quota.updated` when it changed
  something, and is kept on disk.
- Put in it only what the account's own plan shows; a pay-per-use key's per-minute limits are not a
  plan's quota. Core ignores `account_quota` on any other event.

In Go, `Stream.Quota` holds a report and sends it on the reply's next `response.start`, `finish` or
`error` (the error a handler returns included), with the time of the first call since the last
report as `account_quota_at`.

### Banked resets

(0.57) A banked reset is something an account holds that a person may spend to reset some of its
limits, such as a Codex rate-limit reset credit, a Claude reset grant or an Antigravity banked quota
reset. pluxy shows the resets in the account's quota reading and spends one only when a person asks
(`POST /accounts/{id}/resets/use`, [management-api.md](management-api.md)). Routing, background
checks, hooks and host calls never spend one.

| Reset field | Meaning |
| --- | --- |
| `id` | Required, 1 to 256 bytes: the provider's name for the reset, sent back unchanged in `use_reset`. |
| `label` | Its name for people, such as `Full reset`. |
| `left` | How many uses it has left. Absent means 1. |
| `expires_at` | When it can no longer be used. |
| `usable` | True when it can be used now. |
| `reason` | When not usable: why, for people. |
| `clears` | The `id`s of the limits it resets. |

Core refuses a reading with more than 100 resets, or a reset whose `id` is empty or over 256 bytes,
as `extension_protocol`, and removes secrets from the strings. A reading a reply showed keeps the
resets of the last reading core asked the provider for. The quota history keeps no resets.

```json
{"type": "call", "id": "c-4", "op": "use_reset", "account": {...}, "reset": {"id": "<reset id>", "request_id": "<idempotency key>"}}
{"type": "reset.result", "reset_result": {"outcome": "used", "message": "limits reset: 2"}}
```

`request_id` is 8 to 64 bytes of `A-Za-z0-9-`. The extension MUST send it to the provider as its
idempotency key, so the same `request_id` never spends a second reset. Core calls `use_reset` again
only once, with the same `request_id`, when the provider refused the account's credential (`auth`)
and core renewed it.

| `outcome` | Meaning |
| --- | --- |
| `used` | The reset was spent and limits were reset. |
| `already_used` | This `request_id` was already spent: the same as `used`. |
| `not_needed` | Nothing needs a reset now; nothing was spent. |
| `unavailable` | The reset cannot be used (none left, expired, not eligible, cooling down); nothing was spent. |

`message` is one optional line for people, at most 300 bytes, which core redacts and cuts to that
size. Any other `outcome` is `extension_protocol`. An `error` means the outcome is unknown: the
provider may or may not have spent the reset, and the client may send the same `request_id` again.
An extension that cannot use resets for the account (a key with no plan) answers `unsupported`.

The conformance kit never calls `use_reset`, since it has effects; it checks that a program listing
it reports 0.57 or more and that its quota reading's resets have distinct ids. In Go, set
`sdk.Extension.UseReset`.

### `endpoint`

(0.7) A client request to one of a provider's endpoints beyond generation, which core passes to an
account's extension. Apart from the bodies core builds, core reads nothing of it but the model, and
the extension writes the reply's body. Without `endpoint`, core treats the program's accounts as ones
that do not serve the endpoint.

The call carries `account` and `request` as `generate` does. The request has no items. `model` is
the body's `model`, renamed for the account and without its thinking suffix (which is in
`options.thinking_suffix`); it is empty for an endpoint that takes no model when the body names none.
`native` holds the body (the client's, or one core builds) and headers, and `native.format` names the
endpoint. Adding an endpoint format needs no new minor version.

| `native.format` | Client route | Body | Reply |
| --- | --- | --- | --- |
| `openai.responses.compact` | `POST /v1/responses/compact`, `/backend-api/codex/responses/compact` | A Responses request. Core refuses `"stream": true` itself. | One JSON object. |
| `openai.responses.input_tokens` | `POST /v1/responses/input_tokens` | A Responses token-count request. When no account can count, core answers with its estimate, as for the other count routes. | `{"object":"response.input_tokens","input_tokens":N}` |
| `codex.models` | `GET /v1/models?client_version=<version>` | Built by core ([`codex.models`](#codexmodels)). | One JSON object in the Codex catalog shape. |
| `codex.alpha_search` | `POST /v1/alpha/search`, `/backend-api/codex/alpha/search` | Codex's search request. `model` is optional: a request without one goes to any account, with `request.model` empty. | One JSON object. |
| `openai.images.generations` | `POST /v1/images/generations` | An Images API request. Core refuses one without a `prompt`, and names `gpt-image-2` when it names no model. | One JSON object, or server-sent events for `"stream": true`. |
| `openai.images.edits` | `POST /v1/images/edits` | As for generations. A `multipart/form-data` edit arrives in [JSON form](#uploads-in-json-form). Core refuses a form without an image file. | As for generations. |
| `openai.audio.speech` | `POST /v1/audio/speech` | A JSON speech request, passed unchanged. | Binary audio under the upstream's `Content-Type`, as base64 [body pieces](#the-reply); a `text/event-stream` reply is text and not base64. |
| `openai.audio.transcriptions` | `POST /v1/audio/transcriptions` | A `multipart/form-data` body in [JSON form](#uploads-in-json-form). Core refuses one without the file. | The upstream's JSON, text or event-stream body under its `Content-Type`, not base64. |
| `openai.audio.translations` | `POST /v1/audio/translations` | As for transcriptions. | As for transcriptions. |
| `openai.embeddings` | `POST /v1/embeddings` | An OpenAI Embeddings request. The client's `User-Agent` is in `native.headers`. | One JSON object. |
| `gemini.embed_content` | `POST /v1beta/models/{model}:embedContent`, `/v1/models/{model}:embedContent` | (0.36) A Gemini `EmbedContentRequest`; the model comes from the path into `request.model`. Core skips a program below 0.36 with a retryable `unsupported`. | One `EmbedContentResponse`. |
| `gemini.batch_embed_contents` | `POST /v1beta/models/{model}:batchEmbedContents`, `/v1/...` | (0.36) A Gemini `BatchEmbedContentsRequest`, routed as `gemini.embed_content`. | One `BatchEmbedContentsResponse`. |
| `gemini.interactions` | `POST /v1beta/interactions`, `/v1/interactions` | Gemini's Interactions API request ([below](#gemini-interactions-and-resources)). The client's `Api-Revision` is in `native.headers` (`api-revision`). | One JSON object, or server-sent events with each event's name for `"stream": true`. |
| `gemini.rest` | Gemini's account-bound resources ([below](#gemini-interactions-and-resources)) | Built by core. | Google's JSON body, its server-sent events with each event's name, or its bytes as base64 pieces. |
| `xai.videos.generations` | `POST /v1/videos/generations` | xAI's video generation request, as the client sent it. Core names `grok-imagine-video` when it names no model. The client's `X-Idempotency-Key` is in `native.headers` (`x-idempotency-key`). | xAI's `{"request_id": "..."}`, which core reads to send later polls of the job to the account that made it. |
| `xai.videos.edits` | `POST /v1/videos/edits` | As for generations ([Videos](#videos)). | The upstream's JSON object. |
| `xai.videos.extensions` | `POST /v1/videos/extensions` | As for edits. | As for edits. |
| `xai.videos.retrieve` | `GET /v1/videos/{request_id}` | Built by core: `{"request_id": "..."}`, with `request.model` empty. Jobs made by `POST /v1/videos` are polled here too. | The upstream's JSON status object. |
| `openai.rest` | OpenAI's account-bound resources ([below](#openai-resources)) | Built by core. | The upstream's body under its `Content-Type`. |

Google's clients may send the client key in `x-goog-api-key` or `?key=` on every `gemini.*` route.

#### Uploads in JSON form

A `multipart/form-data` body arrives as a JSON object: each field a member, repeated fields as lists.

- `openai.images.edits`: `n`, `output_compression` and `partial_images` are numbers and `stream` a
  boolean; `mask[file_id]` and `mask[image_url]` go inside `mask`, `markup[file_id]` and
  `markup[image_url]` inside `markup`. The image files (`image[]`, else `image`) are added to
  `images` as `{"image_url": "data:..."}`, the mask file as `mask.image_url` and the markup file as
  `markup.image_url`.
- `openai.audio.transcriptions` and `.translations`: the uploaded `file` is
  `{"filename": "...", "content_type": "...", "data": "<base64>"}`.

[Request rules](#rules) and [request hooks](#hooks) see the same JSON form.

#### OpenAI resources

`openai.rest` covers: `POST`, `GET /v1/files`; `GET`, `DELETE /v1/files/{id}`;
`GET /v1/files/{id}/content`; `POST /v1/uploads`; `POST /v1/uploads/{id}/parts`, `/complete`,
`/cancel`; `POST`, `GET /v1/batches`; `GET /v1/batches/{id}`; `POST /v1/batches/{id}/cancel`;
`GET`, `DELETE /v1/responses/{id}`; `POST /v1/responses/{id}/cancel`;
`GET /v1/responses/{id}/input_items`; `POST`, `GET /v1/videos`; `DELETE /v1/videos/{id}`;
`GET /v1/videos/{id}/content`; `POST /v1/videos/{id}/remix`; and `POST /v1/responses` (and
`/responses`, `/backend-api/codex/responses`) with `"background": true`. From a Google client,
`GET /v1/files`, `GET` and `DELETE /v1/files/{id}`, `GET /v1/batches` and `GET /v1/batches/{id}` are
`gemini.rest` calls instead. The status of a video, `GET /v1/videos/{id}`, is `xai.videos.retrieve`.

The body core builds:

```json
{"method": "GET", "path": "files/file-abc/content", "query": "...", "body": null, "raw": {"content_type": "...", "data": "<base64>"}}
```

| Field | Meaning |
| --- | --- |
| `method` | The client's method. |
| `path` | The path after `/v1/`, with no leading slash. Each id in it is one escaped path segment; core refuses an id that is empty, longer than 512 bytes, `.` or `..`, or holds `/` or `\`. |
| `query` | The client's raw query string. |
| `body` | The client's JSON body, or `null`. |
| `raw` | A body that is not JSON (a multipart upload): its `Content-Type` and its bytes in base64, byte for byte. |

`request.model` is the JSON body's `model` or a multipart `model` field, and empty otherwise (any
account then serves the call); `request.stream` is true for `"stream": true` or `?stream=true`.

The reply is the upstream's body under its `Content-Type`. A body that is neither JSON nor `text/*`
(file content) goes as base64 pieces; server-sent events pass through with no keep-alive comments.
`GET /v1/responses/{id}?stream=true&starting_after=N` passes the upstream's events through. Core
answers with the upstream's 200, 201, 202 or 204 and passes its `Content-Disposition` (the `status`
and `headers` of `response.raw`); any other 2xx goes as 200.

A Responses request with `"background": true` is not a `generate` call: core sends it as an
`openai.rest` call with `path` `responses` and the client's body, routed by its model, to the
account that holds its `previous_response_id` when core knows it. Core remembers the account for the
reply's `id` (for a streamed create, the first event's `response.id`). Only an
account on a Responses wire serves it; one on a Chat wire answers a retryable, credential-scoped
`unsupported` error with no `status`, and when every account answers so, the client gets 400 saying
no account can serve a background response.

An account the resource is not on, or whose host does not offer it (404, or 405 on a call that names
no id), answers a retryable, credential-scoped `unsupported` error with the upstream's `status` and
its body in `raw`. Core does not hold that against the account; when every account answers so, the
client gets that status and the upstream's message in OpenAI's error shape.

Core does not serve: the follow-up routes under `/responses/{id}` and
`/backend-api/codex/responses/{id}`; OpenRouter's `GET /v1/batches/{id}/results` and
`DELETE /v1/batches/{id}`; Conversations, vector stores, containers, fine-tuning or stored chat
completions; and `/v1/videos/characters` (its path overlaps `GET /v1/videos/{id}/content` in core's
router: `POST /v1/videos/characters` answers 405, `GET /v1/videos/characters/{character_id}` 404, and
`GET /v1/videos/characters` is read as the status of a video with that id). Core's router answers
these 404, or 405 for a method a served path does not take.

#### Videos

Videos are in OpenAI's Video shape, as OpenAI-compatible hosts still serve it.

- **One job per idempotency key.** A video create (`xai.videos.generations`, `.edits`,
  `.extensions`, `POST /v1/videos`, `POST /v1/videos/{id}/remix`) with an `X-Idempotency-Key` or
  `Idempotency-Key` header of at most 255 bytes, from the same client key to the same path with the
  same key and body (a multipart body is compared without its boundary), gets the first create's
  reply again, with its status and `Idempotent-Replayed: true`, for 24 hours. One that arrives while
  the first is still running waits for it; one with another body is refused with 422. The first
  create runs to its end even when its client goes away, so a client that timed out and retries gets
  the job it already made. A reply that may have made a job is kept: a 2xx, or a failure after an
  account was asked that routing counts as possibly run (no answer after the create was sent, a
  timeout, the extension crashing). Any other failure is forgotten, so a retry creates again. A retry
  cancelled while it waits gets a cancelled error. Core keeps these replies in memory only (at most
  10 000, oldest dropped first, each at most 64 KiB).
- **Retries.** A create that fails once any of it may have reached the upstream (a timeout before
  the reply) is not retryable, so core sends it to no other account; one whose connection failed
  before anything was written is ([Timeouts](#timeouts)).
- **Edits and extensions.** A body that names a `video.id` goes to that video's account when core
  knows it. When such a body names no model, core adds no default: it is routed by the model the
  video was made with, or to any account when core has none; when the video's account no longer
  lists that model, it goes to that account with no model. An account that does not have the video,
  or whose host does not offer the endpoint (404 or 405), answers a retryable, credential-scoped
  `unsupported` error, as for `openai.rest`.
- **Polls.** A job lives on the account that made it: core sends `xai.videos.retrieve` to that
  account when it knows it, and otherwise to each account in turn, of every credential kind, among
  the providers that serve the format. An account the job is not on answers a retryable,
  credential-scoped `unsupported` error with `status` 404 (the upstream's error body in `raw`); when
  every account answers so, the client gets 404 with that body when it is in xAI's shape, and
  otherwise in OpenAI's error shape. An account that fails for a reason of its own (its extension is
  out of service, an upstream 500) does not end the search; when no account then has the job, the
  client gets that failure, not 404.
- **URLs in replies.** In a JSON reply to a video call (`POST /v1/videos` and `/v1/videos/{id}/remix`,
  `GET /v1/videos`, a video's status, `xai.videos.edits` and `.extensions`; not a video's content,
  files, uploads, batches or responses, whose JSON passes byte for byte), core points each
  `polling_url` and each `unsigned_urls` entry (OpenRouter's) at itself when its path is
  `/videos/{id}` or `/videos/{id}/content` for the same object's `id`, in the object or in each
  element of its `data`. Everything before `/videos/{id}` becomes
  `<scheme and host the client reached core by>/v1`; the query and fragment stay. A client that
  follows the URL then polls or downloads through core with its own key. The scheme is `https` when
  the request came over TLS or the first entry of `X-Forwarded-Proto`, from any caller, is `https`
  (it never turns `https` into `http`); the host is the request's `Host`, or the `X-Forwarded-Host`
  of a `trusted_proxies` entry. A core served under a path prefix gives URLs without the prefix, and
  a request with no `Host` gets the reply as it came. A URL for another id or path (or one that
  climbs out with `..`), one without a scheme and host, an `id` core would refuse in a path, a reply
  past the size core buffers, and the signed `urls`, which work without a key, are left as they came.
- **Remembered videos.** Core remembers each video created, listed or remixed until its `expires_at`
  when the reply gives one, and for 24 hours otherwise. A create whose `previous_job_id` (OpenRouter)
  or `input_reference.file_id` in a JSON body names one core knows goes to that account. In a
  multipart create only the `model` field is read, so it does not pin, and the model is not renamed
  for the account.

#### Gemini interactions and resources

`gemini.interactions`: the request names a model or an agent. Core refuses one that names both or
neither, a `stream` that is not a boolean, and a body that is not JSON; removes a `models/` prefix
from the model; and sends a request with an agent and no model to any account whose provider's
payload channel is `gemini`, with `request.model` empty. Every `gemini.interactions` request goes
only to accounts of providers whose payload channel is `gemini`.

`gemini.rest` covers Gemini's account-bound resources under `/v1beta` and `/v1`: `GET` and
`POST /cachedContents`; `GET`, `PATCH` and `DELETE /cachedContents/{id}`; `GET /files`; `GET` and
`DELETE /files/{id}`; `GET /batches`; `GET` and `DELETE /batches/{id}`;
`POST /batches/{id}:cancel`; `POST /models/{model}:batchGenerateContent` and
`:asyncBatchEmbedContent`; `GET` (with `?stream=true`, server-sent events) and
`DELETE /interactions/{id}`; `POST /interactions/{id}/cancel`; `GET /operations/{name}`; and file
uploads, `POST /upload/v1beta/files` and `/upload/v1/files`. A `/v1` path is served only for a Google
client (one that sends `x-goog-api-key`, `x-goog-api-client` or `?key=`); any other client's request
there is a 404, except `GET /v1/files`, `GET` and `DELETE /v1/files/{id}`, `GET /v1/batches` and
`GET /v1/batches/{id}`, which are then `openai.rest` calls. File search stores are not served.

The body core builds:

```json
{"method": "GET", "version": "v1beta", "path": "cachedContents/abc", "query": {...}, "body": null}
```

with the client's method, the API version, the path after it, the query without `key`, and the
client's JSON body or `null`. Every such call goes only to accounts of providers whose payload
channel is `gemini`.

- A call whose path names a model, or a `POST /cachedContents` whose body names one, routes by that
  model with `request.model` holding it; the extension puts the account's name for the model in the
  path and in the body's `model` and `batch.model`. Any other call has no model.
- The extension sends the call to `{base_url}/{version}/{path}` with the account's key (and, for
  `interactions/...`, the client's `Api-Revision` from `native.headers`). It answers Google's JSON
  body; or its server-sent events, with each event's name; or, for a reply that is neither JSON nor
  text (a file's bytes from `GET files/{id}:download?alt=media`), Google's bytes as base64 pieces
  with Google's `Content-Type` and `Content-Disposition`.
- On a named resource, Google's 404 `NOT_FOUND` or 403 `PERMISSION_DENIED`, and any call on a Vertex
  AI account, answer a retryable, credential-scoped `unsupported` (carrying Google's status and body
  for Google's answers), which neither cools nor blocks the account. When no account serves the call
  and one of them answered Google's 404 or 403, the client gets the last such answer in Google's
  shape, even when a later account (a Vertex AI one) refused without a status.
- A list goes to one account and shows that account's items only.

**Uploads.** An upload's call has `"path": "files"` and an `upload` member,
`{"url": "...", "data": "..."}`: `data` is the request's raw bytes in base64 (a multipart body, or a
resumable upload's chunk), and `url` is Google's upload URL a chunk goes to, empty for a multipart
upload and for the request that starts a resumable one, whose JSON metadata is the call's `body`.
The client's `X-Goog-Upload-Protocol`, `-Command`, `-Offset`, `-Header-Content-Length`,
`-Header-Content-Type` and `Content-Type` headers are in `native.headers`. The extension sends it to
`{base_url}/upload/{version}/files`, or to `url` when that is on the account's `base_url`, and
answers one JSON object, `{"status", "url", "size_received", "chunk_granularity", "body"}`: Google's
`X-Goog-Upload-Status`, `-URL`, `-Size-Received` and `-Chunk-Granularity` headers and its JSON body,
or `null`. Core answers the start with its own upload URL,
`<the client's scheme and host>/upload/{version}/files?upload_id=<random id>`, remembers which
account and Google URL the id stands for (in memory, at most 10 000 open uploads, for 7 days), and
sends each chunk to that URL on that account. A chunk to an open upload id is served without a
client key, as Google serves one. A multipart upload, or a resumable upload's final chunk, teaches
core the account of the file its reply names.

**Requests that name a cache, file or interaction.** A Gemini `generateContent`,
`streamGenerateContent` or `countTokens` request whose `cachedContent` or `fileData.fileUri` names a
cache or a file, and a `gemini.interactions` request whose `previous_interaction_id` names an
interaction, go only to accounts of providers whose payload channel is `gemini`, whether core
remembers the name or not: another provider's account cannot be relied on to use the name, and
might answer without it. This leaves out an OpenAI-compatible account on the Gemini wire, whose
channel is `openai`. When no such account serves the model, or the client pins an account of another
provider, the client gets 404 saying only an account that serves the Gemini API can use the name.
Such a request whose names core remembers (`cachedContent`; `fileData.fileUri` as `files/{id}` or
`https://generativelanguage.googleapis.com/{version}/files/{id}`; `previous_interaction_id`) goes to
that account alone when every name it uses that core remembers is on that one account, unless the
client pins one itself. Unlike a `gemini.rest` call, such a request does not fail when that account
is turned off or waits for a sign-in: core routes it as any other and keeps the names on that
account. When the account no longer exists or routing sends it no requests, core forgets the names
and routes the request as any other. Once an account serves such a request, core remembers the names it used on
that account. The Gemini extension answers Google's 403 or 404 to such a request with a retryable,
credential-scoped `unsupported` when the error names the cache or the file (or, for an Interactions
request with a `previous_interaction_id`, is a 404 that does not name the model), so routing tries
the next account before any byte reaches the client; any other 403 stays the account's permission
error.

#### Resource bindings

Core remembers which account holds each resource, so later calls on it go there. Bindings for
`openai.rest`, `gemini.rest` and videos share one store of at most 10 000 entries (the least
recently used go first), kept in `state/bindings.json` across a restart.

| Resource | Learned from |
| --- | --- |
| OpenAI file, upload, batch, stored response, video | The account that made or found it; also the files a batch names, and the file a completed upload made. |
| Gemini resource | Each resource name a reply carries (`name`, `file.name`, the `name` of each item in a list, an Interactions reply's `id`) and each named resource a call reached. A file is kept at most 48 hours unless Google's reply gives its expiry. |
| Stored response from `generate` | The id of a Responses reply when the account passed the client's body through (`translation.passthrough` on `response.start`) and the client did not send `"store": false`. |
| Video job | A create's `request_id`, or else its `id`. |

- A call on a resource core knows goes to that account. A batch whose `input_file_id` core knows goes
  to that file's account.
- When that account is turned off or waits for a sign-in, the call fails without asking any other
  account, and core keeps the binding. When it no longer exists, or routing sends it no requests (it
  only shows its quota, or has weight 0 under the `weighted` strategy), core forgets the binding and
  treats the resource as unknown.
- A call on a resource core does not know goes to each account in turn, of every credential kind,
  among the providers that serve the format (`endpoint_formats`). For `openai.rest`, a `GET` goes on
  past an account that fails for a reason of its own, and when no account then has the id the client
  gets that failure.
- A `DELETE` that succeeds forgets the binding.

**Previous responses.** A Responses request, compaction or input token count whose
`previous_response_id` core knows goes to that account, as one naming files core knows does (when
every id it names is on one account, and the client named no account).

- An OpenAI-compatible upstream that answers such a request 400 or 404 about its previous response
  (`code` `previous_response_not_found`, `param` `previous_response_id`, or, when the error names no
  other `param`, the field or the id in the message, as OpenRouter's refusal of the field does)
  answers the same retryable, credential-scoped `unsupported` error, so routing tries the next
  account. When every account answers so, the client gets the last upstream's status and message in
  OpenAI's error shape, and core makes no input token estimate.
- Once an account has answered so about a request's `previous_response_id` or a file it names (or
  with a 400 whose `param` is `previous_response_id`), core sends that request to no account of
  another provider, which might drop the field and answer only the new turn, and cannot use an
  OpenAI file id either; it sends it on to the provider's other accounts with `drop_policy`
  `reject`, and a refusal from one of them reaches the client as that answer too.
- An account that cannot continue a stored response answers a request that names a
  `previous_response_id` with a retryable, credential-scoped `unsupported` error with no `status`,
  `provider_code` `previous_response_not_found` and OpenAI's error body in `raw`, before any upstream
  call and under either `drop_policy`. When every account answers so, the client gets 400
  `previous_response_not_found` asking for the whole conversation without the field.
- In Go, `sdk.Extension.StoredResponses` says which accounts continue stored responses. On such an
  account, the SDK turns an upstream's 400 or 404 whose `code` is `previous_response_not_found` or
  whose `param` is `previous_response_id` into the same retryable, credential-scoped error with the
  upstream's `status`.

#### Built-in providers

Which of pluxy's own providers serve each format, and how:

| Format | Served by |
| --- | --- |
| `openai.responses.input_tokens` | OpenAI-compatible accounts on the Responses wire and Codex API-key accounts send it upstream. Others (Claude, Gemini, xAI) do not list it, so core estimates. |
| `openai.images.generations` | Gemini accounts translate it to one `:generateContent` call, reads `size`, refuses `n` above 1 and streaming, and sends the request without the fields Gemini has no setting for (the values an edit refuses, below): each is a dropped loss on the reply's `translation`; under `drop_policy` `reject` they refuse it before any upstream call, as a retryable credential-scoped `unsupported` whose `dropped` names them. |
| `openai.images.edits` | OpenAI-compatible, Codex, Gemini and Antigravity accounts. Gemini and Antigravity translate to one `:generateContent` call (Antigravity's in its Cloud Code envelope), with the images as inline data before the prompt, read `size` and refuse `n` above 1 and streaming as for generations. A `mask` or `markup`, a `file_id`, and an image that is not a base64 data URL of an image type are refused as invalid requests. An `input_fidelity` other than `low`, a `quality` other than `auto`, a `background` other than `auto` or `opaque`, an `output_format` other than `png`, a `moderation` other than `auto`, a `response_format` other than `b64_json`, and an edit over the 20 MB inline limit are refused as retryable credential-scoped `unsupported`, so another account can serve the edit. Images come back as `b64_json`. |
| `openai.audio.speech` | OpenAI-compatible accounts and OpenAI API keys on Codex (passthrough; OpenAI-compatible also passes status and `Content-Disposition`). Gemini, translated to `:generateContent` for `pcm` and `wav`. xAI, translated to xAI's `POST /tts` on the official API (never the Grok CLI proxy) for `mp3`, `wav`, `pcm`, `mulaw` and `alaw`. Other formats, streaming where not served, and unsupported fields answer retryable credential-scoped `unsupported`. |
| `openai.audio.transcriptions` | OpenAI-compatible accounts and OpenAI API keys on Codex (rebuilt as a multipart passthrough). Gemini, translated to `:generateContent` inline audio for `json` and `text` within Google's 20 MB inline limit (timestamp and diarization formats and unsupported fields answer retryable credential-scoped `unsupported`). xAI, rebuilt as xAI's `POST /stt` on the official API and answered as `json`, `text` or `verbose_json` with the words xAI timed (`srt`, `vtt`, streaming and speaker or log-probability fields answer the same `unsupported`). |
| `openai.audio.translations` | OpenAI-compatible accounts, OpenAI API keys on Codex, and Gemini (as a transcription, with an instruction to translate into English, the same formats, limit and refusals). xAI answers retryable credential-scoped `unsupported`. |
| `openai.embeddings` | OpenAI-compatible accounts on the Chat or Responses wire, OpenAI API keys on Codex, Gemini, and xAI (whose API-key accounts list the models of xAI's `/v1/embedding-models`). |
| `gemini.embed_content`, `gemini.batch_embed_contents` | Gemini (passthrough on the Gemini API, translated on Vertex AI) and OpenAI-compatible accounts (translated to `POST {base_url}/embeddings` on the Chat or Responses wire, passthrough on the Gemini wire). |
| `xai.videos.generations`, `xai.videos.retrieve` | xAI. `xai.videos.retrieve` also on OpenAI-compatible accounts on the Chat or Responses wire (`GET {base_url}/videos/{id}`). |
| `xai.videos.edits`, `xai.videos.extensions` | xAI, and OpenAI-compatible accounts on the Chat or Responses wire, which send the body as it came to `POST {base_url}/videos/edits` or `/videos/extensions`, a `model` in it renamed for the account. An xAI account answers a 404 on an edit or extension that is not about the model with a retryable, credential-scoped `unsupported`, so a search for a video core does not know goes on to the next account; a call pinned to that account gets the 404. |
| `openai.rest` | OpenAI-compatible accounts on the Chat or Responses wire and OpenAI API keys on Codex. Every other Codex account (a ChatGPT subscription or a Sign in with ChatGPT one) answers `openai.rest`, `openai.embeddings` and `openai.audio.*` with a retryable, credential-scoped `unsupported` with no `status`, before any upstream call. |
| OpenAI videos on xAI | An xAI account serves OpenAI-shaped videos: a create (multipart or JSON; `seconds` becomes xAI's `duration`, `size` its `aspect_ratio` and `resolution`, `input_reference` its `image`; a JSON body's other members pass through, while a multipart body's fields other than `aspect_ratio`, `resolution` and `duration` are dropped) calls xAI's generations endpoint and answers OpenAI's Video object with the id `video_` followed by xAI's `request_id`. The status of a `video_` id is answered in OpenAI's shape. Content downloads the finished video from the URL xAI gives, with neither the account's key nor its headers, and only the `video` variant. Delete confirms the job is on the account and answers it deleted, though xAI has no delete, so the job stays on xAI until it expires. Remix sends the finished video's URL to xAI's edits endpoint. List is not served. |
| Stored responses | Continued (`previous_response_id` passed on) by OpenAI-compatible accounts on the Responses wire, OpenAI API keys on Codex, xAI API keys, and every Kimi and Meta account (which send a Responses request to their upstream's own Responses API). Refused by a ChatGPT or Grok sign-in, an OpenAI-compatible account on the Chat, Messages or Gemini wire, and every account of the other providers. |

#### `codex.models`

The Codex CLI's model catalog.

- The `client_version` query key selects this endpoint, even with an empty value. The GET body is
  ignored.
- One direct call goes to the first enabled, usable account, in account order, whose provider lists
  `codex.models` in `model_lists`, with `request.model` empty and an account carrying only its `id`
  (no settings or credential). No routing reservation, cooldown, concurrency limit, credential
  renewal, result, rotation or usage event is involved. Its errors are returned without updating
  routing state, and are never retried.
- Core builds the body
  `{"client_version":"<version>","models":[{"name":"team/coding","upstream":"gpt-6.1-sol","display_name":"Coding","non_codex":true,"entry":{"slug":"gpt-6.1-sol",...}}]}`.
  It lists that provider's accounts' models under their normal aliases, exclusions and prefixes,
  keeps the first mapping of a repeated public name, and sorts by public name. `display_name` is
  omitted when empty. `non_codex` is true when any other provider's account can also serve that
  public name, including an account with an unknown model list. `entry` (0.66) is the model's
  [native entry](#models) in the `codex.models` format, from the list of the first account of that
  provider whose list has one for `upstream`; omitted when none has (an API-key account's list has
  none).
- The extension returns one JSON object, `{"models":[...]}`, sorted by `priority`: each model's
  `entry` (or, without one, its built-in template for `upstream`; nothing when it has none either)
  with `slug` replaced by `name`, `display_name` by the body's when given, and `upgrade.model` by the
  public name of that upstream in the body (`upgrade` becomes null when the body names no such
  model). It makes no upstream request. Reasoning levels the client's version does not know (`max`
  and `ultra` below 0.144) are removed from `supported_reasoning_levels`, and
  `default_reasoning_level` moves to a level that is left when the default was removed.
- For a model with `non_codex`, the extension sets `prefer_websockets`, `use_responses_lite`,
  `supports_reasoning_effort_updates`, `supports_search_tool` and an existing
  `supports_image_detail_original` to false, `service_tiers` to an empty array, `tool_mode` to
  `"direct"`, and `upgrade` and `availability_nux` to null. It leaves `apply_patch_tool_type` as the
  entry has it: with `freeform`, Codex offers `apply_patch` to the model, and where the account's
  upstream takes no custom tools, core sends it as a function and turns the model's call back into
  the custom tool call Codex reads.
- Core then adds an entry of its own, built from the model's served metadata (display name, context
  length, reasoning levels, image input), for every other chat model it serves that the reply has no
  `slug` for, after the extension's entries. Models that do not answer chat (embeddings, images,
  audio) get none. Without such an account the catalog is those entries alone, and `{"models":[]}`
  when core serves no chat model.

#### The reply

The reply is a stream of events without items: `response.start`, whose `response.format` is the
endpoint's format and whose `response.raw` says how to send the body; then any number of `native`
events, each a JSON string holding the next piece of the body, in order; then `finish`, with `usage`
when the upstream reported it.

```json
{"type": "response.start", "response": {"id": "", "model": "", "format": "openai.responses.compact", "raw": {"content_type": "application/json"}}}
{"type": "native", "raw": "{\"object\":\"response.compaction\",\"output\":[...]}"}
{"type": "finish", "finish": {"reason": "stop"}, "usage": {"input_tokens": 120, "output_tokens": 30}}
```

| `response.raw` field | Meaning |
| --- | --- |
| `content_type` | Required. The body's media type, which core sends as the reply's `Content-Type`. With `text/event-stream`, core sends each piece to the client as soon as it arrives, less any end it holds back ([Body pieces](#secrets-in-body-pieces)). |
| `status` | (0.58) The upstream's status, such as the 202 OpenRouter answers `POST /v1/videos` with. Of pluxy's providers, only the OpenAI-compatible one's passthroughs send it (`openai.rest`, the `xai.videos.*` calls it serves, `openai.audio.*`), with `headers`. Core answers with 200, 201, 202 or 204 as given (dropping the body on a 204), any other 2xx as 200, and refuses a status outside 2xx, or one that is not an integer, as `extension_protocol`. Absent or 0 means 200. Core builds a `gemini.rest` upload reply itself, so it is always 200, but a status outside 2xx there is refused too. |
| `headers` | (0.58) An object of lower-case response header names to values. Core passes only `content-disposition` to the client (exposed to browser clients under CORS), and ignores other names and a value that is empty, longer than 1024 bytes, or holds a byte below 0x20 other than a tab, or 0x7F. A `headers` that is not an object of strings is `extension_protocol`. |

A binary body (`openai.audio.speech`, file content) goes as base64 pieces; core decodes them in
order, and a piece need not end on a whole base64 group. The body is otherwise text: send it as it
should reach the client. Core removes the account's secrets from it, also where one is cut between
pieces ([Secrets in body pieces](#secrets-in-body-pieces)).

#### Errors in the reply

Except for the direct `codex.models` call, an `error` before `response.start` is routed as for
`generate`: core tries another account when it is retryable, and otherwise answers the client with an
error in OpenAI's shape. An `error` after `response.start` ends the body where it is; a
`text/event-stream` body then gets a last `error` event. An account that does not serve the endpoint
(or not for its credential) answers `unsupported`, scope `credential`, `retryable` true, so core tries
another account.

### Sessions

(0.1) A session is a run of requests that needs the same upstream connection, on the same account,
for its whole life: one local connection, one account, one request (a *turn*) at a time. A Responses
WebSocket, for example, keeps the previous response in memory for that socket only (with
`store: false`, nothing else holds it), so the next request names it with `previous_response_id` and
sends only the new input.

```json
{"type": "call", "id": "c-21", "op": "session", "account": {...}, "session": {"format": "openai.responses"}}
```

`session.format` is the request format of its turns, whose upstream state the session holds. The
only kind is [`openai.responses`](#openairesponses-sessions). The extension answers with one frame:

- `{"type": "session.ready"}`: the session is open. The extension may connect upstream now or at the
  first turn.
- An `error`, after which it closes the connection. Code `unsupported` with scope `credential` means
  this account takes no sessions (its settings turn the upstream WebSocket off, say): core then sends
  the same requests to that account as separate `generate` calls and keeps the conversation itself.
  Any other error fails the request that needed the session.

#### Turns

```json
{"type": "session.turn", "account": {...}, "request": {...}}
```

| Field | Meaning |
| --- | --- |
| `account` | Always the account the session opened with. Its `credential` is the newest core holds, which may have been renewed since the session opened: use it for any new upstream connection. A connection already open stays as it is. |
| `request` | A request, as for `generate`. For `openai.responses`, a turn that continues the session's previous response names it in `native.body.previous_response_id`, and its `items` hold only the new input; a turn that continues nothing carries the whole conversation. |
| `capture` | (0.13) As for `generate`. |
| `payload` | (0.15) As for `generate`. |
| `alive` | (0.23) As for `generate`. |
| `raw_parts` | (0.49) As for `generate`. |

Core sends a turn and reads its reply as for a `generate` call: events under the same ordering
rules, ending in one `finish` or `error`. A turn's `error` ends that turn, not the session. Core
sends the next turn only after the last one's terminal event, and once it has read that event, a
turn it sends is never refused. A `session.turn` that arrives before the extension has started to
write the terminal event breaks the protocol: the Go SDK ends the session, cancelling the running
turn and closing the connection. One that arrives while the extension is writing that event is held
as the next turn; its `Turn` starts once the write has finished and the previous `Turn` has
returned.

Core removes every credential the session has carried from every event of every turn.

#### Interrupts

```json
{"type": "session.interrupt", "raw": {"type": "response.interrupt", "response_id": "resp_1", "mode": "discard_partial_items"}}
```

While a turn runs, core may send `session.interrupt` with the client's own control message in `raw`,
in the session's format, only when it targets the running turn's response (the `id` in the turn's
`response.start`). The extension passes it to the upstream and carries on with the turn: whatever
the upstream sends back (an acknowledgement, a `response.incomplete`) arrives as the turn's events.
Nothing answers the frame itself. An extension whose upstream cannot be interrupted ignores it, and
so does one that gets an interrupt after the turn's terminal event was written.

The Go SDK passes every other interrupt, including one that arrives while the terminal event is
being written, to the session's `Interrupt`, once each and in order, while the turn's `Turn` runs.
Interrupts still waiting when `Turn` returns are dropped. It keeps reading the connection while
interrupts wait; more than 16 MiB of waiting interrupts ends the session, and so does an `Interrupt`
call still running 10 seconds after its `Turn` returned.

#### Ending a session

- Core ends a session by closing the connection: when the client disconnects, when the extension's
  generation is replaced (an idle session at once, one with a running turn after that turn), and at
  shutdown. A running turn is cancelled, as for `generate`; the extension then closes its upstream
  connection.
- The extension may end a session by closing the connection between turns. A later turn that
  continues it then fails without reaching the extension, and one that continues nothing opens a new
  session.
- When the upstream connection is lost, the extension keeps the session. A turn running at the time
  ends with an error; a later turn that continues a response held on the lost connection fails
  before any other event; a turn that continues nothing connects upstream again, on the same
  account.

A session holds its extension generation like a running request, so core never moves it to another
account, extension or generation. A crash or stop of the program ends the session. The extension
checks its upstream connection itself (a read deadline between upstream messages, say); the local
connection needs no time limit, since either end sees the other go when it closes.

#### `openai.responses` sessions

The upstream is a Responses WebSocket (`/v1/responses`, as in
[OpenAI's WebSocket mode](https://developers.openai.com/api/docs/guides/websocket-mode)). Each turn
is a Responses request: `native.format` is `openai.responses` and `native.body` is the client's
`response.create` message. The extension sends it upstream as one `response.create` text message,
after applying the turn's [payload rules](#payload-rules).

- `previous_response_id` and `generate` pass through as the client sent them, unless a payload rule
  changes them; the response a turn continues is the `previous_response_id` of the message as it goes
  out. A warmup (`generate: false`) is answered like any turn.
- Every upstream message is one event with the message in `raw`, as for a streamed Responses reply;
  messages the model has no event for travel as `native` events.
- An upstream `error` message or `response.failed` ends the turn with an `error` carrying the message
  in `error.raw`; codes and scopes are chosen as for the same failure over HTTP.
- A connection lost during a turn ends it with an `error`: code `unavailable`, status 502,
  `provider_code` `upstream_websocket_lost`, not retryable (the upstream may have run the turn).
- A turn whose upstream will not take a WebSocket (the Codex extension counts an answer of 400, 404,
  405, 426 or 501 to the upgrade) fails before any other event with code `unsupported`, scope
  `credential`, `provider_code` `upstream_websocket_refused`. Core then closes the session and
  answers that turn, and the client socket's later turns on that account, as for an account that
  takes no sessions.
- A turn that continues a response the session no longer holds fails before any other event with
  code `invalid_request`, status 409, scope `request`, `provider_code`
  `previous_response_not_found`. The client must send the whole conversation again, without
  `previous_response_id`.

Core serves the client side, `GET /v1/responses` upgraded to a WebSocket, and pins one client socket
to one session. Turns on an account that takes no sessions go out as separate `generate` calls, each
carrying the whole conversation so far: core keeps the earlier input and output and removes
`previous_response_id`.

## Login and refresh

Core owns the record of every account added by login: it stores the credential, with a version, and
decides when to renew it. The provider owns the protocol: how to sign in, how to turn an old
credential into a new one, and how to make a [lease](#lease) of one. A provider that signs in lists
`login` and `refresh` in `operations` (and `lease` when it makes leases), and its ways of signing in
in `login_methods`:

```json
"login_methods": [
  {"method": "device", "kind": "device", "label": "Device code"},
  {"method": "browser", "kind": "browser", "label": "Browser"},
  {"method": "api_key", "kind": "api_key", "label": "API key", "inputs": [{"name": "api_key", "label": "API key", "secret": true}]}
]
```

| Field | Meaning |
| --- | --- |
| `method` | Required. Names the method in a login call; unique within the provider. |
| `kind` | Required. `api_key` (the user enters a key), `browser` (the user opens a URL and signs in: OAuth authorization code with PKCE, [RFC 7636](https://www.rfc-editor.org/rfc/rfc7636)) or `device` (the user enters a code on another device: [RFC 8628](https://www.rfc-editor.org/rfc/rfc8628)). |
| `label` | For people. |
| `inputs` | What the user enters when starting the login: each with `name`, `label`, `secret` (hide it) and `optional`. |
| `access` | (0.67) `subscription` (a plan paid by the month) or `key` (a key whose use is paid per request), however the user enters it: a token pasted like a key can still be a subscription's. Core shows it in `pluxy account methods`, and the panel groups the ways to add an account by it; a method without it, or with another value, is grouped by its `kind` and name. It does not set the account's routing, which follows the credential's `kind`, so a method that says `subscription` SHOULD return an `oauth` credential. |
| `about` | (0.71) One or two sentences for people on what the method is for and how it differs from the provider's other methods, at most 300 bytes (core drops a longer one). The panel shows it under the label; without it, the panel describes the method by its `kind`. |
| `more` | (0.71) True marks a method most people never need, such as one that copies a sign-in made elsewhere. The panel lists it under the other ways to add an account. |
| `file` | (0.47) The method also takes a credential file, which core reads with [`login_file`](#login_file) before it logs in. `import` names the management route that takes the file (`vertex` is `POST /vertex/import`), `input` is the method's input that gets the file's content, and `options` are values the route takes beside the file (its form fields or query parameters of the same names). |

The provider does the protocol work: generating and checking the PKCE verifier and `state`, polling
the token endpoint at the interval it gave (and slowing down on `slow_down`), and talking to its own
callback. Core never sees a verifier or an authorization code, only the credential.

### `login`

```json
{"type": "call", "id": "c-9", "op": "login", "account": {"id": "work", "settings": {...}}, "login": {"method": "device", "input": {}}}
```

`login.input` holds what the user entered for the method's `inputs`. The reply is any number of
`login.prompt` frames, then exactly one terminal frame, `login.done` or `error`:

```json
{"type": "login.prompt", "prompt": {"kind": "device", "user_code": "WDJB-MJHT", "verification_uri": "https://example.com/device", "expires_in": 900}}
{"type": "login.done", "grant": {"credential": {"kind": "oauth", "access_token": "...", "refresh_token": "...", "expires_at": 1767225600}, "label": "user@example.com"}}
```

A prompt tells the user what to do; a later prompt replaces an earlier one.

| Prompt field | Meaning |
| --- | --- |
| `kind` | `browser` (open `url`), `device` (open `verification_uri` and enter `user_code`) or `input` (enter `inputs`). |
| `message` | For people. |
| `url` | For `browser`. |
| `user_code`, `verification_uri`, `verification_uri_complete` | For `device`, as RFC 8628 section 3.2 names them. |
| `expires_in` | Seconds the prompt stays valid. |
| `inputs` | What the user may send back, with the fields of a method's `inputs`. An `optional` input is one the login can end without. A browser prompt usually takes the address the browser was sent back to, for when the extension's own callback cannot be reached (the browser is on another machine than core): optional while that callback listens, and required when it does not. |

While a login runs, core may send `login.input` frames with what the user entered for the last
prompt; nothing else follows the call frame:

```json
{"type": "login.input", "input": {"redirect_url": "http://localhost:1455/callback?code=...&state=..."}}
```

| Grant field | Meaning |
| --- | --- |
| `credential` | Required. The new credential. |
| `label` | Names the account for people. Not secret. |
| `identity` | (0.5) The upstream account the credential signs in to, as an object of the fields the provider knows it by, such as `{"email": "user@example.com", "account_id": "..."}`. Not secret; at most 16 fields, each name and value a non-empty string (names up to 64 bytes, values up to 512). |
| `settings` | (0.9) Non-secret, provider-specific account settings, validated and normalised by the extension. MUST NOT hold a secret: secrets belong in `credential`. `null` is absent; any other value MUST be an object of at most 8192 encoded bytes. |

Core uses `identity` and `settings` whatever minor version the program reports. A grant that breaks
their bounds fails the login with `extension_protocol`.

- **Settings.** When adding an account, core merges the grant's settings with the caller's: the
  caller's properties win, explicit `null` included, and nested objects are replaced whole. On a
  login to an existing account, core adds each grant setting the account does not have and changes
  none it has, explicit `null` included. A grant without settings leaves the caller's as they are.
  Caller settings must be an object or absent; `POST /accounts` refuses a non-object with
  `invalid_request` before starting a login.
- **Identity.** Core stores it with the account. On a new login to an existing account, every field
  of the stored identity must be in the new grant's identity with the same value, letter case aside;
  otherwise core refuses the login and keeps the old credential. Report the fields that tell two
  accounts apart: for a provider whose users can belong to several workspaces, both the user and the
  workspace. An account stored without an identity is checked by `label` instead, when both have
  one: the last label a grant for it carried (none when no grant carried one; for an account
  imported from a credential file, the file's e-mail), never a name a person gave the account. An
  account stored before core kept the two apart is checked by its old label, whoever gave it.

A refusal (the user denied access, the code expired, the key was refused) is an `error` with code
`auth`. Closing the connection cancels the login: stop polling and release any callback listener. A
login may wait for a person a long time; core ends it after 15 minutes.

**`login.end`** (0.72). Core keeps the connection open after `login.done` until it has decided on the
grant, then sends one last frame and closes it:

```json
{"type": "login.end", "login_end": {"state": "failed", "code": "same_account", "message": "this sign-in is for account ..."}}
```

`state` is `done`, `failed` or `cancelled`. A failed login has the `code` and `message` of the
management API's login error, such as `same_account` (the sign-in is for an account core already
has) or `different_account`. An extension that serves a page to the person's browser, as the SDK's
callback listener does, can wait for it (at most 10 seconds) to tell the person how the sign-in
ended. An extension needs nothing else from it, and may close the connection after `login.done`.

### `login_file`

(0.47) Core reads a credential file for a login method with `file` before it logs in, to learn which
account the file adds, without the extension signing in or reaching the network.

```json
{"type": "call", "id": "c-12", "op": "login_file", "login": {"method": "service_account", "input": {"service_account": "{...}", "location": "us-east1"}}}
{"type": "login_file.result", "file": {"id": "vertex-my-project", "settings": {"vertex": {"project": "my-project", "location": "us-east1"}}, "label": "my-project (sa@my-project.iam.gserviceaccount.com)", "reply": {"project_id": "my-project", "email": "sa@my-project.iam.gserviceaccount.com", "location": "us-east1"}, "auth_code": "invalid_service_account"}}
```

`login.input` holds the file's content under the method's `file.input`, and each option the person
gave under its name.

| Field | Meaning |
| --- | --- |
| `id` | Required. The ID of the account the file adds, at most 1024 bytes. Core refuses an ID that is not a valid account ID. |
| `settings` | A new account's settings: an object of at most 8192 bytes that never holds a secret (core refuses settings that hold a piece of the method's secret inputs). |
| `label` | Names a new account for people; at most 512 bytes. |
| `reply` | What core adds to its reply to the import, by name: at most 16 fields, names up to 64 bytes, values up to 512. Not secret. |
| `auth_code` | The code of core's reply when the login refuses the file's credential (an `error` with code `auth`): a 400 whose message starts with the code's words, as `invalid service account: ` does for `invalid_service_account`. A lower-case letter and at most 63 lower-case letters, digits and `_`. |

When an account with that ID exists and belongs to the provider, core calls `login_file` again with
`account`: its `id`, `settings` and a `credential` holding only its `kind`. The extension answers
again (the settings, label and reply for that account, such as the location it already has), or
refuses. Core then logs in with the method: to the existing account, or to a new one with `id`,
`settings` and `label`, with the file's content under `file.input`.

To refuse a file, answer an `error` with code `invalid_request`: its `provider_code` is the code of
core's reply (default `invalid_request`), and `status` 409 makes the reply a 409, for a file that
conflicts with the existing account. Core removes the method's secret inputs from the result, from
an error, and from the program's output while the call runs, and treats a result that breaks these
bounds as `extension_protocol`.

### `refresh`

```json
{"type": "call", "id": "c-12", "op": "refresh", "account": {"id": "work", "settings": {...}, "credential": {...}}, "refresh_reason": "scheduled"}
{"type": "refresh.done", "grant": {"credential": {"kind": "oauth", "access_token": "...", "refresh_token": "...", "expires_at": 1767229200}}}
```

The reply is `refresh.done` with the renewed credential, whole (core replaces the stored one with it;
keep the old refresh token when the provider did not send a new one), or an `error`.

`refresh_reason` (0.56) says why core renews, for a provider whose token endpoint takes the reason. A
renewal already running when another reason comes up carries the reason of the one that started it.
An extension that does not know the value treats it as absent.

| Reason | Meaning |
| --- | --- |
| `scheduled` | The time core renews it at has come: its `refresh_at`, or an earlier one for a sign-in it [lends](#lease). |
| `expiry` | Its `expires_at` is within 5 minutes or past. |
| `rejected` | The upstream refused it. |
| `manual` | Someone asked for a renewal through the management API. |

| Failure | Report | What core does |
| --- | --- | --- |
| The provider refused the grant itself (OAuth `invalid_grant`): only a new login helps. | `auth`, scope `credential`, not retryable. | Marks the account as needing a new login and sends no more refreshes for it on its own. Until `expires_at` passes, requests keep using the `access_token`; one with no `expires_at`, or one whose refresh core sent because the upstream refused that `access_token`, is held at once. |
| The request never reached the token endpoint (connection refused, host not found, TLS handshake failed). | `unavailable`, scope `endpoint`, retryable. | Keeps the credential and tries again later. |
| The token endpoint answered 5xx, or the request was sent and then failed (reset, timed out, unreadable reply). | `unavailable` (or `upstream`), scope `endpoint`, not retryable, with `retry_after_ms` when known. | Keeps the credential and tries again later. |
| The token endpoint rate limited the call (429). | `rate_limit`, retryable, with `retry_after_ms` when known. | Keeps the credential and tries again later. |

**One at a time.** Core sends at most one refresh per credential at a time. A request waits for it
unless the credential has an `access_token` and an `expires_at` still to come; then the request uses
it and the refresh runs alongside. Core applies the result only if the stored credential has not
changed since the refresh began (a new login, a removal); otherwise it discards it.

**Never cut short.** A refresh is never cancelled because a client stopped waiting (a provider that
rotates refresh tokens, [RFC 9700 section 4.14](https://www.rfc-editor.org/rfc/rfc9700#section-4.14),
may already have retired the old one): only core shutting down, or the call running past its minute,
ends it. A core that is stopping starts no refresh, and waits up to 8 seconds for the refreshes
already running before it stops its extensions. When saving the renewed credential fails, core uses
it anyway and saves it again later; while core runs, it never sends the old refresh token again. If
core stops before a save works, the old credential is what is on disk, and the next start treats it
as below.

**Renewal out.** Before it sends a refresh, core notes in the account's record that a renewal is out.
A reply that says the request never reached the token endpoint (`retryable` true), an extension that
was not running, a new credential and a refusal clear the note. Any other failure (a 5xx, a request
that failed after it was sent, a call that ran past its minute or was cut off by core stopping)
leaves it, since the provider may have spent the refresh token; so does a core that stops while the
call runs. While the note is there and the credential has an `access_token` whose `expires_at` is
more than 2 minutes away, or that has no `expires_at`, core keeps using that access token and does
not renew on its own until 2 minutes before `expires_at`, or at all without one (a provider that
spent the refresh token refuses it, and some then revoke the whole sign-in). An upstream that refuses
the access token still renews, once 5 minutes have passed since the failed call, and a person asking
for a renewal renews at once. The note is kept on disk with the credential; when it cannot be saved,
core keeps it in memory, sends the refresh, and saves the note as it saves a renewed credential.

**When core renews.** At the credential's `refresh_at`, on the first request after it (a home renews
the sign-ins it can lend with no request, [devices.md](../user/devices.md)); before first use, for an
`oauth` credential with no `access_token` (core does not send one on a request while the extension
can renew it, and a renewal that returns one counts as giving a credential already due); and when the
upstream refuses it with an `auth` error, once per request. After a renewal that failed in a way that
may pass (one that ran past its minute, say), core waits 5 minutes, or the `retry_after_ms` given,
before renewing on its own again; after one that gave a credential already due, 30 seconds. An
extension never refreshes on its own.

### `lease`

(0.52) A lease is a credential that makes calls on an account and nothing else: it cannot renew or
re-create the sign-in it came from. Core asks for one to let a core on another device use the account
while only the core that holds the sign-in renews it.

```json
{"type": "call", "id": "c-14", "op": "lease", "account": {"id": "work", "settings": {...}, "credential": {...}}}
{"type": "lease.done", "grant": {"credential": {"kind": "oauth", "access_token": "...", "expires_at": 1767229200, "data": {"account_id": "..."}}}}
```

The account carries the stored credential, whole. A lease:

- has the stored credential's `kind`, so the account stays in the same pool;
- holds what `generate`, `count_tokens`, `endpoint`, `models`, `check`, `quota` and sessions need,
  and every operation of the extension works with it in place of the stored credential;
- never holds a `refresh_token`, a `refresh_at`, or anything else that renews or re-creates the
  sign-in, such as a client secret, a service-account key, a login token, or an ID token the provider
  trades for an API key (OpenAI's does). Build it from the fields calls read (an allow-list), never
  by removing the ones you know of from the stored credential, so a field the stored credential gains
  later stays out of leases;
- has `expires_at` when its access token stops working, when that is known.

Answer from the stored credential, without reaching the provider, unless the provider can mint a
token for calls only (a service account's access token, a downscoped token); then the lease holds
that token and its `expires_at`. A minted lease SHOULD have more than 20 minutes to live, because the
core that lends it asks for the next one 15 minutes before it expires. Never start a sign-in or spend
a refresh token to make a lease.

| Failure | Report |
| --- | --- |
| The credential cannot be leased (a sign-in with no access token, a kind the extension does not lease). | `unsupported`, scope `credential`. The account stays on the core that holds it. |
| Minting a token failed. | As for `refresh`. |

Core refuses a `lease.done` whose lease has another kind, holds neither `api_key` nor `access_token`,
or holds a `refresh_token`, a `refresh_at` or the stored refresh token anywhere in it, as
`extension_protocol`. In Go, `sdk.CallOnly` builds a lease from the stored credential and the `data`
a type of the extension's own lists, and the SDK refuses a lease core would refuse. `sdk.LeaseKey`
leases an API key with the address `sdk.BindKeyAddress` recorded on it, so a lease of a key checked
at a gateway is sent only there.

### Errors in login and refresh calls

For a `login` or `refresh`, `retryable` is true only when the provider certainly did not run the
request: it never reached the provider, or, for a `refresh`, the provider refused it with a 429.

- Send `retryable: true` for the first only when you are sure: the connection was refused, the host
  name was not found, the TLS handshake failed, or anything else went wrong before the first byte of
  the request was written.
- A request that was written may have run, so these are not retryable: a 5xx, a connection reset or
  timed out after the request was sent, and a reply that could not be read or understood. Keep the
  code and scope you would use otherwise (such as `unavailable` with scope `endpoint`) and set
  `retryable` false.
- For a `refresh`, a 429 stays retryable, with `retry_after_ms` when the provider said how long. For a
  `login`, a 429 is an answer like any other: set `retryable` false and keep `retry_after_ms`; the
  person starts the sign-in again (`sdk.APIKeyLogin` does this).

A login that polls for the user (the device grant) polls again after a poll that failed before the
request was sent, after a 429 or a 5xx (waiting the interval, or `Retry-After` when that is longer,
at most 5 minutes), and after `authorization_pending` and `slow_down`, which work as RFC 8628 says.
It goes on until the user approves, the code's lifetime is over, or the call is cancelled. It stops
with the error when the provider refuses the grant for good (`invalid_grant` and the like), when it
answers anything else that is not a success and that the provider does not use for "not approved
yet", or when a poll failed after it was sent and no answer came back: that one is `unavailable` and
not retryable (`sdk.PollDevice` does this).

In Go, `sdk.TrackSend` wraps a request and tells you, after it failed, whether any of it was written.

## Call options

### Payload rules

(0.14; 0.15 for session turns) Core's config may hold payload rules (`payload`,
[config.md](config.md)): fields to set, fill in or remove in the JSON body an extension sends
upstream. Core works out which rules apply to a `generate`, `count_tokens` or `endpoint` call or a
session turn, and sends only those, in `payload`:

```json
"payload": {
  "override": [{"models": [{}], "params": {"service_tier": "priority", "reasoning.effort": "high"}}],
  "filter": [{"models": [{"exist": ["tools"]}], "params": ["tools.#(name==\"apply_patch\")"]}]
}
```

| Field | Meaning |
| --- | --- |
| `default`, `default-raw` | Rules that write each of their `params` where the body has no value yet. |
| `override`, `override-raw` | Rules that write each of their `params` over what the body has. |
| `filter` | Rules that remove each path in their `params`, a list. |
| rule `params` | For the first four lists, an object of path to value. In the `-raw` lists a value is JSON text (a string), written as the JSON it holds. |
| rule `models` | When the rule applies: when the conditions of any entry hold on the body. Core has already matched each rule's model names, `protocol` (the provider's [`payload_channel`](#what-a-provider-declares)), `from-protocol` and `headers` to the call, so an entry holds only conditions on the body; `{}` always holds. |
| model `match` | A list of objects of path to value: each path's value must equal its value (as decoded JSON, so `1` equals `1.0`). |
| model `not-match` | The same, but no path may equal its value. |
| model `exist`, `not-exist` | Lists of paths that must hold a value that is not `null`, or must not. |

A path is a list of parts joined by dots: a key (`\.` for a dot in it), an array index, or a query
that picks the first element of the array before it that matches (`#(name=="apply_patch")`) or every
one (`#(type=="message")#`). A query is terms `key==value` or `key!=value`, joined by `&&` and `||`
(`&&` binds tighter), where key is a dotted path of plain keys and value is a JSON string, number,
`true` or `false`. Core refuses at config load every path outside this and every raw value that is
not JSON, so an extension may skip any it cannot apply.

An extension applies them:

- to the body of each upstream HTTP request the call makes whose `Content-Type` is
  `application/json` or a `+json` type and that has no `Content-Encoding`, after everything the
  extension does to the body, and once: a request sent again is built afresh and gets them again,
  but a body never gets them twice. Other bodies (protobuf, forms), and a body that is not a JSON
  object or array, stay as they are;
- for a session turn, to the message sent upstream for the turn (for `openai.responses`, the
  `response.create` message), once, after everything the extension does to it. A message that is no
  turn, such as the client's interrupt, gets none, and connecting the upstream socket for a turn
  makes no second message;
- relative to the model request: an extension whose body carries the request inside another object,
  such as `{"project": ..., "request": {...}}`, applies them inside `request`;
- in this order, checking each rule's conditions on the body as it is when the rule's turn comes:
  `default`, then `default-raw`, each rule in order and each of its params in sorted path order,
  writing only where the body has no value and no earlier default wrote one (the first default
  wins); then `override`, then `override-raw` (the last write wins); then `filter`. A field the
  extension filled in itself counts as present.

A query that matches nothing names nothing to write or remove. Writing a path creates what it needs:
the missing objects on the way (in place of a value on the way that is neither an object nor an
array) and, for an index past an array's end, `null` elements up to it.

Older extensions: core fails a call or turn that rules apply to itself, with `unsupported` (scope
`credential`), when the program reports below 0.14 (0.15 for a turn), so routing moves on and the
request never leaves without them. A refused turn does not end its session.

In Go, `sdk.Upstream` applies them to each request made with the handler's context, with the engine
in `github.com/stdotwork/pluxy/sdk/payload`; `sdk.WithPayloadRoot` on a request's context names the
object that holds the request. A session handler passes the message it sends for a turn, made with
the turn's context, to `sdk.ApplyPayload`, once, on the final message; a message sent as an HTTP
request through `sdk.Upstream` already gets them, and MUST NOT go through `sdk.ApplyPayload` too. The
SDK refuses a call or turn with rules when the process has created no `sdk.Upstream` transport.

### Upstream capture

(0.13) The extension reports what it sent upstream and what came back, for core's request logs
(`logs.request_log`, [config.md](config.md)). Core sets `capture` on a `generate`, `count_tokens` or
`endpoint` call or a `session.turn` only while its config writes every request to a request log. A
call without it records nothing. Other operations, and the `session` call that opens a session,
never carry it.

For a call with `capture`, the extension records each upstream HTTP request and WebSocket handshake
the call makes, with what came back, and sends one `diagnostic` frame before the terminal event:

```json
{"type": "diagnostic", "diagnostic": {"upstream": [
  {"request": {"time_ms": 1794268800123, "method": "POST", "url": "https://api.openai.com/v1/chat/completions",
     "headers": {"Authorization": ["Bearer [redacted]"], "Content-Type": ["application/json"]},
     "body": "{\"model\":\"gpt-4.1-mini\",\"stream\":true,...}", "body_size": 312},
   "response": {"time_ms": 1794268800456, "status": 200, "headers": {"Content-Type": ["text/event-stream"]},
     "body": "data: {...}\n\n...", "body_end": "...data: [DONE]\n\n", "body_size": 412345}}
]}}
```

| Field | Meaning |
| --- | --- |
| `upstream` | The call's exchanges, in the order their requests were sent. At most 2: when the call made more, its first and its last. |
| `upstream_left_out` | How many exchanges between those two were left out. |
| exchange `request` | The request as sent: after everything the extension, the account's [headers](#headers) and the [payload rules](#payload-rules) did to it. |
| exchange `response` | What came back. Absent when no response came, with `error` saying why. |
| exchange `error` | Why the request got no response, such as a refused connection. |
| `time_ms` | When the request was sent, or the response's headers arrived, in Unix milliseconds. |
| request `method`, `url` | The HTTP method and the whole URL, without its user name and password and with the values of secret query parameters replaced by `[redacted]`. A query that does not parse (a bad percent escape, a `;`) is replaced whole by `[redacted]`. |
| `headers` | An object of name to a list of values, as sent or received, at most 16 KiB (below). |
| `headers_left_out` | How many header lines did not fit in `headers`. |
| response `status` | The HTTP status. |
| `body` | The body as text (bytes that are not UTF-8 arrive as U+FFFD): all of it, or, when it is longer than 128 KiB, its first 32 KiB. |
| `body_end` | When the body is longer than 128 KiB: its last 96 KiB. |
| `body_size` | The body's full length in bytes; for a response, how much the extension had read when it sent the frame. |
| `body_stopped` | (0.17) True when the body was not read to its end: the extension stopped reading (after the first MiB of an error, or at a stream's last event), a read failed, or the frame was sent first. |

The extension:

- removes secrets first: the value of every header and query parameter whose name is about
  authentication (the rule under [Headers](#headers)) becomes `[redacted]`, keeping a scheme such as
  `Bearer [redacted]`;
- keeps at most 16 KiB of header lines per request and per response, each line (one value of one
  header) counting its name, its value and 3 bytes (so at most 5,461 lines), taking names in sorted
  order and counting the lines that do not fit in `headers_left_out`;
- records a request body as it is sent and a response body as it reads it, keeping only its start
  and end: it never holds a whole stream, delays the request to read its body first, or delays a
  piece of a reply to record it;
- sets `body_stopped` on a body whose reader did not see its end, however the read stopped, unless
  every byte of a body of known length was read (a transport can send a request body's last byte,
  and get the answer, before its last read sees the end). A body known to have nothing to read is
  read to its end; the Go SDK treats only a body the transport gives as `http.NoBody` that way. It
  does not mark a response with neither a length nor chunked encoding whose connection closes early,
  which cannot be told from one that ended there;
- leaves out credential traffic the call makes for itself whose secrets core does not know, such as
  trading a key for an access token;
- records a WebSocket handshake as an exchange: the `GET` request and the `101` response's status
  and headers, with no body. Messages on the socket are not captured. A turn on a socket an earlier
  turn opened makes no exchange, and a socket the `session` call opened before any turn is not
  captured.

A `diagnostic` is not an event and takes no part in the ordering rules. Send at most one per call or
turn, at any point before its terminal event.

Core writes each exchange into the request's log, between the client's request and its reply. It
ignores a `diagnostic` on a call it did not ask to capture, keeps at most two exchanges per request
log (the first and last, across every account a request tried), and holds what it gets to the bounds
above whatever the extension sent. Where a body is cut, core also drops the bytes beside the cut that
could be the start or end of a credential cut in two. A `body` and `body_end` with nothing left out
between them are one text: core redacts them as it does [body pieces](#secrets-in-body-pieces) and
logs them joined. Where a body has `body_stopped`, core drops a run of 4 bytes or more at its end
that starts a form of the credential, leaves out what could be the start of a secret of its config
(as on the start's side of a cut, looking back no further than the last line break), and ends the
body with a line saying it was not read past there. A program below 0.17 never sets `body_stopped`,
so its logged bodies can keep the start of a secret at their end. From the body of a reply whose
status is 400 or more, or of every reply when the call or turn ended in an error, core also removes
the [pieces](#pieces-of-secrets-in-error-text) of the account's secrets; it holds the `diagnostic`
until the terminal event says which.

In Go, `sdk.Upstream` does all of this for each client it wraps, for requests made with the
handler's context; a request made with `sdk.Uncaptured(ctx)` is sent the same way but not recorded.

### Alive frames

(0.23) A model can think for minutes while its upstream sends only bytes that carry no reply, such
as keep-alive comments. The extension then sends `alive` frames, so core can tell a quiet call from
one that stopped answering. Core sets `alive` on a call or turn only for a program that reports 0.23
or more.

```json
{"type": "alive"}
```

- During such a call or turn, when upstream bytes arrive (response headers or any body bytes, over
  HTTP or an upstream WebSocket) and the extension has sent core no frame for 10 seconds, it sends
  one.
- (0.38) It also sends one when the first response headers of a call arrive, unless it has already
  sent a frame.
- An `alive` frame carries nothing else and may come at any point before the terminal event, never
  after. It is not an event: it does not count in the ordering, and core never passes it to a
  client.

Core's deadlines:

- (0.38) A call on which core has received no event and no frame for its `header_ms` plus 5 seconds
  ends (no limit when `header_ms` is 0). The 5 seconds are for the extension's own work before its
  first upstream request; the upstream's wait for headers is inside `header_ms`.
- After the first event or frame, a call or turn on which core receives nothing for as long as the
  SDK may wait on the upstream plus 60 seconds ends: for a streamed request the longer of the header
  and idle limits, and for one that is not streamed the longest of the header, idle and total limits.
  A limit that is off (`0`) counts as one hour here; an account that needs a longer silent wait sets
  the limit instead of turning it off.

Either deadline ends the call or turn with `extension_timeout` and a log line. Before the reply has
started this is retry-safe, so core can move the request to another account; after, it ends the
reply with that error. A program below 0.23 gets no deadline, since it cannot promise alive frames.

The Go SDK sends alive frames for every request made through `sdk.Upstream`; an extension that makes
upstream requests another way sends them itself, or reports a lower minor version.

## Errors

```json
{
  "type": "error",
  "error": {
    "code": "rate_limit",
    "message": "Rate limit reached for requests",
    "status": 429,
    "provider_code": "rate_limit_exceeded",
    "retryable": true,
    "scope": "model",
    "retry_after_ms": 20000
  }
}
```

| Field | Meaning |
| --- | --- |
| `code` | Required. One of the codes below. |
| `message` | Human-readable and safe to show the client. Never include credentials. |
| `status` | The upstream HTTP status, when there was one. |
| `provider_code` | The upstream's own error code, when there was one. |
| `retryable` | True only when the upstream certainly did not run the request (it was refused), so trying again, later or on another account, is safe. For `login` and `refresh`, see [Errors in login and refresh calls](#errors-in-login-and-refresh-calls). |
| `scope` | What the failure is about (below). |
| `retry_after_ms` | When the upstream said to try again, in milliseconds from now. |
| `raw` | The upstream's error body, as the extension got it. |
| `usage` | Usage the upstream reported before the failure, as in `finish.usage`. A reply that fails partway may still have cost tokens. |
| `quota_window_minutes` | (0.6) For `quota`: the length of the usage window that is used up, when the upstream said (300 for a five-hour window). Core passes it on in its usage-limit reply (`routing.quota_response_mode: usage-limit`). |
| `dropped` | (0.16) Only on a refusal under `drop_policy` `reject`: the paths of the request's parts the upstream's format cannot carry, as the translation's losses name them. Core tells such a refusal from an account that cannot serve the call by it ([`count_tokens`](#count_tokens)). |
| `headers` | (0.34) Upstream [rate-limit headers](#rate-limit-headers) on an error reply, such as a 429. |

Core removes the account's secrets from `message`, `provider_code` and `raw` before passing them on
([Secrets](#secrets)).

| Scope | Meaning | Default for |
| --- | --- | --- |
| `request` | This request alone: it is bad, or the upstream's reply to it failed (a 2xx stream that ended before the reply finished). Nothing is held against the account, model or endpoint, except for `account_closed`. | |
| `credential` | This account. | `auth`, `permission`, `account_closed` |
| `model` | This model on this account. A rate limit or quota is `model` unless the provider says it covers the whole account, such as a subscription's used-up usage window; core holds back only the model for a plain 429. | `rate_limit`, `quota`, `not_found` |
| `endpoint` | The upstream endpoint. | `upstream`, `unavailable`, `extension_timeout` |

Codes an extension sends:

| Code | Use for |
| --- | --- |
| `invalid_request` | The upstream rejected the request itself. |
| `auth` | The credential was refused. |
| `permission` | The credential is valid but not allowed this request. |
| `account_closed` | (0.20) The provider closed, suspended or deactivated the account, or refused it for a breach of terms. It counts toward taking the account out whatever its `scope`: three refusals in a row take it out. When `retryable` is true, the request moves on to sibling accounts as for any retry-safe account failure, unless `scope` is `request` (the refusal is about this request's content): then it stops there. |
| `not_found` | The model or resource does not exist upstream. |
| `rate_limit` | Too many requests; try again later. |
| `quota` | A usage allowance is used up. |
| `unsupported` | The extension does not support what was asked. |
| `upstream` | The upstream failed (a 5xx, say). |
| `unavailable` | The upstream could not be reached. |
| `cancelled` | The call was cancelled. |
| `internal` | A bug or unexpected state in the extension. |
| `extension_timeout` | (0.23) The extension's own upstream timer cut an attempt before any response byte arrived. Send status 504, scope `endpoint`, `retryable` true ([Timeouts](#timeouts)). |

Codes core produces itself:

| Code | When |
| --- | --- |
| `extension_crashed` | The connection ended without a terminal event. |
| `extension_protocol` | The program broke a rule of this document. |
| `extension_unavailable` | The program is not running. |
| `extension_timeout` | The program sent nothing for longer than [alive frames](#alive-frames) allow, or a call that is not streamed ran past core's [limit](#timeouts) for it. |

In Go, `sdk.RetryAfter` turns a `Retry-After` header (seconds or an HTTP date) into
`retry_after_ms`, and `sdk.RateLimitRetryAfter` falls back, for a `rate_limit` 429 without a usable
`Retry-After`, to the reset headers OpenAI (`x-ratelimit-reset-*` durations) and Anthropic
(`anthropic-*-reset` RFC 3339 times) document. Those say when a limit is fully replenished, an upper
bound, and are used only for a limit whose `remaining` header is `0` and when nothing better is
given.

## Secrets

Core removes every secret it knows of from everything a program sends back, replacing it with
`[redacted]`, so a provider's echo of a key never reaches a client or a log. A program still MUST
NOT write secrets into its replies or its output, and SHOULD keep values that are not secret,
especially short ones, out of a credential.

### What counts as secret

- **The credential.** Every string in it except `kind` and the values of the `data` members the
  provider declares public ([`credential`](#what-a-provider-declares)).
- **The account's settings.** Every value below a key named like a secret (such as `api_key`,
  `password`, `*_token`, `accessToken` or `aws_secret_access_key`: names are compared in lower case,
  with letters folded as core folds JSON keys (`ſ` is `s`), whatever joins their words, or none, and
  may end in a number or a word such as `value` or `pem`); header values about authentication or
  named like a secret in an object whose name holds `header` (`extra_headers`, `headers_override`);
  any URL with a user name, password or query (a `base_url` with a token in it), or with a parameter
  named like a secret in its fragment, as the management API hides them, and of such a URL also its
  user name, its password, the two together (in Basic form too) and the value of each parameter
  named like a secret (`key`, `token`, `sig`, ...) in its query or fragment, split on `&` or `;`, as
  written and decoded. `true`, `false`, `null` and the empty string below a secret key carry no
  secret. When the settings change, core keeps removing every earlier settings' secrets from the
  program's stderr and stdout until it exits, for calls that still run with them.
- **The proxy's** user name and password, and **header values** named like secrets
  ([Headers](#headers)).
- **The package's secret settings**: `writeOnly` values of 8 bytes or more, and the values core's
  rules find by name ([The attach connection](#the-attach-connection)).
- **A login's inputs**: whole when the login method or prompt marks the input `secret`; by the same
  parts as a URL's when it is a plain `http` or `https` URL; not at all when it is a number of at
  most five digits (such as a port) in an input not marked `secret`; whole otherwise.

A settings secret shorter than 8 bytes is left in text (the management API still shows it as a
placeholder). A credential's strings are removed whatever their length.

### Where core removes them

| From | What |
| --- | --- |
| Events | `message`, `provider_code`, `dropped`, every `raw` field, every `opaque` `data`, the response's `id`, `model` and `translation`, every item's `call_id`, a tool call's name and the finish's `raw_reason`. Generated text is the reply itself and passes as it is. |
| Enumerated fields | In an error's `code` and `scope`, the response's `format`, the finish's `reason` and an opaque's `format`, a value core defines passes as it is, and any other value that holds a secret is replaced whole with `[redacted]`. |
| Other replies | Every string of a `*.result` and `*.done` frame, including a quota's `raw`; login prompts; diagnostics; endpoint [body pieces](#secrets-in-body-pieces); command output; UI piece data; hook refusals and route errors. A login grant's `label` and `identity` pass as they are. |
| Core's own text | An account's health and saved routing state, a saved sign-in refusal, the lines `GET /logs` serves, and the title and body of a `notify` host call get the [error text rules](#pieces-of-secrets-in-error-text) below. |
| The program's output | stderr and stdout lines ([Program output](#program-output)). |

A call's replies, a session turn's and a login's are cleaned of every secret core has sent the
program, also one sent while the call runs, from the moment core sends it.

### Forms

Core removes each secret in its JSON, URL and base64 forms and as quoted in core's own messages,
also where it is spelled with JSON or percent escapes nested up to 8 times, counted from the text as
it reaches core (in JSON, a string's own escapes are the first of those 8), so a text is read to the
same depth whole and in pieces.

- A string that holds invalid UTF-8 is removed as its bytes are, and with each invalid byte read as
  U+FFFD, as a JSON decoder reads it.
- A secret that holds `"` is also removed where that `"` is the quote that starts or ends a JSON
  string: the part inside the string becomes `[redacted]`, so a text that is JSON stays valid JSON
  when it reaches core in one piece; in a body that reaches core in more than one piece, that quote
  can be removed with the secret. Where such a secret runs across two JSON strings, only its
  spelling without escapes is found.
- A string with whitespace before or after it is also removed without that whitespace, when what is
  left is 8 bytes or more.
- In text that is not JSON on its own, a JSON number that holds a secret becomes `0`, so the JSON in
  it stays valid. Where a longer secret starts in that number and goes on past its end, the rest of
  it after the character that ends the number (and any spaces) is replaced too, together with the
  rest of the next number by `0` when it starts that number. Where that rest holds JSON punctuation
  (`"{}[]:,`), only the number becomes `0` when a secret lies wholly inside it, and otherwise the
  whole secret is replaced with `[redacted]`. In JSON, each number is judged on its own: one that
  holds a secret becomes `0`.

**Short forms.** A form shorter than 8 bytes is removed only where it stands as itself: not where it
starts with a letter (`A` to `Z` or `a` to `z`) that follows a word of other letters, or ends with a
letter that another letter follows, so a one-letter key leaves `broke` as written.

- A letter spelled with an escape (`\u0041`) or right after a `\`, a word that follows an escape
  (`%2Afoo`) or runs into a `\` or `%` (`foo\n`, `foo%`), and a letter that is part of another of
  these forms, also where that form is spelled with escapes, do not count as such letters. In a
  string of a text that is JSON, an escape for a character other than a letter, `\` or `%` (such as
  `\"`, `\n`, `\t` or `\u002D`) ends a word as the character itself does.
- Core keeps such a form inside a word only where the text near it settles that, so the same rule
  holds when the text reaches core in pieces. The *run* around the form is the bytes on each side of
  it that are letters, digits, the other characters escapes are written with (`\`, `%`, `"` and
  `/`), bytes of any form core removes, or bytes outside ASCII; on each side it must end within 64
  bytes of the form, at the start or end of the text or at another byte, with no `\` right before
  that byte on the left. The run must be valid UTF-8 and hold no `\` or `%`. Any other form in it
  must be a word of letters under 8 bytes, not only `e` and `E`, that does not overlap the form, and
  then no form may hold `[` or `]`. The word (the form with the letters next to it on both sides)
  must hold a character other than those of a JSON number (digits, `-`, `+`, `.`, `e` and `E`), and
  a run of those characters at the form's start or end must end inside the run.
- When a secret holds U+FFFD or invalid UTF-8, no form stays inside a word.
- A body that reaches core in pieces (an endpoint's reply, a command's output) is judged by the same
  rule on its bytes as they come, before core reads any JSON in it, so there an escape near the word,
  such as `\n`, removes the form where the whole text read as JSON keeps it. Where core gives up on a
  text (in JSON, on a string) because its escapes nest too deeply and replaces all of it with
  `[redacted]`, a body in pieces can still keep such a form inside a word that no escape reaches.

### Parts of a secret

A secret made of parts (in the credential, the settings, the proxy or the headers) also counts part
by part, since an upstream may echo only one part: core removes each part of 8 bytes or more, in the
same forms, but never the public prefix, scheme or name around it. It splits these structures, and
each part again, up to 4 times; of what is still left to split then, the last word is a part too, so
a token behind more schemes or prefixes than that is still found:

- an authorization value, `Bearer <token>` or `Basic <base64>` (the scheme in any letter case): the
  token, or the base64 text (standard or URL-safe, padded or not), what it decodes to when that is
  text or holds a `:` (`user:password`, in any encoding) and the password, or the user name when the
  password is empty, as a key sent as Basic's user name is;
- a token behind a public prefix, `<prefix>$<token>` or `<prefix>:<token>`, such as Devin's
  `devin-session-token$<jwt>`, Meta's `dca:<token>` or `Name: value`, where the prefix is a letter
  and up to 31 more letters, digits, `-`, `_` or `.`, and the token (spaces and tabs after the `$`
  or `:` aside) does not start with `/`, so a URL's `scheme://` is not one: the token;
- a cookie list, `name=value; name=value` (or one pair): each value, its double quotes aside, where
  the name is an HTTP token and the value holds only cookie characters. A value that is empty or only
  `=` characters, its quotes aside, adds no part: after a key's first `=` that is base64 padding, so
  `abc==` is no pair, while `abc=def==` still is.

In Go, `protocol.SecretParts(s, 8)` returns a secret's parts. With a smaller minimum it also returns
shorter parts, so a secret whose parts are all short, which has some, can be told from one with none
of these structures, which has none.

### Pieces of secrets in error text

An upstream may echo a piece of a credential, such as its first 24 characters and `...`, which none
of the forms above is. So from an upstream's error text core also removes every run of token
characters (letters, digits and `_-.+/=~`) that holds 4 or more consecutive characters of one of the
account's secrets, or 8 or more of a long token, reading a run as written and with its escapes
decoded (JSON's `\/`, `\\` and `\uXXXX`, and percent-encoding's `%XX`, nested up to 8 times); a
`[redacted]` already there stays.

- A run also takes any other character one of the account's secrets holds, such as a password's `@`
  or a letter outside ASCII, so a cut of such a secret is one run. Whitespace, control characters,
  quotes, brackets, commas and backslashes always end a run.
- A PEM private key counts by its lines and its unwrapped body, at 8 bytes or more in a row.
- A *long token* is a secret that, trimmed of the whitespace around it, is one run of 32 or more token
  characters and is not base64 (standard or URL-safe, padded or not) of text. A cut of 4 to 7 bytes
  of a long token or a PEM key is not removed, so an ordinary word of an error stays, such as `test`
  for a key that spells it, or `Signature` for a PEM key whose body spells `Sign`. Every other secret
  stays at 4, each by its own text: a shorter one, which may be hand-picked, and a longer value that
  can hold a shorter secret, such as a header with a scheme other than `Bearer` or `Basic`, a JSON
  value, or Basic's base64 of `user:password`.

The rule runs on an error's `message` and on each string value of its `raw` (object keys are names,
and stay), on every call on an account and on a login, and on a [captured](#upstream-capture)
upstream reply's body whose status is 400 or more, or of every reply when the call or turn ended in
an error, such as a 200 stream that ends in an error event. Since it also replaces ordinary words
that share 4 characters with a secret, core never applies it to a reply that succeeded.

The account's secrets for this rule are the credential's `api_key`, `access_token` and
`refresh_token`, the value of each header named like a secret, the proxy's user name and password,
and the secrets core finds in `settings` (those `GET /accounts` hides), a URL counting by its user
name, password and the values of its parameters named like a secret only, in its query or in the
fragment an OAuth redirect carries, split on `&` or `;`; and, on a login, each value the user entered,
as [above](#what-counts-as-secret).

How a value counts: by its parts, so that only words known to be public stay out of the pieces.
Those are a scheme, a public prefix, the names of a real cookie list, and Basic's user name when it
has a password. Every other byte is in a piece:

- a value that is one `name=value`, or holds one behind a scheme or prefix (`Bearer name=value`,
  `dca:name=value`), counts that pair, without the scheme or prefix, whole as well as by its value, so
  the bytes before its `=` are protected (from 8 bytes when the pair is a long token), and a word that
  shares 4 characters with the pair's name goes too. Only the `Cookie` header (its name in any letter
  case) counts a single pair by its value;
- a list of pairs (`a=b; c=d`) counts by its values only when every item is a pair with a value; one
  with anything else in it (a bare token, a padded key, an empty value) counts whole as well;
- a cookie's value and Basic's password count whole, whatever they hold;
- a URL's user name, password and secret parameter values count whole as well as by their parts;
- a value nested deeper than the 4 splits counts whole;
- a value other than the credential's or an input's under 8 bytes adds nothing, and neither does such
  a part. One of 8 bytes or more with no part of 8 bytes or more that nothing else splits (a part that
  only wraps another, such as a scheme or header line around a token, is not one) counts whole
  instead, so short parts never leave it unprotected; the words around its parts, such as its
  scheme, then count too. A credential's field or a login's input keeps parts of any length.

A public key prefix the provider declares (`credential.key_prefixes`, such as `sk-proj-`; the
longest one the secret starts with) gives no piece, for the secrets of that provider's own accounts:
a piece counts only when it holds a byte after the prefix, and only when 16 bytes or more of the
secret follow the prefix, so a short secret keeps every piece. Without a declaration, every part of a
secret gives pieces.

### Shapes of secrets in errors

Core also removes what has the shape of a secret, whatever account it belongs to, from every error
a program sends on a call, a login or a [command](#commands): from its `message`, its
`provider_code` and each string value of its `raw`. A value goes and the words around it stay, so
`OAuth token has expired` reads as written. Removed are:

- JSON Web Tokens (`eyJ…`);
- keys and tokens by their vendor shape (`sk-`, `xai-`, `rk-`, `AIza`, Google's `ya29.` and `1//`,
  GitHub's `ghp_` and its kin), and masked echoes of them such as `sk-ab****yz`;
- a run of 32 or more token characters one of whose pieces between `/`, `+`, `=`, `_` and `-` is 20
  or more characters that mix upper and lower case letters and digits;
- the token after `Bearer`, `Basic`, `Token` or `ApiKey` when it is not a plain word;
- the value of an `Authorization` header and of a cookie;
- a URL's user name and password;
- the value of a query or fragment parameter named like a key, token, secret, password, signature or
  session id, or ending in `code` (the value of a plain `code` or `error_code` stays when it does not
  look like a key);
- the value after a name such as `api_key`, `access_token`, `session_id`, `client_secret` or
  `password`, followed by `:` or `=`, or after "provided:" (`Incorrect API key provided:
  [redacted]`), when it looks like a key: a masked value, 8 or more digits and no letters, 8 or more
  characters mixing letters with digits or symbols, or 24 or more letters with no word break
  (brackets around the value aside, a space, `-` or `_` counting as a word break). After `=` (but not
  after "provided"), any value of 8 or more characters goes. The value of a password or a secret, and
  of a `device_code`, `authorization_code` or `code_verifier`, always goes; a shorter value, or a
  plain word after `:` or "provided:", stays.

A value, and each run of text without whitespace, spelled with percent or `\u` escapes is judged with
them decoded, up to three times; a run that holds a secret is replaced by its decoded and scrubbed
form, or by `[redacted]` when that form is not valid UTF-8, holds a control character or still holds
escapes, or when the secret shows only once quotes, commas and parentheses are taken out. In `raw`, a
string under a key named like a secret goes on the same terms. Of a `message` or `provider_code` over
64 KiB, core keeps what comes before the last whitespace within the first 64 KiB, so no word is cut;
without whitespace there, it keeps up to and including the last character that cannot be part of a
token, and keeps only `[redacted]` when there is none. A `raw` over 64 KiB is dropped.

The same rule runs on what core keeps or shows of a provider's words: an account's health and saved
routing state, a saved sign-in refusal (also one loaded from an older file), the lines `GET /logs`
serves, and the title and body of a `notify` host call.

### Secrets in body pieces

An [endpoint](#endpoint) body, a command's output and a captured body reach core in pieces. Core
reads the pieces as one text for the forms it removes, so a secret that one piece ends partway
through and the next goes on with is removed too. To do so, core holds back the end of a piece until
the next piece shows what it is:

- The end of a piece that could be the start of one of those forms: fewer bytes than the longest of
  those forms.
- A piece that ends partway through a form under 8 bytes that starts or ends with a letter, or less
  than 64 bytes after one with no byte between that ends the run around it: core holds back that whole
  piece and those after it, and passes each on whole once a later piece or the end of the body settles
  it. Once it holds more than 16 KiB, it passes the oldest pieces on, and such a form not yet settled
  is removed.
- When a secret could be part of a JSON number: a colon, bracket or comma at the end of a piece, with
  any spaces after it and the number that follows, if any (a run of digits, `-`, `+`, `.`, `e` and `E`
  that starts with a digit or `-`), when they take 64 bytes or fewer, so that a number holding the
  secret becomes `0` as a whole; where they start inside one of those forms, that form too. A longer
  number goes on as it comes, held back only where it could be the start of a secret; a secret in it
  ends the number there, which becomes `0`, or the digits already sent, and the rest of the number is
  dropped, so a valid JSON body stays valid. A secret that starts inside any number and goes on past
  its end (a credential such as `31415926,xyzw`) can show the part after the number. Other text is not
  held back for this, such as the `e` that ends `there`.
- For a secret spelled with other escapes that core decodes (`\u0073` for `s`, `%73`, `\\u0073` in
  JSON quoted twice): an escape at the end of a piece that the next piece could complete (a backslash,
  `\u` with fewer than four hex digits, the first half of a surrogate pair, `%` with fewer than two
  hex digits), and the end of a piece that decodes to the start of a secret. Core never cuts a piece
  inside an escape. It holds back at most 12 bytes for each byte of the longest of those forms, and at
  least 768 bytes, which covers escapes of up to 11 bytes for each byte of a secret (`\u005cu0073`),
  and runs of escapes nested by escaping the backslash again (`\\\\`, `\u005c\u005c`), which come
  through as they are. For one piece more it can hold back more, where the rest of a secret that
  began in what it had already sent goes on past the start of another (below).

Escapes core cannot follow within that limit:

- A start of a secret written with longer escapes (escapes of escapes, such as each character of
  `\u0073` escaped again, 36 bytes for each byte) is replaced with `[redacted]` whether it completes
  or not, together with what goes on with it in the decoded text up to the end of the secret it began;
  what follows that cannot go on with it comes through.
- Where an escape is nested so deep that core cannot follow what goes on with it within that limit,
  or where what follows it is so heavily escaped that core cannot tell what secrets it holds, core
  replaces instead what follows that could still be part of a secret or an escape: bytes of those
  kinds, up to the first other byte (such as a space or a comma), and no more than 48 bytes past the
  length of the longest of those forms in a row without a backslash or `%`. Where it stops at that
  limit, a secret that began in what it replaced is replaced whole.

When a secret holds U+FFFD, core first reads each byte of invalid UTF-8 in the body as U+FFFD, as a
JSON decoder does.

Where holding back would change what core finds in the text whole (text so heavily escaped that core
replaces all of it with `[redacted]`, say), core sends at once all it has, redacted whole, but for the
end of what it would have held that this left as it was, which it goes on holding back. It then
replaces with `[redacted]` the rest of a secret that began in what it would have held and that later
pieces complete; what it sent of that start stays sent. It replaces too the rest of an escape that
began there and that later pieces complete, up to where no escape or secret in the decoded text goes
on: what the client got for that end may be `[redacted]`, after which the client reads the rest of
such an escape on its own. Where the text after that is so heavily escaped that core cannot tell what
secrets it holds, core replaces the rest of the run of bytes that can be part of a secret or an
escape instead.

Core sends what it still holds once the body ends with `finish`, and drops it when the body breaks
off with an error or is cancelled: the body is broken there anyway, and what it held could be part of
a secret. A body piece core has already sent on before a settings change cannot be taken back; the
bytes core still holds of a secret cut across pieces go through the new secret's check.

Two limits remain; in both the secret is still removed:

- A number that, with what stands before it, takes more than 64 bytes and is cut between pieces may
  become `[redacted]`, or `0` followed by the rest of its digits, rather than `0`, which leaves the
  JSON invalid.
- Core reads as JSON each text that is JSON on its own, so where a cut makes a piece JSON on its own
  that the whole body is not (such as a JSON string), or the other way round, a number holding a
  secret may become `0` rather than `[redacted]`, or the other way round.

### In Go

| Function | Does |
| --- | --- |
| `protocol.NewRedactor(cs...)` | A redactor for credentials: every string in a credential except its `kind` counts as secret. |
| `sdk.NewRedactor` | `protocol.NewRedactor` without the `data` members the served `sdk.Extension`'s `Credential` declares public. |
| `(*protocol.CredentialShape).WithoutPublic(c)` | The credential without its public `data` members, for `protocol.NewRedactor`. |
| `protocol.RemovePieces(s, secrets...)` | The [pieces](#pieces-of-secrets-in-error-text) rule, with no prefixes. |
| `(*protocol.CredentialShape).RemovePieces` | The pieces rule, with the prefixes the shape declares. |
| `protocol.AccountSecretsWith` | An account's secrets with the settings secrets given, as core passes them. |
| `protocol.AccountSecrets(account)` | An account's secrets, finding those in `settings` itself by rules close to core's (a key named like a secret by `protocol.SecretName`, which also takes names core's rules do not, such as `monkey`). |
| `protocol.SecretURLValues(u, secret)` | The one reading of a URL's secret parameters, which both sets of rules use. |
| `sdk.UpstreamText` | The pieces rule with the served extension's `Credential` prefixes, then the [shapes](#shapes-of-secrets-in-errors) rule. `sdk.LoginText` does the same for a login's text. |

## Themes

`contributes.themes` lists file patterns inside the package folder, such as `themes/*.json`, in Go's
`path.Match` syntax on paths relative to the folder, with `/` between folders (`*` does not cross a
`/`). Every pattern MUST match at least one file.

- Each matched file is one theme, named after the file without `.json`: 1 to 64 characters from
  `a-z`, `0-9` and `-`. Two files MUST NOT have the same name. A package holds at most 32 themes.
- Core checks each file as it checks a theme stored with `PUT /themes`: one valid UTF-8 JSON object,
  at most 256 KiB. The theme format is the UI's (`ui/kit/theme/contract.ts`).
- A theme's ID is `<publisher>/<name>/<theme>`. Core lists an enabled package's themes with the
  stored ones and serves them read only; disabling or removing the package takes them away
  ([management-api.md](management-api.md)).
- Theme files are part of the package's fingerprint, so core refuses to load a package whose theme
  files changed since it was installed.

## Rules

(0.40) A package can bring rules: edits core makes itself on each request, reply and upstream
attempt, with no program. A rule is an object with an `id` (1 to 64 characters from `a-z`, `0-9`,
`_` and `-`, unique in the package) and a `phase`:

```json
{"id": "sk-keys", "phase": "request", "match": "\\bsk-[A-Za-z0-9_-]{20,250}", "replace": "[key removed]", "on_error": "refuse"}
```

| Phase | Fields | What core does |
| --- | --- | --- |
| `request` | `match`; then `replace` or `refuse`; `on_error` | Runs on the client's request body after the client key check and before core parses it, wherever a body enters core: generation, token counting, provider endpoints and each turn of a Responses WebSocket. Core parses the edited body, so the parsed request, the body an extension passes through and the request log all hold the edit. With `replace`, each match is replaced by its text, and the edited body may be at most 24 MiB (past that, the rules stop as at their budget). With `refuse`, a request with a match is refused with status 400, code `invalid_request` and the `refuse` text. An upload (`multipart/form-data`) is matched in its [JSON form](#uploads-in-json-form): its fields are text, but its files are base64, which no rule matches inside. |
| `reply` | `match`, `replace`, `on_error` | Runs on the text of the reply's `text.delta` and `reasoning.delta` events, streamed or not. A provider endpoint's raw reply body is not edited. |
| `attempt` | `set_headers` (an object of name to value) and `remove_headers` (a list of names), at least one | Changes the upstream headers of every attempt on an account, as an account's [headers](#headers) do: a set header replaces the extension's own, and a removed one is not sent, whoever set it (a program below 0.40 removes only headers the account itself configures). A rule MUST NOT set or remove a header whose name carries credentials, such as `Authorization`, `Cookie` or `X-Api-Key`. |

The request log keeps no body for a request that rules or hooks refused.

### Patterns

`match` is a Go regular expression ([RE2 syntax](https://github.com/google/re2/wiki/Syntax)). Core
checks every rule when it loads the package, and refuses the package, naming the rule, when a
pattern:

- does not start with at least 3 fixed characters, optionally after `\b` (core looks for those
  characters first, so a rule's cost grows with how often they appear, not with every byte of every
  body; a case-insensitive pattern has no fixed start);
- can match more than 256 bytes, or any length (give every repeat an upper bound: `{20,250}`, not
  `{20,}`, `+` or `*`);
- compiles to more than 512 instructions;
- uses `^`, `$`, `\A` or `\z`.

Core checks a `\b` at the start: the character before a match must not be an ASCII letter, digit or
`_`. At install, core also times each `request` and `reply` rule on text made of its fixed start
repeated, and refuses one that takes more than 16 times as long as a typical key pattern there.

In a JSON body, a match counts only inside one string value: never in an object key, across two
strings or inside an escape sequence, and the replacement is written as JSON. A rule sees the body as
written, so `\n` is two characters and `\u0073` does not match `s`. A body that is not JSON is matched
as text, and so is a match outside every string of a body that starts like JSON when valid JSON could
not hold its fixed start there (`sk-` in `{"a":1} sk-...`).

### Budget

A request's rules run in the package's order, each on the previous one's result, in pieces of
16 KiB, within the package's `rules_budget_ms`. Past it, the rest of the body is not checked, and each
rule not yet finished applies its `on_error`: `pass` sends the request on with the edits made so far;
`refuse` refuses it with status 400 and code `invalid_request`. A request therefore spends at most the
budget and one piece in a package's rules.

When requests run past the budget 5 times within a minute, core pauses the package's request rules
for 30 seconds: meanwhile a request goes on unchecked when every rule says `pass`, and is refused with
status 503, code `unavailable` and a `Retry-After` otherwise. Then one request is checked as a trial,
which ends the pause if it finishes in time.

A reply's rules share the same budget over the whole reply: past it, `pass` sends the rest of the
reply unedited, and `refuse` ends the reply with an `unavailable` error. A match can be cut between
two reply events, so a `reply` rule holds back text from where a match could still be in progress:
from the first occurrence of its fixed start within its longest match from the end, or otherwise only
the last few bytes, in case the fixed start itself is cut. Held text goes out with the next text of
the same item, before any other event, or at the end. Ordinary text is held by at most two bytes.

Every refusal from rules names the package in the reply header `X-Pluxy-Refused-By`, when headers
have not been sent yet. Core counts each rule's runs, matches, refusals, budget overruns and time,
and shows them in `GET /status` ([management-api.md](management-api.md)) and `pluxy status`.

## Hooks

(0.41) A package's program can run hooks: calls core makes to it about each client request, each
upstream attempt and each reply.

| Field | Meaning |
| --- | --- |
| `id` | 1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter or digit, unique in the package. |
| `phase` | `request`, `attempt` or `reply`. |
| `mode` | `observe`, `transform` or `gate`. A `reply` hook is `observe` only. |
| `on_error` | For `transform` and `gate`: what happens to the request when the hook fails. `pass` lets it on unchecked, `refuse` refuses it. Required for a gate; `pass` when a transform leaves it out. An observe hook takes none. |
| `budget_ms` | How long core waits for the hook, 1 to 2000 (default 200). |
| `fields` | For a `request` or `attempt` hook that is not a request transform: the parts of the parsed request it is sent, from `system`, `messages`, `messages.last`, `tools`, `tool_results`, `params` (model, stream and options), `request` (the whole request without its native body) and `native` (0.46: the request's `native`, its `format`, `body` and `headers`, or `null` when it has none), each as the [request](#the-request) model's JSON. None when left out: the hook then gets only the request's description. |
| `formats` | The client formats of the requests the hook is about, such as `anthropic.messages`, `openai.chat` and `openai.responses` (the request's or [endpoint](#endpoint)'s format). Core skips the hook for a request in any other format, and for a [`generate`](#host-calls) host call, which has no client format. Required for a `request` transform, which edits bodies in these formats; (0.46) optional for every other hook, which then runs for every format. |

| Phase | Mode | When, and what the hook can do |
| --- | --- | --- |
| `request` | `transform` | On the client's body, after its key is checked and before core parses it, wherever a body enters core: a model request, an endpoint request, each turn of a Responses WebSocket. The hook gets the body as the client sent it and may answer `replace` with a new body in the same format; core then parses that body, so the native request an extension receives is the edited one. An upload comes in its [JSON form](#uploads-in-json-form), and a replacement is in that form too. Runs after the package's rules. |
| `request` | `gate` | After core parses the request, before routing, for model requests, token counts, provider endpoints and each Responses WebSocket turn: `continue` or `refuse`. A refusal goes to the client with the hook's status (400 to 599) and message. |
| `request` | `observe` | After core parses the request. Core does not wait. |
| `attempt` | `gate` | Before each attempt on an account: `refuse` skips that account, and core tries the next one the route allows. |
| `attempt` | `transform` | Before each attempt: `continue` with `headers` sets upstream headers on this attempt, as an account's [headers](#headers) do; an empty value removes the header. Core refuses names that carry credentials and names an account's headers may not set. |
| `attempt` | `observe` | Before each attempt. Core does not wait. |
| `reply` | `observe` | On the reply's events, in batches: core sends a call when 16 events have gathered, 2 milliseconds after the first of a batch, or at the reply's terminal event, which ends the last batch. The client's stream never waits for it. |

Hooks of one package run in the manifest's order, and packages in the order of their IDs.

**Failure.** A hook fails when no hook connection is free within its budget, when it does not answer
within its budget, when the connection breaks, and when it answers with something its phase and mode
do not allow (`replace` from a gate, a refusal without a message). A failed transform or gate follows
its `on_error`: with `refuse`, the client gets status 503, code `unavailable` and a message naming
the package and hook, and for an `attempt` hook the account is skipped, as by the gate's own refusal.
When a hook fails 5 times within a minute, core stops calling it for 30 seconds and applies its
`on_error` instead (no free connection does not count: it says the program is busy, not that the
hook is wrong); then one call is made as a trial, which ends the pause if it succeeds. Observe hooks
and reply calls wait for no one: core runs at most 256 at once for the package and drops the rest,
counting them.

Every refusal from a hook names the package in the reply header `X-Pluxy-Refused-By`; on a Responses
WebSocket, whose headers were sent when it opened, the `error` event's `headers` carry it.

**Program.** A program whose package declares hooks keeps running while the package is enabled and
MUST serve them. Core refuses to load the package when the program's `describe` does not list `hook`,
reports a `protocol_minor` below 41, or below 46 when a hook lists the field `native` or lists
`formats` and is not a request transform. When the program does not run (it fails to start, or
crashed and waits for its restart), its hooks fail and their `on_error` applies.

Core counts each hook's calls, passes, replacements, refusals, timeouts, calls that found no free
connection, errors, calls skipped while paused and dropped calls, and keeps its p50 and p99 time over
its last 512 calls. `GET /status` and `pluxy status` show them, with the package's open, idle and
waiting connections.

### Hook connections

Core opens a hook connection with a call frame that has no reply:

```json
{"type": "call", "id": "c-4", "op": "hook"}
```

and then sends hook calls on it, one at a time, each answered before core sends the next:

```json
{"type": "hook.call", "id": "c-5", "hook": "no-prod-keys", "phase": "request", "mode": "gate", "budget_ms": 200,
 "request": {"id": "8f2c41d09a7b3e65", "entry": "generate", "format": "anthropic.messages", "model": "claude-sonnet-5-5", "stream": true, "client": "claude-cli/3.1.0", "size": 48213, "headers": {"anthropic-version": "2023-06-01"}},
 "fields": {"messages.last": {"type": "message", "role": "user", "content": [{"type": "text", "text": "..."}]}}}
```

| Field | Meaning |
| --- | --- |
| `id` | Unique among the frames and calls core sends the program; the result repeats it. |
| `hook`, `phase`, `mode` | The hook to run, as the manifest declares it. |
| `budget_ms` | How long core waits for the result from when it sent the call. Past it, core closes the connection and the call fails. |
| `request` | The client's request without its content: `id`, the same on every call about one request; `entry`, where it came in (`generate`, `count`, `endpoint` or `websocket`); `format`; `model` and `stream`, once core has parsed the body (a request transform runs before that); `client`, its `User-Agent`; `size`, the body's length in bytes; and `headers`, by lower-case name, without any header whose name is about authentication or carries the client key. |
| `account` | For an `attempt` hook: the account's `id` (as `GET /accounts` lists it), `provider` (the ID of the package that serves it) and `model`. Never a credential. |
| `fields` | The parts of the request the hook declares, by name. |
| `events` | For a `reply` hook: the reply's [events](#events), in order; the last call about a reply ends with its terminal event. An event whose `raw` would not fit one frame reaches the hook without it. |
| `body_bytes` | For a `request` transform: the length of the client's body, which follows as one [raw frame](#framing). |

The program answers with one frame, followed by a raw frame when its `body_bytes` is above 0. A raw
frame's length MUST be the announced one.

```json
{"type": "hook.result", "id": "c-5", "action": "refuse", "status": 403, "code": "prod_key", "message": "This request holds a production key."}
```

| Field | Meaning |
| --- | --- |
| `action` | `continue`: let the request on unchanged (every observe hook answers it, with nothing else). `replace`: from a request transform, with the new body. `refuse`: from a gate, with no body or headers. |
| `status`, `code`, `message` | A refusal's status (400 to 599), the program's own error code (optional), and a message for the client of 1 to 1000 characters. |
| `headers` | From an attempt transform, with `continue`: upstream headers for this attempt by name; an empty value removes the header. |
| `body_bytes` | With `replace`: the length of the new body, which follows as one raw frame. MUST NOT be 0. |

Core keeps up to 32 hook connections open to a program and opens one when the program starts. A call
waits up to its budget for a free connection, behind at most 256 others, and fails when none frees
up; once sent, it has its full budget for the answer. Core closes a connection whose call ran past
its budget, whose answer it cannot read, or whose answer is for another call, and opens a new one
when it needs it. The program may close a connection to say a call failed, and SHOULD log why on
stderr. A call core could not send because the program had closed that connection is sent once more
on another. Core removes the package's secret settings from a refusal's message.

In Go, set `sdk.Extension.Hooks` to a handler for each hook id. The SDK lists `hook`, serves each
connection's calls in order and connections at once, and ends a handler's context when the call's
budget has passed, the connection closes or the program shuts down. A handler answers with
`sdk.Continue()`, `sdk.Replace(body)`, `sdk.Refuse(status, code, message)` or
`sdk.SetHeaders(headers)`; an error, a panic or a nil result is logged and closes the connection,
which core counts as the hook failing.

## Routing strategies and virtual models

(0.43) A package's program can make routing decisions. Core keeps the one routing engine: it still
picks among accounts of one provider, model and kind of access, keeps conversations on their
account, cools accounts down, retries and caps retries. A router only answers the one question it is
asked.

```json
"contributes": {"routing": {
  "strategies": [{"id": "weekly", "title": "Weekly pacing", "summary": "Spends each account's week on schedule."}],
  "models": [{"id": "auto", "title": "Auto", "summary": "Picks a strong or a fast model.", "needs": ["prompt"], "fallback": "claude-sonnet-5-5"}]
}}
```

| Field | Meaning |
| --- | --- |
| `id` | A strategy's: 1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter or digit, unique in the package. A virtual model's is the model's name: the same, and `.` is allowed too. |
| `title`, `summary` | One line each, at most 80 and 300 characters: what Settings and `pluxy strategy list` show. |
| `budget_ms` | How long core waits for the answer, 1 to 2000 (default 200). |
| `needs` | A virtual model's: `["prompt"]` to be sent the text of the request's last user message (at most 16 KiB). Such a model reads people's requests, and `GET /status` says so. Nothing of a request's content is sent otherwise. |
| `fallback` | A virtual model's: a real model to use when the router fails. Without one, a request to the virtual model then fails 503 with code `unavailable`, provider code `router_failed`, and a message naming the package. |

At most 16 strategies and 16 virtual models a package.

A **strategy** chooses which account takes a request, in place of a built-in strategy such as
`soonest-reset` or `round-robin`. A person selects it as `routing.strategy` `<package>/<id>`
([config.md](config.md)). Core asks it only when it has a real choice: among the free accounts of the
highest priority, when there are at least two, for a request whose conversation is not already kept
on an account (session affinity comes first, since it keeps the prompt cache). It answers an order of
those accounts, and core takes the first. When the strategy fails, is too slow, is paused, is not
installed, or its program is not running, core routes that request with its default built-in
strategy (`soonest-reset`), and counts the fallback.

A **virtual model** is a model name, such as `auto`, that clients see in every model list and ask for
like any other, but that no account serves. For each request, core asks the router which real models
to try, in order, and runs them as that request's [fallback chain](config.md): the first target
through normal routing, the next when every account of the first has failed. A target MUST be a model
an account serves: not a chain and not another virtual model. A name a person's chain or an account's
model already has is not taken over: the chain or real model wins, and the virtual one is left out of
the lists. When two packages declare the same name, the one whose package ID sorts first has it.

**Failure.** A failed call (an error answer, a broken connection, no answer within its budget, or an
answer core cannot use, such as an order naming none of the accounts it was given or a target no
account serves) counts against the router; 5 within a minute pause it for 30 seconds, during which
core does not call it and falls back as above; then one call is made as a trial, which ends the pause
if it succeeds. No free connection within the budget counts as a fallback but never pauses the
router.

**Program.** A package with routers keeps its program running while it is enabled, and core refuses
to load it unless the program's `describe` lists `hook` and `route` and reports a `protocol_minor` of
43 or more. Core counts each router's calls, decisions, fallbacks, timeouts, calls that found no free
connection, errors and calls skipped while paused, keeps its p50 and p99 time and its last failure,
and shows them in `GET /status` and `pluxy status`.

### Route calls

Route calls travel on the program's [hook connections](#hook-connections), one at a time on each,
each answered before core sends the next. A strategy's call:

```json
{"type": "route.call", "id": "c-9", "router": "weekly", "kind": "strategy", "budget_ms": 200,
 "strategy": {"model": "claude-sonnet-5-5", "reason": "first",
  "request": {"id": "8f2c41d09a7b3e65", "entry": "generate", "format": "anthropic.messages", "model": "claude-sonnet-5-5", "stream": true, "size": 48213},
  "candidates": [
   {"id": "acc_1f0c9e2a", "provider": "pluxy/claude", "kind": "oauth", "model": "claude-sonnet-5-5", "priority": 0, "weight": 1, "active": 2,
    "plan": "Ultra", "plan_tier": "200", "quota_at": 1764633600,
    "limits": [{"id": "seven_day", "used_percent": 41, "resets_at": 1765065600, "window_seconds": 604800}]},
   {"id": "acc_77d0b3c1", "provider": "pluxy/claude", "kind": "oauth", "model": "claude-sonnet-5-5", "priority": 0, "weight": 1, "active": 0}]}}
```

| Field | Meaning |
| --- | --- |
| `router`, `kind` | The strategy's or virtual model's `id`, and `strategy` or `model`. |
| `preview` | (0.55) Only ever `true`: see [Previews](#previews). |
| `budget_ms` | How long core waits for the result from when it sent the call. Past it, core closes the connection and routes without the answer. |
| `strategy.model` | The model the accounts are asked for: the client's, or the current step's of a chain or a virtual model. |
| `strategy.reason`, `strategy.failed` | `first` for the request's first account; `retry` after an attempt failed, with `failed`: that attempt's `model`, `account` and `code`. |
| `strategy.request`, `model.request` | The client's request without its content, as a [hook call](#hook-connections)'s `request`. |
| `strategy.candidates` | The accounts core would choose between now, always at least two: the highest priority of the step, not cooling down, not at their concurrency limit and not tried yet by this request. Each has `id` (its public ID, as replies and hooks name it), `provider`, `kind` (its credential's kind), `model` (its name upstream), `priority`, `weight`, `active` (requests it serves now) and, when core has a quota reading, `plan`, `plan_tier`, `limits` (as in a [quota](#quota) result) and `quota_at` (when it was read). Never a credential. |

A virtual model's call has `"kind": "model"` and a `model` object:

```json
{"type": "route.call", "id": "c-12", "router": "auto", "kind": "model", "budget_ms": 200,
 "model": {"model": "auto", "reason": "continuation", "previous": "claude-sonnet-5-5", "state": {"model": "claude-sonnet-5-5"},
  "request": {"id": "0b9e77d2c1a54f38", "entry": "generate", "format": "openai.chat", "model": "auto", "size": 912},
  "prompt": "Rename this function."}}
```

| Field | Meaning |
| --- | --- |
| `model.model` | The virtual model's name as the client asked for it. |
| `model.reason` | `user` for a request with no session key or whose session core has no record of; `continuation` when the session's last request finished; `retry` when it failed. |
| `model.previous` | The real model that served the session's last request. |
| `model.failed` | With `retry`: how the session's last request failed (`model`, `account`, `code`, `message`). |
| `model.state` | What the router answered as `state` for this session last time. |
| `model.prompt` | Only for a model that declares `needs: ["prompt"]`: the text of the request's last user message, at most 16 KiB. |

A session is the client key, the model name and the session key core uses for
[session affinity](config.md) (the session ID the client sends, or one core derives from the
conversation). Core keeps a session's `state`, `previous` and `failed` for an hour after its last
request, and at most 10 000 sessions. A token count is routed too, but does not change what core
keeps.

The program answers with one frame:

```json
{"type": "route.result", "id": "c-9", "order": ["acc_77d0b3c1", "acc_1f0c9e2a"], "valid_ms": 1000}
{"type": "route.result", "id": "c-12", "targets": ["claude-sonnet-5-5", "claude-opus-5-5"], "state": {"model": "claude-sonnet-5-5"}}
```

| Field | Meaning |
| --- | --- |
| `order` | A strategy's: candidate `id`s, best first. Core ignores IDs it did not send and puts the first one it knows first; an order with none fails. Candidates left out are not chosen by the strategy. |
| `valid_ms` | A strategy's, 0 to 5000: core reuses the order for this strategy and model without asking again for that long, as long as the candidates are the same. |
| `targets` | A virtual model's: 1 to 8 real model names in the order to try. Core drops a repeated one, and fails the call when any names a chain or a virtual model, or when none is a model an account serves. |
| `state` | A virtual model's: any JSON value of at most 16 KiB, which core keeps for the session and sends back as `model.state`. |
| `error` | Set when the router could not decide: core counts the call as failed and falls back. |

A `route.result` frame is at most 64 KiB, and a name in `targets` at most 256 bytes; core fails a call
whose answer is longer. Core removes the package's secret settings from an `error`.

In Go, set `sdk.Extension.Strategies` and `sdk.Extension.VirtualModels` to a handler for each id. The
SDK lists `hook` and `route`, takes route calls on the same connections as hooks, and ends a
handler's context when the call's budget has passed. A strategy answers
`&sdk.StrategyResult{Order, Valid}`, a virtual model `&sdk.VirtualModelResult{Targets, State}`; an
error, a panic or a nil result is answered as `error`, and the connection stays open.
`pluxy ext new --kind router` writes a package with one of each, and the conformance kit sends each
router a few calls and checks the answers.

### Previews

(0.55) Core may send a route call with `"preview": true` to show what the router would answer now,
without a request: `pluxy route` and `GET /route` ask for a dry run this way. A preview asks a
strategy for the first account of a request (`reason` `first`), and a virtual model as for the next
request of a session (with its `reason`, `previous`, `failed` and `state`) or of no session. It
carries an empty `request` and no `prompt`. The program answers as it would for a request, and MUST
NOT change any state it keeps because of it. Core keeps nothing of the answer: no `state`, no order
for `valid_ms`, and the call counts toward no counter or breaker of the router. In Go, a preview
reaches the same handler with `Preview` set on the call.

## The attach connection

(0.39) A program whose `describe` lists `attach` gets its package's settings: the values of the
schema in the manifest's `config`, which people set in the panel or with
`PATCH /extensions/{id}/config` ([management-api.md](management-api.md)). Right after `describe`,
before any other call, core opens one more connection and sends:

```json
{"type": "call", "id": "c-2", "op": "attach", "generation": 3, "settings": {"greeting": "hello", "token": "sk-..."}}
```

| Field | Meaning |
| --- | --- |
| `settings` | Every setting, as one object by the names of the schema's properties: the stored value, or the property's `default` when none is stored; properties with neither are left out. `{}` when the manifest has no `config`. |
| `generation` | The config revision core started the program for, for logs. |

**Secret settings.** Values the schema marks `writeOnly` are included, and are secret. A text
property whose name says it is a secret (`api_key`, `client_secret`, `password`, `access_token`,
...) and that has no `enum` counts as `writeOnly` whether or not the manifest says so, and core adds
`"writeOnly": true` to the schema it serves; `max_tokens` and `key_id` stay visible. A change must give
a `writeOnly` value of at least 8 bytes, so core can always remove it from the program's output;
`null` clears it. Core never logs settings, and removes the `writeOnly` values of 8 bytes or more
(a shorter value stored before that rule is not removed) and the secrets its rules find in settings
by name from the program's stderr and stdout and from its replies, also after a change replaced
them. A program MUST NOT write them in either.

The program answers within the deadline the handshake and `describe` keep to, with
`{"type": "attach.ready"}`, or with an `error` when it cannot work with these settings. Core then
does not use the program: a new package or config revision is refused, as when `describe` fails, and
the version that runs keeps serving; a restart that fails this way counts as a crash.

The connection stays open while the program runs. Every frame on it has a `type`, and every frame
core sends has an `id`, unique among the frames and calls core sends that program, so calls can go
both ways on one connection and each reply can be matched to its call. A program skips a frame whose
`type` it does not know; core does the same with frames from the program, and logs the first one.

| Frame | Direction | Meaning |
| --- | --- | --- |
| `configure` | core to program | The settings changed (below). No reply. |
| `event` | core to program | (0.42) An [event](#listening-to-events). No reply. |
| `host` | program to core | (0.42) A [host call](#host-calls); core answers `host.result`. |
| `ui.data` | core to program | (0.44) A [piece's data](#uidata); the program answers `ui.data.result`. |

```json
{"type": "configure", "id": "c-9", "settings": {"greeting": "bonjour", "token": "sk-..."}}
```

`configure` holds all of the settings, as in `attach`. Core sends these frames in order, and leaves
out one that a newer one replaced before it was sent, so the last frame the program has read always
holds the current settings.

**Closing.** Core closes the connection when it stops the program, and when a new version takes the
program's place (the old program finishes its running calls but gets no more settings). When the
program closes the connection, sends a frame core cannot read (longer than the frame limit, or not
JSON), or does not take a frame core sends within 1 minute, core counts it as a crash: it kills the
program and restarts it after the backoff, and the new program gets the current settings in its
`attach`. A program that keeps crashing is quarantined. A program that lists `attach` is stopped for
having no calls like any other (`idle_stop_ms`), which is not a crash; a settings change while it is
stopped does not start it, and the next call starts it with the settings as they are then.

In Go, set `sdk.Extension.Configure`: the SDK then lists `attach`, calls `Configure` with the
settings of the `attach` call and then of each `configure` frame, one at a time, and answers
`attach.ready`. When several frames arrive while `Configure` runs, it next gets only the newest. The
SDK keeps reading the connection while `Configure` runs, and ends `Configure`'s context when the
connection closes. An error from the first call is sent as the `error`; an error from a later call is
logged and closes the connection, so core restarts the program. The SDK also lists `attach` when
`Events`, `Attached` or `Pieces` is set; without `Configure` it answers `attach.ready` at once.

## Events and host calls

(0.42) The attach connection carries the events core publishes, to a program whose package listens
to them, and calls the program makes into core. Both need a program that lists `attach` and reports
0.42 or more.

### Listening to events

A package lists the event types its program wants in `contributes.events`, with the permission each
needs in `permissions`:

```json
{
  "manifest_version": 2,
  "id": "acme/quota-alerts",
  "permissions": ["quota.read", "notify"],
  "contributes": {"events": ["quota.updated"]},
  "...": "..."
}
```

| Event type | Sent when | Permission |
| --- | --- | --- |
| `request.finished` | A client request ends, with its usage record | `usage.read` |
| `account.changed` | An account's state changes, or it is added or removed | `accounts.read` |
| `quota.updated` | Core reads an account's quota | `quota.read` |
| `package.changed` | A package is installed, removed, turned on or off, or its program's state changes | none |
| `config.changed` | A new config revision changes a part of the config | none |
| `core.started` | Core starts, or reloads because a person asked it to | none |
| `notification` | A package raises a [notification](#host-calls) | `accounts.read` (a notification may name an account) |
| `pieces.changed` | (0.44) The [pieces](#ui-pieces) in some slots change; `slots` lists those slots | none |
| `ext.<package>.<event>` | A package emits one of its own events with `events.emit`, such as `ext.acme/quota-alerts.running_low` | none |

The data of each type is as on the management event stream
([management-api.md](management-api.md)), except that, because these can hold an e-mail
address, a name a person chose, or a provider's error text:

- `request.finished`, `account.changed` and `quota.updated` come without `name` and `account_name`;
- `request.finished` also comes without `device_name` and `error`;
- `account.changed` also comes without `reason`.

Core refuses a package that lists a type it does not know, a type twice, or a type whose permission
is not in `permissions`. A package that lists events keeps its program running while it is enabled,
and core refuses to load it when its program's `describe` does not list `attach` or reports below
0.42.

```json
{"type": "event", "id": "c-12", "event": {"id": 118, "type": "quota.updated", "at": "2026-12-01T09:30:00Z", "data": {"account": "alpha-1", "provider": "test/alpha", "fetched_at": "2026-12-01T09:30:00Z", "quota": {"plan": "Pro", "limits": [{"id": "five_hour", "label": "5-hour limit", "used_percent": 85, "resets_at": 1764590400}]}}}}
```

| Field | Meaning |
| --- | --- |
| `event.id` | The event's number on core's bus, rising; the same for every listener. |
| `event.type`, `event.at`, `event.data` | What happened, when (RFC 3339, UTC), and its data. |
| `event.lost` | How many events of the listed types this program missed just before this one. |

Events come in the order core published them. Core never waits for a listener: it keeps up to 1024
events for each program and drops what does not fit, counting it in the next event's `lost`. It sends
nothing while the program is not running, so a program that starts reads what it needs with host
calls. Credentials and the text of requests are never in an event.

### Host calls

A program calls core with a `host` frame on its attach connection, at any time after its
`attach.ready`:

```json
{"type": "host", "id": "h-7", "method": "notify", "params": {"title": "Running low", "body": "alpha-1 has 15% of its 5-hour limit left.", "tone": "warn"}}
```

Core answers each call with one frame that repeats its `id`, holding either `result` or `error`:

```json
{"type": "host.result", "id": "h-7", "result": {"id": "n-3"}}
{"type": "host.result", "id": "h-8", "error": {"code": "permission_denied", "message": "acme/quota-alerts did not list the permission usage.read, which usage.query needs"}}
```

- The `id` is the program's own: 1 to 64 bytes of UTF-8, different from every other unanswered call
  of the program. Core skips a call with any other `id`, noting it in its log. Results may come in
  any order.
- A program may have 16 calls waiting, each counted until core has queued its result and finished
  its work on it; core answers a 17th at once with `rate_limit`.
- Core sends results as the program reads them: while the program does not read, core queues at
  most 64 events and results (4 MiB, or one larger frame) and stops reading the program's calls.
- Each call has a time limit (one minute; five minutes for `generate`), after which core answers
  `unavailable`. When the connection closes, core abandons the calls it has not answered.
- Core refuses `notify` params over 16 KiB, and `events.emit` params over 16 KiB more than the data's
  limit, with `too_large`, without reading them.
- A program that starts with core waits for its calls' results until core has started.

| Method | Permission | Params | Result |
| --- | --- | --- | --- |
| `state.get` | none | `key` | `found`, and `value` when found |
| `state.put` | none | `key`, `value` (any JSON) | `{}` |
| `state.delete` | none | `key` | `found` |
| `state.list` | none | `prefix` (optional) | `keys`, sorted |
| `accounts.list` | `accounts.read` | `provider` (optional, a package ID) | `accounts`: each with `id`, `public_id`, `label`, `provider`, `kind`, `state`, `until`, `reason`, `disabled`, `priority` and `quota_only` (true for an account core never sends a request to), as `GET /accounts` shows them; never a credential |
| `accounts.models` | `accounts.read` | `account` | (0.46) `models`: the account's models as `GET /accounts/{id}/models` lists them, each with the provider's fields of a [model](#models) (`id` and those the provider gives, except `native`), `names` (the names core serves it under) and `excluded` (true when the account's settings leave it out); never a credential |
| `quota.get` | `quota.read` | `account` (optional) | `readings`: the last reading core holds of each account (or the one), each with `account`, `public_id`, `label`, `provider`, `fetched_at`, `source` (0.51: `check` when core read it from the provider, `reply` when a reply showed it) and `quota` as in [`quota`](#quota). Core reads nothing new for the call. |
| `quota.refresh` | `quota.read` | `account` | (0.46) One reading, read from the account's provider for the call, with the fields of a `quota.get` reading |
| `quota.history` | `quota.read` | `account`; `since`, `until` (optional) | (0.51) `readings`: the readings core kept of the account, oldest first, as `GET /accounts/{id}/quota/history` gives them |
| `usage.query` | `usage.read` | `since`, `until` (RFC 3339), `model`, `provider`, `account`, `key_id`, `failed`, `after`, `limit` (up to 1000; 100 when left out or 0), each optional | `events` (usage records as `request.finished` carries them, so without `account_name`, `device_name` and `error`), `next` and `more`, as `GET /usage/events` pages them |
| `notify` | `notify` | `title` (one line, 1 to 120 characters), `body` (up to 1000 characters), `tone` (`info`, `good`, `warn` or `bad`; default `info`), `account` (optional, the account it is about) | `id` |
| `generate` | `generate` | `request`, a [request](#the-request), or (0.46) one with only a native body; `account` (optional) to send it to that account only (an account that only shows its quota fails with `not_found`) | `account`, `provider` and `model` that served it, `text` (the reply's text), `finish` (its finish reason) and `usage` |
| `routing.reset` | `routing.write` | `account` | `cleared`: how many cooldowns core lifted |
| `events.emit` | none | `event` (1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter), `data` (any JSON, up to 64 KiB) | `{}` |

- **State** is the package's own: a key is 1 to 256 bytes of UTF-8 with no control characters, a value
  up to 1 MiB of JSON, and a package holds at most 10,000 keys and 64 MiB. Core writes each change to
  disk before it answers, keeps the state while the package is turned off and across upgrades, and
  deletes it with the package.
- **Account reasons.** An account's `reason` in `accounts.list` is the `action` of its health as
  `GET /accounts` shows it (`sign_in`, `new_key`, `edit_config`, `check_provider`, `wait`, `turn_on`,
  `check_home`, `allow_paid_usage`, `install_extension`, `enable_extension` or `check_extension`): a
  code, never a provider's message, and left out when the account needs nothing from a person.
- **Notifications** show in the panel and the app, and on the management event stream as a
  `notification` event naming the package. Core keeps the last 100 (`GET /notifications`).
- **`generate`** goes through core's routing like a client request: to the model's accounts, or only
  the named one, with retries and cooldowns as usual. It is not streamed to the program, and a failure
  comes back as the request's own error (such as `quota`). Its usage record names the package in
  `package`. Of the [hooks](#hooks), only `attempt` hooks of other packages that list no `formats`
  run for it. Of `request.native.headers`, core keeps only those it would take from a client's
  request in the body's format ([Native passthrough](#native-passthrough); none for other formats),
  drops one whose value holds a control character other than tab, and of two spellings of one name
  keeps the one that sorts first byte by byte (`Anthropic-Beta` before `anthropic-beta`).
- **`generate` with a native body** (0.46): `request.items` may be empty when `request.native` holds a
  client body in `openai.chat`, `openai.responses`, `anthropic.messages` or
  `gemini.generate_content`. Core parses `native.body` as it parses a client's request in that
  format: `model`, `stream`, `items`, `tools`, `options` and `origin` come from the body (for
  `gemini.generate_content`, whose body holds neither model nor stream, they come from the request,
  and `model` is required). It keeps `native`, so a provider that speaks the format sends the body
  upstream unchanged, and native-only calls apply as to a client's request. A `request.model` given
  with the body wins over the body's: core routes by it and puts it in the body's `model`. A thinking
  suffix on the model (`m(high)`) comes off the model and the body's `model` and sets the request's
  thinking. An `openai.chat` body with a `prompt` and no `messages` is a `/v1/completions` body, parsed
  into a chat whose one user message is the prompt. A body that does not parse fails with
  `invalid_request` and the parser's message.
- **`quota.refresh`** reads the account's quota as `GET /accounts/{id}/quota` does: core starts the
  account's provider when it is not running, waits at most 30 seconds for the reading, records it
  for routing and publishes it as `quota.updated`. The provider's error comes back with its code and
  message but without its raw data, as `generate`'s does; an account whose provider reads no quota
  fails with `unsupported`.
- **`routing.reset`** lifts an account's cooldowns, as `pluxy account clear` does. It does not turn on
  an account a person turned off, nor one its provider closed.
- **`events.emit`** publishes `ext.<package>.<event>` with the package's ID, to listeners that list it
  and on the management event stream.

Core removes the secrets it holds for the program (its accounts' credentials and the package's
secret settings) from a notification's text and an emitted event's data before it publishes them.

Errors have the shape of an [error event's](#errors) `error`:

| Code | When |
| --- | --- |
| `permission_denied` | The package's `permissions` do not list what the method needs. |
| `invalid_request` | A parameter is missing, of the wrong type, or out of its range. |
| `not_found` | The `account` names no account. |
| `too_large` | A state value, the package's state, an event's data, or a call's params are over their limit. |
| `rate_limit` | More calls than the method allows (below), counting calls core refuses for their params' values or their account, or 16 calls waiting; `retry_after_ms` says when to try again when core knows. |
| `unsupported` | Core does not know the method, or, for `quota.refresh`, the account's provider reads no quota. |
| `unavailable` | Core cannot answer now: usage statistics are off (`usage.query`), or the call passed its time limit before core started or answered. |
| `internal` | Anything else. |

`generate` also fails with the codes of a client request's errors, and `quota.refresh` and
`accounts.models` with the provider's. Calls refused for a missing permission, an unknown method, too
many waiting, or params over their size do not count toward these rate limits, per package and
method, with bursts of the second number:

| Methods | Calls per minute | Burst |
| --- | --- | --- |
| `state.*` | 6000 | 200 |
| `accounts.list`, `accounts.models`, `quota.get`, `usage.query` | 600 | 20 |
| `quota.refresh`, `quota.history` | 60 | 10 |
| `notify` | 10 | 10 |
| `generate` | 30 | 5 |
| `routing.reset` | 6 | 5 |
| `events.emit` | 3000 | 100 |

In Go, `sdk.Extension.Events` receives the events, one at a time and in order, and
`sdk.Extension.Attached` runs once the attach connection is ready, with a `*sdk.Host` whose methods
make these calls; `sdk.HostFrom(ctx)` returns the same host inside `Configure`, `Events` and
`Attached`. `conformance.Run` checks a program against a fake core, `conformance.Core`, that sends it
events and answers its calls (`Target.Events`, `Target.Calls`).

## UI pieces

(0.44) A package can add pieces to the pages of the panel and the desktop app: a number, meters, a
list, a chart or labelled values, which the UI draws with its own components and theme in named
places on its pages, called slots. A piece declares its slot and the shape of its data, and its data
comes from core or from the package's program. Core checks the data against the declared shape and
its limits before the UI shows any of it, so a piece cannot break a page.

```json
{
  "manifest_version": 2,
  "id": "acme/secret-guard",
  "contributes": {
    "rules": ["..."],
    "pieces_version": 0,
    "pieces": [
      {"slot": "home.card", "id": "removed-today", "title": "Secret guard", "summary": "Keys and tokens removed from your requests today.",
       "shape": "stat", "source": "counter", "counter": "rule_matches", "label": "keys removed today"}
    ]
  },
  "...": "..."
}
```

| Field | Meaning |
| --- | --- |
| `slot` | Required. Where the piece goes ([Slots](#slots)). |
| `id` | Required. 1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter or digit, unique in the package. |
| `title` | Required. One line of at most 80 characters. |
| `summary` | One line of at most 300 characters. |
| `shape` | Required. `stat`, `meters`, `list`, `chart` or `annotations` ([Shapes](#shapes)). |
| `source` | Where the data comes from: `program` (default), `counter`, `quota.account`, `quota.pool` or `quota.history` ([Sources](#sources)). |
| `counter` | Required with source `counter`, and only with it: which of the package's counters. |
| `label` | With source `counter` only: the label core gives the counter's numbers, at most 80 characters (default `today`). |
| `refresh_seconds` | How long core keeps the piece's data before reading it again, 5 to 86400 (default 60). |

Core refuses a package with more than 32 pieces, a field it does not know, two pieces with the same
`id`, a piece whose fields do not fit this table or its source's rules, and a `pieces_version` other
than `0` or without pieces.

### Slots

| Slot | Where | Params |
| --- | --- | --- |
| `home.card` | Home | none |
| `account.detail` | One account's view | `account`: the account it shows |
| `usage.chart` | Usage | none |
| `request.detail` | One request's view | `request`: the request it shows |
| `extension.detail` | The package's own view under Extensions | none |
| `tools.connection` | Tools | none |
| `tray` | A line in the desktop app's tray menu: `<title>: <value> <unit>`; `stat` only | none |

A program gets the params in [`ui.data`](#uidata).

### Sources

| Source | Shapes | Data |
| --- | --- | --- |
| `program` | any | The program answers a [`ui.data`](#uidata) call. Needs `protocol` and `programs`. |
| `counter` | `stat`, `chart` | Core's count of what the package's own rules or hooks did: as a `stat`, today's count; as a `chart`, one point a day for the last 7 days. `rule_matches` and `rule_refusals` need `contributes.rules`; `hook_refusals`, `hook_timeouts` (calls past their budget) and `hook_overloads` (calls that found no free connection) need `contributes.hooks`. |
| `quota.account` | `meters`, in `account.detail` only | The account's quota windows, from the last reading core holds. |
| `quota.pool` | `meters` | The pooled quota totals across accounts. |
| `quota.history` | `chart`, in `account.detail` only | How the account's limits filled and reset over the last 30 days, from the readings core keeps. |

A package with only core-sourced pieces runs no program for them.

### Shapes

A piece's data is one JSON object with the fields of its shape and no others, at most 256 KiB. A
field is either left out or of its type: `null` is refused anywhere, also for an optional field. Text
is one line (no control characters). A `tone` is `neutral`, `good`, `warn`, `bad` or `info`; themes
give tones their colours, and data never carries colours.

| Shape | Fields |
| --- | --- |
| `stat` | `value` (a number, required), `label` (required, at most 80 characters), and optionally `unit` (at most 16), `delta` (a number, the change to show beside the value) and `tone`. |
| `meters` | `items` (required, may be empty): at most 200 bars that fill toward a limit. Each has `label` (required, at most 80), and `used_percent` (0 to 100) or `used` (0 or more) with `limit` (above 0); optionally `unit` (at most 16), `resets_at` and `tone`. |
| `list` | `items` (required, may be empty): at most 200 entries, each with `title` (required, at most 80), `detail` (at most 300), `badge` (at most 32), `tone`, and `href`, a place in pluxy's UI starting with `#/`, at most 512 bytes with no spaces. |
| `chart` | `kind` (`line`, `bar` or `area`), optionally `unit` (at most 16), and `series`: 1 to 4, each with `label` (required, at most 80) and `points`, at most 500 pairs `[t, v]` of exactly two numbers, `t` in whole Unix seconds. |
| `annotations` | `items` (required, may be empty): at most 200 labelled values about one thing, such as a request, each with `label` (required, at most 80), `value` (required, at most 300) and `tone`. |

The panel and the app draw a `line` or `area` chart against time, with the value under the pointer
or the arrow keys and a table of its numbers. A line breaks where readings stop for much longer than
around them. When the first point is more than a day old, the chart offers the last 24 hours and 7
days; 30 days once it is more than a week old; and All once it is more than 31 days old. It opens on 7
days, or on the shortest of these that holds the newest point.

### `ui.data`

Core asks a program for a program-sourced piece's data with a `ui.data` frame on its attach
connection, carrying an `id` of core's, the piece, and the params of its slot (left out in a slot
with none):

```json
{"type": "ui.data", "id": "c-14", "piece": "remaining", "params": {"account": "alpha-1"}}
```

The program answers each with one frame that repeats the `id`, holding either `result` (the piece's
shape and data) or `error`:

```json
{"type": "ui.data.result", "id": "c-14", "result": {"shape": "meters", "data": {"items": [{"label": "5-hour limit", "used_percent": 85, "resets_at": 1764590400}]}}}
{"type": "ui.data.result", "id": "c-15", "error": {"code": "unavailable", "message": "the store is not open yet"}}
```

- Core sends `ui.data` only to a program that lists `attach` and reports 0.44 or more, and only for a
  piece its manifest declares with source `program`. For any other program the call fails in core
  with `unsupported`; for any other piece, with `not_found`. A program answers `not_found` for a
  piece it does not have.
- A stopped program is started for the call, and is not stopped for having no calls while one waits.
- Answers may come in any order. Core waits at most 10 seconds for each, the program's start
  included, and then fails the call with `unavailable`. It keeps at most 16 `ui.data` calls waiting
  for one program, and fails the next at once with `rate_limit` without sending it. When the
  connection closes, every waiting call fails with `unavailable`. Core skips an answer whose `id` it
  is not waiting for, noting the first in its log; such an answer is not a crash.
- A `result` that is not an object of exactly `shape` and `data` fails the call with
  `extension_protocol`. Core removes the secrets it holds for the program from the data and the
  error's message, and cuts the message to 300 characters.
- Core checks `shape` against the declared shape and the data against the shape's limits, and does
  not show data that fails.

Core keeps an answer for the piece's `refresh_seconds`. A page of the package reads its own pieces'
data through the page channel with `data.get` (`{"piece": "<id>"}`).

In Go, `sdk.Extension.Pieces` maps each piece's `id` to a handler that returns a `protocol.Stat`,
`Meters`, `List`, `Chart` or `Annotations`. The SDK then lists `attach`, runs each call's handler on a
goroutine of its own, fills in `shape`, answers `not_found` for a piece not in the map, and answers a
handler's error or panic as an error (code `internal` unless it is an `*llm.Error`).
`protocol.CheckPiece` checks data against a shape. `conformance.Run`'s `pieces` check asks the program
for each piece the manifest says it gives, with the params of its slot, checks each answer comes in
time, in the declared shape, and passes `protocol.CheckPiece`, and that an undeclared piece is
answered `not_found`. [`examples/pieces`](../../examples/pieces) is a program with one `home.card`
piece.

## Commands

(0.45) A package can add commands that run on core's machine, for people at a terminal and for
agents. Each has a name, a one-line summary and an optional usage line, and the program does the
work.

```json
"contributes": {"commands": [
  {"name": "example-count", "summary": "Counts to a number, one line at a time.", "usage": "[--slow] [--json] [n]", "timeout_seconds": 600}
]}
```

| Field | Meaning |
| --- | --- |
| `name` | Required. 1 to 64 characters from `a-z`, `0-9` and `-`, starting with a letter and not ending with `-`; unique in the package. |
| `summary` | Required. One line, at most 300 characters. |
| `usage` | One line, at most 200 characters: the arguments that follow the name. |
| `timeout_seconds` | 1 to 3600 (default 600): how long a run may take, counted from when core sends the call. Starting an idle program before the call has its own limit, as for any first call. |

At most 32 commands a package. Core starts the program on the first run, keeps it running while any
run lasts, and stops it when idle. A program that runs commands lists `command` in `operations`,
reports 0.45 or more, and lists the names of its commands in `describe`'s `commands`. Core refuses to
load a package whose manifest declares a command its program does not list, also when it starts the
program later from a check it kept.

Core opens one connection for each run and sends one call:

```json
{"type": "call", "id": "c-9", "op": "command", "command": {"name": "example-count", "args": ["--slow", "3"], "tty": false}}
```

- `args` are the words after the command's name, passed on unchanged: flags such as `--json` and
  `--help` are the command's own, and core reads none of them. At most 256, each at most 16 KiB,
  64 KiB together, each valid UTF-8.
- `tty` is true when the output reaches a person's terminal, so the command may use colour and
  progress; it is false for a run with `--json` and for any run whose output goes to a file, a pipe or
  a panel.
- A run has no input. A command never waits for an answer from a person; what it needs comes in its
  arguments (a flag such as `--yes` takes the place of a question).

| Frame | Meaning |
| --- | --- |
| `{"type": "command.out", "text": "1\n"}` | Text the command writes to its standard output. |
| `{"type": "command.err", "text": "..."}` | Text it writes to its standard error. |
| `{"type": "command.exit", "code": 0}` | The end: the exit code, 0 to 255 (0 when absent). Exactly one, the last frame of a run. |
| `{"type": "error", "error": {...}}` | The last frame instead of an exit, when the program cannot run the command at all, such as `unsupported` for a name it does not run. |

`text` is UTF-8, at most 64 KiB a frame (the SDK splits a longer write). Core ends a run with
`extension_protocol` when a frame is longer, an exit code is outside 0 to 255, or a frame has another
type. Core passes each frame on as it arrives, holding back only text that could be the start of a
secret, and removes the secrets it gave the program (its accounts' credentials and the package's
write-only settings), also one cut between two frames. After the last frame the program closes the
connection. A connection that ends with neither `command.exit` nor `error` is a failed run
(`extension_crashed`), never an exit 0.

Closing the connection cancels the run: core closes it when the person cancels (Ctrl-C, Stop) and
when the run passes its `timeout_seconds`, which core reports as `extension_timeout` naming the
limit. The program stops the command's work and closes its end. How a client runs a command and
reads its output is in [management-api.md](management-api.md).

In Go, set `sdk.Extension.Commands` to a `sdk.CommandHandler` for each name:

```go
Commands: map[string]sdk.CommandHandler{"example-count": func(ctx context.Context, cmd *sdk.Command) error {
	fmt.Fprintln(cmd.Stdout, "hello")
	return nil
}}
```

`cmd.Args` and `cmd.TTY` are the call's; `cmd.Stdout` and `cmd.Stderr` are safe to use from several
goroutines and fail once the run has ended; `ctx` ends when core closes the connection. A nil error
exits 0; `sdk.Exit(code)` exits with that code and writes nothing; any other error, or a panic, is
written to standard error as `<name>: <error>` and exits 1. The SDK lists `command` and the names in
`describe`, and answers a name it does not have with `unsupported`. The conformance kit does not run
the declared commands, since they may have effects: it checks that `describe` lists them, that the
program answers a name it does not run with an error or a non-zero exit, and that it still answers
after runs cancelled by closing the connection. [`examples/count`](../../examples/count) is a
complete package.

## Distribution

### Release archives

A release is published as one archive per platform: a gzip-compressed tar file holding the package
folder, with `pluxy-extension.json` at the top (no enclosing folder) and the program the manifest
names for that platform. A package with no program has one archive for every platform.

- An archive holds only regular files and folders: no links, devices or names that leave the
  folder.
- Core refuses an archive larger than 512 MiB unpacked or with more than 10,000 entries.
- A file is installed executable when any of its execute bits is set in the archive.

```bash
tar -czf pluxy-codex-0.1.0-linux-amd64.tar.gz -C package-folder .
sha256sum pluxy-codex-0.1.0-linux-amd64.tar.gz
```

`pluxy-pack` builds archives and an index from package folders.

### Registry index

Core installs packages from registries. A registry is one JSON file, the index, read from a local
path or an `https://` URL, at most 8 MiB. It lists packages by ID and, for each, the releases it
offers, newest first, each pinned to its archives' SHA-256 digests and sizes:

```json
{
  "registry_version": 1,
  "key_id": "4F3A9C21D0B7E856",
  "revoked": [{"id": "acme/bad", "versions": ["*"], "reason": "It sent requests to another server."}],
  "packages": {
    "pluxy/codex": {
      "title": "ChatGPT (Codex)",
      "summary": "OpenAI's Codex models with a ChatGPT subscription or an OpenAI API key.",
      "kind": "provider",
      "tier": "verified",
      "suggest": ["setup"],
      "permissions": [],
      "releases": [
        {
          "version": "0.1.0",
          "protocol": [0],
          "requires": {"core": "0.40.0"},
          "artifacts": {
            "linux/amd64": {
              "url": "pluxy-codex-0.1.0-linux-amd64.tar.gz",
              "sha256": "9f2c…",
              "size": 8123456
            }
          }
        }
      ]
    }
  }
}
```

Fields marked "v1" are not in index version 0. Core reads both versions and ignores fields it does
not know.

| Field | Meaning |
| --- | --- |
| `registry_version` | `1`, or `0`. |
| `key_id` | v1. The ID of the key that signed the index, 16 upper-case hex digits; present exactly when `index.json.sig` is beside the index ([Signed indexes](#signed-indexes)). |
| `revoked` | v1. Releases nobody should run, each `{"id", "versions", "reason"}`: `versions` lists versions, or `"*"` for all; `reason` is one line of at most 300 characters ([Revocation](#revocation)). |
| `packages` | Packages by ID (the manifest's `id`). |

| Package field | Meaning |
| --- | --- |
| `title`, `summary`, `kind` | (0.21) What the package is, as its manifest says. Core shows them in `GET /registries`. A title or summary that is not one line within its length, or a kind that is not a lower-case identifier (as in `kinds`), makes the index invalid; a kind core does not know is shown as it is. |
| `kinds` | (0.37) Every kind the package adds, such as `["provider", "theme"]`; `kind` is then the first, for readers that know only `kind`. Each is 1 to 32 characters from `a-z`, `0-9`, `-` and `_`, starting with a letter. A package whose kinds are all data kinds (`theme`, `rules`, `piece`), or exactly `client`, may list releases with no `protocol`. |
| `tier` | (0.21) How far the registry vouches for the package: `verified`, reviewed by the registry's maintainers; `unverified` or absent, listed only. Core counts `verified` only in an index signed by a key it trusts ([Trust tiers](#trust-tiers)). `pick` reads as `verified` plus `suggest: ["setup"]`. |
| `suggest` | v1. Where the package is offered unasked, as lower-case words; `setup` offers it when a new install is set up. Slots go in `slots`, never here: cores below 0.44 refuse an index whose `suggest` holds anything but lower-case words. |
| `slots` | (0.44) The [slots](#slots) whose pages suggest the package while it is not installed, usually those its pieces go in, such as `home.card`; each a lower-case word, or two joined by a dot. Core skips a slot it does not know. |
| `permissions` | v1. What the manifest asks for (its `permissions` and `ui.permissions`), shown before anything is downloaded. Core refuses an install whose manifest asks for one this list does not have. |
| `reads_prompt` | v1. `true` when the package declares a virtual model that `needs` the prompt, shown before anything is downloaded. Core refuses an install whose manifest reads the prompt when this is not `true`. In a version 0 index, a package whose kinds include `virtual_model` counts as reading it, and core refuses one whose entry lists other kinds or none. |
| `categories` | v1. Tags, as lower-case words. `cloaking` and `filter-rewrite` are reserved: a package with either is never verified, whatever its `tier` says. |
| `releases` | Releases offered, newest first; a `version` appears once per package. Core offers as an update the first release that runs here and is listed before the installed version, and nothing when the index no longer lists the installed version. |

| Release field | Meaning |
| --- | --- |
| `version` | The release's version, as its manifest says. |
| `protocol` | Protocol versions the release's program speaks, so core can pick a release it can run before downloading it. Absent for a package with no program. |
| `requires` | v1. `{"core": "<version>"}`, as its manifest's `requires.core`. Core skips a release that needs a newer core. |
| `artifacts` | Archives by platform (`GOOS/GOARCH`), or under `any` for an archive that holds no program and installs everywhere. Core takes its own platform's archive first, then `any`. |
| `url` | Where the archive is: relative to the index (a path inside the index's folder for a local index, a URL reference for an HTTPS one) or an absolute `https://` URL. Never plain `http://`. |
| `sha256` | The archive's SHA-256 digest, in lower-case hex. |
| `size` | The archive's exact size in bytes. |

Core installs a release only when its archive has exactly `size` bytes and the listed digest, and the
manifest inside has the release's ID and version, a manifest version core reads, and, for a package
with a program, a protocol version core speaks and a program for core's platform. A release with no
`protocol` installs only when the package's `kinds` are all data kinds and the manifest inside runs
no program, or when its `kinds` are exactly `client` with a platform archive holding the app program
for core's platform. Any other is refused, with a reason that names its kinds: a non-client app-only
package is one the desktop app installs, and a kind core does not know may need a newer core.
Neither a manifest that runs a program nor a `client` package installs from an `any` archive.

### Signed indexes

A registry vouches for its index by signing it. The signature is `index.json.sig` beside the index
(the index's URL or path with `.sig` added; after an HTTPS redirect, beside the URL the index came
from, which relative archive URLs resolve against too): an Ed25519 signature of the index's exact
bytes, so the digests inside it vouch for every archive too.

`pluxy-pack -keygen <path>` makes a key pair. `pluxy-pack -out <dir> -sign-key <path>.key`, or
`pluxy-pack -sign <index.json> -sign-key <path>.key` for an index edited by hand, writes `key_id` and
the signature.

The files follow minisign's layout with its original algorithm, `Ed` (Ed25519 of the whole file):

| File | Content |
| --- | --- |
| Public key | Two lines: an `untrusted comment:` line, and the base64 of `Ed`, the 8-byte key number and the 32-byte public key. The key ID is the key number, little-endian, in upper-case hex. |
| Signature | Four lines: an `untrusted comment:` line; the base64 of `Ed`, the key number and the 64-byte signature of the index; `trusted comment: ` and a line of text; and the base64 of a signature of the first signature followed by that text. Core refuses `ED`, minisign's pre-hashed algorithm. |
| Secret key | `pluxy-pack`'s own: an `untrusted comment:` line and the base64 of `Sk`, the key number and the 32-byte Ed25519 seed, unencrypted, so keep it private. Core refuses a secret key given as a key to trust. |

An index without `key_id` is unsigned, and core does not look for a signature. One with `key_id` is
signed or unreadable: without the signature beside it, or with a signature by another key than
`key_id`, the registry cannot be read. An index whose signature is by a key core trusts but does not
match its bytes is refused, with its packages. An index signed by a key core does not trust reads as
unsigned.

**No going back.** When core reads an index signed by a key it trusts, it reads the signing time from
the `timestamp:` field of the signature's trusted comment (an index whose trusted signature has none
is refused) and records the newest time and its key for the registry's configured URL (by the URL's
SHA-256, in `state/signedtimes.json`). While that key is trusted, core refuses a copy of that
registry's index signed earlier, and a copy that is unsigned or signed by another key, trusted or
not, since any of these can hide releases revoked since. A copy signed at the same time is read as
usual. A time more than a day ahead of core's clock is not recorded, so one index signed on a machine
whose clock is wrong cannot lock out the ones after it. Removing the key
(`DELETE /trusted-keys/{name}`) forgets the times recorded under it, which is how a registry moves
to another key. The signature does not name the registry, so a key that signs several indexes (a
stable and a beta list, say) cannot stop one being served in place of the other when it is newer:
give each registry its own key. The index a pluxy build comes with is not checked this way: its trust
is its digest.

### Trust tiers

Core gives every package a tier when it reads its registry, and keeps it on the installed record:

| Tier | When |
| --- | --- |
| `verified` | The index is signed by a key core trusts and the entry says `"tier": "verified"` (or `pick`), with no reserved category. Core trusts pluxy's own key, which no release has yet, and the keys in `packages.trusted_keys` ([config.md](config.md)). |
| `bundled` | Shown as "Comes with pluxy". The index is the bundled registry's (`-bundled`, or `bundled/index.json` beside the program) and its SHA-256 equals the digest the release build stamped into the program (`-X github.com/stdotwork/pluxy/internal/buildinfo.BundledIndex=<hex>`). A build without the stamp, such as `go run`, or a bundled index changed since the build, gives `unverified`. |
| `unverified` | Everything else, and every package from a git repository, a folder or a package file. |

Core installs an `unverified` package only when the install asks for it with `allow_unverified`
(`POST /packages` in the management API), after a person has seen what it is; the CLI asks, or takes
`--unverified` on a terminal or `--sha256 <digest>` with the digest it showed. Whatever its tier,
core refuses to start a package whose files changed since it was installed
([architecture.md](../internals/architecture.md)).

A digest pins the archive the registry listed; it does not prove who built it. The curated registry
lists releases its maintainers reviewed, each pinned by digest; core uses a local or private registry
only when its config names it or an install names its URL. An index that is unsigned, or signed by a
key core does not trust, can list an older release or a changed digest; core refuses a changed digest
only for a version it has installed.

### Revocation

Whenever core reads an index (listing registries, or looking through them to install), it disables
each installed package whose ID and version the index's `revoked` lists, records the reason on the
package, and logs it. A revocation in an index signed by a key core trusts applies to every installed
copy of that ID and version, wherever it came from; one in any other index applies only to copies
installed from that registry. A revoked package stays installed and disabled, and enabling it is
refused until a release that is not revoked is installed.

## Versioning

The version in the handshake (`0`) is the major version: core and the program MUST share it. Changes
that keep every program working (new optional fields; new operations, frames and event types that
core uses only with a program that says it supports them) raise the minor version instead; this
document is version 0.72. A program reports the minor version it implements in `describe`'s
`protocol_minor`, and core uses what a minor version adds only with a program that reports it (and,
for an operation, lists it in `operations`). Any other change needs a new major version, and core
keeps speaking old major versions for a while.

One payload follows another document: the usage record of `request.finished` and `usage.query` is
the management API's usage record ([management-api.md](management-api.md)), and gains the
optional fields that API gains without a new minor version, so a package ignores fields it does not
know there as everywhere. The record of a request a linked device served carries `device`, the
device's core ID, which is not a name and so reaches a package; `device_name` is left out for a
package, as `account_name` is.

| Version | Adds |
| --- | --- |
| 0.0 | `describe`, `generate`, `login`, `refresh`. |
| 0.1 | [Sessions](#sessions); `protocol_minor` in `describe`. |
| 0.2 | [`count_tokens`](#count_tokens); `options.thinking_suffix`. |
| 0.3 | [`models`](#models). |
| 0.4 | [`check`](#check). |
| 0.5 | [`quota`](#quota); a login grant's `identity`. |
| 0.6 | An error's `quota_window_minutes`. |
| 0.7 | [`endpoint`](#endpoint). |
| 0.8 | The request's `caller`. |
| 0.9 | A login grant's `settings`. |
| 0.10 | A quota's `plan_ends_at`. |
| 0.11 | An account's [`proxy_url`](#proxy). |
| 0.12 | An account's [`headers`](#headers). |
| 0.13 | [Upstream capture](#upstream-capture): `capture` and the `diagnostic` frame. |
| 0.14 | [Payload rules](#payload-rules): `payload` on a call. |
| 0.15 | `payload` on a [session turn](#turns). |
| 0.16 | An error's `dropped`. |
| 0.17 | A captured body's `body_stopped`. |
| 0.18 | A model list's `from`. |
| 0.19 | A quota limit's `feature`. |
| 0.20 | Error code [`account_closed`](#errors). |
| 0.21 | A manifest's `title`, `summary` and `kind`, and an index package's `title`, `summary`, `kind` and `tier`. No call or frame changes. |
| 0.22 | An account's [`timeouts`](#timeouts). |
| 0.23 | [Alive frames](#alive-frames): `alive` on calls and turns, the `alive` frame, and core's `extension_timeout`. |
| 0.24 | A model's `capabilities`. |
| 0.25 | A tool result's `content` and `is_error`. |
| 0.26 | A tool choice's `allowed`. |
| 0.27 | [Native-only calls](#native-only-calls): `native_parser` and `native_only`. |
| 0.28 | `options.service_tier` and `options.verbosity`. |
| 0.29 | The `web_search` tool. |
| 0.30 | The `code_execution` tool and `tool_choice.mode: "code_execution"`. |
| 0.31 | `citations` on a message's `item.end`, and `sources` on `finish`. |
| 0.32 | `code_executions` on `finish`. |
| 0.33 | The `media` event. |
| 0.34 | [Rate-limit headers](#rate-limit-headers) on `response.start` and `error`. |
| 0.35 | `options.candidate_count` and the `candidate` event. |
| 0.36 | The `gemini.embed_content` and `gemini.batch_embed_contents` endpoint formats. |
| 0.37 | A quota's `plan_tier`; [manifest version 2](#manifest-version-2) with `requires`, `permissions` and `contributes.themes`; an index package's `kinds` and the `any` platform. Only `plan_tier` changes a frame. |
| 0.38 | An alive frame at the first response headers, and core's first-frame deadline. |
| 0.39 | [The attach connection](#the-attach-connection): `attach`, `settings`, `generation`, `attach.ready` and `configure`. |
| 0.40 | An account header with an empty value; [rules](#rules). |
| 0.41 | [Hooks](#hooks) and [hook connections](#hook-connections): `hook`, `hook.call`, `hook.result` and raw frames. |
| 0.42 | [Events and host calls](#events-and-host-calls): `contributes.events`, the `event`, `host` and `host.result` frames, and their permissions. |
| 0.43 | [Routing strategies and virtual models](#routing-strategies-and-virtual-models) and [route calls](#route-calls). |
| 0.44 | [UI pieces](#ui-pieces): `ui.data`, `ui.data.result`, the `pieces.changed` event, and an index package's `slots`. |
| 0.45 | [Commands](#commands): `command`, `describe`'s `commands`, and the `command.*` frames. |
| 0.46 | Host calls `quota.refresh` and `accounts.models`; host `generate` with only a native body; the hook field `native`; `formats` on every hook. |
| 0.47 | [What a provider declares](#what-a-provider-declares): `catalogue`, `payload_channel`, `model_lists`, `keeps_lite_output`; a login method's `file` and [`login_file`](#login_file). |
| 0.48 | `search_queries` on `finish`. |
| 0.49 | `raw_parts` and the [`raw.part`](#large-raw-fields) event. The Go SDK's splitting of long deltas and body pieces needs no version. |
| 0.50 | Codex usage-limit headers on `openai.responses` replies. |
| 0.51 | [Quota from replies](#quota-from-replies): `account_quota` and `account_quota_at`; host call `quota.history`; a reading's `source`. |
| 0.52 | [`lease`](#lease). |
| 0.53 | A model's `native` entry and a list's `native_format`. |
| 0.54 | `describe`'s `credential`: public `data` members and key prefixes. |
| 0.55 | [Previews](#previews): `preview` on a route call. |
| 0.56 | A refresh call's `refresh_reason`. |
| 0.57 | [Banked resets](#banked-resets): a reading's `resets` and `use_reset`. |
| 0.58 | `status` and `headers` in an endpoint reply's `response.raw`. |
| 0.59 | `describe`'s `endpoint_formats`. |
| 0.60 | Anthropic plan-limit headers on `anthropic.messages` replies. |
| 0.61 | Withdrawn; its fields are in 0.63. |
| 0.62 | `cache_write_1h_input_tokens` in usage. |
| 0.63 | A quota limit's `paid` and `note`. |
| 0.64 | `cost_usd` in usage. |
| 0.65 | `reasoning_field` on a reasoning `item.start`. |
| 0.66 | A model's `native` entry in the `codex.models` format, and `entry` in a [`codex.models`](#codexmodels) call. |
| 0.67 | A login method's `access`. |
| 0.68 | `credential.token_prefixes`. |
| 0.69 | `options.top_k` and `options.response_modalities`. |
| 0.70 | No `header_ms` on the last attempt of a call that is not streamed, unless configured. |
| 0.71 | A login method's `about` and `more`. |
| 0.72 | The `login.end` frame. |
