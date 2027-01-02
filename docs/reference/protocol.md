# Extension protocol

Version 0.77. This page is the contract between pluxy core and the programs that packages bring:
every frame core sends, and what a program must answer. pluxy has no release yet, so the page
describes the current version only ([Versioning](#versioning)).

[Write an extension](../develop/extensions.md) is the guide to start from, and
[packages.md](packages.md) has what a package declares in its manifest. The
[Go SDK](../../sdk/README.md) implements the extension side; where a rule is easy to get wrong, the
page names the SDK function that follows it, such as `sdk.Upstream`. The conformance kit
(`sdk/conformance`) checks any program against this page.

## Overview

```
client ──HTTP──▶ core ──one local socket connection per call──▶ extension ──▶ upstream
                      ◀── stream of typed frames, ending in finish or error ──
```

- Core starts the program. The program says which protocol version it speaks and where it listens,
  and core connects to it.
- Each call is a new connection. Core writes one call frame; the program answers with frames and
  closes the connection. Closing it from core's side cancels the call.
- A call ends in exactly one terminal frame. A connection that ends without one is an error.
- Three kinds of connection stay open longer: a [session](#sessions) carries one request after
  another, the [attach connection](#the-attach-connection) carries settings, events and host calls
  while the program runs, and [hook connections](#hook-connections) carry hook and route calls.

A *package* is a folder with a manifest and the files it names, and its *program*, or *extension*,
is the executable it runs, if any. A *provider* is a program that serves model requests by calling
an *upstream*, such as a model vendor's API. An *account* is one credential and its settings, owned
by one provider. A *client* is the coding tool or other program that sends requests to core.

MUST, MUST NOT, SHOULD and MAY are used as in [RFC 2119](https://www.rfc-editor.org/rfc/rfc2119).
JSON fields are optional unless marked required, an absent boolean is false, and readers MUST ignore
fields they do not know. Times are Unix seconds and durations milliseconds (in fields that end in
`_ms`) unless the text says otherwise.

## Transport

### Framing

Every frame is a 4-byte big-endian unsigned length followed by that many bytes of UTF-8 JSON with a
`type`. A frame MUST NOT exceed 64 MiB; a reader that sees a larger length treats the connection as
broken. A *raw frame*, used only by [hooks](#hook-connections), has the same length and limit around
bytes that are not JSON.

When an upstream body or the text of one event would make a frame too long:

- A `text.delta`, `reasoning.delta` or `tool_input.delta` MAY go as several events of the same type
  and `index`, each `delta` at most 4 MiB and cut between characters. The first keeps every other
  field.
- On a call or turn with `raw_parts`, a `raw` that does not fit goes first in `raw.part` events,
  each `delta` the next piece of its JSON text, at most 4 MiB each and 128 MiB in all. The next
  event, which MUST have no `raw` of its own, gets the joined text.
- A piece of an [endpoint](#endpoint) body longer than 4 MiB goes as several pieces.

For a frame that would still be too long, send a small `error` in its place. It ends the reply, not
the connection.

### Starting and the handshake

Core starts a program [when it is needed](packages.md#when-a-program-runs), with a cleared
environment that holds only `PATH`, `TZ` when core has it, `SYSTEMROOT` on Windows, and:

| Variable | Value |
| --- | --- |
| `PLUXY_PROTOCOL_VERSIONS` | The protocol major versions core speaks, comma-separated, such as `0` |
| `PLUXY_SOCKET` | The path of the Unix socket the program MUST listen on, in a folder private to this process |
| `PLUXY_EXTENSION_ID` | The manifest's `id` |
| `PLUXY_TEST_LOGIN_HOSTS` | Only in tests. Unless it is `1`, a program MUST use its provider's own login and token addresses, so account settings cannot decide where a code or refresh token is sent (`sdk.TestLoginHost`) |
| `PLUXY_TEST_TIME_SCALE` | Only in tests. A whole number that divides the program's long waits |

The program then:

1. Picks the highest version that is in `PLUXY_PROTOCOL_VERSIONS` and that it speaks. With none, or
   without the variable, it writes the reason to stderr and exits with a non-zero status.
2. Listens on `PLUXY_SOCKET`.
3. Writes one line to stdout (a fixed marker, the version, the network type and the address) and
   keeps running:

   ```
   pluxy|0|unix|/path/from/PLUXY_SOCKET
   ```

Core allows 10 seconds for that line, the reply to [`describe`](#describe) and, for a program that
lists `attach`, its [attach connection](#the-attach-connection).

### Output, shutdown and restarts

- **Output.** Core logs what the program writes to stderr, and to stdout after the handshake line,
  with the package ID in front. A program MUST NOT write credentials or secret settings there.
- **Shutdown.** Core closes the program's stdin to ask it to stop. The program takes no more calls,
  ends the calls it is running and exits. Stdin also closes when core dies, so a program that
  follows this rule never outlives its core. Core kills the program and everything it started when
  it is still running 5 seconds later.
- **Restarts.** A program MUST NOT count on a long life. On an upgrade core runs the new program
  beside the old one, sends new calls to the new one, and stops the old one when its calls have
  ended. It restarts a program that exits on its own, with growing pauses, and stops trying when it
  keeps crashing.

## Calls

```json
{"type": "call", "id": "c-17", "op": "generate", "account": {...}, "request": {...}}
```

| Field | Meaning |
| --- | --- |
| `id` | The call's ID, unique among what core sends one program |
| `op` | The operation (below) |
| `account` | The [account](#accounts) to use. For `login`, the account being signed in to, without its credential |
| `request` | For `generate`, `count_tokens` and `endpoint`: the [request](#the-request) |
| `capture` | True when core asks for [upstream capture](#upstream-capture) |
| `payload` | The [payload rules](#payload-rules) that apply |
| `alive` | True when core takes [alive frames](#alive-frames) |
| `raw_parts` | True when core takes [`raw.part`](#framing) events |
| `native_only` | True when the request comes without its parsed form ([Native-only calls](#native-only-calls)) |

The fields of one operation only are in its own section.

### Operations

Core sends an operation only to a program whose `describe` lists it. A program that gets an `op` it
does not know answers an `error` with code `unsupported`.

| `op` | Reply |
| --- | --- |
| [`describe`](#describe) | `describe.result` |
| [`generate`](#generate) | [Events](#events), ending in `finish` or `error` |
| [`count_tokens`](#count_tokens) | Events |
| [`endpoint`](#endpoint) | Events carrying a body |
| [`session`](#sessions) | `session.ready` or `error`, then turns |
| [`models`](#models) | `models.result` or `error` |
| [`check`](#check) | `check.result` or `error` |
| [`quota`](#quota) | `quota.result` or `error` |
| [`use_reset`](#banked-resets) | `reset.result` or `error` |
| [`login`](#login) | `login.prompt` frames, then `login.done` or `error` |
| [`login_file`](#login_file) | `login_file.result` or `error` |
| [`refresh`](#refresh) | `refresh.done` or `error` |
| [`lease`](#lease) | `lease.done` or `error` |
| [`attach`](#the-attach-connection) | `attach.ready` or `error`; the connection stays open |
| [`hook`](#hook-connections) | None; `hook.call` and `route.call` frames follow |
| [`command`](#commands) | `command.out` and `command.err`, then `command.exit` or `error` |

A program with [routers](#routing-strategies-and-virtual-models) also lists `route`, whose calls
travel on hook connections.

Core ends a `refresh`, `lease`, `use_reset`, `models` or `quota` call after 1 minute, a `check`
after 30 seconds and a `login` after 15 minutes.

### `describe`

```json
{"type": "describe.result", "info": {"id": "acme/openai-gateway", "version": "0.1.0", "protocol": 0, "protocol_minor": 77, "operations": ["generate", "models"]}}
```

| `info` field | Meaning |
| --- | --- |
| `id` | Required. The manifest's `id` |
| `version` | The program's version |
| `protocol` | Required. The major version from the handshake |
| `protocol_minor` | The minor version the program implements ([Versioning](#versioning)) |
| `operations` | Required. The operations the program serves |
| `login_methods` | With `login`: the ways to sign in ([Login and refresh](#login-and-refresh)) |
| `commands` | With `command`: the names of the commands the program runs |
| `native_parser` | Above 0: the program takes [native-only calls](#native-only-calls) |

A provider also declares what core would otherwise have to know about it by its ID:

| `info` field | Meaning |
| --- | --- |
| `catalogue` | Where core finds the context lengths, output limits and prices of the provider's models in [models.dev](https://models.dev/api.json). `providers` lists its provider keys, searched in order. `when`, a list of `{"setting", "providers"}`, replaces them for an account whose settings hold that member. `any: true` searches every provider, without prices |
| `payload_channel` | The name [payload rules](#payload-rules) match the provider by. Default: the part of the ID after its last `/`. `gemini` also says the accounts serve the Gemini API itself: only they get `gemini.rest` and `gemini.interactions` calls, and Gemini requests that name a cache, file or interaction |
| `endpoint_formats` | The `native.format` names of the [endpoint](#endpoint) calls the provider serves. A provider that lists none is sent every endpoint call |
| `key_endpoint_formats` | Those of `endpoint_formats` that only an account with an API key serves (minor version 76). Core sends such a call past the provider's sign-ins, and tells a client with no key account to add one |
| `model_lists` | The formats of client model lists the provider writes, such as [`codex.models`](#codexmodels) |
| `keeps_lite_output` | A Codex client in Responses-lite mode gets the output of a turn's final event as the provider sent it. Otherwise core fills an empty `output` from the finished items |
| `headers_with_reply` | The upstream may send its response headers only with the first part of a streamed reply, after the model has thought. Core then waits longer for them before it tries another account ([Timeouts](#timeouts)) |
| `credential` | What is not secret about the provider's credentials (below). Without it, every value is secret |

| `credential` field | Meaning |
| --- | --- |
| `public` | Top-level members of a credential's `data` whose values are not secret, such as an account ID or a base URL. Never name one that holds a token, a key or a JWT. Only a string, number, boolean or `null` becomes public, and never one whose name says it is a secret, unless it is an absolute URL. Of a public URL, the user name, the password and the values of parameters named like a secret stay secret when they are 8 bytes or longer; shorter ones become public with it. A name that is over 64 bytes, or is `api_key`, `access_token` or `refresh_token`, declares nothing |
| `key_prefixes` | Public prefixes of the keys the upstream issues, such as `sk-proj-`, so an error that quotes only the prefix stays readable. A prefix counts only for a key with 16 or more bytes after it |
| `token_prefixes` | Public prefixes of sign-in tokens a person may have stored as an API key, such as Claude's `sk-ant-oat`. Core treats such a key as the `oauth` credential a login would have stored, unless the credential has `data`: a key bound to an address stays an API key |

A prefix in either list is 1 to 32 characters from `A-Z`, `a-z`, `0-9`, `-`, `_` and `.`. Core ignores
any other.

## Accounts

```json
{"id": "openai-main", "settings": {"base_url": "https://api.openai.com/v1"}, "credential": {"kind": "api_key", "api_key": "sk-..."}}
```

| Field | Meaning |
| --- | --- |
| `id` | The account's ID in core's configuration |
| `settings` | Provider-specific settings, passed through as configured |
| `credential` | The credential for this call (below) |
| `proxy_url` | The [proxy](#proxy) every upstream request of this call goes through |
| `headers` | Extra HTTP [headers](#headers) every upstream request of this call carries |
| `timeouts` | Upstream request [limits](#timeouts) |

A program only ever receives accounts of its own: core never sends a credential to another
extension.

| Credential field | Meaning |
| --- | --- |
| `kind` | Required. `api_key`, `oauth`, or a kind of the provider's own. Core routes by it: without a fallback chain, a request moves only between accounts of one provider and one kind. Give a subscription's credential `oauth` (or a kind of your own) and a pay-per-use key `api_key`, however the person signed in. After a [timeout](#timeouts), core counts only `oauth` as covered by a plan, and `none` (a server that takes no key) as free |
| `api_key` | For `api_key`: the key |
| `access_token`, `refresh_token` | For `oauth`: the tokens |
| `expires_at` | When the access token stops working, when known |
| `refresh_at` | When core should renew the credential. Default: 5 minutes before `expires_at` |
| `data` | A JSON object of anything else the provider needs, such as an ID token or a service-account key |

A call may carry a [lease](#lease) in place of the stored credential. Use it as any other.

### Proxy

`proxy_url` is `scheme://[user:password@]host[:port]` with scheme `http`, `https`, `socks5` or
`socks5h` (with `socks5h` the proxy resolves host names). The extension MUST send every upstream
request and connection of the call through it: model requests, WebSocket handshakes, token renewals
and everything a `login` sends. An extension that cannot use the proxy fails the call rather than
send without it.

In Go, `sdk.NewClient` returns an HTTP client that applies the call's proxy, headers, timeouts and
payload rules (through `sdk.Upstream`, which wraps its transport) and follows redirects only to the
same origin. A client not wrapped in `sdk.Upstream`, such as `http.DefaultClient`, sends direct. One
that wraps its transport itself follows redirects to any host, with headers such as `X-Api-Key`, unless
it sets a `CheckRedirect` of its own.

### Headers

`headers` is an object of header name to value, such as a key for a gateway in front of the
provider. The extension MUST send them on every upstream request `proxy_url` covers.

- A configured header replaces the extension's own of that name, letter case aside. An empty value
  means the extension sends no header of that name at all.
- They can differ from call to call, so read them from each call.
- Do not send them to another host an upstream reply names, such as a download address
  (`sdk.WithoutAccountHeaders`).
- The value of a header whose name is about authentication is secret (`protocol.SecretName`: a name
  that holds `auth`, `key`, `token`, `secret`, `cookie`, `session`, `password`, `signature` and the
  like).

### Timeouts

| Limit | Default | Bounds |
| --- | --- | --- |
| `header_ms` | 60000 | The wait for response headers once the request is sent, and until then each wait for the upload to make progress; or the wait for the first message of a turn on an open upstream WebSocket |
| `idle_ms` | 300000 | On a streamed request: the gap between body bytes, or between WebSocket messages |
| `total_ms` | 600000 | On a request that is not streamed: the wait for the whole answer once the request is sent, and until then each wait for the upload to make progress |

For SSE and Codex WebSocket replies, the provider also has three idle intervals (15 minutes by
default) to send an event other than a heartbeat. Any such event restarts that wait, including
a thinking update. SSE comments and pings keep the connection alive but do not restart the wait.
If it runs out, the request ends without a retry. Setting `idle_ms` to zero disables both limits.

The defaults are what an extension uses when a call names no limit. For a `header_ms` the user has not
set, core sends one that fits the call:

| Call | `header_ms` |
| --- | --- |
| Streamed, and another account could take it | 60 seconds, or 180 from a provider with [`headers_with_reply`](#describe) |
| Streamed, and no other account can | 300 seconds: giving up sooner helps nobody |
| `generate` that is not streamed, and another account could take it | 180 seconds |

Each gets a second more for every 32 KiB of the request's body, which the model reads first.

`0` turns a limit off. An upstream request that is not streamed sends its headers only with the
whole answer. So for one, core leaves the default `header_ms` out of every `endpoint` and
`count_tokens` call, and of a `generate` call on the last attempt it has; the request may then take up
to `total_ms`. A `header_ms` the user set, on the account or for all, is always sent.

- **Before the first response byte**, a timeout is retryable, although the upstream may still have
  run the request: report code `extension_timeout`, status 504, scope `endpoint`, `retryable` true.
  Core sees to it that no request is [paid for twice](../internals/routing.md#when-a-request-moves-to-another-account).
  After it, a timeout is not retryable. Nor is one, even before the first byte, of a request the SDK
  sent again ([Dropped connections](#dropped-connections)).
- **A connection that was made and then times out** (`ETIMEDOUT` on a read or write) counts as such a
  timeout, however long the request had waited and even with no `header_ms`. One that was reset or
  closed does not. A failed connect is `unavailable`, and retryable too, since nothing was sent.
- **The SDK does this for HTTP requests.** For a turn on an open WebSocket, the extension returns
  `sdk.SilentBeforeReply` itself, as Codex does.
- **A call that creates something upstream**, such as a file, a batch or a video, MUST NOT be
  reported retryable once any of it may have been written, since a second attempt could make it
  twice (`sdk.TrackSend`).

### Dropped connections

The Go SDK sends a model request once more, on a new connection, when its connection failed before
any reply byte and the upstream cannot have run the first send.

- **What shows that it cannot have run.** On Linux, the upstream acknowledged no byte sent since the
  request took the connection (`sdk.NewClient`), as after a change of network, or when the server had
  closed an idle connection. On every system, an idle connection failed before the whole body had
  been handed over to send.
- **Without that evidence it is not sent again**, since the upstream may have run it, and billed it.
  The request fails as `unavailable`, not `retryable`, with `provider_code` `connection_lost`. Core
  then tries no other account or pool member, and tells the client not to retry, unless the account is
  a server without a key and its model has no price. The SDK sets the code itself, on an error the
  handler returns without one.
- **macOS and Windows do not say what was acknowledged.** So a short request on a connection that
  died while idle, as after sleep or a change of network, is sent again on Linux and fails there.
- **One doubt is left**: an upstream that received the request while every acknowledgement of it was
  lost. So once the second send has a connection, no connection error or timeout of the request is
  reported `retryable`. An answer to it, such as a 429, is reported as usual.
- **It covers calls that only ask a model something**: `generate`, `count_tokens`, session turns,
  and `endpoint` calls that compact, count input tokens or embed. Calls that create something
  upstream, other operations and requests sent through `sdk.TrackSend` are never sent again.
- **An answer from the server is not a dropped connection**: a reset HTTP/2 stream is not sent
  again.
- The second send has 5 seconds to connect and 10 more for the TLS handshake. When it gets no
  connection the failure is `retryable`. It shares the call's `timeouts`, except that `header_ms`
  starts anew once it has a connection. Upstream capture shows the two as one exchange.
- The request needs a `GetBody` that returns a new reader of the whole body each time.

## The request

A request is an ordered list of typed items plus options, modelled on Vercel's AI SDK Language Model
Specification and on Open Responses.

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
  "options": {"max_output_tokens": 200, "temperature": 0.2, "stop": ["\n\n"]},
  "native": {"format": "openai.chat", "body": {...}}
}
```

| Field | Meaning |
| --- | --- |
| `model` | The model the client asked for, by the account's name for it |
| `stream` | Whether the client asked for a streamed reply. Core always takes events |
| `items`, `tools`, `options` | The conversation in order, the tools the model may call, and the generation options (below) |
| `native` | The client's own body: `format`, `body` and `headers` ([Native passthrough](#native-passthrough)) |
| `origin` | The client's fields that have no place in this model ([Origin](#origin-and-losses)) |
| `drop_policy` | What to do when the upstream request cannot carry part of this one: `report` (default) sends the rest and reports the losses; `reject` refuses with `unsupported`, and the error's `dropped` names the parts |
| `caller` | Stands for the client key: the same for every request with that key to this extension until core restarts, and not derivable from it. An extension that keeps state between requests, such as reasoning for a later turn, MUST key it by `caller`, so one client never gets another's |

### Items and parts

Every item may also have `id` and `origin`.

| Item type | Fields |
| --- | --- |
| `message` | `role` (`system`, `developer`, `user`, `assistant`); `content`, a list of parts; `text_content`, true when the client gave the content as a plain string |
| `tool_call` | `call_id`, `name`, `arguments` (the raw string, not parsed). `custom` marks a call to a freeform tool, whose `arguments` is not JSON |
| `tool_result` | `call_id`, `output` (string). `content`: a list of parts when the result holds more than text, with `output` still holding the text; `is_error` |
| `reasoning` | `text`. The provider's opaque record of it stays in `origin.raw` |
| `native` | An item core could not interpret, such as a hosted tool call, whole in `origin.raw` |

| Part type | Fields |
| --- | --- |
| `text` | `text` |
| `image` | `url` (`https:` or `data:`) and optional `detail`, or `file_id` |
| `file` | One of `file_id`, `file_data` (inline) or `url`; optional `filename` |
| `native` | `format` and `data`: a part core could not interpret, as it came |

### Tools

| Field | Meaning |
| --- | --- |
| `type` | `function` (default), `web_search`, `code_execution`, or `native` for one core could not interpret |
| `name`, `description` | The tool's name and description |
| `parameters`, `strict` | For a function: its JSON Schema, and whether to follow it strictly |
| `web_search` | For a web search: the settings more than one format can say: `max_uses`, `allowed_domains`, `blocked_domains`, `user_location` (`type`, `country`, `region`, `city`, `timezone`), `search_context_size`, and `disabled` when the client asked for no live search |
| `origin` | The client's tool, whole |

`web_search` and `code_execution` are tools the provider runs. Code execution has no settings that
formats share, so an encoder for another format carries only the tool itself and reports the
settings as dropped.

### Options

An absent option means the client named none, and the upstream's default applies.

| Option | Meaning |
| --- | --- |
| `max_output_tokens`, `temperature`, `top_p`, `top_k`, `stop`, `parallel_tool_calls` | As their names say |
| `tool_choice` | `mode`: `auto`, `none`, `required`, `tool` (with `name`) or `code_execution`. `allowed` limits `auto` and `required` to the named tools |
| `response_format` | `type`: `text`, `json_object`, or `json_schema` with `name`, `description`, `schema` and `strict` |
| `reasoning_effort` | As the client named it |
| `thinking_suffix` | The setting a client put after the model name, as in `gpt-5(high)`: `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, `none`, `auto` or a token budget. It replaces every reasoning setting of the request, also in a native body sent as it came. Send a budget as a budget where the upstream takes one, else as the level it falls in (up to 512 tokens `minimal`, 1024 `low`, 8192 `medium`, 24576 `high`, more `xhigh`) |
| `service_tier` | `auto`, `default`, `flex`, `priority`, `scale`, `ultrafast`, or as the client wrote it. OpenAI's and Anthropic's `fast` arrive as `priority` |
| `verbosity` | `low`, `medium` or `high` |
| `candidate_count` | How many replies the client asked for. Later ones go out as [`candidate`](#events) events |
| `response_modalities` | The kinds of output asked for: `TEXT`, `IMAGE`, `AUDIO` |

Send an option only where you know the upstream takes it, since a third-party upstream may refuse a
field it does not list, and otherwise report it as dropped. **An extension never raises what the
client pays:** send a paid tier only when the client asked for that tier, never for `auto`,
`default` or an absent one.

### Native passthrough

When `native.format` is the format the upstream speaks, the extension SHOULD send `native.body`
unchanged: a body rebuilt from `items` loses the fields core does not model. `native.headers` holds
the client's headers that belong to the format, by lower-case name; send them with it.

| `native.format` | Body | Headers |
| --- | --- | --- |
| `openai.chat` | OpenAI Chat Completions | `user-agent` |
| `openai.responses` | OpenAI Responses | Those the Codex CLI sends, such as `session-id`, `originator` and `x-codex-*` |
| `anthropic.messages` | Anthropic Messages | `anthropic-version`, `anthropic-beta`, the client's identification headers, and Claude Code's session headers (`x-claude-code-*`, `x-claude-remote-*`), which go upstream only for a request that names itself as Claude Code (`anthropicmessages.IsClaudeCode`) |
| `gemini.generate_content` | Gemini GenerateContent. The model and streaming come from the client's path, so read `model` and `stream` | |

### Origin and losses

`origin` on the request, an item, a part or a tool has `format`, `path` (its place in the client's
body, such as `messages[2]`) and `raw`, an object of the client's fields that have no place in this
model. An encoder for the same format writes `raw` back; an encoder for another format cannot, and
reports each field as dropped.

The extension reports how it built the upstream request in `response.translation` on the reply's
`response.start`: `from`, `to`, `passthrough` (true when the client's body went upstream) and
`losses`. Each loss has `kind` (`approximated`: carried in another form; `dropped`: left out),
`path` in the client's body, and `detail`. Everything not listed was preserved.

### Native-only calls

The parsed request repeats what `native.body` holds. A program built with core's own parsers
(`sdk/format`) may declare their version (`format.ParserVersion`) as `native_parser` in `describe`.
While it equals core's, core sends a `generate` call whose body it did not edit with
`native_only: true` and no `items`, `tools` or `origin`. Parse `native.body` with core's parser for
its format to get them, and keep the call's other fields, since core may have renamed `model`. The
SDK does this before your handler runs.

## Events

A reply to `generate`, `count_tokens`, `endpoint` or a session turn is a stream of event frames:
output items, each opened, filled with deltas and closed, then one terminal event.

| Type | Fields | Meaning |
| --- | --- | --- |
| `response.start` | `response`: `id`, `model` (the one that served it), `created`, `format`, `raw`, `translation`, `headers` | First event. `format` is the upstream format the reply came from, `translation` the [losses](#origin-and-losses), `headers` its [rate-limit headers](#rate-limit-headers) |
| `item.start` | `index`; `item`: `kind` (`message`, `reasoning`, `tool_call`), and for a tool call `call_id` and `name` | Opens an output item. `item.reasoning_field` says which field an `openai.chat` upstream carried the reasoning in (`reasoning` or `reasoning_content`), so the client sends it back under that name |
| `text.delta`, `reasoning.delta`, `tool_input.delta` | `index`, `delta` | More text, reasoning or arguments for the open item of that kind |
| `item.end` | `index`; `opaque` on a reasoning item, `citations` on a message | Closes the item ([opaque reasoning](#opaque-reasoning), [citations](#citations-sources-and-code-runs)) |
| `media` | `media`: `kind` (`image`, `audio`), `media_type`, `data` (base64) | One part the model generated: at most 24 MiB, 96 MiB in one reply. Only types on core's list (`image/png`, `audio/wav` and the like; never SVG). Drop any other with a loss |
| `candidate` | `candidate`: `index` (1 or more), `kind`, and the fields of that kind | One step of a reply after the first, which stays on the top-level events. `kind` is `text.delta`, `reasoning.delta`, `tool_call.start`, `tool_input.delta`, `tool_call.end`, `media` or `finish` |
| `native` | `raw` | Upstream data that has no place in the model, in the reply's `format` |
| `raw.part` | `delta` | A piece of the next event's `raw` ([Framing](#framing)). May come before `response.start` |
| `finish` | `finish`: `reason`, `raw_reason`; `usage`, `sources`, `code_executions`, `search_queries` | Terminal: success |
| `error` | `error` ([Errors](#errors)) | Terminal: failure |

`response.start`, `finish` and `error` may also say how much of the account's plan is used
([Quota from replies](#quota-from-replies)).

### Ordering

- The first event is `response.start` or `error`.
- Item indexes start at 0 and go up by one with each `item.start`.
- A delta names an open item of its kind. Items may interleave, and every opened item is closed
  before `finish`.
- A `native` event may come anywhere before the terminal event.
- Nothing follows the terminal event.

A program that breaks a rule fails the call with `extension_protocol`. An `error` may come after
other events, such as when the upstream breaks off halfway; core then ends the client's stream with
it and does not retry.

### Finish and usage

`reason` is `stop`, `length`, `tool_calls`, `content_filter` or `other`; `raw_reason` keeps the
upstream's own value. In `usage`, leave out what the upstream did not report, which is different
from zero:

| Field | Meaning |
| --- | --- |
| `input_tokens` | All input tokens, cached ones included. Anthropic counts cache reads and writes apart; add them |
| `output_tokens` | All output tokens, reasoning included. Gemini counts thoughts apart; add them |
| `cached_input_tokens`, `cache_write_input_tokens` | Input tokens read from, and written to, a cache |
| `cache_write_1h_input_tokens` | The part of the writes to a one-hour cache, which Anthropic prices higher |
| `reasoning_tokens` | Output tokens spent on reasoning |
| `cost_usd` | What the upstream itself says the request cost, in US dollars. Core then does not work out a cost |
| `raw` | The upstream's usage object, unchanged |

The event's `raw` holds the whole upstream body of a reply that was not streamed.

### Citations, sources and code runs

- `citations` on `item.end`: web citations in the item's text, each with an `http` or `https` `url`,
  optional `title`, and an optional `[start_index, end_index)` range in Unicode code points.
- `sources` on `finish`: the web pages (`url`, `title`) the upstream's hosted searches returned, and
  `search_queries`: what they searched for, in order, without repeats.
- `code_executions` on `finish`: the code the provider ran, each with `code`, `language`, `output`,
  `failed`, and `files_omitted` when files or images were left out.

Each kind is at most 4 MiB a reply, and one run's code 1 MiB. Leave out what passes a limit, or
would make the `finish` frame too long, and report it as a dropped loss.

### Opaque reasoning

`opaque` on a reasoning item's `item.end`, `{"format", "data"}`, is the record the provider needs
back to continue from its reasoning: an Anthropic thinking block's signature, or a Responses
reasoning item's `encrypted_content`. Core gives it to a client whose format has a place for it, and
the client replays it.

An extension whose upstream speaks Responses but is not OpenAI, or speaks Chat Completions, tags its
data `<tag>#<blob>`, with a tag of 1 to 32 lower-case letters, digits or hyphens, so no other
upstream takes the blob for its own. For an `openai.chat` upstream the blob is the unpadded
base64url of the reply's `reasoning_details` array. In a later request, send only signatures with
your tag, without it, and drop any other with a loss.

### Upstream data in `raw`

Any event may carry `raw`, the upstream data it came from, as valid JSON (bytes that are not JSON go
in as a string). Core writes it back only to a client that speaks the reply's `format`, which then
gets the upstream's own events unchanged.

| Format | What `raw` carries |
| --- | --- |
| `openai.responses`, `anthropic.messages` | Every event of a streamed reply carries the upstream event it came from, an `error` in `error.raw`; one the model has no event for goes as `native`. The `finish` of a reply that is not streamed carries the whole Response or Message. Events you add yourself carry none, and the client does not see them |
| `openai.chat` | `native` events carry the choices after the first, and audio metadata. A tool call's `item.start` or `item.end` carries its `extra_content`, where Gemini's compatible API puts a thought signature |
| `gemini.generate_content` | Each chunk rides on the first event it produces, or on a `native` event; the body of a reply that is not streamed rides on `response.start`. `finish` carries none; a blocked prompt finishes with `content_filter` |

### Rate-limit headers

`response.headers`, and `error.headers` on a failed reply, hold the upstream's documented rate-limit
headers by lower-case name: at most 32, each value at most 256 bytes. Carry only headers a vendor
documents as rate-limit headers, with values of the documented shape; never cookies, tokens or other
text. Core passes them on to a client of the same format. `sdk/llm/ratelimit.go` lists the names and
shapes, Codex's usage limits and Anthropic's plan limits among them, and the conformance kit refuses
any other.

## Provider operations

### `generate`

The reply is a stream of [events](#events).

- While it streams, the extension MUST keep reading the connection. When the read ends, core has
  cancelled the call: stop the upstream request and stop sending. Core may cancel before the first
  event too.
- Core also closes the connection after the terminal event. That is not a cancel: you may finish
  reading the upstream body so its connection can be reused. If the connection closes once the Go SDK
  has begun to write that event, the SDK cancels the handler's context 150 ms later, not at once.
- Write each event as soon as it is ready, and do not queue events without limit. When a client
  reads slowly, core stops reading the connection; the blocked write SHOULD reach the upstream read,
  so a slow client slows the upstream instead of filling memory.
- Never retry on your own: report what happened with a structured [error](#errors) and let core
  decide.

The Codex extension is an exception: it resends a turn the upstream refused before its reply. With
or without `send_only_new_input`, it leaves out encrypted reasoning the account cannot read (a 400),
unless `drop_policy` is `reject`. It remembers what an account refused for up to 24 hours after its
last use, as hashes in memory, and leaves that out of the account's later turns before sending them.
With `send_only_new_input` on, it also sends the whole conversation once more, on a
new WebSocket, when the state the turn needed is gone: a turn that sent only new input on
`previous_response_not_found`, and any turn on `websocket_connection_limit_reached`. It goes over HTTP
when that limit is reached again, or when the upstream closes the WebSocket because the message is too
big (1009). It reports every other refusal, and never resends a turn whose connection was lost.

### `count_tokens`

Counts the input tokens a request would use, without generating. The reply is `response.start`, then
`finish` whose `usage` holds `input_tokens` and `raw`, the upstream's own count reply in
`response.format`:

```json
{"type": "response.start", "response": {"id": "", "model": "claude-sonnet-4-5", "format": "anthropic.messages"}}
{"type": "finish", "finish": {"reason": "stop"}, "usage": {"input_tokens": 42, "raw": {"input_tokens": 42}}}
```

Count with the upstream's own endpoint; do not estimate. An account that cannot count answers
`unsupported`, scope `credential`, `retryable` true, so core tries another account and in the end
makes its own estimate.

### `models`

Which models an account serves. The reply lists every model its requests can reach, from the
upstream's own list when it has one, else from a catalog the extension carries.

```json
{"type": "models.result", "models": {"owned_by": "openai", "from": "account", "models": [
  {"id": "gpt-6.1-sol", "display_name": "GPT-6.1 Sol", "context_length": 400000, "max_completion_tokens": 128000,
   "capabilities": {"tools": true, "vision": true, "reasoning": true, "reasoning_levels": ["low", "medium", "high"]}}
]}}
```

| Field | Meaning |
| --- | --- |
| `models` | At most 10000 models, by the names the upstream knows them by |
| `owned_by` | Who provides them. Default: the extension's ID |
| `from` | `account` (read from the provider with the account's credential) or `extension` (the extension's own catalog) |
| `native_format` | `anthropic.models` when Anthropic Messages requests reach the upstream untranslated. Core then takes what a model supports only from its `native` entry |

| Model field | Meaning |
| --- | --- |
| `id` | Required. The model's name upstream, unique in the list |
| `name`, `display_name`, `description`, `version`, `created`, `owned_by` | For client lists. `name` is Gemini's resource name |
| `context_length`, `max_completion_tokens` | Its context window and longest reply, in tokens. `input_token_limit` and `output_token_limit` where the provider gives those apart |
| `generation_methods`, `input_modalities`, `output_modalities` | Gemini's lists of what a model supports |
| `capabilities` | `tools`, `structured_output`, `vision`, `pdf`, `reasoning`; `reasoning_levels` (`none` to `max`); `deprecated_at` |
| `native` | The model's entry in the upstream's own list, unchanged: `{"format": "anthropic.models", "entry"}` (at most 16 KiB) or `{"format": "codex.models", "entry"}` (at most 256 KiB). Core answers Anthropic clients and the Codex CLI from it |

**Core routes by the list.** An account whose config names no `models` gets requests only for the
models listed. Reply with an empty list when the upstream has none to read: the account then serves
any model. After an `error`, core keeps the last good list.

### `check`

Whether an account works, without generating. Core shows the result with the account and never holds
a request for it.

```json
{"type": "check.result", "check": {"detail": "the upstream lists 42 models"}}
```

`detail` is for people and not secret. A failing account answers an `error`: `auth` for a refused
credential, `unavailable` for an upstream that cannot be reached, `upstream` for one that fails,
`unsupported` when only generating would tell. Make at most one upstream call that costs the account
nothing, such as its model list, and do not renew the credential.

### `quota`

What an account's plan allows and how much of it is used.

```json
{"type": "quota.result", "quota": {"plan": "plus", "plan_tier": "20", "limits": [
  {"id": "five_hour", "label": "5-hour limit", "used_percent": 42, "resets_at": 1794268800, "window_seconds": 18000},
  {"id": "credits", "label": "Credit balance", "remaining": 120, "unit": "credits", "paid": true}
], "raw": {"usage": {...}}}}
```

| Field | Meaning |
| --- | --- |
| `plan` | The plan as the provider names it |
| `plan_tier` | Its place on a fixed ladder: `500`, `200`, `api`, `100`, `80`, `50`, `30`, `20`, `15`, `10`, `8`, `5`, `3` or `free`. A subscription goes by its monthly price in US dollars; `api` is a pay-per-use key |
| `plan_ends_at` | When the subscription ends |
| `limits` | Usage windows, allowances and balances, at most 1000 (below) |
| `resets` | The [banked resets](#banked-resets) the account holds, at most 100 |
| `raw` | The provider's replies the quota was read from, as one object |

| Limit field | Meaning |
| --- | --- |
| `id` | Required. Names the limit within the extension, the same on every call |
| `label` | For people, in English |
| `used_percent` | The share used, 0 to 100 |
| `used`, `limit`, `remaining`, `unit`, `unlimited` | Amounts, in `requests`, `tokens`, `credits`, `usd` or the provider's own unit |
| `resets_at`, `window_seconds` | When it resets, and the length of its window |
| `models` | The models it applies to, when not all |
| `feature` | True when it counts one feature of the plan, such as code review, not the account's requests to its models |
| `paid` | True when it counts paid use past the plan's own limits, such as Claude's Extra Usage or a credit balance |
| `note` | A short sentence for people, at most 200 bytes, such as why a paid limit is off |

- **A limit that counts only some of the account's requests MUST say so**, with `models` or
  `feature`. Core takes any other used-up limit with a `resets_at` to come as covering the whole
  account, and may keep the account out until then.
- **A `paid` limit never holds an account back.** While the plan's own limits are used up and only a
  paid limit has room, core leaves the account out unless the person turned on `spend_paid_usage`.
- Read quota from the provider's own usage endpoint, never with a request that spends from the plan.
  An account with no plan or balance answers `unsupported`, scope `credential`.

#### Quota from replies

Many upstreams say in every reply how much of the plan is used. Put it on that reply's
`response.start`, `finish` or `error` as `account_quota`, in the shape of `quota` without `raw`,
with the time it was read as `account_quota_at`, in Unix milliseconds:

```json
{"type": "response.start", "response": {...}, "account_quota": {"limits": [{...}]}, "account_quota_at": 1794250800123}
```

It may hold only some limits. Core replaces each limit of the same `id` whole, so give it the `id`,
`label`, unit, window and `resets_at` the `quota` operation gives it. Leave out a pay-per-use key's
per-minute limits, which are not a plan's quota. In Go, `Stream.Quota` sends it.

#### Banked resets

Some plans hold resets a person may spend to reset their limits early. Each entry of `resets` has an
`id` (1 to 256 bytes), `label`, `left` (uses left, default 1), `expires_at`, `usable`, `reason` (why
not), and `clears` (the `id`s of the limits it resets). Core spends one only when a person asks:

```json
{"type": "call", "id": "c-4", "op": "use_reset", "account": {...}, "reset": {"id": "<reset id>", "request_id": "<idempotency key>"}}
{"type": "reset.result", "reset_result": {"outcome": "used", "message": "limits reset: 2"}}
```

The extension MUST send `request_id` to the provider as its idempotency key, so the same one never
spends a second reset.

`outcome` is `used`, `already_used` (by this `request_id`), `not_needed` (nothing to reset; nothing
spent) or `unavailable` (it cannot be used; nothing spent), and `message` one line for people. An
`error` means the outcome is unknown, and core may send the same `request_id` again.

### `endpoint`

A client request to one of a provider's endpoints beyond generation. Core reads nothing of it but
the model, and the extension writes the reply's body. The call carries `account` and `request` as
`generate` does, without items: `model` is the body's model by the account's name for it, and empty
when the body names none; `native` holds the body and headers, and `native.format` names the
endpoint.

| `native.format` | Client route | Body and reply |
| --- | --- | --- |
| `openai.responses.compact` | `POST /v1/responses/compact` | A Responses request, never streamed. One JSON object |
| `openai.responses.input_tokens` | `POST /v1/responses/input_tokens` | `{"object": "response.input_tokens", "input_tokens": N}` |
| `openai.images.generations`, `openai.images.edits` | `POST /v1/images/generations`, `/v1/images/edits` | An Images request; an uploaded edit comes in [JSON form](#uploads-in-json-form). One JSON object, or server-sent events |
| `openai.audio.speech` | `POST /v1/audio/speech` | Binary audio under the upstream's `Content-Type`, or server-sent events |
| `openai.audio.transcriptions`, `openai.audio.translations` | `POST /v1/audio/transcriptions`, `/v1/audio/translations` | An upload in [JSON form](#uploads-in-json-form). The upstream's JSON, text or event stream |
| `openai.embeddings` | `POST /v1/embeddings` | An Embeddings request. One JSON object |
| `openai.rest` | OpenAI's files, uploads, batches, stored responses and videos | Built by core ([OpenAI resources](#openai-resources)) |
| `anthropic.rest` | Anthropic's files and message batches | Built by core, as `openai.rest` ([Anthropic resources](#anthropic-resources)) |
| `gemini.embed_content`, `gemini.batch_embed_contents` | Gemini's `:embedContent`, `:batchEmbedContents` | Gemini's request and reply |
| `gemini.interactions` | `POST /v1beta/interactions` | Gemini's request, with `model` empty when it names an agent. One JSON object, or server-sent events |
| `gemini.rest` | Gemini's caches, files, batches, interactions and operations | Built by core ([Gemini resources](#gemini-resources)) |
| `xai.videos.generations`, `xai.videos.edits`, `xai.videos.extensions` | `POST /v1/videos/generations`, `/edits`, `/extensions` | xAI's request, with the client's `X-Idempotency-Key` in `native.headers`. One JSON object, whose `request_id` ties later polls to the account |
| `xai.videos.retrieve` | `GET /v1/videos/{request_id}` | `{"request_id": "..."}`. One JSON object |
| `codex.models` | `GET /v1/models?client_version=<version>` | Built by core ([`codex.models`](#codexmodels)) |
| `codex.alpha_search` | `POST /v1/alpha/search` | Codex's search request and reply |

#### The reply

`response.start` names the format and, in `response.raw`, how to send the body; any number of
`native` events each hold the next piece of the body as a JSON string; `finish` ends it, with
`usage` when the upstream reported it.

```json
{"type": "response.start", "response": {"id": "", "model": "", "format": "openai.responses.compact", "raw": {"content_type": "application/json"}}}
{"type": "native", "raw": "{\"object\":\"response.compaction\",\"output\":[...]}"}
{"type": "finish", "finish": {"reason": "stop"}, "usage": {"input_tokens": 120, "output_tokens": 30}}
```

| `response.raw` field | Meaning |
| --- | --- |
| `content_type` | Required. The reply's `Content-Type`. Core sends the pieces of a `text/event-stream` as they arrive |
| `status` | The upstream's status. Core sends 200, 201, 202 and 204 (without the body) as they are, any other 2xx as 200, and refuses a status outside 2xx. Default 200 |
| `headers` | Reply headers by lower-case name. Core passes on only `content-disposition` |

The pieces are the body's text, except in two cases, where they are the base64 of its bytes:

- an `openai.audio.speech` reply that is not `text/event-stream`;
- an `openai.rest`, `anthropic.rest` or `gemini.rest` reply whose `Content-Type` is neither JSON nor `text/*`.

`llm.EndpointBodyIsBase64` applies this rule.

An `error` before `response.start` is routed as for `generate`; one after it ends the body where it
is.

#### An account that does not have it

Files, batches, videos and stored responses live on one account. Core remembers which, and asks each
account in turn for one it does not know. So an account that does not have the resource answers a
retryable `unsupported`, scope `credential`, with the upstream's `status` and its body in `raw`.
Core does not hold that against the account.

An account that does not serve an endpoint at all answers the same error without a `status`, before
any upstream call.

#### Uploads in JSON form

A `multipart/form-data` body arrives as a JSON object, each field a member and repeated fields a
list. [Rules](packages.md#rules) and [request hooks](#hooks) see the same form.

- For an image edit, the images are added to `images` as `{"image_url": "data:..."}`, the mask is
  `mask.image_url` and the markup `markup.image_url`. `n`, `output_compression` and `partial_images`
  are numbers and `stream` a boolean.
- For audio, `file` is `{"filename", "content_type", "data"}`, with `data` in base64.

#### OpenAI resources

An `openai.rest` body, which also carries a Responses request with `"background": true`:

```json
{"method": "GET", "path": "files/file-abc/content", "query": "...", "body": null, "raw": {"content_type": "...", "data": "<base64>"}}
```

`path` is what follows `/v1/`, with each ID one escaped segment, `query` the raw query string, and
`body` the client's JSON or `null`. `raw` holds a body that is not JSON. Answer with the upstream's
body, `Content-Type`, `status` and `Content-Disposition`.

#### Anthropic resources

An `anthropic.rest` body has the members of an `openai.rest` one, with `path` as `files/file_abc` or
`messages/batches/msgbatch_abc/results`. The client's `anthropic-version` and `anthropic-beta` are in
`native.headers`: they choose the shape of the reply. When every request of a new batch names one
model, `request.model` has the account's name for it: put that in each request's `params.model`.

#### Gemini resources

A `gemini.rest` body. Send it to `{base_url}/{version}/{path}` with the account's key:

```json
{"method": "GET", "version": "v1beta", "path": "cachedContents/abc", "query": {...}, "body": null}
```

- When the path or body names a model, `request.model` has the account's name for it: put that in
  the path, the body's `model` and `batch.model`.
- Google answers 403 `PERMISSION_DENIED` for a resource of another account: treat it as
  [not having it](#an-account-that-does-not-have-it), as with its 404. The same holds for any other
  call that names a cache, file or earlier interaction the account does not have.
- An upload has `path` `files` and an `upload` member, `{"url", "data"}`: the bytes in base64, and
  the resumable upload's address, empty when it starts. The client's `X-Goog-Upload-*` headers are
  in `native.headers`. Send it to `{base_url}/upload/{version}/files`, or to `url` when that is on
  the account's `base_url`, and answer
  `{"status", "url", "size_received", "chunk_granularity", "body"}` from Google's `X-Goog-Upload-*`
  headers and JSON body.

#### Stored responses

A Responses request that names a `previous_response_id` can be continued only by the account that
made the response. An account that cannot continue stored responses at all answers a retryable
`unsupported`, scope `credential`, `provider_code` `previous_response_not_found`, with OpenAI's
error body in `raw`, before any upstream call. The upstream's own 400 or 404 about the previous
response becomes the same error with its `status`. Never drop the field and answer only the new
turn. In Go, `sdk.Extension.StoredResponses` says which accounts can, and the SDK does the rest.

#### `codex.models`

The Codex CLI's model catalog, asked of one account of a provider that lists the format in
`model_lists`. The body has `client_version` and `models`, each with the public `name`, the
`upstream` name, `display_name`, the [native entry](#models) as `entry`, and `non_codex` when
another provider's account may serve it. Answer `{"models": [...]}` in the Codex backend's shape,
without an upstream request: leave out what the client's version does not know, and for `non_codex`
what only that backend does. `extensions/codex` is the example.

## Sessions

A session is a run of requests that needs one upstream connection, on one account, for its whole
life, such as a Responses WebSocket, which keeps the previous response in memory for that socket
only.

```json
{"type": "call", "id": "c-21", "op": "session", "account": {...}, "session": {"format": "openai.responses"}}
{"type": "session.ready"}
{"type": "session.turn", "account": {...}, "request": {...}}
```

`session.format` is the format of its requests; `openai.responses` is the only one. The extension
answers the call with `session.ready`, or with an `error` and closes the connection. `unsupported`,
scope `credential`, means the account takes no sessions: core sends the requests as separate
`generate` calls instead.

**Turns.** Core sends one `session.turn` at a time and reads its reply as a `generate` call's; the
turn's `error` ends the turn, not the session. `capture`, `payload`, `alive` and `raw_parts` work as
on a call. `account` is always the same one, with the newest credential: use it for any new upstream
connection. A turn that continues the previous response names it in
`native.body.previous_response_id`, and its `items` hold only the new input; any other turn carries
the whole conversation.

**Interrupts.** While a turn runs, core may send `{"type": "session.interrupt", "raw": {...}}` with
the client's own control message. Pass it upstream and carry on with the turn; what the upstream
sends back are the turn's events. Ignore it when the upstream cannot be interrupted or the turn has
ended.

**Ending.** Core ends a session by closing the connection, which cancels a running turn; the
extension then closes its upstream connection. The extension may close the connection between turns.
Watch the upstream connection yourself, such as with a read deadline; the local one needs none.

**`openai.responses`.** Send each turn's `native.body`, the client's `response.create`, upstream as
one text message after its [payload rules](#payload-rules). `previous_response_id` and `generate`
pass through. Every upstream message is one event with the message in `raw`, and an `error` message
or `response.failed` ends the turn with an `error`.

| Failure | Error |
| --- | --- |
| The upstream connection is lost during a turn | `unavailable`, status 502, `provider_code` `upstream_websocket_lost`, not retryable. Keep the session: a turn that continues nothing connects again. A connection that times out before the turn's first message is a [timeout](#timeouts) instead |
| The upstream refuses the WebSocket | Before any other event: `unsupported`, scope `credential`, `provider_code` `upstream_websocket_refused`. Core goes on without a session |
| The turn continues a response the session no longer holds | Before any other event: `invalid_request`, status 409, scope `request`, `provider_code` `previous_response_not_found` |
| The turn is too large for the upstream's WebSocket | Before any other event: `invalid_request`, status 413, scope `request` |
| The upstream refuses reasoning encrypted for another account, on a turn that continues nothing | Send the turn once more without it, before any event and unless `drop_policy` is `reject`. Otherwise `invalid_request`, status 400, `provider_code` `invalid_encrypted_content` |

A conversation that moves to an account that takes sessions, or whose last turn was a `generate`
call, starts there with one turn that carries the whole conversation, including reasoning encrypted
for the account it left. When that turn fails before any other event with one of the last two
errors, core sends it again as a `generate` call: after a 413 also the later turns, while the
conversation is at least that large, and after `invalid_encrypted_content` that turn only, unless
`drop_policy` is `reject`. That call still carries the reasoning, so `generate` has to
resend without it in the same way.

## Login and refresh

Core owns the record of every account added by login: it stores the credential and decides when to
renew it. The provider owns the sign-in protocol. It does the protocol work itself (the PKCE
verifier and `state`, polling, its own callback), and core sees only the credential.

```json
"login_methods": [
  {"method": "device", "kind": "device", "label": "Device code"},
  {"method": "api_key", "kind": "api_key", "label": "API key", "inputs": [{"name": "api_key", "label": "API key", "secret": true}]}
]
```

| Field | Meaning |
| --- | --- |
| `method` | Required. Names the method, unique within the provider |
| `kind` | Required. `api_key`, `browser` (OAuth with PKCE, [RFC 7636](https://www.rfc-editor.org/rfc/rfc7636)) or `device` ([RFC 8628](https://www.rfc-editor.org/rfc/rfc8628)) |
| `label` | For people |
| `inputs` | What the user enters at the start: each with `name`, `label`, `secret` and `optional` |
| `access` | `subscription` or `key` (paid per request), shown to people choosing a method. Routing follows the credential's `kind`, so a method that says `subscription` SHOULD return an `oauth` credential |
| `about` | One or two sentences on what the method is for, at most 300 bytes |
| `more` | True for a method most people never need; the panel lists it apart |
| `file` | The method also takes a [credential file](#login_file): `import` names the management route that takes it, `input` the method's input that gets the content, and `options` the inputs it takes beside the file |

### `login`

```json
{"type": "call", "id": "c-9", "op": "login", "account": {"id": "work", "settings": {...}}, "login": {"method": "device", "input": {}}}
{"type": "login.prompt", "prompt": {"kind": "device", "user_code": "WDJB-MJHT", "verification_uri": "https://example.com/device", "expires_in": 900}}
{"type": "login.done", "grant": {"credential": {"kind": "oauth", "access_token": "...", "refresh_token": "...", "expires_at": 1767225600}, "label": "user@example.com"}}
```

`login.input` holds what the user entered for the method's `inputs`. The reply is any number of
prompts, each replacing the one before, then `login.done` or an `error`. What the user enters for
the last prompt arrives as a frame of its own:

```json
{"type": "login.input", "input": {"redirect_url": "http://localhost:1455/callback?code=...&state=..."}}
```

| Prompt field | Meaning |
| --- | --- |
| `kind` | `browser` (open `url`), `device` (enter `user_code` at `verification_uri`; `verification_uri_complete` holds both) or `input` (fill in `inputs`) |
| `message`, `expires_in` | Text for people, and the seconds the prompt stays valid |
| `inputs` | What the user may send back. A browser prompt takes the address the browser was sent back to, since the browser may be on another computer than core: `optional` while the extension's own callback listens, required when it does not |

| Grant field | Meaning |
| --- | --- |
| `credential` | Required. The new [credential](#accounts) |
| `label` | Names the account for people. Not secret |
| `identity` | The upstream account, as an object of the fields the provider knows it by, such as `{"email", "account_id"}`. Not secret; at most 16 fields, names up to 64 bytes and values up to 512 |
| `settings` | Account settings the sign-in found, at most 8192 bytes. MUST NOT hold a secret. Settings the person gave win over them |

- **Report every field that tells two accounts apart**, such as both the user and the workspace. A
  new sign-in to an existing account must match every stored identity field, letter case aside; core
  refuses it otherwise and keeps the old credential. Without an identity, core compares the `label`.
- **A refusal** (access denied, code expired, key refused) is an `error` with code `auth`. When core
  closes the connection, stop polling and release the callback listener.
- **`login.end`.** After `login.done`, core sends one last frame with what it decided:
  `{"type": "login.end", "login_end": {"state": "failed", "code": "same_account", "message": "..."}}`.
  `state` is `done`, `failed` or `cancelled`. An extension that shows the person a page can wait for
  it, at most 10 seconds, to say how the sign-in ended; any other may close the connection.

### `login_file`

For a method with `file`, core first asks which account a credential file adds, without a sign-in or
a network call:

```json
{"type": "call", "id": "c-12", "op": "login_file", "login": {"method": "service_account", "input": {"service_account": "{...}", "location": "us-east1"}}}
{"type": "login_file.result", "file": {"id": "vertex-my-project", "settings": {"vertex": {"project": "my-project", "location": "us-east1"}}, "label": "my-project", "reply": {"project_id": "my-project"}, "auth_code": "invalid_service_account"}}
```

`id` is the account's ID, and `settings` and `label` are for a new one. `reply` is what core adds to
its reply to the import, and `auth_code` the code of that reply when the login then refuses the
credential. None may hold a secret. When the account exists, core asks again with `account` (without
its secrets), and then logs in with the method. To refuse a file, answer `invalid_request` with
core's reply code in `provider_code`, and `status` 409 when the file conflicts with the existing
account.

### `refresh`

```json
{"type": "call", "id": "c-12", "op": "refresh", "account": {"id": "work", "settings": {...}, "credential": {...}}, "refresh_reason": "scheduled"}
{"type": "refresh.done", "grant": {"credential": {"kind": "oauth", "access_token": "...", "refresh_token": "...", "expires_at": 1767229200}}}
```

Return the renewed credential whole: core replaces the stored one with it, so keep the old refresh
token when the provider sent no new one. `refresh_reason` is `scheduled`, `expiry`, `rejected` (the
upstream refused the access token) or `manual`. Core sends one refresh per credential at a time, and
an extension never refreshes on its own.

| Failure | Report | What core does |
| --- | --- | --- |
| The provider refused the grant (OAuth `invalid_grant`) | `auth`, scope `credential`, not retryable | Asks the person to sign in again |
| The request never reached the provider | `unavailable`, scope `endpoint`, retryable | Tries again after a second, then after twice as long each time, up to a minute |
| It was sent and then failed (a 5xx, a reset, a timeout, an unreadable reply) | `unavailable` or `upstream`, scope `endpoint`, not retryable | Keeps using the access token and holds off renewing, since the refresh token may be spent |
| 429 | `rate_limit`, retryable, with `retry_after_ms` when known | Tries again later |

**Retryable means the provider certainly did not run the request**: nothing of it was written, or a
refresh was refused with a 429. `sdk.TrackSend` tells whether anything was written. For a `login`, a
429 is not retryable either, since the person starts again. A login that polls for the user goes on
after a poll that was never sent, a 429, a 5xx, `authorization_pending` and `slow_down`, and stops
at anything else (`sdk.PollDevice`).

### `lease`

A lease is a credential that makes calls on an account and nothing else. Core asks for one so that a
core on another device can use the account while only the core that holds the sign-in renews it.

```json
{"type": "call", "id": "c-14", "op": "lease", "account": {"id": "work", "settings": {...}, "credential": {...}}}
{"type": "lease.done", "grant": {"credential": {"kind": "oauth", "access_token": "...", "expires_at": 1767229200, "data": {"account_id": "..."}}}}
```

- It has the stored credential's `kind`, and every operation works with it in place of the stored
  one, except `refresh`, which MUST fail.
- It has an `api_key` or an `access_token`. A credential that keeps its secret only in `data` cannot
  be leased as it is.
- It never holds a `refresh_token`, a `refresh_at` or anything else that renews or re-creates the
  sign-in, such as a client secret, a service-account key, or an ID token the provider trades for an
  API key. Build it from the fields calls read, never by removing fields from the stored credential,
  so a field added later stays out (`sdk.CallOnly`).
- A lease of an API key bound to an address keeps that address, so the key is sent nowhere else. In
  Go, lease an API key with `sdk.LeaseKey`: `sdk.CallOnly(c, nil)` drops the address.
- It has `expires_at` when that is known.
- Answer from the stored credential, without reaching the provider, unless the provider can mint a
  token for calls only, which SHOULD live more than 20 minutes. Never spend a refresh token for a
  lease.

Core refuses a lease of another kind, with neither an API key nor an access token, or with a
`refresh_token`, a `refresh_at` or the stored refresh token anywhere in it (`protocol.LeaseProblem`).
A credential that cannot be leased is `unsupported`, scope `credential`. A minting that failed is
reported as for `refresh`.

## Call options

### Payload rules

The config may hold [rules](config.md#top-level-keys) that set, fill in or remove fields of the JSON
body an extension sends upstream. Core sends the ones that apply to a call or turn:

```json
"payload": {
  "override": [{"models": [{}], "params": {"service_tier": "priority", "reasoning.effort": "high"}}],
  "filter": [{"models": [{"exist": ["tools"]}], "params": ["tools.#(name==\"apply_patch\")"]}]
}
```

- `default` and `default-raw` write each of `params` (path to value) where the body has none yet,
  `override` and `override-raw` over what it has, and `filter` removes each path in its list. In the
  `-raw` lists a value is a string of JSON text, written as the JSON it holds.
- A rule applies when every condition of any entry in `models` holds on the body: `match` and
  `not-match` (objects of path to value), `exist` and `not-exist` (lists of paths). `{}` always
  holds.
- A path is parts joined by dots: a key (`\.` for a dot in it), an array index, `#(name=="x")` for
  the first element that matches, or `#(name=="x")#` for all of them, with `!=`, `&&` and `||`
  allowed. Writing one creates the objects it needs.
- Apply the rules once to each JSON body the call sends upstream, after everything else you do to
  it, and once to the message that carries a session turn. A body that wraps the model request has
  them applied to the request inside.
- The order is `default`, `default-raw`, `override`, `override-raw`, `filter`, each condition
  checked when its rule's turn comes. The first default wins, and the last override.

In Go, `sdk.Upstream` applies them to requests, `sdk.WithPayloadRoot` names the object to apply them
to, and `sdk.ApplyPayload` applies them to a session's message.

### Upstream capture

When a call or turn has `capture`, core is writing the request to a log, and the extension sends one
`diagnostic` frame before the terminal event with what it sent upstream and what came back
(`sdk.Upstream` does this):

```json
{"type": "diagnostic", "diagnostic": {"upstream": [{
  "request": {"time_ms": 1794268800123, "method": "POST", "url": "https://...", "headers": {"Authorization": ["Bearer [redacted]"]}, "body": "...", "body_size": 312},
  "response": {"time_ms": 1794268800456, "status": 200, "headers": {...}, "body": "data: {...}", "body_end": "data: [DONE]", "body_size": 412345}}]}}
```

- `upstream` holds the first exchange and the last; `upstream_left_out` counts those between. One
  that got no response has `error` in place of `response`.
- `body` is the whole body, or for one over 128 KiB its first 32 KiB, with the last 96 KiB in
  `body_end`. `body_stopped` says it was not read to its end.
- Replace the values of authentication headers and query parameters with `[redacted]` first, and
  keep at most 16 KiB of headers (`headers_left_out` counts the rest).
- Leave out requests that trade the credential for another, whose secrets core does not know
  (`sdk.Uncaptured`). A WebSocket handshake is an exchange with no body.
- Never hold a whole stream, or delay a request or reply, to record it.

### Alive frames

A model can think for minutes while its upstream sends only keep-alives. On a call or turn with
`alive`, the extension sends `{"type": "alive"}`, so core can tell a quiet call from one that
stopped answering:

- when the upload of a request body first makes progress, and when the first response headers arrive,
  unless it has already sent a frame;
- when the upload makes progress and it has sent core nothing for 10 seconds;
- when upstream bytes arrive and it has sent core nothing for 10 seconds.

While the body uploads, the frame says how far it is (minor version 75):
`{"type": "alive", "upload": {"sent": 450000, "size": 1000000}}`. The numbers count the body as it is
sent, so compressed if it is. Send such a frame when the upload starts, about once a second while it
runs, and once `sent` reaches `size` if the last one was below it. Core shows it in `GET /requests`.

It is not an event and may come at any point before the terminal one. Core ends a call with
`extension_timeout` when it hears nothing for the account's `header_ms` plus 5 seconds at the start,
or later for its longest [limit](#timeouts) plus a minute. `sdk.Upstream` sends alive frames; an
extension that makes upstream requests another way sends them itself.

## Errors

```json
{"type": "error", "error": {"code": "rate_limit", "message": "Rate limit reached for requests", "status": 429,
  "provider_code": "rate_limit_exceeded", "retryable": true, "scope": "model", "retry_after_ms": 20000}}
```

| Field | Meaning |
| --- | --- |
| `code` | Required. One of the codes below |
| `message` | For people, and safe to show the client. Never include credentials |
| `status`, `provider_code` | The upstream's HTTP status and error code. Set `status` whenever the upstream answered: core takes a retryable `unavailable` of scope `endpoint` with neither `status` nor `retry_after_ms` as a connection that was never made |
| `retryable` | True only when the upstream certainly did not run the request, as when it never got a connection, so trying again on another account is safe. One exception: a timeout before the first response byte ([Timeouts](#timeouts)) |
| `scope` | What the failure is about |
| `retry_after_ms` | When the upstream said to try again, from now |
| `limit_resets_at` | When a used-up limit resets, in Unix seconds, if it may open sooner, such as with credit the person adds. Core shows the time and keeps trying; it waits only for `retry_after_ms`, so do not put the reset there |
| `raw` | The upstream's error body as it came. Core drops one over 64 KiB |
| `usage` | Usage the upstream reported before the failure |
| `quota_window_minutes` | For `quota`: the length of the window that is used up, such as 300 |
| `dropped` | On a refusal under `drop_policy` `reject`: the paths of the parts that cannot be carried |
| `headers` | Upstream [rate-limit headers](#rate-limit-headers) |

`scope` is `request` (this request alone; nothing is held against the account), `credential` (this
account), `model` (this model on this account) or `endpoint` (the upstream endpoint). Without one,
the code decides:

| `code` | Use for | Default scope |
| --- | --- | --- |
| `invalid_request` | The upstream rejected the request itself | |
| `auth` | The credential was refused | `credential` |
| `permission` | The credential is valid but not allowed this request | `credential` |
| `account_closed` | The provider closed, suspended or deactivated the account | `credential` |
| `not_found` | The model or resource does not exist upstream. Retryable means the account does not have the model, and core sends the model elsewhere for 12 hours. Otherwise something the request names is missing, and the account goes last for that model for up to a minute | `model` |
| `rate_limit` | Too many requests; try again later | `model` |
| `quota` | A usage allowance is used up. Give scope `credential` when it covers the whole account | `model` |
| `unsupported` | The extension or the account does not support what was asked | |
| `upstream` | The upstream failed (a 5xx, say) | `endpoint` |
| `unavailable` | The upstream could not be reached | `endpoint` |
| `extension_timeout` | The upstream sent no first byte in time, or sent only heartbeats for three idle intervals ([Timeouts](#timeouts)) | `endpoint` before the first byte, `request` for heartbeats |
| `cancelled` | The call was cancelled | |
| `internal` | A bug or unexpected state in the extension | |

Core itself reports `extension_crashed` (the connection ended without a terminal event),
`extension_protocol` (the program broke a rule of this page), `extension_unavailable` (the program
is not running) and `extension_timeout` (the program went silent).

In Go, `sdk.StatusError` turns an upstream's failed response into an error with the right code,
scope and `retryable`, and `sdk.RetryAfter` reads its `Retry-After`. `sdk.Retryable` is true for a
request that never got a connection, and for a timeout before the first response byte, when the
upstream may have run it. It does not check whether a failed dial followed an earlier send or a
redirect. For a call that creates something, use `sdk.TrackSend`.

## Secrets

Core replaces every secret it knows of with `[redacted]` in what a program sends back and in its
output, so a provider's echo of a key never reaches a client or a log. Text the model generated
passes as it is. A program still MUST NOT write secrets into its replies or output.

These count as secret: every string in the credential but `kind` and the `data` members declared
[public](#describe); in the account's settings, values under a key named like a secret, and the user
name, password and secret parameters of a URL, when they are 8 bytes or longer; the values of
authentication headers; the package's secret settings; and what a person enters in a login.

- An authentication header's value under 8 bytes goes only where it stands next to its name, such as
  `X-Api-Key: value`. An upstream that repeats it alone gets it through.
- Mark every sensitive login input `secret: true`. Without it, a number of up to 5 digits stays readable
  in error text, and so does a plain `http` or `https` URL except for its password.
- Keep short values that are not secret out of a credential, or declare them public: core removes
  them whatever their length, and ordinary text with them.
- In an error's `message` and `raw`, core also removes pieces of the account's secrets, the keys and
  credentials in its own config that are 16 characters or longer, and anything shaped like a key.
  Declare your upstream's `key_prefixes`, so an error that names only the prefix stays readable.
- Register a secret you derive during a call with `sdk.Redact`, and pass upstream text you put into
  a message through `sdk.UpstreamText`.

How core does this is in [security.md](../internals/security.md#redaction).

## Hooks

A hook is a call core makes to the package's program about each client request, upstream attempt or
reply. The manifest declares each in `contributes.hooks`, and the program's `describe` lists `hook`.

| Field | Meaning |
| --- | --- |
| `id` | 1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter or digit, unique in the package |
| `phase` | `request`, `attempt` or `reply` |
| `mode` | `observe`, `transform` or `gate` |
| `on_error` | What happens to the request when a `transform` or `gate` fails: `pass` (default for a transform) or `refuse`. Required for a gate |
| `budget_ms` | How long core waits for the hook, 1 to 2000 (default 200) |
| `fields` | The parts of the parsed request the hook is sent: `system`, `messages`, `messages.last`, `tools`, `tool_results`, `params`, `request` (all but its native body) and `native`. None by default. Not for a request transform, which gets the body |
| `formats` | The client formats the hook is about, such as `anthropic.messages`. Required for a request transform |

| Phase | Mode | When, and what the hook can do |
| --- | --- | --- |
| `request` | `transform` | Before core parses the client's body, after the package's rules. Gets the body, and may `replace` it with one in the same format |
| `request` | `gate` | After core parses the request, before routing. May `refuse` it, with a status and message for the client |
| `attempt` | `gate` | Before each attempt on an account. `refuse` skips the account |
| `attempt` | `transform` | Before each attempt. `continue` with `headers` sets upstream headers, and an empty value removes one. Headers that carry credentials are refused |
| `request`, `attempt` | `observe` | At the same points. Core does not wait |
| `reply` | `observe` | On the reply's events, in small batches. The client's stream never waits for it |

`request` hooks run for model requests, token counts, endpoint requests and each WebSocket turn.
Hooks of one package run in the manifest's order, and packages in the order of their IDs.

**Failure.** A hook fails when it does not answer within its budget, answers with something its
phase and mode do not allow, or its program is not running. `on_error` then decides; with `refuse`
the client gets a 503 that names the package, or the account is skipped. A hook that keeps failing
is not called for a while, and `on_error` applies straight away. Core drops calls to observe hooks
rather than queue them without limit.

### Hook connections

Core opens a hook connection with `{"type": "call", "id": "c-4", "op": "hook"}`, which has no reply,
then sends calls on it one at a time, each answered before the next. It keeps up to 32 open to a
program.

```json
{"type": "hook.call", "id": "c-5", "hook": "no-prod-keys", "phase": "request", "mode": "gate", "budget_ms": 200,
 "request": {"id": "8f2c41d09a7b3e65", "entry": "generate", "format": "anthropic.messages", "model": "claude-sonnet-5-5", "stream": true, "client": "claude-cli/3.1.0", "size": 48213, "headers": {"anthropic-version": "2023-06-01"}},
 "fields": {"messages.last": {"type": "message", "role": "user", "content": [{"type": "text", "text": "..."}]}}}
{"type": "hook.result", "id": "c-5", "action": "refuse", "status": 403, "code": "prod_key", "message": "This request holds a production key."}
```

| Call field | Meaning |
| --- | --- |
| `request` | The client's request without its content: `id`, the same on every call about one request; `entry` (`generate`, `count`, `endpoint` or `websocket`); `format`; `model` and `stream`, once core has parsed the body; `client`, its `User-Agent`; `size` in bytes; and `headers`, without any about authentication |
| `account` | For an `attempt` hook: the account's `id`, `provider` and `model`. Never a credential |
| `fields` | The declared parts of the request, by name |
| `events` | For a `reply` hook: the reply's [events](#events), in order. The last call about a reply ends with its terminal event |
| `body_bytes` | For a request transform: the length of the body, which follows as one [raw frame](#framing) |

| Result field | Meaning |
| --- | --- |
| `action` | `continue`, `replace` or `refuse`. An observe hook answers `continue` |
| `status`, `code`, `message` | A refusal's status (400 to 599), a code of the program's own (optional), and a message for the client of 1 to 1000 characters |
| `headers` | From an attempt transform: headers for this attempt |
| `body_bytes` | With `replace`: the length of the new body, which follows as one raw frame |

When a call passes its budget, core closes the connection. The program may close one to say a call
failed, and SHOULD log why on stderr. In Go, a handler's error, panic or nil result counts as the
hook failing.

## Routing strategies and virtual models

A package's program can make one routing decision; core still keeps conversations on their account,
cools accounts down and retries. The program's `describe` lists `hook` and `route`.

```json
"contributes": {"routing": {
  "strategies": [{"id": "weekly", "title": "Weekly pacing", "summary": "Spends each account's week on schedule."}],
  "models": [{"id": "auto", "title": "Auto", "summary": "Picks a strong or a fast model.", "needs": ["prompt"], "fallback": "claude-sonnet-5-5"}]
}}
```

| Field | Meaning |
| --- | --- |
| `id` | As a hook's. A virtual model's is the model's name, and may hold a `.` too |
| `title`, `summary` | One line each, at most 80 and 300 characters |
| `budget_ms` | How long core waits for the answer, 1 to 2000 (default 200) |
| `needs` | A virtual model's: `["prompt"]` to be sent the text of the last user message. People are told that such a model reads their requests |
| `fallback` | A virtual model's: the real model to use when the router fails. Without one, the request fails |

A **strategy** chooses which account takes a request, in place of a built-in one. A person selects
it as `routing.strategy` `<package>/<id>`. Core asks it only when there are at least two free
accounts of the highest priority and the conversation is not already kept on one. When it fails,
core routes with `soonest-reset`.

A **virtual model** is a model name, such as `auto`, that clients see like any other but no account
serves. Core asks the router which real models to try, in order, and runs them as that request's
[fallback chain](config.md#chains). A target MUST be a model an account serves: not a chain, and not
another virtual model. A chain or a real model of the same name hides the virtual one.

A router that keeps failing is not asked for a while.

### Route calls

Route calls travel on [hook connections](#hook-connections):

```json
{"type": "route.call", "id": "c-9", "router": "weekly", "kind": "strategy", "budget_ms": 200,
 "strategy": {"model": "claude-sonnet-5-5", "reason": "first", "request": {...},
  "candidates": [
   {"id": "acc_1f0c9e2a", "provider": "pluxy/claude", "kind": "oauth", "model": "claude-sonnet-5-5", "priority": 0, "weight": 1, "active": 2,
    "plan_tier": "200", "quota_at": 1764633600, "limits": [{"id": "seven_day", "used_percent": 41, "resets_at": 1765065600}]},
   {"id": "acc_77d0b3c1", ...}]}}
{"type": "route.result", "id": "c-9", "order": ["acc_77d0b3c1", "acc_1f0c9e2a"], "valid_ms": 1000}

{"type": "route.call", "id": "c-12", "router": "auto", "kind": "model", "budget_ms": 200,
 "model": {"model": "auto", "reason": "continuation", "previous": "claude-sonnet-5-5", "state": {"tier": "fast"},
  "request": {...}, "prompt": "Rename this function."}}
{"type": "route.result", "id": "c-12", "targets": ["claude-sonnet-5-5", "claude-opus-5-5"], "state": {"tier": "fast"}}
```

| Call field | Meaning |
| --- | --- |
| `request` | As in a [hook call](#hook-connections) |
| `strategy.model` | The model the accounts are asked for |
| `strategy.reason` | `first`, or `retry` with `failed`, the `model`, `account` and `code` of the attempt that failed |
| `strategy.candidates` | The accounts to choose between. `id` is the public ID, `active` the requests it serves now, and `plan`, `plan_tier` and `limits` its last [quota](#quota) reading, read at `quota_at`. Accounts that rest after a timeout are left out while another can serve |
| `model.reason` | `user` for a new conversation, `continuation` when the session's last request finished, `retry` with `failed` when it failed |
| `model.previous` | The real model that served the session's last request |
| `model.state` | What the router answered as `state` for this session last time |
| `model.prompt` | Only with `needs`: the last user message's text, at most 16 KiB |
| `preview` | True when nobody made a request: `pluxy route` asks what the router would answer now, with an empty `request` and no `prompt`. Answer as usual, and MUST NOT change any state because of it |

| Result field | Meaning |
| --- | --- |
| `order` | A strategy's: candidate `id`s, best first. Those left out are not chosen |
| `valid_ms` | A strategy's, 0 to 5000: how long core may reuse the order while the candidates stay the same |
| `targets` | A virtual model's: 1 to 8 real model names in the order to try |
| `state` | A virtual model's: any JSON of at most 16 KiB, which core keeps for the session for an hour after its last request |
| `error` | Set when the router could not decide |

A result is at most 64 KiB. A session is the client key, the model name and the session key core
uses for [session affinity](../user/routing.md#conversations-stay-on-one-account).

## The attach connection

A program that takes settings, listens to events, calls core or serves pieces lists `attach`. Right
after `describe`, core opens one more connection, which stays open while the program runs:

```json
{"type": "call", "id": "c-2", "op": "attach", "generation": 3, "settings": {"greeting": "hello", "token": "sk-..."}}
{"type": "attach.ready"}
```

`settings` holds every setting of the manifest's `config`: the stored value, or the schema's
`default`. The program answers `attach.ready`, or an `error` when it cannot work with them; core
then does not use the program, and the version that ran before keeps serving.

**Secret settings.** Values the schema marks `writeOnly` are in it: never write them to the
program's output or replies. A text property whose name says it is a secret (`api_key`, `password`,
`access_token` and the like) counts as `writeOnly` unless it has an `enum`. Such a value is at least
8 bytes.

Then frames go both ways. Skip one whose `type` you do not know.

| Frame | Direction | Meaning |
| --- | --- | --- |
| `configure` | core to program | The settings changed: all of them again, in `settings`. No reply |
| `event` | core to program | An [event](#listening-to-events). No reply |
| `ui.data` | core to program | A request for a [piece's data](#uidata), answered with `ui.data.result` |
| `host` | program to core | A [host call](#host-calls), answered with `host.result` |

Core closes the connection when it stops or replaces the program. When the program closes it, or
does not read it for a minute, core restarts the program.

### `ui.data`

Core asks for the data of a [UI piece](packages.md#ui-pieces) whose source is the program. `params`
holds the `account` in `account.detail` and the `request` in `request.detail`:

```json
{"type": "ui.data", "id": "c-14", "piece": "remaining", "params": {"account": "alpha-1"}}
{"type": "ui.data.result", "id": "c-14", "result": {"shape": "meters", "data": {"items": [{"label": "5-hour limit", "used_percent": 85, "resets_at": 1764590400}]}}}
{"type": "ui.data.result", "id": "c-15", "error": {"code": "unavailable", "message": "the store is not open yet"}}
```

Answers may come in any order. Core waits at most 10 seconds, the program's start included, for at
most 16 calls at once.

## Events and host calls

### Listening to events

`contributes.events` lists the event types the program wants, and `permissions` what each needs.
Core refuses a type it does not know, or one whose permission is missing.

| Event type | Sent when | `data` | Permission |
| --- | --- | --- | --- |
| `request.finished` | A client request ends | Its usage record, as `usage.query` gives it | `usage.read` |
| `account.changed` | An account is added or removed, or its health, label, turned-off state or `quota_only` setting changes | `id`, `public_id`, `label`, `provider`, `old_state`, `state`, `until` | `accounts.read` |
| `quota.updated` | Core reads an account's quota, or a reply shows it | A reading, as `quota.get` gives it | `quota.read` |
| `package.changed` | A package is installed, removed, turned on or off, or its program's state changes | `id`, `version`, `old_state`, `state`, `error` | none |
| `config.changed` | A new config revision changes a part of the config | `revision`, `sections`, `reason`. Never a value | none |
| `core.started` | Core starts or reloads | `version`, `revision`, `reason` | none |
| `notification` | A package raises a notification | `id`, `package`, `title`, `body`, `tone`, `account`, `at` | `accounts.read` |
| `pieces.changed` | The [pieces](packages.md#ui-pieces) in some slots change | `slots` | none |
| `ext.<package>.<event>` | A package calls `events.emit` | What it emitted | none |

```json
{"type": "event", "id": "c-12", "event": {"id": 118, "type": "quota.updated", "at": "2026-12-01T09:30:00Z", "data": {"account": "alpha-1", "provider": "test/alpha", "fetched_at": "2026-12-01T09:30:00Z", "quota": {"plan": "Pro", "limits": [{"id": "five_hour", "label": "5-hour limit", "used_percent": 85, "resets_at": 1764590400}]}}}}
```

Events come in order. Core never waits for a listener: it keeps up to 1024 for each program and
drops the rest, and `lost` in the next event counts them. It sends nothing while the program is not
running, so a program that starts reads what it needs with host calls. An event never holds a
credential, the text of a request, or a provider's error text. `state` in `account.changed` is the
account's [health](management-api.md#account-health), or `none`.

### Host calls

A program calls core with a `host` frame at any time after its `attach.ready`:

```json
{"type": "host", "id": "h-7", "method": "notify", "params": {"title": "Running low", "body": "alpha-1 has 15% of its 5-hour limit left.", "tone": "warn"}}
{"type": "host.result", "id": "h-7", "result": {"id": "n-3"}}
{"type": "host.result", "id": "h-8", "error": {"code": "permission_denied", "message": "..."}}
```

The `id` is the program's own, 1 to 64 bytes, different from every other call still waiting. Results
may come in any order. A program may have 16 calls waiting, and each has a time limit of one minute
(five for `generate`).

| Method | Permission | Params | Result |
| --- | --- | --- | --- |
| `state.get`, `state.delete` | none | `key` | `found`, and for `get` its `value` |
| `state.put` | none | `key`, `value` (any JSON) | `{}` |
| `state.list` | none | `prefix` | `keys`, sorted |
| `accounts.list` | `accounts.read` | `provider` | `accounts`: each `id`, `public_id`, `label`, `provider`, `kind`, `state`, `until`, `reason` (the `action` of its health), `disabled`, `priority` and `quota_only` |
| `accounts.models` | `accounts.read` | `account` | `models`: each a [model](#models) with the `names` clients use and `excluded` |
| `quota.get` | `quota.read` | `account` (optional) | `readings`: the last one core holds of each account, with `account`, `public_id`, `label`, `provider`, `fetched_at`, `source` (`check` or `reply`) and `quota` |
| `quota.refresh` | `quota.read` | `account` | One reading, read from the provider now |
| `quota.history` | `quota.read` | `account`; `since`, `until` (Unix seconds) | `readings`, oldest first |
| `usage.query` | `usage.read` | `since`, `until` (RFC 3339), `model`, `provider`, `account`, `key_id`, `failed`, `after`, `limit` (100 by default, at most 1000) | `events`, one usage record for each request (`protocol.UsageRecord` in `sdk/protocol/host.go`, including optional `paid_extra`, `service_tier`, `cost_reason` and the applied price’s `multiplier`, `tools_usd` and `media_usd`), `next` and `more` |
| `notify` | `notify` | `title` (one line, at most 120 characters), `body` (at most 1000), `tone` (`info`, `good`, `warn`, `bad`), `account` | `id` |
| `generate` | `generate` | `request` (a [request](#the-request)), `account` (optional, to use only that one) | `account`, `provider`, `model`, `text`, `finish` and `usage` |
| `routing.reset` | `routing.write` | `account` | `cleared`: how many cooldowns core lifted. It does not turn an account on |
| `events.emit` | none | `event` (1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter), `data` (any JSON, at most 64 KiB) | `{}` |

- **Usage records** in both `usage.query` and `request.finished` have four more optional fields
  from minor version 77. Core omits them for programs that report an earlier version.
  - `chain_model` names the model on the selected chain step when it differs from the requested name.
  - `pinned_account` gives the public ID of the account a failed request was pinned to.
  - `reply_note` can be `empty` or `reasoning_only` for a successful native Chat Completions reply.
  - `cost_estimated` marks a cost that a linked computer estimated and sent without its rates.
- **State** is the package's own. Core writes it to disk before it answers, keeps it across upgrades
  and while the package is off, and deletes it with the package. A key is at most 256 bytes, a value
  1 MiB, and a package's whole state 64 MiB in 10,000 keys.
- **`generate`** goes through routing like a client request, with its retries and cooldowns, and
  counts in usage under the package's name. Leave `items` empty and give `native` to send a client
  body as it is.

An `error` has the shape of a call's. `permission_denied` and `too_large` are codes of host calls
only. `rate_limit` means too many calls of that method in a minute, or 16 waiting; `retry_after_ms`
says when to try again. `internal/core/hostcalls.go` has the rates.

## Commands

A command runs on core's machine, for people at a terminal and for agents.

```json
"contributes": {"commands": [
  {"name": "example-count", "summary": "Counts to a number, one line at a time.", "usage": "[--slow] [--json] [n]", "timeout_seconds": 600}
]}
```

`name` is 1 to 64 characters from `a-z`, `0-9` and `-`, starting with a letter and not ending with
`-`. `summary` is one line of at most 300 characters, and `usage`, the arguments after the name, one
of at most 200. `timeout_seconds` is how long a run may take, 1 to 3600 (default 600). The program's
`describe` lists `command` in `operations` and every name in `commands`. Each run is a connection of
its own:

```json
{"type": "call", "id": "c-9", "op": "command", "command": {"name": "example-count", "args": ["--slow", "3"], "tty": false}}
{"type": "command.out", "text": "1\n"}
{"type": "command.err", "text": "..."}
{"type": "command.exit", "code": 0}
```

- `args` are the words after the name, unchanged: `--json` and `--help` are the command's own. At
  most 256, 16 KiB each and 64 KiB together.
- `tty` says the output reaches a person's terminal, so the command may use colour and progress.
  There is no input: what a run needs comes in its arguments, such as a flag `--yes` in place of a
  question.
- `text` is at most 64 KiB a frame, and core passes each on as it arrives.
- A run ends with one `command.exit` (0 to 255), or an `error` when the program cannot run the
  command at all. A connection that ends with neither is a failed run, never an exit 0.
- Core closes the connection when the person cancels or the time is up. Stop at once.

## Versioning

The version is `major.minor`, now 0.77. The major version is in the handshake, and core and the
program MUST share it: core refuses a program that speaks none of its own. Changes that keep every
program working (new optional fields, operations, frames, event types and enum values) raise the
minor version, so skip what you do not know.

A program reports the minor version it implements as `protocol_minor` in `describe`:
`protocol.Minor` in Go, which the SDK sends for you. Report the version you built against. Core uses
what a minor version adds only with a program that reports it. With one that reports less, core:

- ignores what the program sends that its version does not have, and leaves out what it could not
  read, reporting a lost part of a request as a [loss](#origin-and-losses);
- refuses with `unsupported` a call that needs a proxy, headers or payload rules the program would
  not apply;
- refuses to load the package when the manifest declares something its program does not serve.

The [manifest and registry index](packages.md) have version numbers of their own.
