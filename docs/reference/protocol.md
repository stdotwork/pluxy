# Extension protocol

Version 0.72.

The contract between pluxy core and the programs that packages bring, and the formats of packages
and the registries that list them. This page is the reference for what a package must do;
[extensions.md](../develop/extensions.md) is the guide to writing one. The [Go SDK](../../sdk)
(`github.com/stdotwork/pluxy/sdk`) implements the extension side, and its conformance kit
(`sdk/conformance`) checks a program against this document.

## Overview

```
client ──HTTP──▶ core ──one local socket connection per call──▶ extension ──▶ upstream
                      ◀── stream of typed frames, ending in finish or error ──
```

- Core starts the program. The program says which protocol version it speaks and where it
  listens, and core connects to it.
- Each call opens a new connection. Core writes one call frame; the program answers with a stream
  of frames and closes the connection.
- Closing the connection cancels the call.
- A call ends in exactly one `finish` or `error`. A connection that ends without one is an error.
- Three kinds of connection stay open longer: a [session](#sessions) carries one request after
  another; the [attach connection](#the-attach-connection) is open while the program runs and
  carries settings, events and host calls; [hook connections](#hook-connections) carry hook and
  route calls one after another.

### Terms

| Term | Meaning |
| --- | --- |
| package | A folder with a manifest, `pluxy-extension.json`, and the files it names. |
| program, extension | The executable a package runs, if any. |
| provider | A program that serves model requests by calling an upstream service, and may sign in to accounts. |
| upstream | The service a provider calls, such as a model vendor's API. |
| account | One credential and its settings, owned by one provider. |
| client | The coding tool or other HTTP client that sends requests to core. |

### Conventions

- MUST, MUST NOT, SHOULD and MAY are used as in [RFC 2119](https://www.rfc-editor.org/rfc/rfc2119).
- JSON fields are optional unless marked required, and an absent boolean is false. Readers MUST
  ignore fields they do not know.
- Times are Unix seconds unless the field name ends in `_ms` or the text says otherwise. Durations
  ending in `_ms` are milliseconds. KiB is 1024 bytes, MiB is 1024 KiB.
- "(0.N)" marks what minor version N added. What core does with a program that reports a lower minor
  version is under [Versioning](#versioning).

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
| `manifest_version` | Required. Write `2`. Core also reads `0` and `1`, which have no `requires`, `permissions` or `contributes`. A core that does not know a package's version refuses it. |
| `id` | Required. `publisher/name`: lower-case letters, digits, `-` and `.`. |
| `version` | Required. Chosen by the publisher: 1 to 64 letters, digits, `.`, `+`, `_` and `-`, starting with a letter or digit. |
| `protocol` | The protocol major versions the program speaks; core picks one it also speaks. Required when the package has a program. |
| `programs` | The program to run per platform, keyed by Go's `GOOS/GOARCH`. Paths are relative to the manifest's folder and MUST NOT leave it. Required when the package has a program. |
| `title` | Required. The package's name for people, a few words such as `Claude`. One line, at most 80 characters. |
| `summary` | Required. One sentence saying what the package adds, for someone who does not know the provider. One line, at most 300 characters. |
| `requires` | What the package needs of core. `core` is the oldest core version it runs on, as `1.2.3`; an older core refuses to install it. A build with no release version, such as a source build, does not check. |
| `permissions` | What the program may read and do through [host calls](#host-calls) and [events](#events-and-host-calls): any of `accounts.read`, `quota.read`, `usage.read`, `notify`, `generate` and `routing.write`. Core shows them before an install, and refuses a call or event whose permission the package did not list. |
| `contributes` | What the package adds, by kind ([Contributions](#manifest-version-2)). |
| `ui` | Pages the panel shows for the package, with their own `version`. Core serves them on a separate origin (`internal/pages/pages.go`); `ui/kit/extensions/channel.ts` defines the page channel. Needs a program. |
| `config` | The schema of the package's settings, with its own `version`; the panel draws a form from it, and `internal/extconfig/schema.go` defines what it may hold. A program that lists `attach` gets the values over its [attach connection](#the-attach-connection). Needs a program. |

The package version, manifest version, protocol version and the versions of `ui` and `config` are
independent.

A version 0 or 1 manifest may set `kind`: `provider` (the default with `protocol`) or `client`, a
coding-tool add-on. Only pluxy's own add-ons use version 1's `app` section, which
[desktop/app-host](../../desktop/app-host/README.md) describes; core refuses every other app-only
package.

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

A package's kinds say what it adds. Core works them out from the manifest, and `GET /packages` lists
them.

| Kind | Declared by | What runs |
| --- | --- | --- |
| `provider` | `protocol` and `programs`, with none of the kinds below that need a program | The program, which core [starts](#starting-and-the-handshake) and sends calls. |
| `quota_reader` | A `provider` whose `describe` lists `quota` and not `generate` | As a provider, but core sends it no requests: its accounts only show their [quota](#quota). |
| `theme` | `contributes.themes` | Nothing: core reads the files. |
| `rules` | `contributes.rules` | Nothing: core runs the [rules](#rules). |
| `hook` | `contributes.hooks` | The program, kept running, sent [hook calls](#hooks). |
| `listener` | `contributes.events` | The program, kept running, sent [events](#events-and-host-calls) on its attach connection. |
| `strategy`, `virtual_model` | `contributes.routing` | The program, kept running, sent [route calls](#route-calls). |
| `piece` | `contributes.pieces` | For core-sourced pieces, nothing. For program-sourced pieces, the program, started on the first [`ui.data`](#uidata) call and stopped when idle. |
| `command` | `contributes.commands` | The program, started when a [command](#commands) runs and stopped when idle. |
| `client` | `"kind": "client"` with a native `app` section (version 1) | Nothing in core: a coding-tool add-on. |

### When a program runs

Core starts a program once when its package is installed, upgraded or turned on, to
check its handshake and keep its `describe` reply. After that it starts the program on the first
call that needs it, and stops it after `idle_stop_ms` without a call (10 minutes by default,
[config.md](config.md#extensions)). The programs of hooks, listeners, routing strategies and virtual
models run as long as the package is enabled.

## Transport

### Framing

Every frame is a 4-byte big-endian unsigned length followed by that many bytes of UTF-8 JSON. A
frame MUST NOT exceed 64 MiB; a reader that sees a larger length treats the connection as broken.
Every JSON frame has a `type`.

A *raw frame*, used only by [hooks](#hook-connections), is a 4-byte big-endian length and that many
bytes with no JSON around them, under the same limit.

When an upstream body or the text of one event would make a frame too long:

- A `text.delta`, `reasoning.delta` or `tool_input.delta` MAY go as several events of the same type
  and `index`, each `delta` at most 4 MiB and cut only between characters. The first keeps every
  other field of the event; the others carry only `type`, `index` and `delta`.
- On a call or turn with `raw_parts` (0.49), a `raw` longer than 4 MiB goes first in
  [`raw.part`](#large-raw-fields) events.
- A piece of an [endpoint](#endpoint) body longer than 4 MiB goes as several pieces.

For a frame that would still overflow, send a small `error` in its place. It ends the reply, the
login or the call; the connection stays usable, so a session goes on to its next turn. The Go SDK
does all of this.

### Starting and the handshake

Core starts the program with a cleared environment. It sets only `PATH` (and `SYSTEMROOT` on
Windows) and these variables:

| Variable | Value |
| --- | --- |
| `PLUXY_PROTOCOL_VERSIONS` | The protocol major versions core speaks, comma-separated, such as `0`. |
| `PLUXY_SOCKET` | The path of the Unix socket the program MUST listen on, at most 107 bytes, in a folder private to this process. |
| `PLUXY_EXTENSION_ID` | The manifest's `id`. |
| `TZ` | Only when core's own environment holds it. |
| `PLUXY_TEST_LOGIN_HOSTS` | Set only by tests. With `1`, an extension MAY take the address of its provider's login or token endpoint from an account's settings. Without it, the extension MUST use the provider's own hosts, so settings cannot decide where a login's codes or a refresh token are sent. `sdk.TestLoginHost` applies the rule. |
| `PLUXY_TEST_TIME_SCALE` | Set only by tests. A whole number that divides the waits of extensions that wait minutes. |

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

Core allows 10 seconds for the handshake line, the reply to [`describe`](#describe), whose `id` must
match the manifest, and, for a program that lists `attach`, its
[attach connection](#the-attach-connection).

### Program output

Core logs what the program writes to stderr, and to stdout after the handshake line, prefixed with
the extension ID. A program MUST NOT write credentials or secret settings there. Core
[removes the secrets](#secrets) it knows of, and holds the lines that arrive during a `refresh`,
`lease` or `login` until the call ends, so the new credential is removed too.

### Shutdown

Core closes the program's stdin to ask it to stop. The program stops accepting calls, ends the
calls it is running and exits. Stdin also closes when core dies, so a program that follows this
rule never outlives its core.

Core starts each program in a process group of its own (on Windows, a job object), kills the whole
group if the program is still running 5 seconds later, and kills what is left in the group once the
program has exited.

### Restarts

A program MUST NOT count on a long life. When a new version of a package is installed, core starts
the new program beside the old one, sends new calls to the new one, and asks the old one to stop
once its calls have ended or a deadline has passed. A program that exits on its own is restarted
after a backoff, and one that keeps crashing is quarantined (`restart` in
[config.md](config.md#extensions)).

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
| `endpoint_formats` | (0.59) [Below](#what-a-provider-declares). |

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
| `catalogue` | (0.47) Where core finds the context lengths, output limits and prices of the provider's models in its copy of [models.dev](https://models.dev/api.json). `providers` are models.dev provider keys, searched in order. `when` replaces them for an account whose settings hold the member `setting`, other than `null`; the first match counts. `any: true` says the accounts may serve any provider's models: core searches every provider it keeps and prices none of them. Without `catalogue`, core finds nothing. |
| `payload_channel` | (0.47) The name a [payload rule](#payload-rules)'s `protocol` matches the provider's calls by, such as `openai`. Default: the part of the ID after its last `/`. The channel `gemini` also says the accounts serve the Gemini API itself: only they get `gemini.rest` and `gemini.interactions` calls, and Gemini requests that name a cache, file or interaction. |
| `model_lists` | (0.47) The native formats of client model lists the provider writes, such as [`codex.models`](#codexmodels). |
| `keeps_lite_output` | (0.47) A Codex client in Responses-lite mode gets the output of a turn's final event as the provider sent it. Otherwise core fills an empty `output` from the turn's finished items. |
| `credential` | (0.54) What the provider declares about its credentials (below). Without it, every value is secret and no key has a public prefix. |
| `endpoint_formats` | (0.59) The `native.format` names of the [endpoint](#endpoint) calls the provider serves. Core sends an endpoint call only to providers that list its format. A provider that lists none is sent every endpoint call. |

`credential` has three lists. An entry that is empty, longer than its limit, or (for prefixes) holds
a byte other than an ASCII letter, digit, `-`, `_` or `.` declares nothing.

| `credential` field | Meaning |
| --- | --- |
| `public` | Top-level members of a credential's `data` whose values are not secret, such as an account ID, a project ID or a base URL; core leaves them in what a call sends back. Only a string, number, boolean or `null` becomes public, and never one whose name counts as a secret's (`protocol.SecretName`), except an absolute URL, whose user name, password and secret parameters stay secret. At most 64 bytes a name. Never name a member that holds a token, a key or a JWT. |
| `key_prefixes` | Public prefixes (at most 32 bytes) of the keys and tokens the upstream issues, such as `sk-proj-`, so an error that quotes only the prefix stays readable. |
| `token_prefixes` | (0.68) Public prefixes (at most 32 bytes) of sign-in tokens a person may have stored as an API key, such as Claude's `sk-ant-oat` setup tokens. Core treats such a stored key as the `oauth` credential a login would have stored for that token. |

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
| `kind` | Required. `api_key`, `oauth`, or a kind of the provider's own. Core routes by it: without a fallback chain, a request moves only between accounts of one provider and one kind. Give a subscription's credential `oauth` (or a kind of your own) and a pay-per-use key `api_key`, however the person signed in. |
| `api_key` | For `api_key`: the key. |
| `access_token`, `refresh_token` | For `oauth`: the tokens. |
| `expires_at` | When the access token stops working. Absent when it does not expire or is not known. |
| `refresh_at` | When core should renew the credential. Absent: 5 minutes before `expires_at`. |
| `data` | A JSON object of anything else the provider needs (an ID token, a service-account key, an account ID). Every value in it is secret except the members the provider declares [public](#what-a-provider-declares). |

A call may carry a [lease](#lease) in place of the stored credential: an access token or key and the
`data` calls need, with no refresh token. Use it as any other credential.

### Proxy

`proxy_url` is an `http://`, `https://`, `socks5://` or `socks5h://` URL:
`scheme://[user:password@]host[:port]`. The extension MUST send every upstream request and connection
of the call through it: model requests, WebSocket handshakes, token renewals, and everything a
`login` sends.

- An `http` or `https` proxy gets plain HTTP requests in absolute form and a `CONNECT` tunnel for
  TLS. A SOCKS5 proxy gets a `CONNECT` to the target; with `socks5h` the proxy resolves the target's
  host name.
- The user name and password authenticate to the proxy (HTTP Basic in `Proxy-Authorization`, or
  SOCKS5 user/password) and are secret.
- An extension that cannot use the proxy fails the call rather than send it without one.

Core decides the proxy; the extension never chooses one.

In Go, `sdk.Upstream` sends requests made with the handler's context through the call's proxy, and
applies its headers, timeouts and payload rules. A client that is not wrapped in it, such as
`http.DefaultClient`, sends direct, so wrap them all. The SDK refuses a call that carries a proxy,
headers or payload rules when the process has created no `sdk.Upstream` transport.

### Headers

`headers` is an object of header name to value, such as `{"X-Gateway-Key": "..."}` for a gateway in
front of the provider. The extension MUST send each of them on every upstream request and connection
of the call, the same set `proxy_url` covers.

- A configured header replaces the extension's own value for that name, letter case aside. An empty
  value (0.40) means the extension sends no header of that name at all.
- A request to a URL an upstream reply names on another host, such as a finished video's download
  URL, goes through the account's proxy but without these headers (`sdk.WithoutAccountHeaders`), so
  a gateway key is not handed to that host. A redirect to another host drops the headers whose names
  are secret.
- The headers of one account can differ from call to call, since a value may be copied from the
  client's request. Read them from each call.
- Core never sends `Host`, `Content-Length`, `Transfer-Encoding` or `Connection`.
- The value of a header whose name is about authentication is secret (`protocol.SecretName`: a name
  that holds `auth`, `key`, `token`, `secret`, `cookie`, `session`, `password`, `signature` and the
  like).

### Timeouts

`timeouts` holds `header_ms`, `idle_ms` and `total_ms`. Each is optional; `0` turns that limit off.

| Limit | Default | Bounds |
| --- | --- | --- |
| `header_ms` | 60000 | The wait for HTTP response headers. On a turn on an upstream WebSocket that is already open, the wait for its first message (`idle_ms` when `header_ms` is 0). |
| `idle_ms` | 300000 | On a streamed upstream request: the gap between raw body bytes, or between messages on an upstream WebSocket turn. |
| `total_ms` | 600000 | On a request that is not streamed: the whole request, start to finish. `header_ms` still bounds its headers. |

An upstream request that is not streamed sends its headers only after the whole answer. So on the
last attempt routing has for one, core leaves out a `header_ms` that nobody configured (0.70), and
the request may take up to `total_ms`. An upstream request the extension streams anyway keeps the
default. `sdk.HeaderTimeout` reads the limit.

**Before the first response byte**, a timeout (no headers; for `idle_ms`, no body byte; no message on
a WebSocket turn) is retry-safe, so core can move the request to another account. Report it with code
`extension_timeout`, status 504, scope `endpoint` and `retryable` true. The Go SDK does this for you,
whatever error the handler returns, unless the handler has sent an event or made a later upstream
request.

**After the first response byte**, a timeout ends the reply with an error that is not retryable.

**A call that creates something upstream**, such as a file, a batch or a video, MUST NOT be reported
retryable once any of it may have been written, since a second attempt could make it twice.
`sdk.TrackSend` tells you whether any of a request was written.

Core also ends a `refresh`, `lease`, `use_reset`, `models` or `quota` call after 1 minute, a `check`
after 30 seconds and a `login` after 15 minutes, whatever the account's `timeouts` say.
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
| `caller` | (0.8) A value that stands for the client key the request came with: the same for every request with that key to this extension until core restarts, different for another key or extension, and not derivable from the key. Absent when the client sent no key. An extension that keeps state from replies across requests, such as reasoning to put back into a later turn, MUST key that state by `caller`, so one client never gets another's. |

### Items

| Type | Fields |
| --- | --- |
| `message` | `role` (`system`, `developer`, `user`, `assistant`); `content`, a list of [parts](#content-parts); `text_content`, true when the client gave the content as a plain string. |
| `tool_call` | `call_id`, `name`, `arguments` (the raw argument string, not parsed); `custom` (default false) marks a call to a custom (freeform) tool, whose `arguments` is the tool's raw input rather than JSON. |
| `tool_result` | `call_id`, `output` (string). (0.25) `content`: a list of parts, when the result holds more than text (images, files, parts core could not interpret), with `output` still holding its text parts joined; `is_error`, true when the tool reported a failure. |
| `reasoning` | `text`: reasoning text or summary the client replayed. Opaque reasoning data (an OpenAI encrypted blob, an Anthropic thinking signature) stays in `origin.raw`. |
| `native` | An item core could not interpret (a hosted tool call, Anthropic redacted thinking); `origin.raw` holds it whole, in its place in the conversation. |

Every item may also carry `id` (its identifier in the client's format) and `origin`.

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

**Web search** (0.29) is a provider-hosted web search tool, read from Responses (`web_search`,
`web_search_preview*`), Messages (`web_search_*`), Chat Completions (`web_search_options`) and Gemini
GenerateContent (`googleSearch`). The client's tool stays whole in `origin`; `tool.web_search` holds
the settings more than one format can say:

| `tool.web_search` field | Meaning |
| --- | --- |
| `max_uses` | Integer: the most searches the model may make. |
| `allowed_domains` | Domains results are limited to. |
| `blocked_domains` | Domains excluded from results. |
| `user_location` | Approximate location: `type`, `country`, `city`, `region`, `timezone`. |
| `search_context_size` | Such as `low`, `medium`, `high`; carried between Chat Completions and Responses. |
| `disabled` | True when the client asked for no live web search (such as Responses `external_web_access: false`). |

**Code execution** (0.30) is a provider-hosted code execution tool, read from Responses
(`code_interpreter`), Messages (`code_execution_*`) and Gemini GenerateContent (`codeExecution`,
`code_execution`). The client's tool stays whole in `origin`. No settings are shared across formats,
so an encoder for another format carries only the tool itself and reports every setting as a dropped
loss.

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
code tool, and drops it with a loss otherwise.

**Thinking suffix** (0.2). A client may name a thinking setting after the model, in brackets:
`gpt-5(high)`, `claude-sonnet-4-5(16000)`. Core takes the suffix off `model` (and off the model in
`native.body`) and puts it in `thinking_suffix`: a level (`minimal`, `low`, `medium`, `high`,
`xhigh`, `max`), `none`, `auto`, or a token budget (a whole number; `0` is `none`). Apply it to the
upstream request in place of any reasoning or thinking settings the request has, also to a native
body sent unchanged: as the upstream's own effort or thinking settings, and a budget as a budget
where the upstream takes one, otherwise as the level it falls in (up to 512 tokens `minimal`, 1024
`low`, 8192 `medium`, 24576 `high`, more `xhigh`).

**Service tier and verbosity** (0.28). `service_tier` is `auto`, `default`, `flex`, `priority`,
`scale`, `ultrafast`, or another value as the client wrote it. OpenAI's `fast` is the same tier as
`priority`; Messages' `standard_only` arrives as `default` and its `speed: "fast"` as `priority`;
Gemini's `standard` arrives as `default`. `verbosity` is `low`, `medium` or `high`.

**Candidate count** (0.35) is how many candidate replies the client asked for, 1 or more. Later
candidates reach the client as [`candidate`](#events) events.

**Top-k and response modalities** (0.69). `top_k` is the number of most likely tokens to sample
from, and `response_modalities` the kinds of output asked for, as Google spells them (`TEXT`,
`IMAGE`, `AUDIO`).

Build the upstream request from an option only where you know the upstream takes the same setting,
since a third-party upstream may refuse a field it does not list, and otherwise report it as a
dropped loss at the client's field. A candidate count of 1 is the default and needs no report. Core
takes these options out of `origin.raw` when it reads them; a body sent as the client wrote it
(`native.body`) still holds them.

An extension never raises what the client pays: a paid tier is sent only when the client asked for
that tier or its equivalent, never for `auto`, `default`, an absent tier or a value the upstream does
not name.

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
| `anthropic.messages` | `anthropic-version`, `anthropic-beta`; the headers the client names itself with (`user-agent`, `x-app`, `x-client-app`, `x-client-request-id`, `x-stainless-*`, `x-anthropic-additional-protection`, `anthropic-dangerous-direct-browser-access`); and Claude Code's session, subagent and remote headers (`x-claude-code-*`, `x-claude-remote-*`). Send the Claude Code ones upstream only for a request that names itself as Claude Code (`anthropicmessages.IsClaudeCode`). |
| `openai.responses` | The headers the Codex CLI sends: `session-id`, `thread-id`, `x-client-request-id`, `version`, `originator`, `user-agent`, `x-openai-subagent`, `x-openai-internal-codex-responses-lite` and its `x-codex-*` headers. |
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

(0.27) The parsed request repeats the content of `native.body`, so an extension that sends
`native.body` upstream needs only the body. Such an extension MAY declare in `describe`, as
`native_parser`, the version of core's parsers it was built with (`format.ParserVersion` in
`sdk/format`). While that equals core's own version, core sends a `generate` call whose body it did
not edit with `native_only: true` and no `items`, `tools` or `origin`.

On `native_only`, parse `native.body` with core's parser for its format (the `sdk/format` packages;
for `gemini.generate_content`, with the request's `model` and `stream`) and take `items`, `tools` and
`origin` from the result. Keep the call's other fields: core may have renamed `model`.

The Go SDK does this before the handler runs (`nativeonly.Parse`), so a handler gets the same request
as from a full call. When `sdk.Extension.SendsNative` lists the call's `native.format`, the SDK does
not parse and the handler gets no `items`, `tools` or `origin`. `count_tokens` and `endpoint` calls
and session turns always carry the full request.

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
in one event.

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
  files or images were left out). When runs are missing from the list, because they passed a limit or
  had no result to read, a last record with only `files_omitted` set says so (`llm.CodeRuns` adds it).

| Limit | Size |
| --- | --- |
| Citations per reply (`llm.MaxCitationBytes`) | 4 MiB, counting each entry's `url`, `title` and 64 bytes |
| Sources and search queries per reply | 4 MiB, each counting its bytes and 64 bytes |
| Code runs per reply (`llm.MaxCodeExecutionBytes`) | 4 MiB |
| One run's code (`llm.MaxCodeExecutionCodeBytes`) | 1 MiB |

Leave out what passes a limit and report it as a dropped loss. When `finish.raw`, `sources` and
`code_executions` together would pass the frame limit less 1 MiB, leave out the runs first, then the
sources and search queries, with a loss: `raw` already holds them.

### Media

`media.kind` is `image` or `audio`. `media_type` is one well-formed image or audio type from core's
list (`image/png`, `image/jpeg`, `audio/wav` and the like; never `image/svg+xml`, and no parameters
after the subtype). `data` is non-empty valid base64, at most 24 MiB per part and 96 MiB per reply.
Drop a part beyond those limits, or with unsafe or invalid data, with a loss rather than failing the
reply. An event whose `raw` also holds the part, and so would not fit one frame, goes as `native`
instead, with a loss.

### Opaque reasoning

`item.end.opaque` on a reasoning item is the provider's opaque record of the reasoning, which it
needs back to continue from it: for `anthropic.messages`, the thinking block's signature; for
`openai.responses`, the reasoning item's `encrypted_content`.

- A client format with a place for it carries it: a Responses client gets a thinking signature as the
  reasoning item's `encrypted_content`, and a Messages client gets a Responses reasoning item's
  encrypted content as the thinking block's signature when it is OpenAI's (a `gAAAA` blob) or tagged.
- An extension whose upstream speaks Responses but is not OpenAI tags its `openai.responses` data
  `<tag>#<blob>`, the tag being 1 to 32 lower-case letters, digits or hyphens (the xAI extension tags
  Grok's `grok`), so no other upstream takes the blob for its own. A Responses client gets the blob
  untagged.
- An `openai.chat` opaque is tagged the same way, its blob the unpadded base64url of the reply's
  `reasoning_details` entries as a JSON array. A Messages client gets it as the thinking block's
  signature; a Responses client does not get it.
- When the client replays the item or block, a Responses request built for a tag sends only
  signatures with that tag, without it, and a Chat request built for a tag joins them back into the
  message's `reasoning_details`. Drop a signature that belongs to another upstream, and report it as a
  loss.

### Upstream data in `raw`

Any event may carry `raw`: the upstream data it came from. `raw` MUST be valid JSON; upstream bytes
that are not JSON go in as a JSON string. Core writes upstream data back only to a client that speaks
the reply's `format`: the `response.start` fields, `native` events and the usage `raw` (so fields
such as a vendor's cost survive). Other clients do not get it.

| Format | What `raw` carries |
| --- | --- |
| `openai.responses`, `anthropic.messages` | Every event of a streamed reply carries the upstream stream event it came from (an `error` in `error.raw`), and the `finish` of a non-streamed reply carries the whole Response or Message. A client in that format gets them unchanged; events the extension adds itself carry no `raw` and are not written. When an `anthropic.messages` upstream sends its reply whole on a call the client streams, each event before `finish` carries in `raw` the stream event it stands for. |
| `openai.chat` | A `tool_call`'s `item.start` or `item.end` carries the call's `extra_content` as `{"extra_content": ...}` when the upstream sent one. Gemini's OpenAI-compatible API puts a call's thought signature there. |
| `gemini.generate_content` | Each upstream chunk (a whole GenerateContentResponse) rides in the `raw` of the first event it produces, or of a `native` event when it produces none; a non-streamed reply's body rides on `response.start`. `finish` carries no `raw`; `finish.raw_reason` keeps Gemini's finish reason, and a blocked prompt finishes with reason `content_filter` and the block reason as `raw_reason`. |

### Large raw fields

(0.49) On a call or turn with `raw_parts`, an event whose `raw` would not fit one frame sends it
first as `raw.part` events. Each `delta` is a JSON string holding the next piece of that `raw`'s JSON
text, at most 4 MiB. Core joins the pieces and gives them to the next event that is not a `raw.part`
as its `raw`. That event MUST have no `raw` of its own, and the joined text MUST be valid JSON of at
most 128 MiB.

### Rate-limit headers

(0.34) `response.headers`, and `error.headers` on an error reply such as a 429, hold the upstream's
documented rate-limit response headers by lower-case name: at most 32 entries, each value at most
256 bytes with no control characters. Carry only headers a vendor documents as rate-limit headers,
with a value of a documented shape: a non-negative integer or exactly `-1`, an RFC 3339 time, or a
duration such as `1s`, `6m0s` or `17ms`; never cookies, tokens or other text. Core forwards to a
client only the headers of that client's format.

Two families are also carried, each only on its own format's replies:

| Family | Format | Headers |
| --- | --- | --- |
| Codex usage limits (0.50) | `openai.responses` | Each limit family's `x-codex-…-primary-` and `-secondary-` headers ending in `used-percent`, `window-minutes` or `reset-at`; `x-codex-credits-has-credits`, `x-codex-credits-unlimited`, `x-codex-credits-balance` and `x-codex-rate-limit-reached-type`. Never a free-text Codex header, such as a limit's name or a promotion message. |
| Anthropic plan limits (0.60) | `anthropic.messages` | `anthropic-ratelimit-unified-` with `status`, `reset`, `representative-claim` or `fallback`; `5h-`, `7d-` or `7d_oi-` with `status`, `reset`, `utilization` or `surpassed-threshold`; or `overage-` with `status`, `reset`, `utilization`, `surpassed-threshold`, `disabled-reason` or `in-use`. When the cap of 32 applies, these come first. |

`sdk/llm/ratelimit.go` holds the exact names and value shapes. The conformance kit refuses a program
that sends any other header or value.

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
own shape. Count with the upstream's own count endpoint; do not estimate. An account that cannot
count (its upstream has no such endpoint, or not for this format) answers `unsupported`, scope
`credential`, `retryable` true, so core tries another account. When every account answers so, or the
provider does not list `count_tokens`, core answers with its own estimate (unless
`token_count_estimate` is off).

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
| `native_format` | (0.53) `anthropic.models` when Anthropic Messages requests reach the account's upstream untranslated. Core then takes what these models support from each model's `native` entry only, and answers `capabilities: null` for a model without one. |
| model `id` | Required. The model's name upstream, as requests name it; unique in the list (core keeps the first of repeats). |
| model `name` | Its resource name in Gemini's list, such as `models/gemini-2.5-pro`. Default `id`. |
| model `display_name`, `description`, `version` | For people. |
| model `created` | When the model was released. |
| model `owned_by` | Who provides this model, when it differs from the list's. |
| model `context_length`, `max_completion_tokens` | Its context window and longest reply, in tokens. |
| model `input_token_limit`, `output_token_limit` | Gemini's names for the same limits, where the provider gives them apart. Default: the two above. |
| model `generation_methods`, `input_modalities`, `output_modalities` | Gemini's `supportedGenerationMethods`, `supportedInputModalities` and `supportedOutputModalities`. |
| model `capabilities` | (0.24) `tools`, `structured_output`, `vision`, `pdf`, `reasoning` (booleans); `reasoning_levels` (from `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, when `reasoning` is true); `deprecated_at`. |
| model `native` | (0.53) The model's entry as the upstream's own list gives it, `{"format": ..., "entry": {...}}` (below). |

Every field but `id` is optional and shown only where a client's list has a place for it. List the
models the account can use, from the upstream's own list when it has one or from a catalog the
extension carries, and leave out models the account's requests cannot reach through this extension.
Core renames, leaves out and prefixes them by the account's naming rules (`models`,
`excluded_models`, `model_alias`, `prefix`), and asks again when the account's settings change or it
signs in again.

**Routing by the list.** An account whose config names no `models` gets only requests for the models
its list names. An empty list, or an `error` when core has no earlier list for the account, leaves it
serving any model, so reply with an empty list when the upstream has no model list for the account (a
gateway whose list endpoint answers 404, say). An `error` after a good list keeps that list.

**Native entries.** `native.format` is one of:

- `anthropic.models` (0.53): `entry` is one item of the `data` of Anthropic's `GET /v1/models`, as it
  came, at most 16 KiB. Core answers an Anthropic client's model list from it.
- `codex.models` (0.66): `entry` is one item of the `models` of the Codex backend's
  `GET /models?client_version=...`, as it came, at most 256 KiB. Core answers the Codex CLI's catalog
  from it ([`codex.models`](#codexmodels)).

Core drops an entry in another format, one that is not a JSON object, and one over its limit.

### `check`

(0.4) Whether an account works, without generating. Core checks an account when it starts and when
the account is added, changed or signed in again, shows the result in its account list, and never
waits for a check before serving requests. Without `check`, the program's accounts show as not
checked.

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
- When the account cannot be checked without generating, answer `unsupported`.

### `quota`

(0.5) What an account's plan allows and how much of it is used. Core asks when a person asks, when
the last reading is old or a window has reset since, and to check an account routing keeps out.
Replies that carry [quota](#quota-from-replies) keep the reading fresh in between.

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

- **A limit that counts only some of the account's requests MUST say so**, with `models` or
  `feature`. Core reads a used-up limit (`used_percent` 100, or `remaining` 0) with a `resets_at` to
  come as covering the whole account otherwise, and may keep the account out until it resets.
- **A `paid` limit is never a plan limit.** Used up, it holds nothing back. It has room when it shows
  `used_percent` below 100, `remaining` above 0 or `unlimited`; one with none of these, such as one
  switched off, has none. While an account's plan limits for a model are used up and a paid limit has
  room, core leaves the account out, unless its `spend_paid_usage` is on.
- **Where to read it.** Use the provider's own usage endpoint, with the same client identity (user
  agent and the like) as the account's requests, and never a request that spends from the plan. An
  account with no plan or balance to report answers `unsupported` with scope `credential`.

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
  upstream's headers arrived, in Unix milliseconds. Core ignores the report when it already has a
  newer reading, and keeps a block that started after that time.
- The report may hold only some limits: core replaces each limit of the same `id` in its last reading
  and keeps the rest. A limit sent here MUST have the `id`, `label`, units and window the `quota`
  operation gives the same limit, and a window its `resets_at`, since core replaces the whole limit.
- Put in it only what the account's own plan shows; a pay-per-use key's per-minute limits are not a
  plan's quota. Core ignores `account_quota` on any other event.

In Go, `Stream.Quota` holds a report and sends it, with its time, on the reply's next
`response.start`, `finish` or `error`.

### Banked resets

(0.57) A banked reset is something an account holds that a person may spend to reset some of its
limits, such as a Codex rate-limit reset credit or a Claude reset grant. pluxy lists the resets with
the account's quota and spends one only when a person asks.

| Reset field | Meaning |
| --- | --- |
| `id` | Required, 1 to 256 bytes: the provider's name for the reset, sent back unchanged in `use_reset`. |
| `label` | Its name for people, such as `Full reset`. |
| `left` | How many uses it has left. Absent means 1. |
| `expires_at` | When it can no longer be used. |
| `usable` | True when it can be used now. |
| `reason` | When not usable: why, for people. |
| `clears` | The `id`s of the limits it resets. |

Core refuses a reading with a reset whose `id` is empty or over 256 bytes.

```json
{"type": "call", "id": "c-4", "op": "use_reset", "account": {...}, "reset": {"id": "<reset id>", "request_id": "<idempotency key>"}}
{"type": "reset.result", "reset_result": {"outcome": "used", "message": "limits reset: 2"}}
```

`request_id` is 8 to 64 bytes of `A-Za-z0-9-`. The extension MUST send it to the provider as its
idempotency key, so the same `request_id` never spends a second reset.

| `outcome` | Meaning |
| --- | --- |
| `used` | The reset was spent and limits were reset. |
| `already_used` | This `request_id` was already spent: the same as `used`. |
| `not_needed` | Nothing needs a reset now; nothing was spent. |
| `unavailable` | The reset cannot be used (none left, expired, not eligible, cooling down); nothing was spent. |

`message` is one optional line for people, at most 300 bytes. An `error` means the outcome is
unknown: the provider may or may not have spent the reset, and the client may send the same
`request_id` again. An extension that cannot use resets for the account answers `unsupported`.

### `endpoint`

(0.7) A client request to one of a provider's endpoints beyond generation. Core reads nothing of it
but the model, and the extension writes the reply's body. Which client routes these are, and which
of pluxy's own providers serve them, is in [client-api.md](client-api.md).

The call carries `account` and `request` as `generate` does. The request has no items. `model` is
the body's `model`, renamed for the account and without its thinking suffix (which is in
`options.thinking_suffix`); it is empty when the body names none. `native` holds the body and
headers, and `native.format` names the endpoint. Adding an endpoint format needs no new minor
version.

| `native.format` | Client route | Body | Reply |
| --- | --- | --- | --- |
| `openai.responses.compact` | `POST /v1/responses/compact` | A Responses request, never streamed. | One JSON object. |
| `openai.responses.input_tokens` | `POST /v1/responses/input_tokens` | A Responses token-count request. | `{"object":"response.input_tokens","input_tokens":N}` |
| `codex.models` | `GET /v1/models?client_version=<version>` | Built by core ([`codex.models`](#codexmodels)). | One JSON object in the Codex catalog shape. |
| `codex.alpha_search` | `POST /v1/alpha/search` | Codex's search request. `model` is optional. | One JSON object. |
| `openai.images.generations` | `POST /v1/images/generations` | An Images API request with a `prompt` and a model. | One JSON object, or server-sent events for `"stream": true`. |
| `openai.images.edits` | `POST /v1/images/edits` | As for generations. A `multipart/form-data` edit arrives in [JSON form](#uploads-in-json-form). | As for generations. |
| `openai.audio.speech` | `POST /v1/audio/speech` | A JSON speech request, passed unchanged. | Binary audio under the upstream's `Content-Type`, as base64 [body pieces](#the-reply); a `text/event-stream` reply is text and not base64. |
| `openai.audio.transcriptions`, `openai.audio.translations` | `POST /v1/audio/transcriptions`, `/v1/audio/translations` | A `multipart/form-data` body in [JSON form](#uploads-in-json-form). | The upstream's JSON, text or event-stream body under its `Content-Type`, not base64. |
| `openai.embeddings` | `POST /v1/embeddings` | An OpenAI Embeddings request. | One JSON object. |
| `gemini.embed_content`, `gemini.batch_embed_contents` | `POST /v1beta/models/{model}:embedContent`, `:batchEmbedContents` | (0.36) Gemini's request; the model comes from the path into `request.model`. | Gemini's reply. |
| `gemini.interactions` | `POST /v1beta/interactions` | Gemini's Interactions API request, naming a model or an agent. The client's `Api-Revision` is in `native.headers`. | One JSON object, or server-sent events with each event's name for `"stream": true`. |
| `gemini.rest` | Gemini's account-bound resources | Built by core ([below](#gemini-interactions-and-resources)). | Google's JSON body, its server-sent events with each event's name, or its bytes as base64 pieces. |
| `xai.videos.generations`, `xai.videos.edits`, `xai.videos.extensions` | `POST /v1/videos/generations`, `/edits`, `/extensions` | xAI's request, as the client sent it. The client's `X-Idempotency-Key` is in `native.headers`. | The upstream's JSON object. A generation's `request_id` ties later polls to the account. |
| `xai.videos.retrieve` | `GET /v1/videos/{request_id}` | Built by core: `{"request_id": "..."}`, with `request.model` empty. | The upstream's JSON status object. |
| `openai.rest` | OpenAI's account-bound resources | Built by core ([below](#openai-resources)). | The upstream's body under its `Content-Type`. |

#### An account that does not have it

Files, batches, videos and stored responses live on one account. Core remembers which, but asks each
account in turn for a resource it does not know. So an account that does not have the resource, or
whose host does not offer the call (404, or 405 on a call that names no id), answers a retryable,
credential-scoped `unsupported` error with the upstream's `status` and its body in `raw`. Core does
not hold that against the account, and when every account answers so, gives the client that status
and message. This rule holds for `openai.rest`, `gemini.rest` and the `xai.videos.*` formats.

An account that does not serve an endpoint at all, or not for its credential, answers the same error
without a `status`, before any upstream call.

#### Uploads in JSON form

A `multipart/form-data` body arrives as a JSON object: each field a member, repeated fields as lists.
[Request rules](#rules) and [request hooks](#hooks) see the same form.

- `openai.images.edits`: `n`, `output_compression` and `partial_images` are numbers and `stream` a
  boolean; `mask[file_id]` and `mask[image_url]` go inside `mask`, `markup[file_id]` and
  `markup[image_url]` inside `markup`. The image files (`image[]`, else `image`) are added to
  `images` as `{"image_url": "data:..."}`, the mask file as `mask.image_url` and the markup file as
  `markup.image_url`.
- `openai.audio.transcriptions` and `.translations`: the uploaded `file` is
  `{"filename": "...", "content_type": "...", "data": "<base64>"}`.

#### OpenAI resources

`openai.rest` carries OpenAI's files, uploads, batches, stored responses and videos, and a Responses
request with `"background": true`. The body core builds:

```json
{"method": "GET", "path": "files/file-abc/content", "query": "...", "body": null, "raw": {"content_type": "...", "data": "<base64>"}}
```

| Field | Meaning |
| --- | --- |
| `method` | The client's method. |
| `path` | The path after `/v1/`, with no leading slash and each id one escaped path segment. |
| `query` | The client's raw query string. |
| `body` | The client's JSON body, or `null`. |
| `raw` | A body that is not JSON (a multipart upload): its `Content-Type` and its bytes in base64. |

`request.model` is the JSON body's `model` or a multipart `model` field, and empty otherwise;
`request.stream` is true for `"stream": true` or `?stream=true`.

The reply is the upstream's body under its `Content-Type`, with its `status` and
`Content-Disposition` in [`response.raw`](#the-reply). A body that is neither JSON nor `text/*` goes
as base64 pieces. Pass server-sent events through without keep-alive comments.

A background response goes out as `path` `responses` with the client's body. An account whose upstream
does not speak Responses answers a retryable, credential-scoped `unsupported` error without a
`status`.

#### Gemini interactions and resources

Core sends `gemini.interactions` and `gemini.rest` calls, and Gemini requests that name a cache, file
or interaction, only to providers whose [`payload_channel`](#what-a-provider-declares) is `gemini`.
A `gemini.interactions` request that names an agent has an empty `request.model`.

`gemini.rest` carries Gemini's cached contents, files, batches, interactions, operations and file
uploads. The body core builds:

```json
{"method": "GET", "version": "v1beta", "path": "cachedContents/abc", "query": {...}, "body": null}
```

with the client's method, the API version, the path after it, the query without `key`, and the
client's JSON body or `null`.

- When the path or a `POST /cachedContents` body names a model, `request.model` holds it: put the
  account's name for the model in the path and in the body's `model` and `batch.model`.
- Send the call to `{base_url}/{version}/{path}` with the account's key (and, for
  `interactions/...`, the client's `Api-Revision` from `native.headers`).
- Google's 403 `PERMISSION_DENIED` on a named resource counts as
  [not having it](#an-account-that-does-not-have-it), as its 404 does. So does a 403 or 404 on a
  `generate` or `count_tokens` call whose error names the cache or file the request used, and a 404 on
  a `gemini.interactions` call with a `previous_interaction_id` whose error does not name the model.

An upload's call has `"path": "files"` and an `upload` member, `{"url": "...", "data": "..."}`:
`data` is the request's raw bytes in base64 (a multipart body, or a resumable upload's chunk), and
`url` is Google's upload URL a chunk goes to, empty for a multipart upload and for the request that
starts a resumable one, whose JSON metadata is the call's `body`. The client's `X-Goog-Upload-*` and
`Content-Type` headers are in `native.headers`. Send it to `{base_url}/upload/{version}/files`, or to
`url` when that is on the account's `base_url`, and answer one JSON object,
`{"status", "url", "size_received", "chunk_granularity", "body"}`: Google's `X-Goog-Upload-Status`,
`-URL`, `-Size-Received` and `-Chunk-Granularity` headers and its JSON body, or `null`.

#### Stored responses

A Responses request, compaction or input token count may name a `previous_response_id`, which only
the account that made the response can continue.

- An account that cannot continue stored responses at all answers a retryable, credential-scoped
  `unsupported` error with no `status`, `provider_code` `previous_response_not_found` and OpenAI's
  error body in `raw`, before any upstream call and under either `drop_policy`. Never drop the field
  and answer only the new turn.
- An upstream's 400 or 404 about the previous response (`code` `previous_response_not_found`, or
  `param` `previous_response_id`) becomes the same error with the upstream's `status`, so routing
  tries the next account.

In Go, `sdk.Extension.StoredResponses` says which accounts continue stored responses, and the SDK does
the rest.

#### `codex.models`

The Codex CLI's model catalog. Core sends the call to the first usable account of a provider that
lists `codex.models` in [`model_lists`](#what-a-provider-declares), with only the account's `id` and
this body:

```json
{"client_version": "0.150.0", "models": [
  {"name": "team/coding", "upstream": "gpt-6.1-sol", "display_name": "Coding", "non_codex": true, "entry": {"slug": "gpt-6.1-sol", "...": "..."}}
]}
```

`models` lists the provider's accounts' models by their public `name`. `non_codex` is true when
another provider's account can also serve that name. `entry` (0.66) is the model's
[native entry](#models) in the `codex.models` format, when a list has one.

Return one JSON object, `{"models": [...]}`, sorted by `priority`, without an upstream request:

- each model's `entry` (or the extension's own template for `upstream`; nothing when it has neither)
  with `slug` replaced by `name`, `display_name` by the body's when given, and `upgrade.model` by the
  public name of that upstream (`upgrade` null when the body names no such model);
- no reasoning level the client's version does not know (`max` and `ultra` below 0.144), and a
  `default_reasoning_level` that is still listed;
- for a model with `non_codex`, nothing only the Codex backend does: `prefer_websockets`,
  `use_responses_lite`, `supports_reasoning_effort_updates`, `supports_search_tool` and an existing
  `supports_image_detail_original` false, `service_tiers` empty, `tool_mode` `"direct"`, and
  `upgrade` and `availability_nux` null.

Core adds an entry of its own for every other chat model it serves.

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
| `content_type` | Required. The body's media type, which core sends as the reply's `Content-Type`. With `text/event-stream`, core sends each piece to the client as it arrives. |
| `status` | (0.58) The upstream's status. Core answers with 200, 201, 202 or 204 as given (dropping the body on a 204) and any other 2xx as 200, and refuses one outside 2xx. Absent or 0 means 200. |
| `headers` | (0.58) An object of lower-case response header names to values. Core passes only `content-disposition` to the client. |

A binary body goes as base64 pieces; core decodes them in order, and a piece need not end on a whole
base64 group. The body is otherwise text: send it as it should reach the client.

An `error` before `response.start` is routed as for `generate`: core tries another account when it is
retryable, and otherwise answers the client with it. An `error` after `response.start` ends the body
where it is; a `text/event-stream` body then gets a last `error` event.
### Sessions

(0.1) A session is a run of requests that needs the same upstream connection, on the same account,
for its whole life: one local connection, one account, one request (a *turn*) at a time. A Responses
WebSocket, for example, keeps the previous response in memory for that socket only (with
`store: false`, nothing else holds it), so the next request names it with `previous_response_id` and
sends only the new input.

```json
{"type": "call", "id": "c-21", "op": "session", "account": {...}, "session": {"format": "openai.responses"}}
```

`session.format` is the request format of its turns. The only kind is
[`openai.responses`](#openairesponses-sessions). The extension answers with one frame:

- `{"type": "session.ready"}`: the session is open. The extension may connect upstream now or at the
  first turn.
- An `error`, after which it closes the connection. Code `unsupported` with scope `credential` means
  this account takes no sessions: core then sends the same requests as separate `generate` calls and
  keeps the conversation itself. Any other error fails the request that needed the session.

#### Turns

```json
{"type": "session.turn", "account": {...}, "request": {...}}
```

| Field | Meaning |
| --- | --- |
| `account` | Always the account the session opened with. Its `credential` is the newest core holds: use it for any new upstream connection. A connection already open stays as it is. |
| `request` | A request, as for `generate`. For `openai.responses`, a turn that continues the session's previous response names it in `native.body.previous_response_id`, and its `items` hold only the new input; a turn that continues nothing carries the whole conversation. |
| `capture`, `payload`, `alive`, `raw_parts` | (0.13, 0.15, 0.23, 0.49) As for `generate`. |

Core reads a turn's reply as a `generate` call's: events under the same ordering rules, ending in one
`finish` or `error`. A turn's `error` ends that turn, not the session. Core sends the next turn only
after the last one's terminal event; one that arrives earlier breaks the protocol.

#### Interrupts

```json
{"type": "session.interrupt", "raw": {"type": "response.interrupt", "response_id": "resp_1", "mode": "discard_partial_items"}}
```

While a turn runs, core may send `session.interrupt` with the client's own control message in `raw`,
in the session's format. The extension passes it to the upstream and carries on with the turn:
whatever the upstream sends back arrives as the turn's events. Nothing answers the frame itself. An
extension whose upstream cannot be interrupted ignores it, and so does one that gets an interrupt
after the turn's terminal event.

The Go SDK passes interrupts to the session's `Interrupt`, once each and in order, while the turn's
`Turn` runs. An `Interrupt` call still running 10 seconds after its `Turn` returned ends the session.

#### Ending a session

- Core ends a session by closing the connection: when the client disconnects, when the extension is
  replaced, and at shutdown. A running turn is then cancelled, and the extension closes its upstream
  connection.
- The extension may end a session by closing the connection between turns. A later turn that
  continues it then fails, and one that continues nothing opens a new session.
- When the upstream connection is lost, keep the session. A turn running at the time ends with an
  error; a later turn that continues a response held on the lost connection fails before any other
  event; a turn that continues nothing connects upstream again.

The extension checks its upstream connection itself (a read deadline between upstream messages, say).
The local connection needs no time limit.

#### `openai.responses` sessions

The upstream is a Responses WebSocket (`/v1/responses`, as in
[OpenAI's WebSocket mode](https://developers.openai.com/api/docs/guides/websocket-mode)). Each turn
is a Responses request: `native.format` is `openai.responses` and `native.body` is the client's
`response.create` message. The extension sends it upstream as one `response.create` text message,
after applying the turn's [payload rules](#payload-rules).

- `previous_response_id` and `generate` pass through as the client sent them. A warmup
  (`generate: false`) is answered like any turn.
- Every upstream message is one event with the message in `raw`; messages the model has no event for
  travel as `native` events.
- An upstream `error` message or `response.failed` ends the turn with an `error` carrying the message
  in `error.raw`; codes and scopes are chosen as for the same failure over HTTP.

| Failure | Error |
| --- | --- |
| The connection is lost during a turn | `unavailable`, status 502, `provider_code` `upstream_websocket_lost`, not retryable (the upstream may have run the turn) |
| The upstream refuses the WebSocket (such as 400, 404, 405, 426 or 501 to the upgrade) | Before any other event: `unsupported`, scope `credential`, `provider_code` `upstream_websocket_refused`. Core then answers this and later turns as for an account that takes no sessions |
| The turn continues a response the session no longer holds | Before any other event: `invalid_request`, status 409, scope `request`, `provider_code` `previous_response_not_found`. The client must send the whole conversation again |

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
| `access` | (0.67) `subscription` (a plan paid by the month) or `key` (a key whose use is paid per request). People see it when choosing a method. It does not set the account's routing, which follows the credential's `kind`, so a method that says `subscription` SHOULD return an `oauth` credential. |
| `about` | (0.71) One or two sentences for people on what the method is for and how it differs from the provider's other methods, at most 300 bytes. |
| `more` | (0.71) True marks a method most people never need, such as one that copies a sign-in made elsewhere. The panel lists it under the other ways to add an account. |
| `file` | (0.47) The method also takes a credential file, which core reads with [`login_file`](#login_file) before it logs in. `import` names the management route that takes the file (`vertex` is `POST /vertex/import`), `input` is the method's input that gets the file's content, and `options` are values the route takes beside the file. |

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

A grant that breaks these bounds fails the login with `extension_protocol`.

- **Settings.** For a new account, core merges the grant's settings with the caller's: the caller's
  properties win, and nested objects are replaced whole. On a login to an existing account, core adds
  only the settings the account does not have.
- **Identity.** On a new login to an existing account, every field of the stored identity must be in
  the new grant's identity with the same value, letter case aside; otherwise core refuses the login
  and keeps the old credential. Report the fields that tell two accounts apart: for a provider whose
  users can belong to several workspaces, both the user and the workspace. Without an identity, core
  compares the provider's `label` instead.

A refusal (the user denied access, the code expired, the key was refused) is an `error` with code
`auth`. Closing the connection cancels the login: stop polling and release any callback listener.
Core ends a login after 15 minutes.

**`login.end`** (0.72). Core keeps the connection open after `login.done` until it has decided on the
grant, then sends one last frame and closes it:

```json
{"type": "login.end", "login_end": {"state": "failed", "code": "same_account", "message": "this sign-in is for account ..."}}
```

`state` is `done`, `failed` or `cancelled`. A failed login has a `code` and `message`, such as
`same_account` (the sign-in is for an account core already has) or `different_account`. An extension
that serves a page to the person's browser can wait for it, at most 10 seconds, to tell the person
how the sign-in ended. An extension may ignore it and close the connection after `login.done`.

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

`refresh_reason` (0.56) says why core renews, for a provider whose token endpoint takes the reason.
Treat a value you do not know as absent.

| Reason | Meaning |
| --- | --- |
| `scheduled` | Its `refresh_at` has come. |
| `expiry` | Its `expires_at` is within 5 minutes or past. |
| `rejected` | The upstream refused it. |
| `manual` | A person asked for a renewal. |

| Failure | Report | What core does |
| --- | --- | --- |
| The provider refused the grant itself (OAuth `invalid_grant`): only a new login helps. | `auth`, scope `credential`, not retryable. | Marks the account as needing a new login and stops renewing it. |
| The request never reached the token endpoint (connection refused, host not found, TLS handshake failed). | `unavailable`, scope `endpoint`, retryable. | Tries again later. |
| The token endpoint answered 5xx, or the request was sent and then failed (reset, timed out, unreadable reply). | `unavailable` (or `upstream`), scope `endpoint`, not retryable, with `retry_after_ms` when known. | Keeps using the access token, and holds off renewing: the provider may have spent the refresh token. |
| The token endpoint rate limited the call (429). | `rate_limit`, retryable, with `retry_after_ms` when known. | Tries again later. |

Core sends at most one refresh per credential at a time, never cancels one because a client stopped
waiting, and decides alone when to renew: an extension never refreshes on its own.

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
that token and its `expires_at`. A minted lease SHOULD have more than 20 minutes to live, because core
asks for the next one 15 minutes before it expires. Never start a sign-in or spend a refresh token to
make a lease.

| Failure | Report |
| --- | --- |
| The credential cannot be leased (a sign-in with no access token, a kind the extension does not lease). | `unsupported`, scope `credential`. The account stays on the core that holds it. |
| Minting a token failed. | As for `refresh`. |

Core refuses a lease that breaks these rules. In Go, `sdk.CallOnly` builds one from the stored
credential and the `data` a type of the extension's own lists, and `sdk.LeaseKey` leases an API key
with the address `sdk.BindKeyAddress` recorded on it, so a key checked at a gateway is sent only
there.

### Errors in login and refresh calls

For a `login` or `refresh`, `retryable` is true only when the provider certainly did not run the
request:

- it never reached the provider: the connection was refused, the host name was not found, the TLS
  handshake failed, or anything else went wrong before the first byte was written;
- or, for a `refresh`, the provider refused it with a 429.

A request that was written may have run, so a 5xx, a connection reset or timed out after that, and an
unreadable reply are not retryable. For a `login`, a 429 is not retryable either: the person starts
the sign-in again. `sdk.TrackSend` tells you whether any of a request was written, and
`sdk.APIKeyLogin` follows these rules.

A login that polls for the user (the device grant) polls again after a poll that failed before it was
sent, after a 429 or a 5xx (waiting the interval, or `Retry-After` when that is longer, at most 5
minutes), and after `authorization_pending` and `slow_down`. It stops when the user approves, the
code's lifetime is over, the call is cancelled, the provider answers anything else that is not a
success, or a poll was sent and no answer came back (`unavailable`, not retryable). `sdk.PollDevice`
does this.

## Call options

### Payload rules

(0.14; 0.15 for session turns) Core's config may hold [payload rules](config.md#top-level-keys):
fields to set, fill in or remove in the JSON body an extension sends upstream. Core sends the ones
that apply to a call or turn in `payload`:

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
`true` or `false`. Core refuses every other path when it loads the config, so an extension may skip
any it cannot apply.

An extension applies them:

- to the body of each upstream HTTP request the call makes whose `Content-Type` is
  `application/json` or a `+json` type and that has no `Content-Encoding`, after everything else the
  extension does to the body, and once. Other bodies, and a body that is not a JSON object or array,
  stay as they are;
- for a session turn, to the message sent upstream for the turn, once. A message that is no turn, such
  as the client's interrupt, gets none;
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

In Go, `sdk.Upstream` applies them to each request made with the handler's context, with the engine
in `sdk/payload`; `sdk.WithPayloadRoot` names the object that holds the request. A session handler
passes the final message it sends for a turn to `sdk.ApplyPayload`, once, unless it goes out as an
HTTP request through `sdk.Upstream`.

### Upstream capture

(0.13) When a call or turn has `capture`, core is writing the request to a request log
(`logs.request_log`), and the extension reports what it sent upstream and what came back: each
upstream HTTP request and WebSocket handshake the call makes, in one `diagnostic` frame before the
terminal event. A call without `capture` records nothing. In Go, `sdk.Upstream` does all of this; a
request made with `sdk.Uncaptured(ctx)` is sent the same way but not recorded.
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
| request `method`, `url` | The HTTP method and the whole URL, without its user name and password and with the values of secret query parameters replaced by `[redacted]`. |
| `headers` | An object of name to a list of values, as sent or received, at most 16 KiB (below). |
| `headers_left_out` | How many header lines did not fit in `headers`. |
| response `status` | The HTTP status. |
| `body` | The body as text (bytes that are not UTF-8 arrive as U+FFFD): all of it, or, when it is longer than 128 KiB, its first 32 KiB. |
| `body_end` | When the body is longer than 128 KiB: its last 96 KiB. |
| `body_size` | The body's full length in bytes; for a response, how much the extension had read when it sent the frame. |
| `body_stopped` | (0.17) True when the body was not read to its end: the extension stopped reading, a read failed, or the frame was sent first. |

The extension:

- removes secrets first: the value of every header and query parameter whose name is about
  authentication (the rule under [Headers](#headers)) becomes `[redacted]`, keeping a scheme such as
  `Bearer [redacted]`;
- keeps at most 16 KiB of header lines per request and per response, each line counting its name, its
  value and 3 bytes, taking names in sorted order;
- records a request body as it is sent and a response body as it reads it, keeping only its start
  and end: it never holds a whole stream or delays a request or a reply to record it;
- leaves out credential traffic the call makes for itself whose secrets core does not know, such as
  trading a key for an access token;
- records a WebSocket handshake as an exchange with no body. Messages on the socket are not
  captured, and a turn on a socket an earlier turn opened makes no exchange.

A `diagnostic` is not an event and takes no part in the ordering rules. Send at most one per call or
turn. Core removes the account's secrets from it before it writes the log.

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

Core ends a call or turn with `extension_timeout`:

- (0.38) when it has received nothing for the call's `header_ms` plus 5 seconds (no limit when
  `header_ms` is 0);
- after the first event or frame, when it receives nothing for the longest limit the call waits on
  (header and idle, and total for one that is not streamed) plus 60 seconds. A limit that is off
  counts as one hour here.

Before the reply has started, core can then move the request to another account. The Go SDK sends
alive frames for every request made through `sdk.Upstream`; an extension that makes upstream requests
another way sends them itself.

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

| Scope | Meaning | Default for |
| --- | --- | --- |
| `request` | This request alone: it is bad, or the upstream's reply to it failed (a 2xx stream that ended before the reply finished). Nothing is held against the account, model or endpoint. | |
| `credential` | This account. | `auth`, `permission`, `account_closed` |
| `model` | This model on this account. A rate limit or quota is `model` unless the provider says it covers the whole account, such as a subscription's used-up usage window; core holds back only the model for a plain 429. | `rate_limit`, `quota`, `not_found` |
| `endpoint` | The upstream endpoint. | `upstream`, `unavailable`, `extension_timeout` |

Codes an extension sends:

| Code | Use for |
| --- | --- |
| `invalid_request` | The upstream rejected the request itself. |
| `auth` | The credential was refused. |
| `permission` | The credential is valid but not allowed this request. |
| `account_closed` | (0.20) The provider closed, suspended or deactivated the account, or refused it for a breach of terms. It counts toward taking the account out whatever its `scope`. |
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

In Go, `sdk.RetryAfter` turns a `Retry-After` header into `retry_after_ms`, and
`sdk.RateLimitRetryAfter` falls back to the reset headers OpenAI and Anthropic document.
`sdk.Retryable` reports whether an error is retry-safe.

## Secrets

Core replaces every secret it knows of with `[redacted]` in what a program sends back and in its
output, so a provider's echo of a key never reaches a client or a log. Generated text is the reply
itself and passes as it is. A program still MUST NOT write secrets into its replies or its output.

These count as secret:

- every string in the credential, except `kind` and the `data` members the provider declares
  [public](#what-a-provider-declares);
- in the account's settings, every value below a key named like a secret (`api_key`, `password`,
  `*_token` and the like, however the name joins its words), and a URL's user name, password and
  secret parameters;
- the proxy's user name and password, and the values of [headers](#headers) about authentication;
- the package's secret settings ([The attach connection](#the-attach-connection));
- what a person enters in a login: whole when the input is marked `secret`, and otherwise unless it
  is a plain URL or a number of at most five digits.

What this means for an extension:

- Keep values that are not secret, especially short ones, out of a credential, or declare them
  public. A credential's strings are removed whatever their length, so a short one can take ordinary
  text with it.
- Core also removes each part of a secret made of parts, such as the token in `Bearer <token>`, the
  password in Basic authorization or each value of a cookie, and every secret in its JSON, URL and
  base64 forms.
- An error may quote a piece of a key. From an error's `message` and `raw`, core removes every run of
  token characters that shares 4 or more characters in a row with one of the account's secrets (8 for
  a long token), and anything shaped like a key, a token or a password. Declare the public prefixes
  of your upstream's keys (`key_prefixes`), so an error that names only the prefix stays readable.
- An error's `raw` over 64 KiB is dropped.
- A secret cut between two pieces of an [endpoint](#endpoint) body or a command's output is found
  too: core holds back the end of a piece that could be the start of a secret.

In Go, `sdk.Redact` registers a secret a handler derives during a call, so the SDK removes it as
well. `sdk.UpstreamText` applies the error rules to upstream text you put in a message yourself, and
`sdk.LoginText` does the same for a login.

How core does this is in [security.md](../internals/security.md#redaction).

## Themes

`contributes.themes` lists file patterns inside the package folder, such as `themes/*.json`, in Go's
`path.Match` syntax on paths relative to the folder, with `/` between folders (`*` does not cross a
`/`). Every pattern MUST match at least one file.

- Each matched file is one theme, named after the file without `.json`: 1 to 64 characters from
  `a-z`, `0-9` and `-`. Two files MUST NOT have the same name. A package holds at most 32 themes.
- Each file is one valid UTF-8 JSON object of at most 256 KiB. The theme format is the UI's
  (`ui/kit/theme/contract.ts`).
- A theme's ID is `<publisher>/<name>/<theme>`. People can select it while the package is enabled.

## Rules

(0.40) A package can bring rules: edits core makes itself on each request, reply and upstream
attempt, with no program. A rule is an object with an `id` (1 to 64 characters from `a-z`, `0-9`,
`_` and `-`, unique in the package) and a `phase`:

```json
{"id": "sk-keys", "phase": "request", "match": "\\bsk-[A-Za-z0-9_-]{20,250}", "replace": "[key removed]", "on_error": "refuse"}
```

| Phase | Fields | What core does |
| --- | --- | --- |
| `request` | `match`; then `replace` or `refuse`; `on_error` | Runs on the client's request body after the client key check and before core parses it, wherever a body enters core: generation, token counting, provider endpoints and each turn of a Responses WebSocket. Core parses the edited body, so an extension and the request log get only the edit. With `replace`, each match is replaced by its text (the edited body may be at most 24 MiB). With `refuse`, a request with a match is refused with status 400, code `invalid_request` and the `refuse` text. An upload (`multipart/form-data`) is matched in its [JSON form](#uploads-in-json-form); no rule matches inside its files. |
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
status 503 otherwise. Then one request is checked as a trial, which ends the pause if it finishes in
time.

A reply's rules share the same budget over the whole reply: past it, `pass` sends the rest of the
reply unedited, and `refuse` ends the reply with an `unavailable` error. A `reply` rule holds back
the text a match could still be in progress in, and sends it with the next text or at the end.

A refusal names the package in the reply header `X-Pluxy-Refused-By`. `pluxy status` shows each
rule's runs, matches, refusals, budget overruns and time.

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
within its budget, when the connection breaks, when its program is not running, and when it answers
with something its phase and mode do not allow. A failed transform or gate follows its `on_error`:
with `refuse`, the client gets status 503, code `unavailable` and a message naming the package and
hook, and for an `attempt` hook the account is skipped. When a hook fails 5 times within a minute
(not counting calls that found no free connection), core stops calling it for 30 seconds and applies
its `on_error` instead; then one call is made as a trial. Observe hooks and reply calls wait for no
one: core runs at most 256 at once for the package and drops the rest.

A refusal names the package in the reply header `X-Pluxy-Refused-By`; on a Responses WebSocket, in
the `error` event's `headers`. `pluxy status` shows each hook's counts and its p50 and p99 time.

**Program.** The program's `describe` MUST list `hook` and report a `protocol_minor` of 41 or more,
or 46 or more when a hook lists the field `native`, or lists `formats` and is not a request
transform. Core refuses to load the package otherwise.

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

Core keeps up to 32 hook connections open to a program. A call waits up to its budget for a free
connection, and once sent has its full budget for the answer. The program may close a connection to
say a call failed, and SHOULD log why on stderr. A call core could not send because the program had
closed that connection is sent once more on another.

In Go, set `sdk.Extension.Hooks` to a handler for each hook id. The SDK lists `hook` and ends a
handler's context when the call's budget has passed, the connection closes or the program shuts
down. A handler answers with `sdk.Continue()`, `sdk.Replace(body)`,
`sdk.Refuse(status, code, message)` or `sdk.SetHeaders(headers)`; an error, a panic or a nil result
counts as the hook failing.

## Routing strategies and virtual models

(0.43) A package's program can make routing decisions. Core still keeps conversations on their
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
`soonest-reset`. A person selects it as `routing.strategy` `<package>/<id>`
([config.md](config.md#routing)). Core asks it only when it has a choice: among the free accounts of
the highest priority, when there are at least two, for a request whose conversation is not already
kept on an account. It answers an order of those accounts, and core takes the first. When the
strategy fails, core routes that request with `soonest-reset`.

A **virtual model** is a model name, such as `auto`, that clients see in every model list and ask for
like any other, but that no account serves. For each request, core asks the router which real models
to try, in order, and runs them as that request's [fallback chain](config.md#chains). A target MUST be
a model an account serves: not a chain and not another virtual model. When a chain or an account's
model already has the name, the virtual one is left out of the lists. When two packages declare the
same name, the one whose package ID sorts first has it.

**Failure.** A failed call (an error answer, a broken connection, no answer within its budget, or an
answer core cannot use, such as an order naming none of the accounts it was given) falls back as
above; 5 within a minute pause the router for 30 seconds, after which one call is made as a trial. No
free connection within the budget counts as a fallback but never pauses the router.

**Program.** The program's `describe` MUST list `hook` and `route` and report a `protocol_minor` of 43
or more. `pluxy status` shows each router's calls, decisions, fallbacks, timing and last failure.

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
[session affinity](../user/routing.md#conversations-stay-on-one-account). Core keeps a session's `state`, `previous` and
`failed` for an hour after its last request, and at most 10 000 sessions. A token count is routed too,
but does not change what core keeps.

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
whose answer is longer.

In Go, set `sdk.Extension.Strategies` and `sdk.Extension.VirtualModels` to a handler for each id. The
SDK lists `hook` and `route`, and ends a handler's context when the call's budget has passed. A
strategy answers `&sdk.StrategyResult{Order, Valid}`, a virtual model
`&sdk.VirtualModelResult{Targets, State}`; an error, a panic or a nil result is answered as `error`,
and the connection stays open.

### Previews

(0.55) Core may send a route call with `"preview": true` to show what the router would answer now,
without a request (`pluxy route`). A preview carries an empty `request` and no `prompt`; the rest is
as for the next request. The program answers as it would for a request, and MUST NOT change any state
it keeps because of it. Core keeps nothing of the answer. In Go, a preview reaches the same handler
with `Preview` set on the call.

## The attach connection

(0.39) A program whose `describe` lists `attach` gets its package's settings: the values of the
schema in the manifest's `config`, which people change in the panel or with `pluxy ext settings`.
Right after `describe`, before any other call, core opens one more connection and sends:

```json
{"type": "call", "id": "c-2", "op": "attach", "generation": 3, "settings": {"greeting": "hello", "token": "sk-..."}}
```

| Field | Meaning |
| --- | --- |
| `settings` | Every setting, as one object by the names of the schema's properties: the stored value, or the property's `default` when none is stored; properties with neither are left out. `{}` when the manifest has no `config`. |
| `generation` | The config revision core started the program for, for logs. |

**Secret settings.** Values the schema marks `writeOnly` are included, and are secret: a program MUST
NOT write them to its output or its replies. A text property whose name says it is a secret
(`api_key`, `client_secret`, `password`, `access_token`, ...) and that has no `enum` counts as
`writeOnly` whether or not the manifest says so. A `writeOnly` value is at least 8 bytes, so core can
always remove it from the program's output.

The program answers with `{"type": "attach.ready"}`, or with an `error` when it cannot work with
these settings. Core then does not use the program: a new package or config revision is refused and
the version that runs keeps serving, and a restart that fails this way counts as a crash.

The connection stays open while the program runs. Every frame on it has a `type`, and every frame
core sends has an `id`, so calls can go both ways and each reply can be matched to its call. A program
skips a frame whose `type` it does not know, and so does core.

| Frame | Direction | Meaning |
| --- | --- | --- |
| `configure` | core to program | The settings changed (below). No reply. |
| `event` | core to program | (0.42) An [event](#listening-to-events). No reply. |
| `host` | program to core | (0.42) A [host call](#host-calls); core answers `host.result`. |
| `ui.data` | core to program | (0.44) A [piece's data](#uidata); the program answers `ui.data.result`. |

```json
{"type": "configure", "id": "c-9", "settings": {"greeting": "bonjour", "token": "sk-..."}}
```

`configure` holds all of the settings, as in `attach`. Core may leave out one that a newer one
replaced, so the last frame the program has read always holds the current settings.

**Closing.** Core closes the connection when it stops the program, and when a new version takes the
program's place (the old program finishes its running calls but gets no more settings). When the
program closes the connection, sends a frame core cannot read, or does not take a frame within 1
minute, core counts it as a crash and restarts the program.

In Go, set `sdk.Extension.Configure`: the SDK then lists `attach` and calls `Configure` with the
settings of the `attach` call and then of each `configure` frame, one at a time and newest only. An
error from the first call is sent as the `error`; an error from a later call closes the connection, so
core restarts the program. The SDK also lists `attach` when `Events`, `Attached` or `Pieces` is set.

## Events and host calls

(0.42) The attach connection carries the events core publishes to the programs that listen to them,
and the calls programs make into core.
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
([management-api.md](management-api.md#events)), without what can hold an e-mail address, a name a
person chose, or a provider's error text: `name`, `account_name` and `device_name`, the `error` of
`request.finished` and the `reason` of `account.changed`.

Core refuses a package that lists a type it does not know, a type twice, or a type whose permission
is not in `permissions`, and one whose program does not list `attach`.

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
  of the program. Results may come in any order.
- A program may have 16 calls waiting; core answers a 17th at once with `rate_limit`. Keep reading the
  connection: core stops reading calls while its results pile up unread.
- Each call has a time limit (one minute; five minutes for `generate`), after which core answers
  `unavailable`.
- Core refuses `notify` params over 16 KiB, and `events.emit` params over 16 KiB more than the data's
  limit, with `too_large`.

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
- **Account reasons.** An account's `reason` in `accounts.list` is a code for what a person should do,
  the `action` of its [health](management-api.md#health), never a provider's message.
- **`generate`** goes through core's routing like a client request: to the model's accounts, or only
  the named one, with retries and cooldowns as usual. It is not streamed to the program, and a failure
  comes back as the request's own error (such as `quota`). Its usage record names the package. Of the
  [hooks](#hooks), only `attempt` hooks of other packages that list no `formats` run for it.
- **`generate` with a native body** (0.46): `request.items` may be empty when `request.native` holds a
  client body in `openai.chat`, `openai.responses`, `anthropic.messages` or
  `gemini.generate_content`. Core parses it as it parses a client's request in that format, and a
  provider that speaks the format sends it upstream unchanged. A `request.model` given with the body
  wins over the body's; for `gemini.generate_content`, whose body holds neither, `model` is required
  and `stream` comes from the request. Core keeps only the `native.headers` it would take from a
  client ([Native passthrough](#native-passthrough)). A body that does not parse fails with
  `invalid_request`.
- **`quota.refresh`** starts the account's provider when it is not running and waits at most 30
  seconds for the reading, which core then uses for routing and publishes as `quota.updated`.
- **`routing.reset`** lifts an account's cooldowns, as `pluxy account clear` does. It does not turn on
  an account a person turned off, nor one its provider closed.
- **`events.emit`** publishes `ext.<package>.<event>` to listeners that list it and on the management
  event stream.

Core removes the secrets it holds for the program from a notification's text and an emitted event's
data before it publishes them.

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
`accounts.models` with the provider's. The rate limits, per package and method:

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

Core refuses a package whose pieces do not fit this table.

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

- Core asks only for a piece the manifest declares with source `program`. Answer `not_found` for a
  piece you do not have.
- Answers may come in any order. Core waits at most 10 seconds for each, the program's start
  included, and keeps at most 16 `ui.data` calls waiting for one program.
- A `result` is an object of exactly `shape` and `data`. Core checks it against the declared shape and
  its limits, and does not show data that fails.

Core keeps an answer for the piece's `refresh_seconds`. A page of the package reads its own pieces'
data through the page channel with `data.get` (`{"piece": "<id>"}`).

In Go, `sdk.Extension.Pieces` maps each piece's `id` to a handler that returns a `protocol.Stat`,
`Meters`, `List`, `Chart` or `Annotations`; `protocol.CheckPiece` checks data against a shape.
[`examples/pieces`](../../examples/pieces) is a program with one `home.card` piece.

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
run lasts, and stops it when idle. A program that runs commands lists `command` in `operations`, and
the names of its commands in `describe`'s `commands`; core refuses to load a package whose manifest
declares a command its program does not list.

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

`text` is UTF-8, at most 64 KiB a frame (the SDK splits a longer write). After the last frame the
program closes the connection. Core passes each frame on as it arrives, without the secrets it gave
the program. A connection that ends with neither `command.exit` nor `error` is a failed run
(`extension_crashed`), never an exit 0.

Core closes the connection when the person cancels (Ctrl-C, Stop) and when the run passes its
`timeout_seconds`. The program then stops the command's work and closes its end.

In Go, set `sdk.Extension.Commands` to a `sdk.CommandHandler` for each name:

```go
Commands: map[string]sdk.CommandHandler{"example-count": func(ctx context.Context, cmd *sdk.Command) error {
	fmt.Fprintln(cmd.Stdout, "hello")
	return nil
}}
```

`cmd.Args` and `cmd.TTY` are the call's; `cmd.Stdout` and `cmd.Stderr` are safe to use from several
goroutines; `ctx` ends when core closes the connection. A nil error exits 0; `sdk.Exit(code)` exits
with that code and writes nothing; any other error, or a panic, is written to standard error as
`<name>: <error>` and exits 1. [`examples/count`](../../examples/count) is a complete package.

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

Fields marked "v1" are not in index version 0, which core also reads.

| Field | Meaning |
| --- | --- |
| `registry_version` | `1`, or `0`. |
| `key_id` | v1. The ID of the key that signed the index, 16 upper-case hex digits; present exactly when `index.json.sig` is beside the index ([Signed indexes](#signed-indexes)). |
| `revoked` | v1. Releases nobody should run, each `{"id", "versions", "reason"}`: `versions` lists versions, or `"*"` for all; `reason` is one line of at most 300 characters ([Revocation](#revocation)). |
| `packages` | Packages by ID (the manifest's `id`). |

| Package field | Meaning |
| --- | --- |
| `title`, `summary`, `kind` | (0.21) What the package is, as its manifest says. A title or summary that is not one line within its length makes the index invalid. |
| `kinds` | (0.37) Every kind the package adds, such as `["provider", "theme"]`; `kind` is then the first. Each is 1 to 32 characters from `a-z`, `0-9`, `-` and `_`, starting with a letter. |
| `tier` | (0.21) How far the registry vouches for the package: `verified`, reviewed by the registry's maintainers; `unverified` or absent, listed only. Core counts `verified` only in an index signed by a key it trusts ([Trust tiers](#trust-tiers)). |
| `suggest` | v1. Where the package is offered unasked, as lower-case words; `setup` offers it when a new install is set up. |
| `slots` | (0.44) The [slots](#slots) whose pages suggest the package while it is not installed, such as `home.card`. |
| `permissions` | v1. What the manifest asks for (its `permissions` and `ui.permissions`), shown before anything is downloaded. Core refuses an install whose manifest asks for one this list does not have. |
| `reads_prompt` | v1. `true` when the package declares a virtual model that `needs` the prompt. Core refuses an install whose manifest reads the prompt when this is not `true`. |
| `categories` | v1. Tags, as lower-case words. `cloaking` and `filter-rewrite` are reserved: a package with either is never verified. |
| `releases` | Releases offered, newest first; a `version` appears once per package. Core offers as an update the first release that runs here and is listed before the installed version, and nothing when the index no longer lists the installed version. |

| Release field | Meaning |
| --- | --- |
| `version` | The release's version, as its manifest says. |
| `protocol` | Protocol versions the release's program speaks. Absent for a package with no program. |
| `requires` | v1. `{"core": "<version>"}`, as its manifest's `requires.core`. Core skips a release that needs a newer core. |
| `artifacts` | Archives by platform (`GOOS/GOARCH`), or under `any` for an archive that holds no program and installs everywhere. Core takes its own platform's archive first, then `any`. |
| `url` | Where the archive is: relative to the index (a path inside the index's folder for a local index, a URL reference for an HTTPS one) or an absolute `https://` URL. Never plain `http://`. |
| `sha256` | The archive's SHA-256 digest, in lower-case hex. |
| `size` | The archive's exact size in bytes. |

Core installs a release only when its archive has exactly `size` bytes and the listed digest, and the
manifest inside has the release's ID and version, a manifest version core reads, and, for a package
with a program, a protocol version core speaks and a program for core's platform. A release with no
`protocol` installs only when the manifest inside runs no program, or for a `client` package. An
`any` archive never holds a program.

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

An index without `key_id` is unsigned, and core does not look for a signature. One with `key_id` but
without the signature beside it, or with a signature by another key, cannot be read. An index whose
signature is by a key core trusts but does not match its bytes is refused. An index signed by a key
core does not trust reads as unsigned.

**No going back.** From an index signed by a key it trusts, core records the signing time (the
`timestamp:` field of the trusted comment, which MUST be there). It then refuses a copy of that
registry's index that was signed earlier, is unsigned, or is signed by another key, since any of these
can hide releases revoked since. Removing the key (`pluxy ext keys remove`) forgets the recorded
times, which is how a registry moves to another key. The signature does not name the registry, so a
key that signs several indexes (a stable and a beta list, say) cannot stop one being served in place
of the other: give each registry its own key.

### Trust tiers

Core gives every package a tier when it reads its registry, and keeps it on the installed record:

| Tier | When |
| --- | --- |
| `verified` | The index is signed by a key core trusts and the entry says `"tier": "verified"`, with no reserved category. Core trusts pluxy's own key, which no release has yet, and the keys in `packages.trusted_keys`. |
| `bundled` | Shown as "Comes with pluxy": the package is from the registry that came with this pluxy build, unchanged since (the build holds the index's SHA-256). |
| `unverified` | Everything else, and every package from a git repository, a folder or a package file. |

Core installs an `unverified` package only after a person has seen what it is and agreed
([extensions.md](../user/extensions.md#trust)). Whatever its tier, core refuses to start a package
whose files changed since it was installed.

### Revocation

Whenever core reads an index, it disables each installed package whose ID and version the index's
`revoked` lists, and records the reason. A revocation in an index signed by a key core trusts applies
to every installed copy of that ID and version; one in any other index applies only to copies
installed from that registry. A revoked package cannot be enabled until a release that is not revoked
is installed.

## Versioning

The version in the handshake (`0`) is the major version: core and the program MUST share it. Changes
that keep every program working (new optional fields; new operations, frames and event types) raise
the minor version instead. A program reports the minor version it implements in `describe`'s
`protocol_minor`, and lists the operations it serves. Report the version you built against:
`protocol.Minor` in Go.

Core uses what a minor version adds only with a program that reports it. For a program that reports
less:

- core ignores a newer field or value the program sends, and does not send the ones it cannot read;
- part of a request the program cannot read (such as a tool result's images, or `service_tier`) goes
  back where the client wrote it in `origin.raw`, or is left out and reported as a dropped loss. Under
  `drop_policy` `reject`, core refuses the request instead;
- a call that needs a proxy, account headers or payload rules the program does not know fails in core
  with `unsupported`, scope `credential`, so the request never leaves without them.

Payloads that follow the management API, such as the usage record of `request.finished` and
`usage.query`, gain optional fields without a new minor version.
