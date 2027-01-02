# Client API

The API coding tools and other programs call. It is served on core's `listen` address in the
formats of OpenAI, Anthropic and Gemini, and any format can reach any model: pluxy translates the
request for the account that serves it, and the reply back.

To try it, [send a first request](../user/first-request.md). To control a running core, use the
[management API](management-api.md).

## Keys

Send a client key (`pluxy key add`) as `Authorization: Bearer <key>` or `x-api-key`. The Gemini routes
also take it as `x-goog-api-key` or `?key=`. A wrong key is a 401 with `X-Should-Retry: false`.
So is a key past [its end](../user/accounts.md#a-key-for-someone-else), with the code `key_ended`.
Different wrong keys from another computer are [counted](../internals/security.md#wrong-keys), and a
blocked address gets a 429 with `Retry-After`.

Two routes take a key of their own: [`GET /v0/quota`](#quota-for-outside-tools) and
[`POST /mcp`](#agent-tools-over-http).

## Endpoints

A request body may be compressed with gzip or zstd, named in `Content-Encoding`. The size limit applies
after decompression. For zstd it also applies to the compressed body.

| Route | What it serves |
| --- | --- |
| `POST /v1/chat/completions`, `/v1/completions` | OpenAI Chat Completions |
| `POST /v1/responses` | OpenAI Responses. `GET` with a WebSocket upgrade opens a Responses WebSocket |
| `POST /v1/responses/compact`, `/v1/responses/input_tokens` | Compaction and token counts for Responses |
| `POST /v1/messages`, `/v1/messages/count_tokens` | Anthropic Messages |
| `POST /v1beta/models/{model}:generateContent`, `:streamGenerateContent`, `:countTokens` | Gemini GenerateContent |
| `GET /v1/models`, `GET /v1beta/models` | The models clients can ask for, in the caller's format |
| `POST /v1/images/generations`, `/v1/images/edits` | Images |
| `POST /v1/audio/speech`, `/v1/audio/transcriptions`, `/v1/audio/translations` | Audio |
| `POST /v1/embeddings`; Gemini's `:embedContent` and `:batchEmbedContents` | Embeddings |
| `POST /v1/videos`, `/v1/videos/{id}/remix`; xAI's `/v1/videos/generations`, `/edits`, `/extensions` | Video jobs. `GET /v1/videos/{id}` polls either kind |
| `/v1/files`, `/v1/uploads`, `/v1/batches`, `/v1/responses/{id}` | OpenAI files, uploads, batches and stored responses |
| `/v1/files` for a client that sends `anthropic-version`, `/v1/messages/batches` | Anthropic files and message batches |
| Gemini's `cachedContents`, `files`, `batches`, `interactions`, `operations` and `/upload/v1beta/files` | Gemini's resources, under `/v1beta` (and `/v1` for a client that sends Google's key header, `x-goog-api-client` or `?key=`) |
| `/responses`, `/backend-api/codex/responses`, `POST /v1/alpha/search` | The paths the Codex CLI uses |
| `GET /healthz` | `ok`, with no key |

Not served: Conversations, vector stores, containers, fine-tuning, stored chat completions, Gemini
file search stores and `/v1/videos/characters`.

A request body is at most 32 MiB. On a Responses WebSocket a larger message closes the socket.

If pluxy returns HTTP 413 because the body exceeds this limit, start a new chat or send fewer
attachments. pluxy refuses the request before it appears in history. Look for the trace ID
from `X-CPA-TRACE-ID` in **Requests** → **pluxy's log** or run `pluxy log show --problems`.
If a provider returns 413 and the request appears in history, run `pluxy why <trace>`.
For Anthropic’s `/v1/messages/count_tokens` and Gemini’s `:countTokens`, read the error in the
client reply. These two routes stay out of history.

### Which accounts serve what

Every account serves generation in every format. The rest depends on the account:

| Endpoint | Accounts |
| --- | --- |
| Images | Codex, Gemini, Antigravity, xAI and OpenAI-compatible. Gemini and Antigravity return one image per request, take edit images only as data URLs, and refuse masks and streaming |
| Speech and transcription | OpenAI API keys under Codex, OpenAI-compatible, Gemini and xAI's API. Gemini speaks `pcm` and `wav`, and transcribes to `json` and `text`; xAI transcribes to `json`, `text` and `verbose_json` |
| Audio translation | As transcription, without xAI |
| Embeddings | OpenAI API keys under Codex, OpenAI-compatible, Gemini and xAI API keys |
| Video | xAI, OpenAI API keys under Codex and OpenAI-compatible. xAI also takes OpenAI's video shape: it has no list, only the `video` variant, and no real delete |
| Files, uploads, batches, stored and background responses | OpenAI API keys under Codex and OpenAI-compatible. Background responses need an account on the Responses API |
| Anthropic files and message batches | Anthropic API keys, not Claude subscriptions |
| Gemini resources and interactions | Gemini API keys, not Vertex AI |
| `previous_response_id` | OpenAI API keys under Codex, OpenAI-compatible accounts on the Responses API, xAI API keys, Kimi and Meta |

"OpenAI-compatible" means an account whose `wire_api` is `chat` or `responses`. An account that cannot
serve a request passes it on to the next one. When none can, the client gets the last account's
error.

## Resources that live on one account

A file, batch, video, cache or stored response exists only on the account that made it. pluxy
remembers which account that is (up to 10 000 resources, across restarts) and sends later calls
there. For one it does not know, it asks each account that could have it. A list shows one account's
items: the one that took this client's last file or batch, so a new file is in the next list.

- **Turned-off accounts.** A call on a resource whose account is off or signed out fails rather than
  going elsewhere.
- **`previous_response_id`.** When no account can continue the response, the client gets a 400
  `previous_response_not_found` asking for the whole conversation without the field.
- **Creating a video twice.** A create with an `X-Idempotency-Key` or `Idempotency-Key` header (at
  most 255 bytes) gets the first create's reply again for 24 hours, with `Idempotent-Replayed: true`,
  also when the first client gave up waiting. The same key with another body is a 422.
- **Tool arguments from Gemini and Antigravity.** Where a model's arguments do not fit the client's own
  schema and only one reading is possible, pluxy puts them right: `"10"` for a number, `filePath` for
  `file_path`, one value for a list. Anything less certain goes to the client as it came, so the client
  can refuse it. Gemini clients get Google's reply unchanged.
- **Tool arguments from Vertex AI** arrive while Gemini 3 and newer models write them.
- **A file in a message.** A request that names an uploaded file goes to the account that has it, and
  never to a subscription, which cannot read it.
- **Models in a message batch.** When every request names one model, it can be any name pluxy serves,
  an alias included. A batch that mixes models needs the provider's own names.
- **Batch results and video links.** `results_url`, `polling_url` and `unsigned_urls` in a reply point at pluxy, so
  the client polls and downloads with its own key.

## Reply headers and errors

Every reply that passed the key check has `X-CPA-TRACE-ID`, such as
`20261109061500-3f9a0c2e5b7d4e18`: the ID `pluxy usage events` and `pluxy log request` use. A Responses
WebSocket has one for all its turns.

Once a request reached an account, its reply or error also has `X-Pluxy-Account` (the account's
public ID), `X-Pluxy-Provider`, `X-Pluxy-Model` and `X-Pluxy-Attempts`. A request may send
`X-Pluxy-Account` to go only to that account; an unknown one is a 404 `account_not_found`, and one that
only shows its quota a 404 `account_quota_only`.

A request that fails before a reply starts gets the error its own format uses, with a `pluxy` member:

```json
{"error": {"code": "model_cooldown", "message": "...", "type": "rate_limit_error",
  "pluxy": {"trace": "20261119120000-9f2c0a5b7d4e1830",
    "tried": [{"account": "acc_4e26e0c2", "provider": "pluxy/codex", "model": "gpt-6.1-sol", "result": "quota"}],
    "left_out": [{"account": "acc_306dcbdb", "state": "exhausted", "until": "2026-11-19T17:00:00Z"},
                 {"account": "acc_0702c008", "state": "needs_login"}]}}}
```

`result` is one of core's error codes, or `error`. `state` is the account's
[health](management-api.md#account-health), or `paused`, `busy`, `skipped` (cut off by `max_attempts` or
`max_accounts`), `quota_only`, `paid_usage`, `other_pool` or `kept_for_others` ([who may use an
account](../user/accounts.md#who-may-use-an-account)). It never holds an upstream's words.

`routing.explain=false` leaves out the `X-Pluxy-*` headers and the `pluxy` member.

### When to retry

When a pin restricts the request to one account, the quota and cooldown messages refer
only to that account. Other accounts may still have quota.

| Situation | Reply |
| --- | --- |
| Every account waits, for up to 5 minutes | `Retry-After` |
| Every account waits longer, or for a person | `X-Should-Retry: false`, no `Retry-After` |
| Every account is out of quota until a known reset | `resets_at` (Unix seconds) and `reset_seconds` in the error. When the reset is over 5 minutes away: 429, `X-Should-Retry: false`, code `model_cooldown`, type `usage_limit_reached` (`rate_limit_error` for Anthropic clients). Gemini clients get Google's own shape: code 429, status `RESOURCE_EXHAUSTED` and a `RetryInfo` detail, which makes Gemini CLI stop at once |
| The same, with `routing.quota_response_mode=retryable` | A plain 429 with `Retry-After` and `X-Should-Retry: true` |
| Every account waits, and the first to come back waits because the provider failed (a 5xx, a timeout, no connection) | 503 `model_cooldown` with `Retry-After`; the message ends with the last error |
| The provider refused the account's own key or sign-in | 503 `account_signed_out` with `X-Should-Retry: false`. The message names the account and says the tool's own key is fine |
| Every account has run out of credit | 429 `model_cooldown`; the message holds what the provider said |
| The provider is paused after repeated failures | 503 `provider_paused` with `Retry-After` |
| The connection to the provider was lost before it answered, and it may have run the request | 503 `connection_lost` with `X-Should-Retry: false`: trying again may be paid for twice. A server without a key charges nothing, so there the request moves on, or ends as a plain 503 |
| The provider did not answer a paid account's request in time, and no account covered by a plan or server without a key could answer it | 504 `paid_timeout` with `X-Should-Retry: false`: the provider may still run and charge for the first one, so sending it again may be charged again. Whether to is up to you |
| The connection was lost and the provider did not run the request | pluxy sends it again itself. When that cannot connect either, 503 without `X-Should-Retry: false`: trying again is safe |

On Linux pluxy can tell these two apart. On macOS and Windows it can only for a long request that was
cut off while it was being sent, so there the first request after sleep or a change of network may end
as `connection_lost`. Send it again yourself when paying twice does not matter.

Codex 0.180 ignores `X-Should-Retry` and sends a 503 or 504 again up to 30 times. So Codex gets
`connection_lost` and `paid_timeout` as a 400 with code `invalid_prompt`, which it shows and does not
send again. The message is the same.

With a usage-limit reply, Codex clients also get `X-Codex-*` limit headers and Anthropic clients
`anthropic-ratelimit-unified-*` headers, so the tool can show its own usage-limit message. A successful
reply carries the serving account's own rate-limit headers.

On a Responses WebSocket, pluxy can replay the conversation over HTTP or after an extension
session ends. If you send `previous_response_id`, it must match the last response saved on that
socket for replay. A mismatch or missing history returns 409 `previous_response_not_found`.
Resend the full conversation without the ID. To interrupt a turn over HTTP, send
`response.interrupt` with the active `response_id` from `response.created`. A stale ID returns
400 and leaves the turn running.

On a Responses WebSocket, a turn that fails gets a `response.failed` event (`rate_limit_exceeded` or
`server_error`, which Codex retries) and the socket closes with 1011. A failure the client should not
retry comes as an `error` message with `X-Should-Retry` in its `headers`.

A request that is not streamed may get its status 200 before the answer
([`nonstream_keepalive_ms`](config.md#routing)); a later error then arrives as an error body.

A streamed request gets its 200 after 50 seconds without a reply, then keep-alives every 15: comments,
or `keepalive` events for Codex, whose WebSocket gets them from the first 15 seconds. A later error arrives in the stream. Gemini routes get neither.

## Quota for outside tools

`GET /v0/quota` lists each account's plan limits, for tools that show quota. It takes only a quota key
(`pluxy key quota add`), which opens nothing else. It answers from readings core already holds, never
asking a provider, in T3 Code's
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

- `accounts` holds each account turned on whose last reading has a limit with a share used, sorted by
  `label`.
- `windows` holds at most 32 per account. `usedPercent` is 0 to 100 to one decimal; `kind` is
  `session` (a day or less), `weekly` (6 to 8 days), `monthly` (28 to 31 days) or `other`; `resetsAt` is
  there when it is in the future.
- The reply stays under 1 MiB; accounts past that are left out.

### Today's usage and live changes

Add `?usage=today` for each account's `provider` ID and `fetchedAt` (UTC, when known), and a
top-level `today` object with totals across all accounts recorded by this core since midnight UTC.
These totals include accounts without a quota reading. If recording is off, `enabled` is false
and the zero counts mean unavailable. Token counts depend on what providers report.

```json
{"date":"2026-12-13","enabled":true,"requests":18,"failed":1,"tokens":23700}
```

Both shapes use version 1. Ignore extra fields. Reads share a snapshot for up to a second.
Poll every 30 seconds for a status bar, or send `Accept: text/event-stream` for an immediate
snapshot and another full JSON snapshot on each change, checked once per second.

```sh
curl -N -H "Authorization: Bearer $QUOTA_KEY" -H 'Accept: text/event-stream' \
  'http://127.0.0.1:7589/v0/quota?usage=today'
```

Read the `data:` field of each message. Ignore keepalive comments. Reconnect with backoff on
disconnect and replace the whole view. A removed key closes its streams at the next check.
Stop on 401 and respect Retry-After on 429.
See [status lines and desktop examples](../../examples/statusline/README.md).

## Agent tools over HTTP

`POST /mcp` serves the read-only tools by default from
[`pluxy mcp`](../user/coding-tools.md#give-an-agent-pluxys-tools) over MCP's Streamable HTTP transport.
It takes only an agent key (`pluxy key agent add`), which opens nothing else; there is no OAuth server.

- A key made with `pluxy key agent add --allow-pause` also offers `pause_account` with an `account` ID.
- `clients`, `set_client_model`, `pin_session` and `unpin_session` are not offered.
- `request_detail` gives each body's size instead of the body, and leaves out the client's address and
  headers. `refresh_quota` asks the provider only when the reading is over a minute old.
- Each message is its own `POST`, at most 1 MiB, and gets one JSON reply. There is no session and no
  stream.
- A request with an `Origin` header is a 403: browsers send one, MCP clients do not.
