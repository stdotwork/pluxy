# pluxy extension protocol, version 0.72

This is the contract between the pluxy core and an extension program, and the manifest and
registry formats of the packages that carry them. The main kind of extension is a **provider**: a
program that takes a model request from core, calls an upstream model service, and streams the reply
back; a provider may also sign in to accounts and renew their credentials (see
[Login and refresh](#login-and-refresh)). Packages can also add hooks, listeners, routing
strategies, virtual models, UI pieces, commands, rules and themes ([Kinds](#kinds)).
[Versioning](#versioning) lists what each minor version adds.

The [Go SDK](../sdk) (`github.com/stdotwork/pluxy/sdk`) implements the extension side of
this document, and the conformance kit (`github.com/stdotwork/pluxy/sdk/conformance`) checks an
extension against it.

## Overview

```
client ──HTTP──▶ core ──one local socket connection per call──▶ extension ──▶ upstream
                      ◀── stream of typed events, ending in finish or error ──
```

- Core starts the extension program, the extension says which protocol version it speaks and
  where it listens, and core connects to it.
- Every call opens a new connection. Core sends one call frame; the extension replies with a
  stream of frames and closes the connection. There are no per-token round trips.
- Closing the connection is how core cancels a call.
- A call has exactly one terminal outcome: a `finish` event or an `error` event. A connection
  that ends without one is an error, never a success.
- A [session](#sessions) (since 0.1) is the one call that carries more than one request: its
  connection stays open while core sends one turn after another, each answered like a `generate`
  call.
- The [attach connection](#the-attach-connection) (since 0.39) carries no request: core opens it
  when the program starts and keeps it open while it runs, to send the program its package's
  settings.
- A [hook connection](#hook-connections) (since 0.41) carries one hook call after another, each
  answered before the next; core keeps several open to a program whose package declares hooks.

## Package manifest

An extension ships as a folder with a manifest named `pluxy-extension.json`:

```json
{
  "manifest_version": 0,
  "id": "pluxy/openai-compatible",
  "version": "0.1.0",
  "protocol": [0],
  "programs": {
    "linux/amd64": "bin/openai-compatible-linux-amd64",
    "darwin/arm64": "bin/openai-compatible-darwin-arm64"
  }
}
```

| Field | Meaning |
| --- | --- |
| `manifest_version` | Version of this manifest format: 0, described here; 1, which adds app contributions; or 2, which adds [contributions](#manifest-version-2). |
| `id` | Publisher-qualified ID, `publisher/name`: lower-case letters, digits, `-` and `.`. |
| `version` | The package version, chosen by the publisher: 1 to 64 letters, digits, `.`, `+`, `_` and `-`, starting with a letter or digit. Core compares versions only for equality. |
| `protocol` | Protocol versions the program speaks. Core picks one it also speaks. A version 2 manifest with no programs leaves it out. |
| `programs` | Program to run per platform, keyed by Go's `GOOS/GOARCH`. Paths are relative to the manifest's folder and may not leave it. A version 2 manifest that only contributes data leaves it out. |
| `ui` | Optional: pages the panel shows for the extension, with their own `version`. Core serves them on a separate origin; `internal/pages/pages.go` serves them and `ui/kit/extensions/channel.ts` defines the page channel. |
| `config` | Optional: the schema of the extension's settings, with its own `version`; the panel draws a form from it. `internal/extconfig/schema.go` defines what it may hold. A program that lists `attach` gets their values over its [attach connection](#the-attach-connection). |
| `title` | Since 0.21: the package's name for people, a few words such as `Claude`. One line, at most 80 characters. Core does not need it. `pluxy-pack` refuses to pack without it a provider extension, or an app tool that sets `summary` or `"kind": "client"`. |
| `summary` | Since 0.21: one sentence saying what the package adds, for someone who does not know the provider. One line, at most 300 characters. `pluxy-pack` needs it as it needs `title`. |
| `kind` | Since 0.21, optional: what the package adds. `provider` (the default for a manifest with `protocol`), or `client` for an app tool that points a coding client at core. Later versions add kinds. |

The package version, manifest version, protocol version and the versions of `ui` and `config`
are separate: each can change without the others.

App contributions use manifest version 1 (the desktop app checks them, in `desktop/src-tauri/src`);
it changes no provider operation or frame. Core installs coding-tool add-ons (`"kind": "client"`
with a native `app` section, programs and operations, and no `protocol`, `programs`, `ui` or `config`,
at the top or in `app`),
verifies their platform archive and app program, and does not start them as extension programs.
Core refuses every other app-only package, and uses only the provider part of a mixed package.

### Manifest version 2

Version 2 lets a package bring more than a provider. A package declares what it adds under
`contributes`, so core can check it, and show it, before anything runs. Today the one kind of
contributions are themes and [rules](#rules). A package may contribute them and have a provider
program too, or contribute them alone, with no program: core then starts no process for it.

```json
{
  "manifest_version": 2,
  "id": "acme/themes",
  "version": "1.0.0",
  "title": "Acme themes",
  "summary": "Two dark themes.",
  "requires": {"core": "0.40.0"},
  "contributes": {"themes": ["themes/*.json"]}
}
```

Version 2 keeps every field of version 0 except `kind` (core works out a version 2 package's kinds
from what it declares) and leaves out version 1's `app`, and adds:

| Field | Meaning |
| --- | --- |
| `title`, `summary` | Required, as described above. |
| `requires` | Optional: what the package needs of core. `core` is the oldest core version it runs on, as `1.2.3`; a core older than that refuses to install it (a build with no release version, such as a source build, does not check). Core refuses a `requires` key it does not know. |
| `permissions` | Optional: what the package may read and do through [host calls](#host-calls) and [events](#events-and-host-calls), from `accounts.read`, `quota.read`, `usage.read`, `notify`, `generate` and `routing.write`. Core refuses any other name, shows them before an install, and refuses a call or an event the package did not list the permission for. |
| `contributes` | What the package adds, by kind. Core refuses a key it does not know, so a misspelled or newer kind is never ignored: `contributes.widgets: this core does not know this kind of contribution (it reads: commands, events, hooks, pieces, routing, rules, themes)`. |
| `protocol`, `programs` | Optional in version 2: a package with neither runs no program and must contribute something. Such a package may not have `ui` or `config`, which need a program. |

| Contribution | Kind | Meaning |
| --- | --- | --- |
| `themes` | `theme` | File patterns inside the package folder, such as `themes/*.json`, at most 32 patterns. Every pattern must match at least one file. |
| `rules` | `rules` | Since 0.40: at most 64 [rules](#rules), each an object. |
| `rules_budget_ms` | | Since 0.40: the time a request may spend in the package's rules, 1 to 2000 milliseconds (50 when left out). Only with `rules`. |
| `hooks` | `hook` | Since 0.41: at most 32 [hooks](#hooks), each an object, which the package's program runs. Needs `protocol` and `programs`. |
| `events` | `listener` | Since 0.42: at most 32 [event types](#events-and-host-calls) the package's program is sent, each a string. Needs `protocol` and `programs`, and the permission each type needs. |
| `routing` | `strategy`, `virtual_model` | Since 0.43: an object with `strategies` and `models`, each a list of at most 16 [routers](#routing-strategies-and-virtual-models) the package's program runs. Needs `protocol` and `programs`. |
| `pieces` | `piece` | Since 0.44: at most 32 [UI pieces](#ui-pieces), each an object. A piece whose data the package's program gives needs `protocol` and `programs`. |
| `pieces_version` | | Since 0.44: the version of the pieces' format, `0`, the only one this core reads; core refuses a package that names another. Only with `pieces`. |
| `commands` | `command` | Since 0.45: at most 32 [commands](#commands), each an object, which the package's program runs when a person or an agent runs them. Needs `protocol` and `programs`. |

A pattern uses Go's `path.Match` syntax on paths relative to the package folder, with `/` between
folders; `*` does not cross a `/`. Each file it matches is one theme, named after the file without
`.json`: the name must be 1 to 64 characters from `a-z`, `0-9` and `-`, and two files may not have
the same name. Core checks each file as it checks a theme stored with `PUT /themes` (one valid UTF-8
JSON object, at most 256 KiB) and allows at most 32 themes per package. A theme's ID is the package's
ID and its name, `<publisher>/<name>/<theme>`. Core lists an enabled package's themes with the stored
ones and serves them read only; disabling or removing the package takes them away
([management-api.md](management-api.md#themes)). The author's guide, with a theme package to
follow step by step, is [extensions.md](extensions.md). The theme files are part of the package's fingerprint, so core
refuses to load a package whose theme files changed since it was installed.

Core reads manifest versions 0, 1 and 2. A core that does not know version 2 refuses such a
package, so a package never installs on a core that would drop what it contributes. Versions 0 and
1 read as before; their `contributes`, `requires` and `permissions`, if present, are ignored.

### Rules

Since 0.40 a package can bring rules: edits that core makes itself on each request, reply and
upstream attempt, with no program. A rule is an object with an `id` (1 to 64 characters from
`a-z`, `0-9`, `_` and `-`, unique in the package) and a `phase`:

```json
{"id": "sk-keys", "phase": "request", "match": "\\bsk-[A-Za-z0-9_-]{20,250}", "replace": "[key removed]", "on_error": "refuse"}
```

| Phase | Fields | What core does |
| --- | --- | --- |
| `request` | `match`, then `replace` or `refuse`, and `on_error` | Runs on the client's request body after the client key check and before core parses it, at every place a body enters core: generation, token counting, provider endpoints and each turn of a Responses WebSocket. Core parses the edited body, so the parsed request, the body an extension passes through unchanged and the request log all hold the edit. With `replace`, each match is replaced by its text, and the edited body may be at most 24 MiB (past that, the rules stop as at their budget, below); with `refuse`, a request with a match is refused with status 400, code `invalid_request` and the `refuse` text. The request log keeps no body for a request that rules or hooks refused. A provider endpoint that takes an upload (`multipart/form-data`) is matched in its JSON form: its fields are text, but its files are base64, which no rule matches inside. |
| `reply` | `match`, `replace`, `on_error` | Runs on the text of the reply's `text.delta` and `reasoning.delta` events, streamed or not. A provider endpoint's raw reply body is not edited. |
| `attempt` | `set_headers` (an object of name to value) and `remove_headers` (a list of names), at least one | Changes the upstream headers of every attempt on an account, as an account's [headers](#headers) do: a set header replaces the extension's own, and a removed one is not sent, whoever set it (an extension below 0.40 removes only headers the account itself configures). A rule may neither set nor remove a header whose name carries credentials, such as `Authorization`, `Cookie` or `X-Api-Key`: those belong to the account's provider. |

`match` is a Go regular expression ([RE2 syntax](https://github.com/google/re2/wiki/Syntax)). Core
checks every rule when it loads the package and refuses the package, naming the rule, when its
pattern:

- does not start with at least 3 fixed characters, optionally after `\b` (core looks for those
  characters first, so the cost of a rule grows with how often they appear, not with every byte of
  every body; a case-insensitive pattern has no fixed start);
- can match more than 256 bytes, or any length (give every repeat an upper bound: `{20,250}`, not
  `{20,}`, `+` or `*`);
- compiles to more than 512 instructions;
- uses `^`, `$`, `\A` or `\z`.

A `\b` at the start is checked by core: the character before a match must not be an ASCII letter,
digit or `_`. At install, core also times each `request` and `reply` rule on text made of its fixed
start repeated, and refuses one that takes more than 16 times as long as a typical key pattern
there: such a rule would spend its budget on bodies that nearly match it.

In a JSON body, a match counts only inside one string value: never in an object key, across two
strings or inside an escape sequence, and the replacement is written as JSON. A rule sees the body
as written, so `\n` is two characters and a character written as `\u0073` does not match `s`. A
body that is not JSON is matched as text, and so is a match outside every string of a body that
starts like JSON when valid JSON could not hold its fixed start there (`sk-` in `{"a":1} sk-...`).

A request's rules run in the package's order, each on the previous one's result, in pieces of 16
KiB, and the package's `rules_budget_ms` bounds them: past it, the rest of the body is not checked,
and each rule not yet finished applies its `on_error`. `pass` sends the request on with the edits
made so far; `refuse` refuses it with status 400 and code `invalid_request`. A request therefore
spends at most the budget and one piece in a package's rules. When requests run past the budget
5 times within a minute, core pauses the package's request rules for 30 seconds: meanwhile each
request goes on unchecked when every rule says `pass`, and is refused with status 503, code
`unavailable` and a `Retry-After` otherwise; then one request is checked as a trial, which ends the
pause if it finishes in time. A reply's rules share the same budget over the whole reply: past it,
`pass` sends the rest of the reply unedited, and `refuse` ends the reply with an `unavailable`
error. Every refusal from rules names the package in the reply header `X-Pluxy-Refused-By`, when
headers have not been sent yet.

A match can be cut between two reply events, so a `reply` rule holds back text from where a match
could still be in progress: from the first occurrence of its fixed start within its longest match
from the end, or otherwise only the last few bytes, in case the fixed start itself is cut. Held
text goes out with the next text of the same item, before any other event, or at the end. Ordinary
text is held by at most two bytes.

Core counts each rule's runs, matches, refusals, budget overruns and time, and shows them in
`GET /status` ([management-api.md](management-api.md)) and `pluxy status`.

### Hooks

Since 0.41 a package's program can run hooks: calls core makes to it about each client request,
each upstream attempt and each reply, over [hook connections](#hook-connections). A hook is an
object:

| Field | Meaning |
| --- | --- |
| `id` | 1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter or digit, unique in the package. |
| `phase` | `request`, `attempt` or `reply` (below). |
| `mode` | `observe`, `transform` or `gate`; a `reply` hook is `observe` only. |
| `on_error` | For `transform` and `gate`, what happens to the request when the hook fails: `pass` lets it on unchecked, `refuse` refuses it. Required for a gate, `pass` when a transform leaves it out; an observe hook takes none. |
| `budget_ms` | How long core waits for the hook, 1 to 2000 milliseconds (200 when left out). |
| `fields` | For a `request` or `attempt` hook that is not a request transform: the parts of the parsed request it is sent, from `system`, `messages`, `messages.last`, `tools`, `tool_results`, `params` (model, stream and options), `request` (the whole request without its native body) and, since 0.46, `native` (the request's `native`: its `format`, `body` and `headers`, or `null` when the request has none), each as core's [request](#the-request) model's JSON. None when left out: the hook then gets only the request's description. |
| `formats` | The client formats of the requests the hook is about, such as `anthropic.messages`, `openai.chat` and `openai.responses` (the `format` of [the request](#the-request), or of an [endpoint](#endpoint)). Core skips the hook for a request in any other format, and for a [`generate`](#host-calls) call, which comes in no client format. Required for a `request` transform, which edits bodies in these formats; since 0.46 optional for every other hook, which runs for requests in every format when it is left out. |

When each phase runs:

| Phase | Mode | When, and what the hook can do |
| --- | --- | --- |
| `request` | `transform` | On the client's body, after its key is checked and before core parses it, at every place a body enters core: a model request, an endpoint request, and each turn of a Responses WebSocket. The hook gets the body as the client sent it and may answer `replace` with a new body in the same format; core then parses that body, so the native request an extension receives is the edited one. An upload (`multipart/form-data`) comes in its JSON form, as [rules](#rules) see it, and a replacement is in that form too. Runs after the package's rules. |
| `request` | `gate` | After core parses the request, before routing, for model requests, token counts, provider endpoints and each Responses WebSocket turn: `continue` or `refuse`. A refusal goes to the client with the hook's status (400 to 599) and message. |
| `request` | `observe` | After core parses the request: core sends the call and does not wait. |
| `attempt` | `gate` | Before each attempt on an account: `refuse` skips that account, and core tries the next one the route allows. |
| `attempt` | `transform` | Before each attempt: `continue` with `headers` sets upstream headers on this attempt, as an account's [headers](#headers) do; an empty value removes the header. Core refuses names that carry credentials and the names an account's headers may not set. |
| `attempt` | `observe` | Before each attempt, not waited on. |
| `reply` | `observe` | On the reply's events, in batches: core sends a call when 16 events have gathered, 2 milliseconds after the first one of a batch, or at the reply's terminal event, which ends the last batch. The client's stream never waits for it. |

Hooks of one package run in the manifest's order, and packages in the order of their IDs.

A hook fails when no hook connection is free within its budget, when it does not answer within its
budget, when the connection breaks, and when it answers with something its phase and mode do not
allow (such as `replace` from a gate, or a refusal without a message). A failed transform or gate
follows its `on_error`: with `refuse` the client gets status 503, code `unavailable`, and a message
naming the package and hook, and for an `attempt` hook the account is skipped, as by the gate's own
refusal. When a hook fails 5 times within a minute, core stops calling it for
30 seconds and applies its `on_error` instead (no free connection does not count, since it says
the program is busy, not that the hook is wrong); then one call is made as a trial, which ends the
pause if it succeeds. Observe hooks and reply calls wait for no one: core runs at most 256 at once
for the package and drops the rest, counting them. Every refusal from a hook names the package in
the reply header `X-Pluxy-Refused-By`; on a Responses WebSocket, whose headers were sent when it
opened, the `error` event's `headers` carry it.

A program whose package declares hooks keeps running while the package is enabled (it is not
stopped for having no calls), and must serve them: core refuses to load a package whose program's
describe does not list `hook` or reports a `protocol_minor` below 41, or below 46 when a hook lists
the field `native`, or lists `formats` and is not a request transform. When the program does not run
(it fails to start, or crashed and waits for its restart), its hooks fail and their `on_error`
applies.

Core counts each hook's calls, passes, replacements, refusals, timeouts, calls that found no free
connection, errors, calls skipped while it was paused and dropped calls, and keeps its p50 and p99
time over its last 512 calls. `GET /status` ([management-api.md](management-api.md)) and `pluxy
status` show them, with the package's open, idle and waiting connections.

### Routing strategies and virtual models

Since 0.43 a package's program can make routing decisions, over [route calls](#route-calls). Core
keeps the one routing engine: it still picks among accounts of one provider, model and kind of
access, keeps conversations on their account, cools accounts down, retries and caps retries. A
router only answers the one question it is asked. `contributes.routing` holds two lists:

```json
"contributes": {"routing": {
  "strategies": [{"id": "weekly", "title": "Weekly pacing", "summary": "Spends each account's week on schedule."}],
  "models": [{"id": "auto", "title": "Auto", "summary": "Picks a strong or a fast model.", "needs": ["prompt"], "fallback": "claude-sonnet-5-5"}]
}}
```

A **strategy** chooses which account takes a request, in place of a built-in strategy such as
`soonest-reset` or `round-robin`. A person selects it as `routing.strategy` `<package>/<id>`
([config.md](config.md)). Core asks it only when it has a real choice: among the free accounts of the
highest priority, when there are at least two, for a request whose conversation is not already
kept on an account (session affinity comes first, since it keeps the prompt cache). It answers an
order of those accounts; core takes the first. When the strategy fails, is too slow, is paused (see
below), is not installed, or its program is not running, core routes that request with its default
built-in strategy (`soonest-reset`), and counts the fallback.

A **virtual model** is a model name, such as `auto`, that clients see in every model list and ask
for like any other, but that no account serves. For each request core asks the router which real
models to try, in order, and runs them as that request's [fallback chain](config.md): the first
target through normal routing, the next when every account of the first has failed. A target must
be a model an account serves: not a chain and not another virtual model. A name a person's chain or
an account's model already has is not taken over: the chain or the real model wins, and the virtual
one is left out of the lists. When two packages declare the same name, the one whose package ID
sorts first has it.

| Field | Meaning |
| --- | --- |
| `id` | A strategy's: 1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter or digit, unique in the package. A virtual model's is the model's name: the same, and `.` is allowed too. |
| `title`, `summary` | One line each, at most 80 and 300 characters: what Settings and `pluxy strategy list` show. |
| `budget_ms` | How long core waits for the answer, 1 to 2000 milliseconds (200 when left out). |
| `needs` | A virtual model's: `["prompt"]` to be sent the text of the request's last user message (at most 16 KiB). Such a model reads your requests, and `GET /status` says so. Nothing of the request's content is sent otherwise. |
| `fallback` | A virtual model's: a real model to use when the router fails. Without one, a request to the virtual model fails 503 with code `unavailable`, provider code `router_failed`, and a message naming the package. |

At most 16 strategies and 16 virtual models a package. A failed call (an error answer, a broken
connection, no answer within its budget, or an answer core cannot use, such as an order naming none
of the accounts it was given or a target no account serves) counts against the router; 5 within a
minute pause it for 30 seconds, during which core does not call it and falls back as above; then
one call is made as a trial, which ends the pause if it succeeds. No free connection within the
budget counts as a fallback but never pauses the router. A package with routers keeps its program
running while it is enabled, and core refuses to load it unless the program's describe lists `hook`
and `route` and reports a `protocol_minor` of 43 or more.

Core counts each router's calls, decisions, fallbacks, timeouts, calls that found no free
connection, errors and calls skipped while paused, keeps its p50 and p99 time and its last failure,
and shows them in `GET /status` and `pluxy status`.

### Kinds

A package's kinds say what it adds. Core works them out from the manifest, never from a field
that names them: `GET /packages` lists them for each package
([management-api.md](management-api.md#packages-and-registries)). The kinds that exist today:

| Kind | Declared by | What runs |
| --- | --- | --- |
| `provider` | `protocol` and `programs` (a version 0 or 1 manifest may also say `"kind": "provider"`) | The package's program, which core [starts](#starting-and-the-handshake) and sends its calls |
| `quota_reader` | A `provider` whose program's `describe` lists `quota` and not `generate` (worked out from the `describe` reply core keeps, so a registry index and the manifest still say `provider`) | The same as a provider's, but core sends it no requests: it signs in to accounts and reads their [quota](#quota), and every account of it only shows its quota (`quota_only`, [config.md](config.md#accounts)) |
| `theme` | `contributes.themes` (version 2) | Nothing: core reads the files |
| `rules` | `contributes.rules` (version 2, since 0.40) | Nothing: core runs the [rules](#rules) itself |
| `hook` | `contributes.hooks` (version 2, since 0.41) | The package's program, which core keeps running and sends [hook calls](#hook-connections); such a package is not a `provider` |
| `listener` | `contributes.events` (version 2, since 0.42) | The package's program, which core keeps running and sends [events](#events-and-host-calls) over its attach connection; such a package is not a `provider` |
| `strategy` | `contributes.routing.strategies` (version 2, since 0.43) | The package's program, which core keeps running and sends [route calls](#route-calls); such a package is not a `provider` |
| `virtual_model` | `contributes.routing.models` (version 2, since 0.43) | The same |
| `piece` | `contributes.pieces` (version 2, since 0.44) | For a [piece](#ui-pieces) whose data core gives, nothing; for one whose data the program gives, the package's program, which core starts on the first [`ui.data`](#uidata) call and stops when it has had no call for a while; such a package is not a `provider` |
| `command` | `contributes.commands` (version 2, since 0.45) | The package's program, which core starts when a [command](#commands) runs and stops when it has been idle; such a package is not a `provider` |
| `client` | `"kind": "client"` with a native `app` section (version 1) | Core installs the package and verifies its app program for this platform, and does not start it as an extension program |

Core refuses every other app-only package (such as `web` tier or a native tool without `"kind": "client"`). Two parts of a manifest belong to a package rather than to one kind: `config`, its settings, which
core stores and sends over the [attach connection](#the-attach-connection), and `ui`, its pages.

When a program runs: core starts it once when a package is installed, upgraded, turned on or its
files change, to check its handshake and read its `describe` reply, then stops it and keeps that
reply. After that, core starts it on the first call that needs it, also after a restart of core,
and checks that its `describe` reply is the one it kept; it stops a program that has had no call
for the package's `idle_stop_ms` (10 minutes by default), closing its attach connection with it,
and a later call starts it again with the current settings. A package that only contributes data runs no program.
The kinds that must answer the moment a request or event arrives keep their program running while
their package is enabled: hooks, event listeners, routing strategies and virtual models.

### Release archives

A release of a package is published as one archive per platform: a gzip-compressed tar file
holding the package folder, with `pluxy-extension.json` at the top (no enclosing folder) and the
program the manifest names for that platform. A package with no program has one archive for every
platform. An archive may hold only regular files and
folders: no links, devices or names that leave the folder. Core refuses an archive larger
than 512 MiB unpacked or with more than 10,000 entries. A file is installed executable when any
of its execute bits is set in the archive.

```bash
tar -czf pluxy-codex-0.1.0-linux-amd64.tar.gz -C package-folder .
sha256sum pluxy-codex-0.1.0-linux-amd64.tar.gz
```

### Registry index

Core installs packages from registries. A registry is one JSON file, the index, read from a
local path or an `https://` URL. It lists packages by ID and, for each, the releases it offers,
newest first, each pinned to its archives' SHA-256 digests and sizes:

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

| Field | Meaning |
| --- | --- |
| `registry_version` | Version of this index format: 1, described here, or 0, which has none of the fields marked "version 1". Core reads both. |
| `key_id` | Version 1, optional: the ID of the key that signed the index, 16 upper-case hex digits. It is given exactly when `index.json.sig` is beside the index ([Signed indexes](#signed-indexes)). |
| `revoked` | Version 1, optional: releases nobody should run, each `{"id", "versions", "reason"}`; `versions` lists versions or `"*"` for all of them, and `reason` is one line of at most 300 characters. Core never installs a revoked release, and disables an installed copy of one the next time it reads the index, with the reason ([Revocation](#revocation)). |
| `packages` | Packages by ID (the manifest's `id`). |
| `title`, `summary`, `kind` | Since 0.21, optional: what the package is, as its manifest says ([Package manifest](#package-manifest)). Core shows them in management's `GET /registries`. A title or summary that is not one line within its length, or a kind that is not a lower-case identifier (see `kinds`), makes the index invalid. A kind core does not know is shown as it is. |
| `kinds` | Since 0.37, optional: every kind the package adds, such as `["provider", "theme"]`; `kind` is then the first of them, for readers that know only `kind`. Each must be a lower-case identifier: 1 to 32 characters from `a-z`, `0-9`, `-` and `_`, starting with a letter (as `virtual_model` and `quota_reader` are). A package whose kinds are all data kinds (`theme`, `rules`, `piece`), or exactly `client`, may list releases with no `protocol`. |
| `tier` | Since 0.21, optional: how far the registry vouches for the package. `verified`: reviewed by the registry's maintainers; `unverified` or absent: listed only. Core counts `verified` only in an index signed by a key it trusts ([Trust tiers](#trust-tiers)). The old value `pick` reads as `verified` plus `suggest: ["setup"]`. |
| `suggest` | Version 1, optional: where the package is offered unasked, as lower-case words; `setup` offers it when a new install is set up. Slots go in `slots`, never here: cores before 0.44 refuse an index whose `suggest` holds anything but lower-case words. |
| `slots` | Since 0.44, optional: the [slots](#slots) whose pages suggest the package while it is not installed, usually those its pieces go in, such as `home.card`; each is a lower-case word, or two joined by a dot. Core skips a slot it does not know. Cores before 0.43 ignore the field. |
| `permissions` | Version 1: what the package's manifest asks for (its `permissions` and `ui.permissions`), shown before anything is downloaded. Core refuses an install whose manifest asks for one this list does not have. |
| `reads_prompt` | Version 1, optional: `true` when the package declares a virtual model that `needs` the prompt, so it is sent the text of each request; shown before anything is downloaded. Core refuses an install whose manifest reads the prompt when this is not `true`. In an index older than version 1, which has no such field, a package whose kinds include `virtual_model` counts as reading it, and core refuses one whose entry lists other kinds or none. |
| `categories` | Version 1, optional: tags, as lower-case words. `cloaking` and `filter-rewrite` are reserved: a package with either is never verified, whatever its `tier` says. |
| `releases` | Releases offered, newest first. A release's `version` appears once per package. The order matters for updates: core offers the first release that runs here and is listed before the installed version, and nothing when the index no longer lists the installed version. |
| `protocol` | Protocol versions the release's program speaks, so core can pick a release it can run before downloading it. Absent for a package with no program. |
| `requires` | Version 1, optional: `{"core": "<version>"}`, the oldest core the release runs on, as its manifest's `requires.core`. Core skips a release that needs a newer core. |
| `artifacts` | The release's archives by platform (`GOOS/GOARCH`), or under `any` for an archive that holds no program and installs on every platform. Core takes its own platform's archive first, then `any`, and refuses an archive from `any` whose manifest runs a program. |
| `url` | Where the archive is: relative to the index (a path inside the index's folder for a local index, a URL reference for an HTTPS one) or an absolute `https://` URL. Never plain `http://`. |
| `sha256` | The archive's SHA-256 digest, in lower-case hex. |
| `size` | The archive's exact size in bytes. |

Core installs a release only when its archive has exactly `size` bytes and the digest it lists,
and when the manifest inside has the release's ID and version, a manifest version core reads, and,
for a package with a program, a protocol version core speaks and a program for core's platform.
A release with no `protocol` installs only when the package's `kinds` are all data kinds and the
manifest inside runs no program (it has neither `protocol` nor `programs`), or when its `kinds` are
exactly `client` with a platform archive holding the app program for core's platform; any other is
refused, with a reason that names its kinds: a non-client app-only package is one the desktop app
installs, and a kind core does not know may need a newer core. Neither a manifest that runs a
program nor a `client` package installs from an `any` archive. Core reads at most 8 MiB of an
index. Unknown fields are ignored, so later versions of the format can add optional ones.

### Signed indexes

A registry vouches for its index by signing it. The signature is `index.json.sig` beside the index
(the index's URL or path with `.sig` added; after an HTTPS redirect, beside the URL the index came from,
which relative archive URLs are resolved against too), an Ed25519 signature of the index's exact bytes, so the
digests inside it vouch for every archive too. `pluxy-pack -keygen <path>` makes a key pair, and
`pluxy-pack -out <dir> -sign-key <path>.key` (or `pluxy-pack -sign <index.json> -sign-key
<path>.key` for an index edited by hand) writes `key_id` and the signature.

The files follow minisign's layout with its original algorithm, `Ed` (Ed25519 of the whole file).
The public key is two lines: an `untrusted comment:` line and the base64 of `Ed`, the 8-byte key
number and the 32-byte public key. The key ID is that key number, little-endian, in upper-case hex.
The signature file is four lines: an `untrusted comment:` line; the base64 of `Ed`, the key number
and the 64-byte signature of the index; `trusted comment: ` and a line of text; and the base64 of a
signature of the first signature followed by that text. Core refuses `ED`, minisign's pre-hashed
algorithm. The secret key file is `pluxy-pack`'s own: an `untrusted comment:` line and the base64 of
`Sk`, the key number and the 32-byte Ed25519 seed, unencrypted, so keep it private. Core refuses a
secret key given as a key to trust.

An index without `key_id` is unsigned, and core does not look for a signature. One with `key_id`
is signed or unreadable: without the signature beside it, or with a signature by another key than
`key_id`, the registry cannot be read. An index whose
signature is by a key core trusts but does not match its bytes is refused, and so are its packages.
An index signed by a key core does not trust reads as unsigned.

Core also keeps each registry from going back in time. When it reads an index signed by a key it
trusts, it reads the signing time from the `timestamp:` field of the signature's trusted comment
(an index whose trusted signature has none is refused) and records the newest time and its key for
the registry's configured URL (by the URL's SHA-256, in `state/signedtimes.json`). While that key is
trusted, core refuses a copy of that registry's index signed earlier, and a copy that is unsigned or
signed by another key, trusted or not, since any of these can hide releases revoked since. The
signature does not name the registry, so a key that signs several indexes (a stable and a beta
list, say) cannot stop one of them being served in place of the other when it is newer; give each
registry its own key. A copy signed at
the same time is read as before. Removing the key (`DELETE /trusted-keys/{name}`) forgets the times
recorded under it, which is how a registry moves to another key. A time more than a day ahead of core's clock is not recorded, so one index
signed on a machine whose clock is wrong cannot lock out the ones after it. The index this build of
pluxy comes with is not checked: its trust is its digest.

### Trust tiers

Core gives every package a tier when it reads its registry, and keeps it on the installed record:

- `verified`: the index is signed by a key core trusts and the entry says `"tier": "verified"` (or
  `pick`), with no reserved category. Core trusts pluxy's own key, which no release has yet, and the
  keys in `packages.trusted_keys` ([config.md](config.md)).
- `bundled`: shown as "Comes with pluxy". The index is the bundled registry's (`-bundled`, or
  `bundled/index.json` beside the program) and its SHA-256 equals the digest the release build
  stamped into the program (`-X github.com/stdotwork/pluxy/internal/buildinfo.BundledIndex=<hex>`).
  A build without the stamp, such as `go run`, or a bundled index changed since the build, gives
  `unverified`.
- `unverified`: everything else, and every package from a git repository, a folder or a package
  file.

Core installs an `unverified` package only when the install asks for it with `allow_unverified`
(see the management API's `POST /packages`), after a person has seen what it is; the CLI asks, or
takes `--unverified` on a terminal or `--sha256 <digest>`, the digest it showed. Whatever its tier, core refuses to start a package whose files changed since
it was installed ([architecture.md](architecture.md)).

### Revocation

Whenever core reads an index (listing registries, or looking through them to install), it disables each installed
package whose ID and version the index's `revoked` lists, records the reason on the package, and
logs it. A revocation in an index signed by a key core trusts applies to every installed copy of
that ID and version, wherever it came from; one in any other index applies only to copies installed
from that registry. A revoked package stays installed and disabled, and enabling it is refused
until a release that is not revoked is installed.

Trust: the curated registry lists releases its maintainers reviewed, each pinned by digest; core
uses a local or private registry only when its config names it or an install names its URL. A digest pins the archive the
registry listed; it does not prove who built it. An index that is unsigned, or signed by a key core
does not trust ([Signed indexes](#signed-indexes)), can list an older release or a changed digest;
core refuses a changed digest only for a version it has installed.

## Starting and the handshake

Core starts the program with a cleared environment. It sets only `PATH` (and `SYSTEMROOT` on
Windows) and these variables:

| Variable | Value |
| --- | --- |
| `PLUXY_PROTOCOL_VERSIONS` | Protocol versions core speaks, comma-separated, for example `0`. |
| `PLUXY_SOCKET` | Path of the Unix socket the extension must listen on. Its folder is private to this extension process, and the path is short enough for a Unix socket (at most 107 bytes on Windows and Linux): core makes the folder in the temporary folder, or in `/tmp` (`%PUBLIC%` on Windows) when the temporary folder's path is too long. |
| `PLUXY_EXTENSION_ID` | The manifest `id`, for logs. |
| `TZ` | Passed on only when core's own environment holds it, empty too, so the program reads local time in the same time zone as core. |
| `PLUXY_TEST_LOGIN_HOSTS` | Passed on only when core's own environment holds it; only tests set it. With `1`, an extension may take the address of its provider's login or token endpoint from an account's settings, so a test can point it at a fake provider. Without it the extension must use the provider's own hosts: an account's settings must not decide where a login's codes or a refresh token are sent. The Go SDK's `sdk.TestLoginHost` applies the rule. |
| `PLUXY_TEST_TIME_SCALE` | Passed on only when core's own environment holds it; only tests set it. A whole number above 1 that shortens to that fraction the waits of extensions that wait minutes (the cache keeper's tick, warm-up interval and the hold after a window-starting request), so a test need not wait them out. |

The extension then:

1. Picks the highest version that is both in `PLUXY_PROTOCOL_VERSIONS` and one it speaks. If there
   is none, it writes the reason to stderr and exits with a non-zero status, without writing a
   handshake line.
2. Listens on `PLUXY_SOCKET`.
3. Writes one handshake line to stdout and keeps running:

   ```
   pluxy|0|unix|/path/from/PLUXY_SOCKET
   ```

   The fields are a fixed marker, the chosen protocol version, the network type and the address.

If `PLUXY_PROTOCOL_VERSIONS` is not set, the program was not started by pluxy: it should say so on
stderr and exit with a non-zero status.

Core waits for the handshake line for 10 seconds by default, counted from when the program is
running (the time the system takes to start it does not count). After the line, core sends a
`describe` call, which keeps to the same deadline, and checks that the reply's `id` matches the
manifest. These are the only limits on how long starting an extension may take; the work itself is
bounded by an account's [timeouts](#timeouts), by [alive frames](#alive-frames) and by core's own
limits on calls that are not streamed (also under [Timeouts](#timeouts)).

Anything the extension writes to stderr goes to core's log, prefixed with the extension ID. Never
write credentials there. Anything written to stdout after the handshake line is also logged.
Core removes the credentials it knows of from these lines. While a `refresh`, `lease` or `login` runs,
core holds each line that arrives and logs it once every refresh, lease and login that was running when
the line arrived has ended, so this also covers the credential it returns. A line that arrives when
none runs is logged at once. When a refresh, lease or login ends without a credential (it fails, times
out, or the extension stops), the lines that arrived while it ran are left out instead, with notes
saying so, since core cannot remove a credential it was never given. Core ends a login after 15
minutes and a refresh or lease after 1 minute (see [Timeouts](#timeouts)), so no line is held longer than 15
minutes. At most 1 MiB is held, counting 64 bytes for each line besides its
text; past that, the rest of the held lines are left out, with notes saying so. When more than
256 credentials are replaced while lines are held, all of the held lines are left out, with notes.

## Shutdown

Core closes the extension's stdin to ask it to stop. The extension stops accepting calls, ends the
calls it is running and exits. Core starts each program in a process group of its own (on
Windows, a job object) and kills the whole group if the program is still running 5 seconds later.
Once the program has exited, for any reason, core also kills what is left in its group, so the
processes it started end with it. On Unix a process that moves itself to another process group or
session (`setsid`, `setpgid`) does not end with it; on Windows the job still holds it. Stdin also closes when
core itself dies, so an extension that follows this rule never outlives its core.

Core removes the folder of `PLUXY_SOCKET` when the program exits. When core itself is killed
first, the folder stays. On Unix, the first time core starts an extension, it removes such
folders from the temporary folder: those named `pluxy-ext-` and digits, owned by the same user,
last changed more than an hour ago, and with no socket in them or a socket that refuses a
connection. On Windows it removes none yet: it cannot check a folder's owner there. Where core made
the folder in `/tmp` (`%PUBLIC%` on Windows) because the temporary folder's path was too long for a
socket, it looks there too.

A program must not count on a long life. Core stops a program that has had no calls for a while
and starts it again for the next call. When a new version of an extension is installed, core
starts the new program next to the old one, sends new calls to the new one, and asks the old one to
stop once its calls have ended (or at a deadline). A program that exits on its own is restarted
after a backoff; one that keeps crashing is quarantined, and core then tries one start after a wait
that doubles with each try that fails (`restart` in [config.md](config.md#extensions)). Each
program sees one start, its calls and one stop.

## Framing

Every frame is a 4-byte big-endian unsigned length followed by that many bytes of UTF-8 JSON. A
frame may not exceed 64 MiB; a reader that sees a larger length treats the connection as broken.
An extension bounds what it adds beside an upstream body it passes on in `raw` (see `finish`
below) and what it collects over a reply (citations and sources, runs, media; see Events). The Go
SDK splits what the body or the text of one event makes too long for a frame. A `text.delta`,
`reasoning.delta` or `tool_input.delta` event that would take more than the limit less 1 MiB goes
as several events of the same type and `index`, each `delta` at most 4 MiB and cut only between
characters: the first keeps every other field of the event, `raw` included, and the others carry
only `type`, `index` and `delta`. Since 0.49, on a call or turn with `raw_parts`, an event that
still would not fit and whose `raw` is longer than 4 MiB sends that `raw` first, in
[`raw.part`](#events) events, and then goes without it. A piece of an [endpoint](#the-reply) body
longer than 4 MiB goes as several pieces. An event that does not fit even so, such as one with a
long `raw` on a call without `raw_parts`, overflows.
An extension does not send a frame that would overflow: it sends a small `error` in its place.
The Go SDK does this, with code `internal` and a message that names the frame's type and size, for
every frame of a reply (an event, the `native` piece of a body held back until `finish`, and a
`diagnostic`), for the frames of a login (`login.prompt` and `login.done`), and for the results of
`refresh`, `lease`, `models`, `check` and `quota`. The `error` ends the reply, the login or the call, and the
connection stays usable, so a session goes on to its next turn. A handler whose own write
overflowed (an event it sends, a prompt) gets the same error back, and later writes of that reply
or login fail; a frame the SDK writes after the handler has returned (`login.done`, a
result) is replaced by the `error` alone. An `alive` frame is too small to overflow.
Unknown JSON fields must be ignored, so later versions can add fields.

## Calls

Core opens a connection and writes one call frame:

```json
{"type": "call", "id": "c-17", "op": "generate", "account": {...}, "request": {...}}
```

| Field | Meaning |
| --- | --- |
| `id` | Call ID for logs and traces. Unique among the calls core sends one program. |
| `op` | The operation: `describe`, `generate`, `login` and `refresh`; since 0.1 `session`, since 0.2 `count_tokens`, since 0.3 `models`, since 0.4 `check`, since 0.5 `quota`, since 0.7 `endpoint`, since 0.39 `attach`, since 0.41 `hook`, since 0.45 `command`, since 0.52 `lease`, and since 0.57 `use_reset`. |
| `account` | For `generate`, `count_tokens`, `endpoint`, `refresh`, `lease`, `use_reset`, `session`, `models`, `check` and `quota`: the account to use (below). For `login`: the account being signed in to, with its `id`, `settings`, `proxy_url` and `headers` but no `credential`. |
| `request` | For `generate`, `count_tokens` and `endpoint`: the model request (below). |
| `login` | For `login`: what to sign in with (see [Login and refresh](#login-and-refresh)). |
| `session` | For `session`: what kind of session to open (see [Sessions](#sessions)). |
| `capture` | Since 0.13, for `generate`, `count_tokens` and `endpoint`: true when core asks for the call's [upstream capture](#upstream-capture). Absent: false. |
| `payload` | Since 0.14, for `generate`, `count_tokens` and `endpoint`, and since 0.15 for a `session.turn`: the [payload rules](#payload-rules) that apply to the call or turn. Absent: none. |
| `alive` | Since 0.23, for `generate`, `count_tokens` and `endpoint`: true when core takes [alive frames](#alive-frames) on the call. Absent: false. |
| `native_only` | Since 0.27, for `generate`, to an extension whose describe's `native_parser` is core's: true when core left the request's `items`, `tools` and `origin` out, for the extension to parse from `native.body` (see [Native-only calls](#native-only-calls)). Absent: false. |
| `settings`, `generation` | Since 0.39, for `attach`: the package's settings and the config revision the program was started for (see [The attach connection](#the-attach-connection)). |
| `command` | Since 0.45, for `command`: the command to run, its arguments and whether its output reaches a terminal (see [Commands](#commands)). |
| `reset` | Since 0.57, for `use_reset`: the reset to spend, `{"id", "request_id"}` (see [Banked resets](#banked-resets)). |
| `raw_parts` | Since 0.49, for `generate`: true when core takes [`raw.part`](#events) events on the call. Core sets it only for an extension that reports `protocol_minor` 49 or more. Absent: false. |
| `refresh_reason` | Since 0.56, for `refresh`: why core renews the credential (see [`refresh`](#refresh)). |

An extension that gets an `op` it does not know replies with an `error` event whose code is
`unsupported`.

### `describe`

The reply is one frame, then the extension closes the connection:

```json
{"type": "describe.result", "info": {"id": "pluxy/openai-compatible", "version": "0.1.0", "protocol": 0, "protocol_minor": 1, "operations": ["generate"]}}
```

`protocol` is the version from the handshake; `protocol_minor` is the revision of that version
the extension implements (absent means 0; see [Versioning](#versioning)). `operations` lists the
operations the extension serves: `generate` when it serves requests, `login` and `refresh` when it signs in to
accounts, `session` when it holds [sessions](#sessions), `count_tokens` when it
[counts tokens](#count_tokens), `models` when it lists its accounts' [models](#models), and
`check` when it [checks](#check) its accounts, `quota` when it reads their [quota](#quota),
`endpoint` when it serves [endpoint calls](#endpoint), `attach` when it takes its package's
settings over the [attach connection](#the-attach-connection), and, since 0.45, `command` when it runs
its package's [commands](#commands), with `commands` listing their names, and, since 0.47, `login_file` when a
login method takes a credential file ([`login_file`](#login_file)), and, since 0.52, `lease` when it makes
[leases](#lease) of its sign-ins, and, since 0.57, `use_reset` when it can spend a [banked reset](#banked-resets). A provider whose program lists
`quota` and not `generate` is a [quota reader](#kinds): core sends it no requests. An extension that lists `login` also lists
its `login_methods` (see [Login and refresh](#login-and-refresh)). Since 0.27, a
`native_parser` above 0 says the extension takes [native-only calls](#native-only-calls), and
which version of core's parsers it parses them with.

#### What a provider declares

Since 0.47, a provider tells core in describe what core would otherwise have to know about it by its
ID. Each field is optional, and core uses it only from an extension that reports `protocol_minor`
47 or more:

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
| `catalogue` | Where core's model catalogue, a copy of [models.dev](https://models.dev/api.json), finds the context lengths, output limits and prices of the extension's models. `providers` are models.dev provider keys, searched in order. `when` replaces them for an account whose settings hold a member: the first entry whose `setting` is a top-level member of the account's settings, other than `null`, gives the `providers`. `any: true` says the accounts may serve any provider's models: core searches every provider its catalogue keeps, and prices none of them. Without `catalogue`, core finds nothing for the extension's models. The copy built into core holds the providers pluxy's own extensions name; when an installed extension names another key, core's next refresh of the catalogue (`models.catalogue_refresh`) keeps that key too, and core refreshes as soon as such a key appears rather than waiting for the saved copy to age. `any` searches only the providers pluxy's own extensions name. |
| `payload_channel` | The name the `protocol` of a [payload rule](#payload-rules) matches the extension's calls by, such as `openai` for an OpenAI-compatible provider. Default: the part of the extension's ID after its last `/`. Core also sends `gemini.rest` and `gemini.interactions` calls, and Gemini requests that use a cache, file or interaction, only to accounts of extensions whose channel is `gemini` (see `gemini.rest` under [`endpoint`](#endpoint)). |
| `model_lists` | The native formats of client model lists the extension writes, such as [`codex.models`](#codexmodels): core sends a client's request for one to the first account of an extension that lists its format. |
| `credential` | Since 0.54, and only from an extension that reports `protocol_minor` 54 or more: what the provider declares about its credentials. `public` names top-level members of a credential's `data` whose values are not secret, such as an account ID, a project ID or a base URL; core and the Go SDK leave them in what a call sends back (see [Secrets](#secrets)). Only a string, number, boolean or `null` value becomes public: an object or array stays secret, and so does a value whose name `protocol.SecretName` counts as a secret's (such as `id_token` or `private_key`) unless it is an absolute URL. A value that is an absolute URL keeps its user name, password and secret parameter values of 8 bytes or more secret. A name that is empty, longer than 64 bytes, or `api_key`, `access_token` or `refresh_token` declares nothing, and a credential's own fields stay secret whatever `public` names. `key_prefixes` are the public prefixes of the keys and tokens the provider's upstream issues, such as `sk-proj-`; core uses them only for the secrets of that extension's own accounts. A prefix that is empty, longer than 32 bytes, or holds a byte other than an ASCII letter, a digit, `-`, `_` or `.` declares nothing. `token_prefixes`, since 0.68, are the public prefixes of tokens of a sign-in that a person may have stored as an `api_key` credential, such as Claude's `sk-ant-oat` setup tokens: core reads a stored `api_key` credential whose key starts with one, and that has no `data`, as the `oauth` credential a login would have stored for that token (the token as `access_token`, nothing to renew), so it lists and routes as a subscription and is sent to the extension that way; the stored credential is not changed. A prefix that is empty, longer than 32 bytes, or holds a byte other than an ASCII letter, a digit, `-`, `_` or `.` declares nothing. Without `credential`, every value is secret and no key has a public prefix. Never name a member that holds a token, a key, a private key or a JWT. |
| `keeps_lite_output` | A turn of a Responses-lite client (the request's `x-openai-internal-codex-responses-lite` header, or its `client_metadata` member `ws_request_header_x_openai_internal_codex_responses_lite`, is `true`) on a [Responses WebSocket](#openairesponses-sessions) that the extension serves gets the output of its final event as the extension sent it. Otherwise core fills an empty `output` of a lite turn's final event from the turn's finished items. |
| `endpoint_formats` | Since 0.59, and only from an extension that reports `protocol_minor` 59 or more: the `native.format` names of the [endpoint](#endpoint) calls the extension serves, such as `openai.images.generations`. Core sends an endpoint call only to accounts of extensions that list its format, so a call on a resource core does not know (a video poll, a file) asks only the extensions that could have it; when none of them has an account for the call, the client gets 404 saying only an account whose extension serves the format can serve it. An extension that lists none is sent every endpoint call, as before. `gemini.rest` calls are also kept to extensions whose payload channel is `gemini`, as that row says. |

A [login method](#login-and-refresh) may also take a credential file (`file`), which core reads with
[`login_file`](#login_file).

### `generate`

The reply is a stream of event frames (next section), ending with exactly one `finish` or `error`
event, after which the extension closes the connection.

While it streams, the extension must keep reading from the connection. When the read ends (core
closed the connection), the call is cancelled: stop the upstream request and stop sending. Core
may cancel at any time, including before the first event.

Write each event as soon as it is ready and do not queue events in memory without limit. When
core cannot write to its client, it stops reading the connection; your writes then block, and
that blocking should reach your upstream read. This is how a slow client slows the upstream
instead of filling memory.

Extensions do not retry on their own: report what happened with a structured error and let core
decide. Two built-in extensions resend once, before any content has been sent to core:

- Codex drops encrypted reasoning items and resends on an upstream HTTP 400 that refuses foreign
  encrypted reasoning (`invalid_encrypted_content`, or a message that the encrypted content could
  not be verified or decrypted), unless `drop_policy` is `reject`.
- Claude removes the web search calls, results and citations with encrypted content and resends on
  an upstream HTTP 400 whose message is one of Anthropic's three for search content it cannot
  decrypt (`Invalid encrypted_content in search_result block`, `Invalid encrypted_index in text
  block`, `Failed to decrypt web search result content`), unless `drop_policy` is `reject`. A
  `generate` call reports the removed blocks as dropped losses; `count_tokens` resends the same way.

The Go SDK also sends a request once more by itself, below the handler, when it took an idle
connection that then failed before any reply byte: usually the server, a load balancer or a NAT had
dropped the connection while it was idle. A reset or a closed connection counts only within 2
seconds, since a stale connection shows itself in one round trip; silence (an HTTP/2 ping that goes
unanswered, a TCP timeout) counts within 45, since the ping needs 30 to notice it. Having seen no
reply byte does not prove that the provider did not run the request, so it may run it, and bill it,
twice. The second send uses a connection of its own, within the same `timeouts`, and the call's
capture shows the two as one exchange. It has 5 seconds to connect and 10 more for the TLS
handshake; without a connection the request fails as retry-safe, since only the first send went out.
A failure or timeout after both went out is never retry-safe. This adds at most one send per attempt
on an account. Only calls that ask a model something are sent again: `generate`, `count_tokens`,
session turns, and `endpoint` calls that compact, count input tokens or embed. These are not: calls
that make something upstream (images, videos, files, batches), other operations, requests sent
through `sdk.TrackSend`, requests that joined others on a busy HTTP/2 connection, requests that one
of the `timeouts` ended or that were cancelled, requests whose own body could not be read, and
HTTP/2 requests whose stream the server reset or whose connection it closed after a GOAWAY that
covers them (it says that it may have run them). The SDK cannot always see that the server answered:
when the connection goes silent after such a GOAWAY, or when the server refuses a large body early
and closes the connection so that the answer is lost, the request is sent again. The request's
`GetBody` must return a new reader of the whole body each time.

### `count_tokens`

Since 0.2. Counts the input tokens a request would use on the account, as Anthropic's
`/v1/messages/count_tokens` and Gemini's `countTokens` do, without generating anything. The call
carries `account` and `request` as `generate` does (`stream` is false; the request's items, tools
and options are what to count), and the reply is a stream of events as for `generate`, without
items: `response.start`, then `finish` whose `usage` holds `input_tokens`, the count, and `raw`,
the upstream's count reply as it came, in `response.format`. Core answers a client in that format
with `raw` as it is, and any other client with the count in its own shape.

```json
{"type": "response.start", "response": {"id": "", "model": "claude-sonnet-4-5", "format": "anthropic.messages"}}
{"type": "finish", "finish": {"reason": "stop"}, "usage": {"input_tokens": 42, "raw": {"input_tokens": 42}}}
```

Count with the upstream's own count endpoint; an extension does not estimate. An account that
cannot count (its upstream has no such endpoint, or not for this request's format) answers with
code `unsupported`, scope `credential` and `retryable` true, so core tries another account. Core
sends `count_tokens` only to an extension whose describe reports `protocol_minor` 2 or more and
lists it in `operations`; for any other, core treats the account as one that cannot count. Core
routes a count like a request: the same accounts, blocks and retries.

When the count gets no answer and an account tried answered `unsupported` with a scope other than
`request` and without `dropped` (one that cannot count, or a drop refusal from an extension before
0.16, which sends no `dropped`), core answers the client with its own estimate, or with the last
error when the config turns `token_count_estimate` off. Otherwise the last error reaches the
client as it is: an upstream's 400 or 429, a refusal under `drop_policy` `reject` (an
`unsupported` error with `dropped`), or an `unsupported` error with scope `request`.

### `models`

Since 0.3. Core asks which models an account serves, for the model lists clients ask core for
(`GET /v1/models` and Gemini's `GET /v1beta/models`). Core sends it only to an extension that
reports `protocol_minor` 3 or more and lists `models` in `operations`; for any other extension's
accounts, core lists only the models the account's config names.

```json
{"type": "call", "id": "c-21", "op": "models", "account": {"id": "work", "settings": {...}, "credential": {...}}}
```

The reply is one frame, then the extension closes the connection: a `models.result`, or an `error`
event as for `generate`.

```json
{"type": "models.result", "models": {"owned_by": "openai", "from": "account", "models": [
  {"id": "gpt-6.1-sol", "display_name": "GPT-6.1 Sol", "created": 1794268800, "context_length": 400000, "max_completion_tokens": 128000,
   "capabilities": {"tools": true, "structured_output": true, "vision": true, "pdf": false, "reasoning": true, "reasoning_levels": ["low", "medium", "high", "xhigh", "max"]}}
]}}
```

| Field | Meaning |
| --- | --- |
| `models` | The models the account serves, by the names its upstream knows them by. Empty when the extension has no list for the account. At most 10000. |
| `owned_by` | Who provides the account's models, shown as `owned_by` for models without one of their own, and for the models the account's config names. Default: the extension's ID (never the account's: an account ID can be an email address or a label). |
| `from` | Optional, since 0.18: where the list came from — `"account"` (read from the provider using the account's credential) or `"extension"` (the extension's built-in catalog). Omitted when unknown or reported by an older extension. |
| `native_format` | Optional, since 0.53: `"anthropic.models"` when Anthropic Messages requests reach the account's upstream untranslated (the Claude extension, an OpenAI-compatible account whose `wire_api` is `messages`, Kimi). Core then builds nothing in Anthropic's shape for these models: it answers an Anthropic client's model list from each model's `native` entry, and gives a model without one `capabilities: null` and no `deprecated_at`, `retires_at` or `line`, since only the upstream knows which features (thinking types, server tools) each model takes. Core drops any other value, and the field from an extension below 0.53. |
| model `id` | The model's name upstream, as requests name it. Required, unique in the list; core keeps the first of any repeats. |
| model `name` | Its resource name in Gemini's list, such as `models/gemini-2.5-pro`. Default `id`. |
| model `display_name`, `description`, `version` | For people. |
| model `created` | When the model was released, in Unix seconds. |
| model `owned_by` | Who provides this model, when it differs from the list's `owned_by`. |
| model `context_length`, `max_completion_tokens` | Its context window and longest reply, in tokens. |
| model `input_token_limit`, `output_token_limit` | Gemini's names for the same limits, where the provider gives them apart. Default: the two above. |
| model `generation_methods`, `input_modalities`, `output_modalities` | Gemini's `supportedGenerationMethods`, `supportedInputModalities` and `supportedOutputModalities`. |
| model `capabilities` | Optional, since 0.24: what the model supports and when it was deprecated — `tools`, `structured_output`, `vision`, `pdf`, `reasoning` (booleans), `reasoning_levels` (optional list from `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max` when `reasoning` is true), and `deprecated_at` (optional Unix seconds). For an extension below 0.24, core ignores `capabilities` and fills them from its catalog only. |
| model `native` | Optional, since 0.53: the model's entry as the upstream's own list gives it, `{"format": "anthropic.models", "entry": {...}}`, where `entry` is one item of the `data` of Anthropic's `GET /v1/models`, as it came. Core answers an Anthropic client's model list with the entry's `capabilities` (marking `batch` unsupported, since core serves no Message Batches API; `null` when the entry has none), `created_at`, `lifecycle`, `deprecated_at`, `retires_at` and `line`, and takes the other fields from the model as above. A model with neither an `anthropic.models` entry nor a list `native_format`, from an account whose list core has read, gets capabilities core builds from its `capabilities` above, with what they cannot say marked unsupported, or `null` without them; while core has no list for the account, it cannot tell whether the model's requests are translated, and answers `null`. An account whose config names its models gets the entries of the models its list also has. Since 0.66 the format may also be `codex.models`: `entry` is one item of the `models` of the Codex backend's `GET /models?client_version=...`, as it came (a ChatGPT subscription's own list), and core answers the Codex CLI's catalog from it (see [`codex.models`](#codexmodels)). A Codex entry may be up to 256 KiB, as it carries the model's system prompt. Core drops an entry in another format, one that is not a JSON object, one over its format's limit (16 KiB; 256 KiB for `codex.models`), every entry from an extension below 0.53, and a `codex.models` entry from an extension below 0.66. |

Every field but `id` is optional and shown only where a client's list has a place for it. Core
renames, leaves out and prefixes the listed models by the account's naming rules (its `models`,
`excluded_models`, `model_alias` and `prefix`), and asks again when the account's settings change or
it signs in again. List the models the account can use: from the upstream's own list when it has
one, or from a catalog the extension carries. Leave out models the account's requests cannot
reach through this extension.

Core also routes by the list: an account whose config names no `models` gets only requests for
the models its list names (after its naming rules), and a request for any other model is
refused without a `generate` call. An empty list, or an `error` reply when core has no earlier
list for the account, leaves the account serving any model, so reply with an empty list when the
upstream has no model list for the account (a gateway whose list endpoint answers 404, for
example). An `error` reply after a good list keeps that list. Core reads a failed list again a
minute later, and until an account's first read ends the account serves no model by guess. A
request never waits for a read while an account it can use serves its model.

### `check`

Since 0.4. Core asks whether an account works, without generating anything: when it starts,
when a reload adds an account or changes one (its settings, its credential or its extension), and
when a login adds an account or one comes back after a new login. Core shows the result in the
management API's account listing and its log. It never waits for a check before serving
requests, and gives a check 30 seconds. Core sends `check` only to an extension that reports
`protocol_minor` 4 or more and lists `check` in `operations`; any other extension's accounts show
as not checked.

```json
{"type": "call", "id": "c-22", "op": "check", "account": {"id": "work", "settings": {...}, "credential": {...}}}
```

The reply is one frame, then the extension closes the connection: a `check.result` when the
account works, or an `error` event as for `generate` when it does not.

```json
{"type": "check.result", "check": {"detail": "the upstream lists 42 models"}}
```

| Field | Meaning |
| --- | --- |
| `detail` | What was checked, for people. Optional. Not secret. |

Make at most one call upstream, and only one that costs the account nothing: its model list, or
the provider's own call that tells whether a token is valid. Never generate, and do not renew the
credential: core renews it when it is due. A refused credential is an `auth`
error, an upstream that cannot be reached `unavailable`, an upstream failure `upstream`. When the
account cannot be checked without a generation (the upstream has no such call), reply with code
`unsupported`: core shows the account as not checked, not as failing.

### `quota`

Since 0.5. Core asks what an account's plan allows and how much of it is used, for the management
API's quota view (`GET /v0/management/accounts/{id}/quota`). Core sends it only to an extension that
reports `protocol_minor` 5 or more and lists `quota` in `operations`, and only when someone asks, to
check an account that routing keeps out after a refusal (at most once every 15 minutes for each
such account), or when its reading is due under any routing strategy: none yet, one older than
`routing.quota_refresh_ms`, or one a window of which has reset since. Replies that carry
[quota](#quota-from-replies) keep the reading of an account that serves fresh, so core reads such an
account only when a window resets and now and then for what replies do not show, such as the plan.

```json
{"type": "call", "id": "c-22", "op": "quota", "account": {"id": "work", "settings": {...}, "credential": {...}}}
```

The reply is one frame, then the extension closes the connection: a `quota.result`, or an `error`
event as for `generate`.

```json
{"type": "quota.result", "quota": {"plan": "plus", "plan_tier": "20", "limits": [
  {"id": "five_hour", "label": "5-hour limit", "used_percent": 42, "resets_at": 1794268800, "window_seconds": 18000},
  {"id": "credits", "label": "Credit balance", "remaining": 120, "unit": "credits", "paid": true}
], "raw": {"usage": {...}}}}
```

| Field | Meaning |
| --- | --- |
| `plan` | The account's plan, as the provider names it, for people. |
| `plan_tier` | Optional, since 0.37: where the plan sits on a fixed ladder, highest first: `500`, `200`, `api`, `100`, `80`, `50`, `30`, `20`, `15`, `10`, `8`, `5`, `3`, `free`. A subscription is placed by its monthly price in US dollars; `api` is a pay-per-use key; `free` is a free plan. Core drops any other value, and the field from an extension below 0.37, as if it were absent. A later version may add values within the same minor version (`15`, `8` and `5` were added after 0.37), so a reader treats a value it does not know as absent. |
| `plan_ends_at` | Optional, since 0.10: when the subscription ends, in Unix seconds. Omitted when unknown. |
| `limits` | The plan's limits: usage windows, allowances and balances. At most 1000. |
| limit `id` | Names the limit within the extension, the same on every call (`five_hour`, `weekly`). Required, unique in the list. |
| limit `label` | For people, in English (`5-hour limit`, `Weekly limit`). |
| limit `used_percent` | The share used, from 0 to 100. |
| limit `used`, `limit`, `remaining` | Amounts, in `unit`. |
| limit `unit` | What the amounts count: `requests`, `tokens`, `credits`, `usd`, or the provider's own word. |
| limit `unlimited` | True when the limit does not run out. |
| limit `resets_at` | When it resets, in Unix seconds. |
| limit `window_seconds` | The length of its usage window. |
| limit `models` | The models it applies to, when not all of the account's. |
| `resets` | Optional, since 0.57: the [banked resets](#banked-resets) the account holds. At most 100. |
| limit `paid` | Optional, since 0.63: `true` when the limit counts paid use past the plan's own limits, such as Claude's Extra Usage, a Codex credit balance or an xAI prepaid balance. A `paid` limit is never a plan limit: being used up, it holds nothing back, and it is not a window `soonest-reset` ranks by. It has room when it shows `used_percent` below 100, `remaining` above 0 or `unlimited`; a limit with none of these, such as one switched off, has none. Core leaves an account out of a model's routing while that model's plan limits are used up and a `paid` limit has room, until the plan limits reset, unless the account's `spend_paid_usage` is on. A limit that is not a plan limit of the model (`feature`, `unlimited`, one with another model's `models`, or with no future `resets_at`) does not count as used up. |
| limit `note` | Optional, since 0.63: a short sentence for people about the limit, such as why a paid limit is off; at most 200 bytes, and core drops a longer one. |
| limit `feature` | Optional, since 0.19: `true` when the limit counts a feature of the plan (code review, another app's allowance, a credit pool for one product) rather than the account's requests to its models. A feature's limit lists no `models`. |
| `raw` | The provider's replies the quota was read from, as one JSON object, for what `limits` has no place for. |

Every field of a limit but `id` is optional; report what the provider gives.

Core's routing reads `limits` to check a block it keeps on an account after a refusal: a limit with
a `resets_at` to come that is used up (`used_percent` 100, or `remaining` 0) keeps the block until
it resets, if it covers the block. A limit covers the whole account unless it says otherwise: one
with `models` covers only blocks on those models, and one with `feature` covers none. So a limit
that counts only some of the account's requests must say so, with `models` when the extension can
name them and `feature` when it counts a feature, or core may keep the whole account out until it
resets.

Read the quota from the provider's own usage endpoint for the account's subscription, with the same
client identity (user agent and the like) the extension uses for the account's requests, and never
with a request that spends from the plan (a generation). An account that has no plan or balance to
report (for example, an API key on a provider with no usage endpoint) answers with code
`unsupported` and scope `credential`. Core removes the account's credential from every string and
from `raw`, as from every other reply.

### Quota from replies

Since 0.51. Many upstreams say in every reply how much of the account's plan is used, such as in
rate-limit headers or a stream event. An extension that reads them puts what the reply showed in
`account_quota` on that reply's `response.start`, `finish` or `error` event, in the shape of a
[`quota.result`](#quota)'s `quota` without `raw`:

```json
{"type": "response.start", "response": {"id": "msg_1", "model": "claude-sonnet-4-5"},
 "account_quota": {"limits": [{"id": "five_hour", "label": "5-hour limit", "used_percent": 43, "resets_at": 1794268800, "window_seconds": 18000}]},
 "account_quota_at": 1794250800123}
```

`account_quota_at` is when the extension read what `account_quota` shows, such as when the
upstream's headers arrived, in Unix milliseconds; the earliest such time when the report joins
several reads. A reply's event can come long after its headers, when the extension reads the whole
body first, and in that time a refusal can put the account in a quota block: core keeps a block
that started after `account_quota_at`, and ends or moves only one that started before it. Core
ignores the report when its last reading of the account is newer than `account_quota_at`, and gives a
reading it takes that time as its `fetched_at`. Without `account_quota_at`, or with a time after
core takes the event, core uses the time it takes the event.

It may hold only some of the account's limits: core replaces each limit of the same `id` in its last
reading of the account and keeps the rest, and keeps the reading's `plan`, `plan_tier` and
`plan_ends_at` unless `account_quota` sets them. So a limit sent here must have the `id`, `label`,
units and window the extension's `quota` operation gives the same limit, and a window its
`resets_at`: core replaces the whole limit, so a window the reply showed without a reset would wipe
the reset core holds; leave such a window out. Core checks it as it
checks a `quota.result` (an entry without `id`, or an amount that is not a number, drops the whole
report, not the reply), removes the account's secrets from it, takes it out of the event before
anything else reads the event, and uses it as any other reading: it shows in the account list and
in `quota.get`, ends a quota block it shows room for, publishes `quota.updated` when it changed
something, and is kept on disk with the others. Core ignores `account_quota` on any other event and
from an extension below 0.51. With a reply keeping an account's reading fresh, core does not read
that account's quota until a window it showed has reset or the reading is old (see
[config.md](config.md), `routing.quota_refresh_ms`). Put in it only what the account's own plan
shows; a pay-per-use key's per-minute limits are not a plan's quota. The Go SDK's
`Stream.Quota` holds a report and sends it on the reply's next `response.start`, `finish` or
`error` event, the error a handler returns included, with the time of the first call since the
last report as `account_quota_at`.

### Banked resets

Since 0.57. A banked reset is something an account holds and a person may spend to reset some of its
limits, such as a Codex rate-limit reset credit, a Claude reset grant or an Antigravity banked quota reset. pluxy shows the resets in the account's
[quota](#quota) reading and spends one only when a person asks through the management API
(`POST /accounts/{id}/resets/use`, [management-api.md](management-api.md)). Routing, background
checks, hooks and host calls never spend one: the only caller of `use_reset` is that route. Core
calls it again only once, with the same `request_id`, when the provider refused the account's
credential (`auth`) and core renewed it.

A quota reading lists each reset in `resets`:

| Field | Meaning |
| --- | --- |
| `id` | Required, 1 to 256 bytes: the provider's name for the reset, sent back unchanged in `use_reset`. |
| `label` | Optional: its name for people, such as `Full reset`. |
| `left` | Optional: how many uses it has left. Absent means 1. |
| `expires_at` | Optional, in Unix seconds: when it can no longer be used. |
| `usable` | `true` when it can be used now. |
| `reason` | Optional, when not usable: why, for people. |
| `clears` | Optional: the `id`s of the limits it resets. |

Core refuses a reading with more than 100 resets, or a reset whose `id` is empty or over 256 bytes,
as `extension_protocol`, removes secrets from the strings as from a limit's, and drops every reset
from an extension that reports `protocol_minor` below 57. A reading a reply showed keeps the resets
of the last reading core asked the provider for. The quota history keeps no resets.

Core sends `use_reset` only to an extension that reports `protocol_minor` 57 or more and lists
`use_reset` in `operations`:

```json
{"type": "call", "id": "c-4", "op": "use_reset", "account": {...}, "reset": {"id": "<reset id>", "request_id": "<idempotency key>"}}
```

`request_id` is 8 to 64 bytes of `A-Za-z0-9-`. The extension sends it to the provider as its
idempotency key, so the same `request_id` again never spends a second reset. The reply is one frame,
`reset.result`, or an `error`:

```json
{"type": "reset.result", "reset_result": {"outcome": "used", "message": "limits reset: 2"}}
```

| `outcome` | Meaning |
| --- | --- |
| `used` | The reset was spent and limits were reset. |
| `already_used` | This `request_id` was already spent: the same as `used`. |
| `not_needed` | Nothing needs a reset now; nothing was spent. |
| `unavailable` | The reset cannot be used (none left, expired, not eligible, cooling down); nothing was spent. |

`message` is optional: one line for people, at most 300 bytes, which core redacts and cuts to that
size. Any other `outcome` is `extension_protocol`. An `error` frame means the outcome is unknown:
the provider may or may not have spent the reset, and the client may send the same `request_id`
again. An extension that cannot use resets for the account (a key with no plan) answers code
`unsupported`. The conformance kit never calls `use_reset`, since it has effects; it checks that an
extension listing it reports `protocol_minor` 57 or more and that the resets of its quota reading
have distinct ids. In Go, set `sdk.Extension.UseReset`.

### `endpoint`

Since 0.7. A client request to one of the provider's endpoints beyond generation, which core
passes to an account's extension. Except for core-built bodies below, core reads nothing of it
but the model, and the extension writes the reply's body. Core sends it only to an extension whose describe reports
`protocol_minor` 7 or more and lists `endpoint` in `operations`; for any other, core treats the
account as one that does not serve the endpoint.

The call carries `account` and `request` as `generate` does. The request has no items: `model`
is the body's `model` (renamed for the account and without its thinking suffix, which is in
`options.thinking_suffix`, as for `generate`; empty for an endpoint that takes no model, when the
body names none), and `native` holds the body (the client's, or core-built as below) and headers,
with `native.format` naming the endpoint:

| `native.format` | Client route | Body |
| --- | --- | --- |
| `openai.responses.compact` | `POST /v1/responses/compact` (and `/backend-api/codex/responses/compact`) | A Responses request; the reply is one JSON object. Core refuses `"stream": true` itself. |
| `openai.responses.input_tokens` | `POST /v1/responses/input_tokens` | A Responses token-count request; the reply is `{"object":"response.input_tokens","input_tokens":N}`. OpenAI-compatible accounts on the Responses wire and Codex API-key accounts send it to their upstream; when no account can count, including when the model's only accounts are of extensions that do not list this format (such as Claude, Gemini or xAI accounts), core answers with its estimate, as it does for the other count routes. |
| `codex.models` | `GET /v1/models?client_version=<version>` | A body core builds (see [`codex.models`](#codexmodels) below); the reply is one JSON object in the Codex catalog shape. |
| `codex.alpha_search` | `POST /v1/alpha/search` (and `/backend-api/codex/alpha/search`) | Codex's search request, in Codex's own shape; the reply is one JSON object. Its `model` is optional: a request without one is sent to any account, with `request.model` empty. |
| `openai.images.generations` | `POST /v1/images/generations` | An Images API request; the reply is one JSON object, or server-sent events when it asks for `"stream": true`. Core refuses a request without a `prompt` and names `gpt-image-2` as the model when it names none. Gemini accounts translate a generation to one `:generateContent` call and send it without the fields Gemini has no setting for (the values an edit refuses, below): each is a dropped loss on the reply's `translation`, which core logs; under `drop_policy` `reject` they refuse it before any upstream call, as a retryable `unsupported` for the credential whose `dropped` names the fields. |
| `openai.images.edits` | `POST /v1/images/edits` | As for generations. A `multipart/form-data` edit arrives in its JSON form: each field a member (`n`, `output_compression` and `partial_images` as numbers, `stream` as a boolean, `mask[file_id]` and `mask[image_url]` inside `mask`, `markup[file_id]` and `markup[image_url]` inside `markup`), the image files (`image[]`, else `image`) added to `images` as `{"image_url": "data:..."}`, the mask file as `mask.image_url` and the markup file as `markup.image_url`. Core refuses a form without an image file. Served by OpenAI-compatible, Codex, Gemini and Antigravity accounts. Gemini and Antigravity accounts translate an edit to one `:generateContent` call (Antigravity's in its Cloud Code envelope), the images as inline data before the prompt, read `size` as for generations and, as for generations, refuse `n` above 1 and streaming; a `mask` or `markup`, a `file_id` and an image that is not a base64 data URL of an image type are refused as invalid requests; an `input_fidelity` other than `low`, a `quality` other than `auto`, a `background` other than `auto` or `opaque`, an `output_format` other than `png`, a `moderation` other than `auto` and a `response_format` other than `b64_json` are refused as retryable `unsupported` for the credential, so another account can serve the edit, as is an edit whose request is over the 20 MB inline limit (the images come back as `b64_json`). |
| `openai.audio.speech` | `POST /v1/audio/speech` | A JSON speech request whose body core passes unchanged, and whose reply is binary audio in the upstream's `Content-Type` (and, from an OpenAI-compatible account, its status and `Content-Disposition`; see `response.raw`). Served by OpenAI-compatible accounts and OpenAI API keys on the Codex extension (passthrough), Gemini accounts (translated to `:generateContent` for `pcm` and `wav`; other formats and unsupported fields answer retryable credential-scoped `unsupported`) and xAI accounts (translated to xAI's `POST /tts` on the official API, never the Grok CLI proxy, for `mp3`, `wav`, `pcm`, `mulaw` and `alaw`; streaming and other formats answer the same `unsupported`). The reply's body pieces are base64-encoded; core decodes them in order, and a piece need not end on a whole base64 group. A `text/event-stream` reply is text and is not base64-encoded. |
| `openai.audio.transcriptions` | `POST /v1/audio/transcriptions` | A transcription request whose `multipart/form-data` body arrives in its JSON form: each field a member, repeated fields as lists, and the uploaded `file` as `{"filename": "...", "content_type": "...", "data": "<base64>"}`. Served by OpenAI-compatible accounts and OpenAI API keys on the Codex extension (rebuilt as multipart passthrough), Gemini accounts (translated to `:generateContent` inline audio for `json` and `text` within Google's 20 MB inline limit; timestamp/diarization formats and unsupported fields answer retryable credential-scoped `unsupported`) and xAI accounts (rebuilt as xAI's `POST /stt` on the official API and answered as `json`, `text` or `verbose_json` with the words xAI timed; `srt`, `vtt`, streaming and speaker or log-probability fields answer the same `unsupported`). The reply is the upstream's JSON, text or event-stream body under its `Content-Type` (and, from an OpenAI-compatible account, its status and `Content-Disposition`; see `response.raw`); it is not base64-encoded. Core refuses a request without the file. |
| `openai.audio.translations` | `POST /v1/audio/translations` | As for transcriptions, with the same JSON form and reply. Served by OpenAI-compatible accounts, OpenAI API keys on the Codex extension and Gemini accounts (translated as a transcription is, with an instruction to translate into English and the same formats, limit and refusals); xAI accounts leave it unserved (retryable credential-scoped `unsupported`). |
| `openai.embeddings` | `POST /v1/embeddings` | An OpenAI Embeddings API request, served by OpenAI-compatible accounts whose wire is Chat or Responses, by OpenAI API keys on the Codex extension, by Gemini accounts and by xAI accounts (whose API-key accounts list the models of xAI's `/v1/embedding-models`); the reply is one JSON object. The client's `User-Agent` is in `native.headers` (`user-agent`). |
| `gemini.embed_content` | `POST /v1beta/models/{model}:embedContent` (and `/v1/models/{model}:embedContent`) | Since 0.36. A Gemini `EmbedContentRequest` JSON body (the model comes from the URL path and is placed in `request.model`), answered with one `EmbedContentResponse` JSON object. Core sends it only to an extension whose describe reports `protocol_minor` 36 or more (skipping older extensions with a retryable unsupported error). Served by Gemini accounts (passthrough on Gemini API; translated on Vertex AI) and OpenAI-compatible accounts (translated to `POST {base_url}/embeddings` on Chat or Responses wires; passthrough on a Gemini wire). Google's clients may send the client key in `x-goog-api-key` or `?key=`. |
| `gemini.batch_embed_contents` | `POST /v1beta/models/{model}:batchEmbedContents` (and `/v1/models/{model}:batchEmbedContents`) | Since 0.36. A Gemini `BatchEmbedContentsRequest` JSON body (the model comes from the URL path and is placed in `request.model`), answered with one `BatchEmbedContentsResponse` JSON object. Core gates it on `protocol_minor` 36 or more and routes it as for `gemini.embed_content`. |
| `gemini.interactions` | `POST /v1beta/interactions` (and `/v1/interactions`) | Gemini's Interactions API request, in Google's own shape; the reply is one JSON object, or server-sent events when it asks for `"stream": true`, which the extension sends with each event's name. The request names a model or an agent: core refuses one that names both or neither, a `stream` that is not a boolean, and a body that is not JSON, removes a `models/` prefix from the model, and sends a request with an agent and no model to any account whose extension's payload channel is `gemini`, with `request.model` empty. Core sends every `gemini.interactions` request only to accounts of the extensions whose payload channel is `gemini`. The client's `Api-Revision` header is in `native.headers` (`api-revision`). Google's clients may send the client key in `x-goog-api-key` or `?key=`. |
| `gemini.rest` | Gemini's account-bound resources, under `/v1beta` and `/v1` (a `/v1` path only for a Google client, one that sends `x-goog-api-key`, `x-goog-api-client` or `?key=`; any other client's request there is a 404 as before, except on `GET /v1/files`, `GET` and `DELETE /v1/files/{id}`, `GET /v1/batches` and `GET /v1/batches/{id}`, which are then `openai.rest` calls): `GET` and `POST /cachedContents`, `GET`, `PATCH` and `DELETE /cachedContents/{id}`, `GET /files`, `GET` and `DELETE /files/{id}`, `GET /batches`, `GET` and `DELETE /batches/{id}`, `POST /batches/{id}:cancel`, `POST /models/{model}:batchGenerateContent` and `:asyncBatchEmbedContent`, `GET` (with `?stream=true`, server-sent events) and `DELETE /interactions/{id}`, `POST /interactions/{id}/cancel`, `GET /operations/{name}`, and file uploads, `POST /upload/v1beta/files` (and `/upload/v1/files`). File search stores are not served. | A body core builds: `{"method": "GET", "version": "v1beta", "path": "cachedContents/abc", "query": {...}, "body": null}`, with the client's method, the API version, the path after it, the query without `key`, and the client's JSON body or `null`. Every such call goes only to accounts of the extensions whose payload channel is `gemini`. A call whose path names a model, or a `POST /cachedContents` whose body names one, routes by that model with `request.model` holding it; the extension puts the account's name for the model in the path and in the body's `model` and `batch.model`. Any other call has no model: core sends it to the account it remembers for the resource the path names, else to every account in turn, of every credential kind. When the account core remembers is turned off or waits for a sign-in, the call fails without asking any other account, and core keeps the resource on that account; when that account no longer exists, or routing sends it no requests (it only shows its quota, or has weight 0 under the `weighted` strategy), core forgets the resource and tries every account. The extension sends the call to `{base_url}/{version}/{path}` with the account's key (and, for `interactions/...`, the client's `Api-Revision` from `native.headers`) and answers Google's JSON body, or its server-sent events with each event's name, or, for a reply that is neither JSON nor text (a file's bytes from `GET files/{id}:download?alt=media`), Google's bytes as base64 body pieces with Google's `Content-Type` and `Content-Disposition`, as for `openai.rest`. On a named resource, Google's 404 `NOT_FOUND` or 403 `PERMISSION_DENIED`, and a Vertex AI account, answer retryable credential-scoped `unsupported` (carrying Google's status and body for Google's answers), which neither cools nor blocks the account; when no account serves the call and one of them answered Google's 404 or 403, the client gets the last such answer in Google's shape, even when a later account (a Vertex AI one) refused the call without a status. Core remembers, in the store that also holds the `openai.rest` and video bindings (at most 10 000 in all, the least recently used go first, kept in `state/bindings.json` across a restart), and for a file at most 48 hours unless Google's reply gives its expiry, the account of each resource name a reply carries (`name`, `file.name`, the `name` of each item in a list, an Interactions reply's `id`) and of each named resource a call reached, and forgets one a `DELETE` removed. A list goes to one account and shows that account's items only. An upload's call has `"path": "files"` and an `upload` member, `{"url": "...", "data": "..."}`: `data` is the request's raw bytes in base64 (a multipart body, or a resumable upload's chunk), and `url` is Google's upload URL a chunk goes to, empty for a multipart upload and for the request that starts a resumable one, whose JSON metadata is the call's `body`; the client's `X-Goog-Upload-Protocol`, `-Command`, `-Offset`, `-Header-Content-Length`, `-Header-Content-Type` and `Content-Type` headers are in `native.headers`. The extension sends it to `{base_url}/upload/{version}/files`, or to `url` when that is on the account's `base_url`, and answers one JSON object, `{"status", "url", "size_received", "chunk_granularity", "body"}`: Google's `X-Goog-Upload-Status`, `-URL`, `-Size-Received` and `-Chunk-Granularity` headers and its JSON body, or `null`. Core answers the start with its own upload URL, `<the client's scheme and host>/upload/{version}/files?upload_id=<random id>`, remembers which account and Google URL the id stands for (in memory, at most 10 000 open uploads, for 7 days), and sends each chunk to that URL on that account; a chunk to an open upload id is served without a client key, as Google serves one. A multipart upload, or a resumable upload's final chunk, teaches core the account of the file its reply names. A Gemini `generateContent`, `streamGenerateContent` or `countTokens` request whose `cachedContent` or `fileData.fileUri` names a cache or a file, and a `gemini.interactions` request whose `previous_interaction_id` names an interaction, go only to accounts of the extensions whose payload channel is `gemini`, whether core remembers the name or not: another extension's account cannot be relied on to use the name, and might answer without the cache, file or interaction. This leaves out an OpenAI-compatible account on the Gemini wire too, whose payload channel is `openai`. When no such account serves the model, or the client pins an account of another extension, the client gets 404 saying only an account that serves the Gemini API can use the name. Such a request whose `cachedContent` names a cache core remembers, or whose `fileData.fileUri` names a remembered file (`files/{id}` or `https://generativelanguage.googleapis.com/{version}/files/{id}`), and a `gemini.interactions` request whose `previous_interaction_id` names a remembered interaction, goes to that account alone when every name it uses that core remembers is on that one account, unless the client pins one itself (when that account no longer exists or routing sends it no requests, core forgets the names and routes the request as it would any other; when it is turned off or waits for a sign-in, core routes the request as it would any other and keeps the names on that account); once an account serves such a request, core remembers the names it used on that account. The Gemini extension answers Google's 403 or 404 to such a request with retryable credential-scoped `unsupported` when the error names the cache or the file (or, for an Interactions request with a `previous_interaction_id`, is a 404 that does not name the model), so routing tries the next account before any byte reaches the client, and the account is neither cooled nor blocked; any other 403 stays the account's permission error. Google's clients may send the client key in `x-goog-api-key` or `?key=`. |
| `xai.videos.generations` | `POST /v1/videos/generations` | xAI's video generation request, in xAI's own shape, as the client sent it; the reply is xAI's one JSON object, `{"request_id": "..."}`, which core reads to send later polls of the job to the account that made it. Core names `grok-imagine-video` as the model when the body names none. The client's `X-Idempotency-Key` header is in `native.headers` (`x-idempotency-key`). Core itself makes one job per idempotency key: a video create (this, `xai.videos.edits` and `.extensions`, and `POST /v1/videos` and `/v1/videos/{id}/remix`) with an `X-Idempotency-Key` or `Idempotency-Key` header of at most 255 bytes, from the same client key to the same path with the same key and the same body (a multipart body is compared without its boundary, which a client picks anew for each send), gets the first create's reply again, with its status and `Idempotent-Replayed: true`, for 24 hours; one that arrives while the first is still running waits for it, and one with another body is refused with 422. The first create runs to its end even when its client goes away, so a client that timed out and retries gets the job it already made. A reply that may have made a job is kept that way: a 2xx, or a failure after an account was asked that routing counts as possibly run (the upstream did not answer after the create was sent, a timeout, the extension crashing). Any other failure is forgotten, so a retry creates again. A retry that is cancelled while it waits gets a cancelled error. Core keeps these replies in memory only (at most 10 000, the oldest dropped first, each at most 64 KiB), so a restart forgets them. A create that fails once any of it may have reached xAI (a timeout before the reply) is not retryable, so core sends it to no other account; one whose connection failed before anything was written is. |
| `xai.videos.edits` | `POST /v1/videos/edits` | As for generations, but also served by OpenAI-compatible accounts on a Chat or Responses wire, which send the body as it came to `POST {base_url}/videos/edits`, a `model` in it renamed to the account's name for it; the reply is the upstream's JSON object, from which core remembers the job by its `request_id`, or else its `id`, and in which core points a `polling_url` or `unsigned_urls` entry at itself (see `openai.rest`), under the upstream's status (see `response.raw`). A body that names a `video.id` goes to that video's account when core knows it; when that account no longer exists, or routing sends it no requests (it only shows its quota, or has weight 0 under the `weighted` strategy), core forgets the video and routes the body as it would any other. When such a body names no model, core adds no default: it is routed by the model the video was made with, or to any account when core has none for it; when the video's account no longer lists that model, it goes to that account with no model. An account that does not have the video, or whose host does not offer the endpoint (404 or 405), answers a retryable, credential-scoped `unsupported` error as for `openai.rest`. An xAI account answers a 404 on an edit or extension that is not about the model the same way, so a search for a video core does not know goes on to the next account; a call pinned to that account gets the 404. |
| `xai.videos.extensions` | `POST /v1/videos/extensions` | As for edits, to `POST {base_url}/videos/extensions`. |
| `xai.videos.retrieve` | `GET /v1/videos/{request_id}` | A body core builds, `{"request_id": "..."}`, with `request.model` empty; the reply is the upstream's JSON status object, in which core points a `polling_url` or `unsigned_urls` entry at itself (see `openai.rest`) and passes everything else as it came, under the upstream's status (see `response.raw`), except that an xAI account answers a `video_` id (a job made by `POST /v1/videos` or a remix) in OpenAI's Video shape. xAI accounts serve it, and OpenAI-compatible accounts on a Chat or Responses wire (`GET {base_url}/videos/{id}`). Jobs made by `POST /v1/videos` are polled here too. A job lives on the account that made it: core sends the poll to that account when it knows it, and otherwise to each account in turn, of every credential kind, among the extensions that serve it (`endpoint_formats`). An account the job is not on answers a retryable, credential-scoped `unsupported` error with `status` 404 (xAI's error body in `raw`); core does not hold that against the account, and when every account answers so, the client gets 404 with that body when it is in xAI's shape, and otherwise in OpenAI's error shape. An account that fails for a reason of its own (its extension is out of service, an upstream 500) does not end that search either; when no account then has the job, the client gets that failure, not 404. When the account core knows for the job is turned off or waits for a sign-in, the poll fails without asking any other account, and core keeps the job on that account; when that account no longer exists, or routing sends it no requests (it only shows its quota, or has weight 0 under the `weighted` strategy), core forgets the job and asks each account in turn. |
| `openai.rest` | `POST`, `GET /v1/files`; `GET`, `DELETE /v1/files/{id}`; `GET /v1/files/{id}/content`; `POST /v1/uploads`; `POST /v1/uploads/{id}/parts`, `/complete`, `/cancel`; `POST`, `GET /v1/batches`; `GET /v1/batches/{id}`; `POST /v1/batches/{id}/cancel`; `GET`, `DELETE /v1/responses/{id}`; `POST /v1/responses/{id}/cancel`; `GET /v1/responses/{id}/input_items`; `POST`, `GET /v1/videos`; `DELETE /v1/videos/{id}`; `GET /v1/videos/{id}/content`; `POST /v1/videos/{id}/remix`; `POST /v1/responses` (and `/responses`, `/backend-api/codex/responses`) with `"background": true`. From a Google client, `GET /v1/files`, `GET` and `DELETE /v1/files/{id}`, `GET /v1/batches` and `GET /v1/batches/{id}` are `gemini.rest` calls instead. | A call on one of OpenAI's account-bound resources, in a body core builds: `{"method": "GET", "path": "files/file-abc/content", "query": "...", "body": {...} \| null, "raw": {"content_type": "...", "data": "<base64>"}}`. `method` is the client's; `path` follows `/v1/`, with no leading slash, and each id in it is one escaped path segment (core refuses an id that is empty, longer than 512 bytes, `.` or `..`, or holds `/` or `\`); `query` is the client's raw query string. `body` is the client's JSON body, or `null`; a body that is not JSON (a multipart upload) is in `raw`, its `Content-Type` and its bytes in base64, byte for byte. `request.model` is the JSON body's `model` or a multipart `model` field, and empty otherwise (any account then serves the call); `request.stream` is true for `"stream": true` or `?stream=true`. The reply is the upstream's body under its `Content-Type`: one that is neither JSON nor `text/*` (file content) goes as base64 pieces, and server-sent events pass through with no keep-alive comments. Core answers with the upstream's 200, 201, 202 or 204 and passes its `Content-Disposition` (see the `status` and `headers` fields of the reply's `response.raw`; any other 2xx goes as 200). Core remembers the account that made or found each file, upload, batch, stored response and video (and the files a batch names, and the file a completed upload made), also across a restart (`state/bindings.json`), and sends later calls on it to that account (when that account no longer exists, or routing sends it no requests, because it only shows its quota or has weight 0 under the `weighted` strategy, core forgets the id and treats it as one it does not know); a call on an id core does not know goes to each account in turn, of every credential kind, among the extensions that serve `openai.rest` (`endpoint_formats`) (a `GET` goes on past an account that fails for a reason of its own, and when no account then has the id the client gets that failure), and a `DELETE` that succeeds forgets the id. A batch whose `input_file_id` core knows goes to that file's account. `POST /v1/videos` and `/v1/videos/{id}/remix` with an idempotency key are answered once per key, as `xai.videos.generations` says. Videos are in OpenAI's shape, as OpenAI-compatible hosts still serve it (OpenAI shut its own Videos API down on 2026-09-24): core remembers each video created, listed or remixed, until its `expires_at` when the reply gives one in Unix seconds and for 24 hours otherwise, and a create whose `previous_job_id` (OpenRouter) or `input_reference.file_id` in a JSON body core knows goes to that account. In a multipart create only the `model` field is read, so it does not pin, and the model is not renamed to the account's name for it. The status of a video is `GET /v1/videos/{id}`, which is `xai.videos.retrieve`. In a JSON reply to a video call (`POST /v1/videos` and `/v1/videos/{id}/remix`, `GET /v1/videos` and a video's status, and `xai.videos.edits` and `.extensions`; not a video's content, files, uploads, batches or responses, whose JSON passes byte for byte), core points each `polling_url` and each `unsigned_urls` entry (OpenRouter's) at itself when its path is `/videos/{id}`, or `/videos/{id}/content`, for the same object's `id`, in the object itself or in each element of its `data`: everything before `/videos/{id}` becomes `<scheme and host the client reached core by>/v1`, and the query and fragment stay, so a client that follows the URL polls or downloads through core with its own key, not on the upstream host with a credential it should not send there. The scheme is `https` when the request came over TLS or the first entry of `X-Forwarded-Proto`, from any caller, is `https` (it never turns `https` into `http`), and the host is the request's `Host`, or the `X-Forwarded-Host` of a `trusted_proxies` entry; a core served under a path prefix gives URLs without the prefix, as for the Gemini upload URL, and a request with no `Host` gets the reply as it came. A URL for another id, with another path (or one that climbs out with `..`), without a scheme and host, an `id` core would refuse in a path, or a reply past the size core buffers is left as it came, and so are the signed `urls`, which work without a key. An xAI account serves OpenAI-shaped videos too: a create (multipart or JSON; `seconds` becomes xAI's `duration`, `size` its `aspect_ratio` and `resolution`, `input_reference` its `image`, and a JSON body's other members pass through, while a multipart body's other fields other than `aspect_ratio`, `resolution` and `duration` are dropped) calls xAI's generations endpoint and answers OpenAI's Video object with the id `video_` followed by xAI's `request_id`; the status of a `video_` id is answered in OpenAI's shape; content downloads the finished video from the URL xAI gives, with neither the account's key nor its headers, and only the `video` variant; delete confirms the job is on the account and answers it deleted, though xAI has no delete, so the job stays on xAI until it expires; remix sends the finished video's URL to xAI's edits endpoint; list is not served. A Responses request with `"background": true` is not a generate call: core sends it as this call, with `path` `responses` and the client's body, routed by its model, to the account that holds its `previous_response_id` when core knows it, and remembers the account for the reply's `id` (for a streamed create, the first event's `response.id`). Only an account on a Responses wire serves it; one on a Chat wire answers a retryable, credential-scoped `unsupported` error with no `status`, and when every account answers so, the client gets 400 saying no account can serve a background response. `GET /v1/responses/{id}?stream=true&starting_after=N` passes the upstream's events through. An account the resource is not on, or whose host does not offer it (404, or 405 on a call that names no id), answers a retryable, credential-scoped `unsupported` error with the upstream's `status` and its body in `raw`; core does not hold that against the account, and when every account answers so, the client gets that status and the upstream's message in OpenAI's error shape. Served by OpenAI-compatible accounts on a Chat or Responses wire and by OpenAI API keys on the Codex extension. Every other Codex account, a ChatGPT subscription or a Sign in with ChatGPT one, answers any of the formats that this row and the `openai.embeddings` and `openai.audio.*` rows list with a retryable, credential-scoped `unsupported` error with no `status`, before any upstream call. Generate calls use the same bindings: core remembers the account for the id of a Responses reply when that account passed the client's body through (`translation.passthrough` on `response.start`) and the client did not send `"store": false`, and a Responses request, compaction or input token count whose `previous_response_id` core knows goes to that account, as one naming files core knows does (when every id it names is on one account, and the client named no account). An OpenAI-compatible upstream that answers such a request 400 or 404 about its previous response (`code` `previous_response_not_found`, `param` `previous_response_id`, or, when the error names no other `param`, the field or the id in the message, as OpenRouter's refusal of the field does) answers the same retryable, credential-scoped `unsupported` error, so routing tries the next account; when every account answers so, the client gets the last upstream's status and message in OpenAI's error shape, and core makes no input token estimate once any account has answered so. Once an account has answered so about a request's `previous_response_id` or a file the request names (or with a 400 whose `param` is `previous_response_id`), core sends that request to no account of another extension, which might drop the field and answer with only the new turn and cannot use an OpenAI file id either, and gives the client that answer instead; it sends it on to the extension's other accounts with `drop_policy` `reject`, and a refusal from one of them reaches the client as that answer too. An account that cannot continue a stored response answers a Responses request, compaction or input token count that names a `previous_response_id` with a retryable, credential-scoped `unsupported` error with no `status`, `provider_code` `previous_response_not_found` and OpenAI's error body in `raw`, before any upstream call and under either `drop_policy`, so routing tries the next account and no account answers only the new turn; when every account answers so, the client gets 400 `previous_response_not_found` asking for the whole conversation without the field. An OpenAI-compatible account on a Responses wire, an OpenAI API key on the Codex extension, an xAI API key and every Kimi and Meta account (which send a Responses request to their upstream's own Responses API) pass the field on; a ChatGPT or Grok sign-in, an OpenAI-compatible account on a Chat, Messages or Gemini wire and every account of the other extensions refuse. An extension built on the SDK says which of its accounts pass it on with `sdk.Extension.StoredResponses`. On an account that continues one, the SDK turns an upstream's 400 or 404 whose `code` is `previous_response_not_found` or whose `param` is `previous_response_id` into the same retryable, credential-scoped error with the upstream's `status`, as for an OpenAI-compatible upstream above. Core does not serve the follow-up routes under `/responses/{id}` or `/backend-api/codex/responses/{id}`, nor OpenRouter's `GET /v1/batches/{id}/results` or `DELETE /v1/batches/{id}`, Conversations, vector stores, containers, fine-tuning or stored chat completions: core's own router answers them 404, or 405 for a method a served path does not take. `/v1/videos/characters` is not served either (the path of `GET /v1/videos/characters/{character_id}` overlaps that of `GET /v1/videos/{id}/content` in core's router): `POST /v1/videos/characters` answers 405, `GET /v1/videos/characters/{character_id}` 404, and `GET /v1/videos/characters` is read as the status of a video with that id. |

Adding an endpoint format uses the existing version 0.7 operation and frames; it does not
require a new protocol minor version (as with `codex.alpha_search`, `gemini.interactions` and `gemini.rest`).

#### `codex.models`

- The presence of the `client_version` query key selects this endpoint, even with an empty value.
  The GET body is ignored.
- Core builds the body
  `{"client_version":"<version>","models":[{"name":"team/coding","upstream":"gpt-6.1-sol","display_name":"Coding","non_codex":true,"entry":{"slug":"gpt-6.1-sol",...}}]}`.
  It lists the accounts of the extension that serves the list (below) under their normal aliases,
  exclusions and prefixes, keeps the first mapping of a repeated public name, and sorts by public
  name. `display_name` is omitted when empty. `non_codex` is true when any other extension's account
  can also serve that public name, including an account with an unknown model list. Since 0.66,
  `entry` is the model's [`native` entry](#models) in the `codex.models` format, taken from the
  list of the first account of that extension whose list has one for `upstream`; it is omitted
  when no account has one (an API-key account's list has none).
- One direct call goes to the first enabled, usable account in account order whose extension lists
  `codex.models` in describe's `model_lists` (0.47), and it is that extension's accounts the body lists,
  carrying only its `account.id` (no settings or credential), with `request.model` empty. No
  routing reservation, cooldown, concurrency limit, credential renewal, result, rotation or usage
  event is involved. Catalog errors are returned without updating routing state, and are never
  retried. Core then adds an entry of its own, built from the model's served metadata (display name, context length, reasoning levels, image input), for every other chat model it serves that the reply has no `slug` for, after the extension's entries; models that do not answer chat (embeddings, images, audio) get none. Without such an account the catalog is those entries alone, and `{"models":[]}` when core serves no chat model.
- The extension returns one JSON object in the Codex catalog shape, `{"models":[...]}`: each
  model's `entry` (for a model without one, the extension's built-in template for `upstream`, and
  none when it has no template either) with its `slug` replaced by `name` and its `display_name`
  by the body's, when given, and its `upgrade.model` replaced by the public name of that upstream
  in the body (`upgrade` becomes null when the body names no such model), sorted by `priority`. It makes no upstream request or remote refresh.
  Reasoning levels the client's version does not know (`max` and `ultra` below 0.144) are removed
  from `supported_reasoning_levels`, and `default_reasoning_level` moves to a level that is left
  when the default was removed.
- For a model with `non_codex`, the extension clears `prefer_websockets`, `use_responses_lite`,
  `supports_reasoning_effort_updates`, `supports_search_tool` and an existing
  `supports_image_detail_original` to false, sets `service_tiers` to an empty array and
  `tool_mode` to `"direct"`, and sets `upgrade` and `availability_nux` to null. It leaves
  `apply_patch_tool_type` as the entry has it: with `freeform`, Codex offers `apply_patch` to the model, and where the
  account's upstream takes no custom tools core sends it as a function and turns the model's call back into the
  custom tool call Codex reads.

#### The reply

The reply is a stream of events as for `generate`, without items: `response.start`, whose
`response.format` is the endpoint's format and whose `response.raw` says how to send the body,
then any number of `native` events, each a JSON string holding the next piece of the body, in
order, then `finish`, with `usage` when the upstream reported it.

```json
{"type": "response.start", "response": {"id": "", "model": "", "format": "openai.responses.compact", "raw": {"content_type": "application/json"}}}
{"type": "native", "raw": "{\"object\":\"response.compaction\",\"output\":[...]}"}
{"type": "finish", "finish": {"reason": "stop"}, "usage": {"input_tokens": 120, "output_tokens": 30}}
```

| `response.raw` field | Meaning |
| --- | --- |
| `content_type` | The body's media type, which core sends as the reply's `Content-Type`. Required. With `text/event-stream`, core sends each piece to the client as soon as it arrives, less any end it holds back (below). |
| `status` | Optional, since 0.58: the upstream's status, such as the 202 OpenRouter answers `POST /v1/videos` with. Core answers with 200, 201, 202 or 204 as given (on a 204 it drops the body), any other 2xx as 200, and refuses a status outside 2xx, or one that is not an integer, as an `extension_protocol` error. Absent or 0 means 200, as does the status of an extension below 0.55, whose field core ignores. Only the OpenAI-compatible extension's passthroughs send it: `openai.rest`, the `xai.videos.*` calls it serves and `openai.audio.*`; every other reply is 200. Core builds a `gemini.rest` upload reply itself, so it is always 200, but a status outside 2xx there is refused too. |
| `headers` | Optional, since 0.58: an object of lower-case response header names to values. Core passes only `content-disposition` to the client (lower-case in this field, and exposed to browser clients under CORS), and ignores the other names and a value that is empty, is longer than 1024 bytes, or holds a byte below 0x20 other than a tab, or 0x7F. A `headers` that is not an object of strings is refused as an `extension_protocol` error, and an extension below 0.55's `headers` is ignored. The OpenAI-compatible extension sends the upstream's `Content-Disposition`. |

#### Secrets in the body

The body is text: send it as it should reach the client. Core removes the account's secrets from it
(its credential and the secrets in its `settings`, `proxy_url` and `headers`; see
[Secrets](#secrets)) as from `raw` fields, and reads the pieces as one text for the forms it
removes (as they are, escaped in JSON or a URL, base64; see [Secrets](#secrets)): a secret in one of
those forms that one piece ends partway through and the next goes on with is removed too. To do so,
core holds back the end of a piece until the next piece shows what it is:

- The end of a piece that could be the start of one of those forms: fewer bytes than the longest
  of those forms.
- A piece that ends partway through a form under 8 bytes that starts or ends with a letter, or
  less than 64 bytes after one with no byte between that ends the run around it (see
  [Secrets](#secrets)), so that core can tell whether the form stands inside a word: core holds
  back that whole piece and those after it, and passes each on whole once a later piece or the end
  of the body settles it. Once it holds more than 16 KiB, it passes the oldest pieces on, and such
  a form that is not yet settled is removed.
- When a secret could be part of a JSON number: a colon, bracket or comma at the end of a piece,
  with any spaces after it and the number that follows, if any (a run of digits, `-`, `+`, `.`,
  `e` and `E` that starts with a digit or `-`), when they take 64 bytes or fewer, so that a
  number holding the secret becomes `0` as a whole; where they start inside one of those forms,
  that form too. A longer number goes on to the client as it comes, held back only where it could
  be the start of a secret; a secret in it ends the number there, which becomes `0`, or the digits
  already sent, and the rest of the number is dropped, so a valid JSON body stays valid. A secret
  that starts inside any number and goes on past its end (a credential such as `31415926,xyzw`)
  can show the part after the number. Other text is not held back for this, such as the `e` that ends
  `there`.
- For a secret spelled with other escapes that core decodes (`\u0073` for `s`, `%73`,
  `\\u0073` in JSON quoted twice): an escape at the end of a piece that the next piece could
  complete (a backslash, `\u` with fewer than four hex digits, the first half of a surrogate pair,
  `%` with fewer than two hex digits), and the end of a piece that decodes to the start of a
  secret. Core never cuts a piece inside an escape. For this it holds back at most 12 bytes for
  each byte of the longest of those forms, and at least 768 bytes, which covers escapes of up to 11
  bytes for each byte of a secret (`\u005cu0073`), and runs of escapes nested by escaping the
  backslash again (`\\\\`, `\u005c\u005c`), which come through as they are. For one piece more
  it can hold back more, where the rest of a secret that began in what it had already sent goes on
  past the start of another (below).

Escapes core cannot follow within that limit:

- A start of a secret written with longer escapes (escapes of escapes, such as each character of
  `\u0073` escaped again, 36 bytes for each byte) is replaced with `[redacted]` whether it
  completes or not, together with what goes on with it in the decoded text up to the end of the
  secret it began; what follows that cannot go on with it comes through.
- Where an escape is nested so deep that core cannot follow what goes on with it within that
  limit, or where what follows it is so heavily escaped that core cannot tell what secrets it
  holds, core replaces instead what follows that could still be part of a secret or an escape:
  bytes of those kinds, up to the first other byte (such as a space or a comma), and no more than
  48 bytes past the length of the longest of those forms in a row without a backslash or `%`.
  Where it stops at that limit, a secret that began in what it replaced is replaced whole.

When a secret holds U+FFFD, core first reads each byte of invalid UTF-8 in the body as U+FFFD, as a
JSON decoder does.

Where holding back would change what core finds in the text whole (for example text so heavily
escaped that core replaces all of it with `[redacted]`), core sends at once all it has, redacted
whole, but for the end of what it would have held that this left as it was, which it goes on
holding back. It then replaces with `[redacted]` the rest of a secret that began in what it
would have held and that later pieces complete; what it sent of that start stays sent. It
replaces too the rest of an escape that began there and that later pieces complete, up to where
no escape or secret in the decoded text goes on: what the client got for that end may be
`[redacted]`, after which the client reads the rest of such an escape on its own. Where the text
after that is so heavily escaped that core cannot tell what secrets it holds, core replaces the
rest of the run of bytes that can be part of a secret or an escape instead.

Core sends what it still holds once the body ends with `finish`, and drops it
when the body breaks off with an error or is cancelled: the body is broken there anyway, and what
it held could be part of a secret.

Two limits remain; in both the secret is still removed:

- A number that, with what stands before it, takes more than 64 bytes and is cut between pieces may
  become `[redacted]`, or `0` followed by the rest of its digits, rather than `0`, which leaves
  the JSON invalid.
- Core reads as JSON each text that is JSON on its own, so where a cut makes a piece JSON on its own
  that the whole body is not (such as a JSON string), or the other way round, a number holding a
  secret may become `0` rather than `[redacted]`, or the other way round.

#### Errors in the reply

Except for the direct `codex.models` call above, an `error` before `response.start` is
routed as for `generate`: core tries another account when it is retryable, and otherwise answers
the client with an error in OpenAI's shape. An `error` after `response.start` ends the body where
it is; a `text/event-stream` body then gets a last `error` event. An account that does not serve
the endpoint (or does not serve it for this account's credential) answers with code
`unsupported`, scope `credential` and `retryable` true, so core tries another account.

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
| `settings` | Extension-specific settings, passed through as configured. |
| `credential` | The credential for this call (below). |
| `proxy_url` | Since 0.11, optional: the proxy every upstream request of this call goes through (below). Absent: no proxy. |
| `headers` | Since 0.12, optional: extra HTTP headers every upstream request of this call carries, an object of header name to value (below). Absent: none. |
| `timeouts` | Since 0.22, optional: upstream request limits in milliseconds (`header_ms`, `idle_ms`, `total_ms`; below). Absent: extension defaults. |

An extension only ever receives its own accounts: core stores each credential with the ID of the
extension that created it and never sends it to another.

A credential has a `kind` and the fields that kind uses:

| Field | Meaning |
| --- | --- |
| `kind` | `api_key`, `oauth`, or a kind of the extension's own. Core routes by it: without a fallback chain, a request moves only between accounts of one provider and one kind, so give a subscription's credential `oauth` (or a kind of your own) and a pay-per-use key `api_key`, whichever way the person signed in. |
| `api_key` | For `api_key`: the key. |
| `access_token`, `refresh_token` | For `oauth`: the tokens. |
| `expires_at` | When the access token stops working, in Unix seconds; absent when it does not expire or is not known. |
| `refresh_at` | When core should renew the credential, in Unix seconds. Absent: 5 minutes before `expires_at`. A provider whose tokens are best renewed well ahead (days, for some) sets it. |
| `data` | A JSON object of anything else the provider needs (an ID token, a service-account key, an account ID). Core stores it and passes it on without reading it. Every value in it is secret but those of the members the provider declares public (describe's [`credential`](#what-a-provider-declares)). |

A call may carry a [lease](#lease) in place of the stored credential: an access token or key and
the `data` calls need, with no refresh token. Make calls with it as with any other credential. Core
never sends a lease to `refresh`.

### Secrets

Every string in a credential except `kind` and the values of the `data` members the provider
declares public (describe's [`credential`](#what-a-provider-declares), since 0.54) counts as
secret: core removes each of them, in their
JSON, URL and base64 forms and as quoted in core's own messages, from everything a call sends
back, also where they are spelled with JSON or percent escapes nested up to 8 times, counted from
the text as it reaches core (in JSON, a string's own escapes are the first of those 8), so a text
is read to the same depth whole and in pieces. A string that holds invalid UTF-8 is removed as its
bytes are and with each invalid byte read as U+FFFD, as a JSON decoder reads it. A secret that holds
`"` is also removed where that `"` is the quote that starts or ends a JSON string: the part inside
the string becomes `[redacted]`, so a text that is JSON stays valid JSON when it reaches core in one
piece; in a body that reaches core in more than one piece, that quote can be removed with the
secret. Where such a secret runs across two JSON strings, only its spelling without escapes is
found. A string with whitespace before or after it is also removed without that whitespace, when
what is left is 8 bytes or more. In events, it removes them from `message`, `provider_code`, `dropped`,
every `raw` field, every `opaque` `data`, the response's `id`, `model` and `translation`, every
item's `call_id` and the finish's `raw_reason`, before passing them on. In the error's `code`
and `scope`, the response's `format`, the finish's `reason` and an opaque's `format`, a value
core defines is passed on as it is, and any other value that holds the credential is replaced
whole with `[redacted]`. Keep values that are not secret, especially short ones, out of the
credential. A form shorter than 8 bytes is removed only where it stands as itself: not where it
starts with a letter (`A` to `Z` or `a` to `z`) that follows a word of other letters, or ends with a
letter that another letter follows, so a one-letter key leaves `broke` as written. A letter spelled
with an escape (`\u0041`) or right after a `\`, a word that follows an escape (`%2Afoo`) or runs
into a `\` or `%` (`foo\n`, `foo%`), and a letter that is part of another of these forms, also where
that form is spelled with escapes, do not count as such letters. In a string of a text that is JSON,
an escape for a character other than a letter, `\` or `%` (such as `\"`, `\n`, `\t` or `\u002D`)
ends a word as the character itself does. Core keeps such a form inside a word only where the text
near it settles that, so that the same rule holds when the text reaches core in pieces. The run
around the form is the bytes on each side of it that are letters, digits, the other characters
escapes are written with (`\`, `%`, `"` and `/`), bytes of any form core removes, or bytes outside
ASCII; on each side it must end within 64 bytes of the form, at the start or end of the text or at
another byte, with no `\` right before that byte on the left. The run must be valid UTF-8 and hold
no `\` or `%`. Any other form in it must be a word of letters under 8 bytes, not only
`e` and `E`, that does not overlap the form, and then no form may hold `[` or `]`. The word (the
form with the letters next to it on both sides) must hold a character other than those of a JSON
number (digits, `-`, `+`, `.`, `e` and `E`), and a run of those characters at the form's start or
end must end inside the run. When a secret holds U+FFFD or invalid UTF-8, no form stays inside a
word. A body that reaches core in pieces (an endpoint's reply, a command's output) is judged by
the same rule on its bytes as they come, before core reads any JSON in it, so there an escape near
the word, such as `\n`, removes the form where the whole text read as JSON keeps it. Where core
gives up on a text (in JSON, on a string) because its escapes nest too deeply and replaces all of it
with `[redacted]`, a body in pieces can still keep such a form inside a word that no escape
reaches. In text that is not JSON on its own, a JSON number that holds a
secret becomes `0`, so the JSON in it stays valid. Where a longer secret starts in that number and
goes on past its end, the rest of it after the character that ends the number (and any spaces) is
replaced too, together with the rest of the next number by `0` when it starts that number. Where
that rest holds JSON punctuation (`"{}[]:,`), only the number becomes `0` when a secret lies wholly
inside it, and otherwise the whole secret is replaced with `[redacted]`. In JSON, each number is
judged on its own: one that holds a secret becomes `0`.

Core removes the secrets in the account's `settings` the same way: every value below a key named
like a secret (such as `api_key`, `password`, `*_token`, `accessToken` or `aws_secret_access_key`:
names are compared in lower case, with letters folded as core folds JSON keys (`ſ` is `s`),
whatever joins their words, or none, and may end in a number or a word such as `value` or `pem`),
header values about authentication or named like a secret in an object whose name holds `header`
(`extra_headers`, `headers_override`), and any URL with a user
name, password or query (a `base_url` with a token in it), or with a parameter named like a secret
in its fragment, as its management API hides them; of such a URL also its user name, its password,
the two together (in Basic form too) and the value of each parameter named like a secret (`key`,
`token`, `sig`, ...) in its query or fragment, split on `&` or `;`, as written and decoded, on their
own. Below a key named like a secret, `true`, `false`, `null` and the empty string are not secrets:
they carry none. Unlike a credential's strings, a settings secret shorter than 8 bytes is left in
text (the management API still shows it as a placeholder). When the settings change, core keeps
removing the secrets of every earlier settings from the extension's stderr and stdout until the
program exits, for calls that still run with them.

A secret made of parts (in the credential, the settings, the proxy or the headers) counts part by
part too, since an upstream may echo only one part: core also removes each part of 8 bytes or
more, in the same forms, but never the public prefix, scheme or name around it. It splits these
structures, and each part again, up to 4 times; of what is still left to split then, the last
word is a part too, so a token behind more schemes or prefixes than that is still found:

- an authorization value, `Bearer <token>` or `Basic <base64>` (the scheme in any letter case):
  the token, or the base64 text (standard or URL-safe, padded or not), what it decodes to when
  that is text or holds a `:` (`user:password`, in any encoding) and the password, or the
  user name when the password is empty, as a key sent as Basic's user name is;
- a token behind a public prefix, `<prefix>$<token>` or `<prefix>:<token>`, such as Devin's
  `devin-session-token$<jwt>`, Meta's `dca:<token>` or `Name: value`, where the prefix is a letter
  and up to 31 more letters, digits, `-`, `_` or `.`, and the token (spaces and tabs after the `$`
  or `:` aside) does not start with `/`, so a URL's `scheme://` is not one: the token;
- a cookie list, `name=value; name=value` (or one pair): each value, its double quotes aside,
  where the name is an HTTP token and the value holds only cookie characters. A value that is empty
  or only `=` characters, its quotes aside, adds no part: after a key's first `=` that is base64
  padding, so `abc==` is no pair, while `abc=def==` still is.

In Go, `protocol.SecretParts(s, 8)` returns a secret's parts. With a smaller minimum it also
returns shorter parts, so that a secret whose parts are all short, which has some, can be told
from one with none of these structures, which has none.

An upstream may echo a piece of a credential, such as its first 24 characters and `...`, which none
of the forms above is. So from an upstream's error text core also removes every run of token
characters (letters, digits and `_-.+/=~`) that holds 4 or more consecutive characters of one of the
account's secrets, or 8 or more of a long token, reading a run as written and with its escapes
decoded (JSON's `\/`, `\\` and `\uXXXX` and percent-encoding's `%XX`, nested up to 8 times); a
`[redacted]` already there stays as it is. A run also takes any other character one of the account's
secrets holds, such as a password's `@` or a letter outside ASCII, so a cut of such a secret is one
run; whitespace, control characters, quotes, brackets, commas and backslashes always end a run. A
PEM private key counts by its lines and its unwrapped body, at 8 bytes or more in a row. A long
token is a secret that, trimmed of the whitespace around it, is one run of 32 or more token
characters and is not base64 (standard or URL-safe, padded or not) of text. A cut of 4 to 7 bytes of
either is not removed, so an ordinary word of an error stays, such as `test` for a key that spells
it, or `Signature` for a PEM key whose body spells `Sign`. Every other secret stays at 4, each by
its own text: a shorter one, which may be hand-picked, and a longer value that can hold a shorter
secret, such as a header with a scheme other than `Bearer` or `Basic`, a JSON value, or Basic's
base64 of `user:password`. The rule runs on an [error](#errors)'s `message` and on each string value
of its `raw` (object keys are names, and stay), on every call on an account and on a
[login](#login), and on a [captured](#upstream-capture) upstream reply's body whose status is 400 or
more, or of every reply when the call or turn ended in an error, such as a 200 stream that ends in
an error event.

Core also removes what has the shape of a secret, whatever account it belongs to, from every error
an extension sends on a call, a login or a [command](#commands): from its `message`, its
`provider_code` and each string value of its `raw`. A value goes, and the words around it stay, so
`OAuth token has expired` reads as written. Removed are: JSON Web Tokens (`eyJ…`); keys and tokens
by their vendor shape (`sk-`, `xai-`, `rk-`, `AIza`, Google's `ya29.` and `1//`, GitHub's `ghp_` and
its kin), masked echoes of them such as `sk-ab****yz`; a run of 32 or more token characters one of
whose pieces between `/`, `+`, `=`, `_` and `-` is 20 or more characters that mix upper and lower
case letters and digits; the token after `Bearer`, `Basic`, `Token` or `ApiKey` when it is not a
plain word; the value of an `Authorization` header and of a cookie; a URL's user name and password;
the value of a query or fragment parameter named like a key, token, secret, password, signature or
session id, or ending in `code` (the value of a plain `code` or `error_code` stays when it does not
look like a key); and the value after a name such as `api_key`, `access_token`, `session_id`,
`client_secret` or `password`, followed by `:` or `=`, or after "provided:" (`Incorrect API key
provided: [redacted]`), when it looks like a key: a masked value, 8 or more digits and no letters, 8
or more characters mixing letters with digits or symbols, or 24 or more letters with no word break
(brackets around the value aside, with a space, `-` or `_` counting as a word break). After `=` (but
not after "provided"), any value of 8 or more characters goes. The value of a password or a secret,
and of a `device_code`, `authorization_code` or `code_verifier`, always goes; a shorter value, or a
plain word after `:` or "provided:", stays. A value, and each run
of text without whitespace, spelled with percent or `\u` escapes is judged with them decoded, up to
three times; a run that holds a secret is replaced by its decoded and scrubbed form, or by
`[redacted]` when that form is not valid UTF-8, holds a control character or still holds escapes, or
when the secret shows only once quotes, commas and parentheses are taken out. In `raw`, a string
under a key named like a secret goes on the same terms. Of a `message` or `provider_code` over 64
KiB, core keeps what comes before the last whitespace within the first 64 KiB, so no word is cut;
without whitespace there, it keeps up to and including the last character that cannot be part of a
token, and keeps only `[redacted]` when there is none; a `raw` over 64 KiB is dropped. The same rule
runs on what core keeps or shows of a provider's words: an account's health and saved routing state,
a saved sign-in refusal (also when core loads a file written before), the lines `GET /logs` serves,
and the title and body of a `notify` [host call](#host-calls).

The account's secrets for this rule are the credential's `api_key`, `access_token` and
`refresh_token`, the value of each header named like a secret, the proxy's user name and
password, and the secrets core's own rules find in `settings` (those `GET /accounts` hides), a
URL counting by its user name, password and the values of its parameters named like a secret
only, in its query or in the fragment an OAuth redirect carries, split on `&` or `;`; on a login,
also each value the user entered: whole when the login method or prompt marks its input `secret`,
by the same parts when it is a plain `http` or `https` URL, not at all when it is a number of at
most five digits (such as a port) in an input not marked `secret`, and whole otherwise.

One rule says how a value counts: by its parts, so that only words known to be public stay out of
the pieces. Those are a scheme, a public prefix, the names of a real cookie list, and Basic's user
name when it has a password. Every other byte is in a piece:

- a value that is one `name=value`, or holds one behind a scheme or prefix (`Bearer name=value`,
  `dca:name=value`), counts that pair, without the scheme or prefix, whole as well as by its value,
  so the bytes before its `=` are protected (from 8 bytes when the pair is a long token), and a
  word that shares 4 characters with the pair's name goes too. Only the `Cookie` header (its name
  in any letter case) counts a single pair by its value;
- a list of pairs (`a=b; c=d`) counts by its values only when every item is a pair with a value.
  One with anything else in it (a bare token, a padded key, an empty value) counts whole as well;
- a cookie's value and Basic's password count whole, whatever they hold;
- a URL's user name, password and secret parameter values count whole as well as by their parts;
- a value nested deeper than the 4 splits counts whole;
- one other than the credential's or an input's under 8 bytes adds nothing, and neither does such
  a part. One of 8 bytes or more with no part of 8 bytes or more that nothing else splits (a part
  that only wraps another, such as a scheme or header line around a token, is not one) counts
  whole instead, so short parts never leave it unprotected; the words around its parts, such as
  its scheme, then count too. A credential's field or a login's input keeps parts of any length.

A public key prefix the provider declares (describe's `credential.key_prefixes`, such as
`sk-proj-`; the longest one the secret starts with) gives no piece, for the secrets of that
provider's own accounts: a piece counts only when it holds a byte after the prefix, and only when
16 bytes or more of the secret follow the prefix, so a short secret keeps every piece. Without a
declaration, every part of a secret gives pieces. The rule still replaces any other word of the error that shares 4
characters with a secret, or 8 with a long token or a PEM private key's body, so
core never applies it to a reply that succeeded.

In Go, `protocol.RemovePieces(s, secrets...)` applies the rule with no prefixes, and
`(*protocol.CredentialShape).RemovePieces` with the prefixes a shape declares;
`(*protocol.CredentialShape).WithoutPublic(c)` is the credential without its public `data` members,
for `protocol.NewRedactor`. `protocol.AccountSecretsWith`
returns an account's secrets with the settings secrets given, as core passes them;
`protocol.AccountSecrets(account)` finds those in `settings` itself, by rules close to core's (a
key named like a secret by `protocol.SecretName`, which also takes names core's rules do not,
such as `monkey`), for an extension:
`sdk.UpstreamText` applies the rule, with the prefixes of the served `sdk.Extension`'s
`Credential`, then the rule above for what has the shape of a secret, as `sdk.LoginText` does for a
login's text. `sdk.NewRedactor` is `protocol.NewRedactor` without the data members that
`Credential` declares public.
`protocol.SecretURLValues(u, secret)` is the one reading of a URL's secret parameters, which both
sets of rules use.

### Proxy

Since 0.11 an account may carry `proxy_url`, an `http://`, `https://`, `socks5://` or
`socks5h://` URL: `scheme://[user:password@]host[:port]`. The extension sends every upstream
request and connection of the call through it: model requests, WebSocket handshakes, token
renewals in `refresh`, and everything a `login` sends (token exchange, device polling). An
`http` or `https` proxy gets plain HTTP requests in absolute form and a `CONNECT` tunnel for
TLS; a SOCKS5 proxy gets a `CONNECT` to the target, and with `socks5h` it resolves the
target's host name (Go's `net/http` lets the proxy resolve it for `socks5` too). The user name and password, when present, authenticate to the proxy
(HTTP Basic in `Proxy-Authorization`, or SOCKS5 user/password) and are secret: an extension never
logs or shows them, and core removes them from everything a call sends back, as it does a
credential's strings. An extension that cannot use the proxy fails the call rather than send
it without one.

Core decides the proxy; the extension never chooses one. It sends the account's own
`proxy_url` setting, else core's global `proxy_url`; an account set to `direct` or `none` gets
none even when the global one is set, and then `proxy_url` is absent. A `login` that adds a new
account carries the `proxy_url` the request to add it named, else the global one, so even a
first sign-in goes through the proxy. The request that starts a sign-in, a new account's or an
existing one's, may name a proxy for that sign-in alone (`login_proxy_url` in the
[management API](management-api.md#sign-ins)); the `login` call then carries it as `proxy_url`
instead (absent for `direct` or `none`), and later calls do not. Core sends a call that has a proxy only to an extension
whose describe reports `protocol_minor` 11 or more; for any other it fails the call itself with
`unsupported` (scope `credential`), so routing moves on, and the traffic never leaves without the
proxy.

In Go, `sdk.Upstream` does all of this for each client it wraps: requests made with the
handler's context go through the call's proxy. A proxy is honoured only by clients wrapped in
`sdk.Upstream`; a client that is not, such as `http.DefaultClient`, sends direct. So the SDK
answers a call that carries a proxy with `unsupported` (scope `credential`, retryable) and never
runs the handler when the extension process has not created any `sdk.Upstream` transport. An
extension that wraps some of its clients and not others still sends the others direct: wrap them
all.

### Headers

Since 0.12 an account may carry `headers`, an object of header name to value, such as
`{"X-Gateway-Key": "..."}` for a gateway in front of the provider. The extension sends each of
them on every upstream request and connection of the call, the same set `proxy_url` covers:
model requests, WebSocket handshakes, token renewals in `refresh`, and everything a `login`
sends. The one exception is a request to a URL an upstream reply names on another host, such as
a finished video's download URL: it goes through the account's proxy but without these headers
(the Go SDK's `sdk.WithoutAccountHeaders`), so a gateway key is not handed to that host. A
configured header replaces the extension's own value for that name, letter case aside;
the extension's other headers stay. Core never sends `Host`, `Content-Length`,
`Transfer-Encoding` or `Connection`, two names that differ only in letter case, an empty value,
or a value with a line break or another control character: its config load refuses them.

Since 0.40 a header with an empty value means the opposite: the extension sends no header of that
name, letter case aside, including one it would set itself. Such entries come from an `attempt`
[rule](#rules), never from an account's config; core sends them only to an extension whose
describe reports `protocol_minor` 40 or more, and leaves them out for any other.

An account header configured to copy a header from the client's request (`$` and its name) is
filled in by core before each call, so an extension never sees the setting: a `generate`,
`count_tokens`, `endpoint` or `session` call made for a client's request carries the client's
value, and one the client did not send is left out, as is every such header on any other call.
The headers of one account can therefore differ from call to call: read them from each call.

The value of a header whose name is about authentication (its name holds `auth`, `key`,
`token`, `secret`, `cookie`, `session`, `password`, `passphrase` or `signature`, letter case aside) is a
secret: an extension never logs or shows it, and core removes it from everything a call sends
back, as it does a credential's strings; a value shorter than 8 bytes is removed only next to
its name, as text shows a header (`Name: value`, `Name:value`, `Name=value`, JSON's
`"Name":"value"`, with the name as configured, in canonical form, in lower case or in upper case),
so it does not scrub unrelated text; in another spelling a value that short stays. A value made
of parts, such as `Bearer <token>` or a list of cookies, has each part removed on its own too
(see [Secrets](#secrets)). Other values are not removed.

Core sends a call that has headers only to an extension whose describe reports
`protocol_minor` 12 or more; for any other it fails the call itself with `unsupported` (scope
`credential`), so routing moves on, and the traffic never leaves without them. A `login` that
adds a new account carries the `headers` the request to add it named.

In Go, `sdk.Upstream` sets them on each request made with the handler's context. On a redirect
to another host or scheme (`https` to `http`) than the first request's it removes the headers
whose names are secret, including a value the extension set itself under such a name, as
`net/http` leaves out `Authorization` and `Cookie` there, so the redirect target never gets
them; the other headers stay. The SDK refuses a call that carries headers when the process has
created no `sdk.Upstream` transport, as it does a call with a [proxy](#proxy).

### Timeouts

Since 0.22 an account may carry `timeouts`, an object with `header_ms`, `idle_ms` and
`total_ms` in milliseconds. Each is optional; `0` turns that limit off. On a streamed upstream
request, `header_ms` (default 60000) bounds the wait for HTTP response headers and `idle_ms`
(default 300000) bounds the gap between raw upstream body bytes (and between messages on an
upstream WebSocket turn). A turn on an upstream WebSocket that is already open has no response
headers, so `header_ms` bounds the wait for its first message instead (`idle_ms` when `header_ms`
is `0`), and core sends a session turn its limits as for a streamed request; in Go,
`sdk.HeaderTimeout` reads the limit and `sdk.SilentBeforeReply` makes the retry-safe timeout. On a request that is not streamed, `total_ms` (default 600000) bounds
the whole upstream request from start to finish, and `header_ms` bounds the wait for headers too.
Core resolves each limit from the account's override and `routing.timeouts`, and sends `timeouts`
only to extensions whose `protocol_minor` is 22 or more. For a request that is not streamed whose
`header_ms` neither the account nor `routing.timeouts` sets, core sends the default `header_ms` on
an attempt routing could still move to another account, and on the last attempt routing has it
leaves `header_ms` out (since 0.70; to an extension below 0.70 it sends the resolved `total_ms` as
`header_ms`): an upstream request that is not streamed sends its headers only after the whole
answer, so the default 60 seconds would end a slow but healthy request with nowhere left to go,
while an upstream request the extension streams anyway (as Codex's always is) keeps the default. The Go SDK tells the two apart by the upstream
request itself (`Accept: text/event-stream`, a `streamGenerateContent` path, or a Connect stream).

A timeout that fires before any upstream response byte arrives (no response headers, for
`idle_ms` no body byte, or no message on an upstream WebSocket turn) is retry-safe so core can move the request to another account, once: core
recognises a timeout only by the code `extension_timeout`, never by message text, and after a
second timeout at one upstream (accounts that send to the same upstream, as `routing.pause_provider_after`
counts them) the request tries no more accounts of that upstream: it moves to the next step of its
fallback chain, or fails. A fourth timeout in one request, across upstreams, ends it. In Go, `sdk.Retryable` reports it. The SDK also records when the timer of
any of the three limits cut a call's or session's attempt that way (`total_ms` only before the
response headers): whatever error the handler then returns (whether or not it is already retryable)
is sent as code `extension_timeout`, status `504`, scope `endpoint` and retryable, unless the
handler has sent an event or has made a later upstream request. A request the handler sends through
`sdk.TrackSend` is the exception once any of it may have been written: the handler's own error
stands, so a request the upstream may have run (such as an xAI video create) is not moved to
another account. Core keeps to that rule for every call that makes something upstream, whatever the
extension marks: an `openai.rest` or `gemini.rest` call whose client method is `POST` or `PATCH`, an
`xai.videos.generations`, `xai.videos.edits` or `xai.videos.extensions` call, and a
`gemini.interactions` request with `"background": true` go to another account, or to the same one
again, only after an error that shows the upstream did not run them: an upstream status from 400 to
499; code `invalid_request`, `auth`, `permission`, `account_closed`, `not_found`, `rate_limit`,
`quota`, `unsupported` or `extension_unavailable`; or an error the extension marks retryable (such
as a refused connection), as it may only when the upstream certainly did not run the call, unless
its code is `extension_timeout`, `extension_crashed`, `extension_protocol` or `internal`, or its
upstream status is 500 or above (an overload's 503 or 529 included: a gateway may answer one after
it made the job). Any other
error, a timeout included, reaches the client, since none of these providers takes an idempotency
key on such a call and a second attempt could make the file, batch or job twice. Once a response byte has arrived, a timeout ends the stream or request with an
error instead; a `total_ms` that fires after the response headers is not retry-safe either.

Core also bounds the calls that are not streamed itself, for every extension and whatever the
account's `timeouts` say (`0` does not turn these off): it ends a `refresh`, `lease`, `use_reset`, `models`, `check` or
`quota` call that has not finished after 1 minute, and a `login` after 15 minutes. It closes the
call's connection, logs a line that names the call and the account, and fails the call with
`extension_timeout`. A caller in core may give a call less time, as it does a `check` (30 seconds);
a `refresh`, `models`, `check` or `quota` call that runs out of that time fails with `cancelled`,
while a `login` whose deadline runs out, core's or its caller's, fails with `extension_timeout` and
logs the line.

## The request

A request is an ordered list of typed items plus options, modelled on the prompt types of Vercel's
AI SDK Language Model Specification and on the items of Open Responses. A [native-only
call](#native-only-calls) (since 0.27) carries it without its `items`, `tools` and `origin`, which
the extension parses from `native.body`.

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
| `model` | The model name the client asked for. |
| `stream` | Whether the client asked for a streamed reply. Core always receives events; this only tells the extension how the client is being served, in case the upstream call should match. |
| `items` | The conversation, in order. Absent in a [native-only call](#native-only-calls), as are `tools` and `origin`. |
| `tools` | Tools the model may call: function tools (`parameters` is a JSON Schema), canonical `web_search` tools (since 0.29), or `native` tools (see below). |
| `options` | Generation options; any field may be absent: `max_output_tokens`, `temperature`, `top_p`, `stop`, `tool_choice` (`mode`: `auto`, `none`, `required`, `tool` with `name`, or, since 0.30, `code_execution`; since 0.26 `allowed`: the tool names the model may choose from, with `mode` `auto` or `required`), `parallel_tool_calls`, `response_format` (`type`: `text`, `json_object` or `json_schema` with `name`, `description`, `schema`, `strict`), `reasoning_effort` (as the client named it), `service_tier` and `verbosity` (since 0.28; see below), `top_k` and `response_modalities` (since 0.69; see below), `thinking_suffix` (since 0.2; see below). An extension below 0.26 cannot read `tool_choice.allowed`: core sends the choice without the list and keeps only the function tools the list names in `tools`, so the model can still call only those, and refuses the request as invalid when the list names none of them. |
| `native` | The client's original request body and its format, when core received one; `headers` holds the client's request headers that belong to that format, by lower-case name (for `anthropic.messages`: `anthropic-version` and `anthropic-beta`, and the headers the client names itself with: `user-agent`, `x-app`, `anthropic-dangerous-direct-browser-access`, `x-claude-code-session-id`, `x-client-request-id`, the `x-stainless-*` headers of Anthropic's SDKs, `x-client-app` and `x-anthropic-additional-protection`; and Claude Code's subagent, request and remote-session headers (`x-claude-code-agent-id`, `x-claude-code-parent-agent-id`, `x-claude-code-agent-type`, `x-claude-code-request-class`, `x-claude-code-prev-tool-durations`, `x-claude-code-compaction`, `x-claude-code-context-compacted`, `x-claude-remote-container-id`, `x-claude-remote-session-id`), which an extension should send upstream only for a request that names itself as Claude Code (`anthropicmessages.IsClaudeCode`: `x-app: cli`, a `claude-cli/` User-Agent and the `claude-code-20250219` beta); for `openai.responses`: the headers the Codex CLI sends: `session-id`, `thread-id`, `x-codex-window-id`, `x-codex-turn-metadata`, `x-codex-turn-state`, `x-codex-beta-features`, `x-client-request-id`, `version`, `originator`, `user-agent`, `x-openai-internal-codex-responses-lite`, `x-openai-subagent` and `x-codex-parent-thread-id` (both sent in sub-agent sessions), and `x-codex-exclude` and `x-codex-exclude-stream-fields` (fields the client asks the upstream to leave out of its reply); for `openai.chat`, `user-agent`)). |
| `origin` | The request's top-level fields that have no place in the model (see Origin below). |
| `drop_policy` | What to do when building a request would drop part of this one, whether core is building it for an extension below a minor version it needs (0.25's tool result parts, 0.28's service tier and verbosity) or the extension is building the upstream request: `report` (default: send what can be sent and report the losses) or `reject` (refuse with `unsupported`; since 0.16 the error's `dropped` names what could not be carried, which the message may name too). |
| `caller` | Since 0.8. A value that stands for the client key the request came with: the same for every request with that key to this extension, different for another key or another extension, and not derivable from the key (core derives it with a secret it makes each time it starts, so it changes when core restarts). Absent when the client sent no key. Core sends it with `generate`, `count_tokens` and `endpoint` calls, to every extension. An extension that keeps state from replies across requests, such as reasoning to put back into a later turn, keys that state by `caller`, so one client never gets another's. |

Item types:

| Type | Fields |
| --- | --- |
| `message` | `role` (`system`, `developer`, `user`, `assistant`), `content`: a list of parts; `text_content` is true when the client gave the content as a plain string. |
| `tool_call` | `call_id`, `name`, `arguments` (the raw argument string, not parsed); `custom` (default false) marks a call to a custom (freeform) tool, whose `arguments` is the tool's raw input rather than JSON. |
| `tool_result` | `call_id`, `output` (string). Since 0.25, `content`: a list of parts as a message's, when the result holds more than text (images, files or parts core could not interpret), with `output` still holding its text parts joined; and `is_error`, true when the tool reported a failure. An extension below 0.25 cannot take them: core sends the result's text only, lists the `content` parts and `is_error` it left out as dropped losses, and refuses the request when its `drop_policy` is `reject`. |
| `reasoning` | `text`: reasoning text or summary the client replayed. Opaque reasoning data (such as an OpenAI encrypted blob or an Anthropic thinking signature) stays in `origin.raw`. |
| `native` | An item core could not interpret (for example a hosted tool call or Anthropic redacted thinking); `origin.raw` holds it whole, in its place in the conversation. |

Every item may also carry `id` (its identifier in the client's format) and `origin`.

Content part types:

| Type | Fields |
| --- | --- |
| `text` | `text`. |
| `image` | `url` (an `https:` or `data:` URL), optional `detail`; or `file_id`. |
| `file` | One of `file_id`, `file_data` (inline) or `url`; optional `filename`. |
| `native` | `format` and `data`: a part core could not interpret, kept as the client sent it. |

Tools: `type` (`function`, the default; `web_search`, since 0.29, for a provider-hosted web search
tool; `code_execution`, since 0.30, for a provider-hosted code execution tool; or `native` for any
other tool core could not interpret, held whole in `origin.raw`), `name`,
`description`, `parameters` (JSON Schema), `strict`, `web_search` (since 0.29, see below), `origin`.

**Origin.** The request, every item, part and tool may carry `origin`: `format` (the format it
came from), `path` (where it was in the client's body, for example `messages[2]` or `input[0]`)
and `raw` (a JSON object of its fields that have no place in the model, such as a message's `name`
in Chat Completions). An encoder for `format` writes `raw` back, so those fields survive a round
trip; an encoder for another format cannot, and reports each of them as dropped.

**Native passthrough.** When `native.format` is the format the extension's upstream speaks, the
extension should send `native.body` upstream unchanged instead of rebuilding a body from `items`.
That keeps fields core does not model. It also sends `native.headers` with it (for `anthropic.messages`, at least `anthropic-version` and `anthropic-beta`; the client's identification headers when the upstream should see the real client). Formats in version
0: `openai.chat` (OpenAI Chat Completions request body), `openai.responses` (OpenAI Responses
request body), `anthropic.messages` (Anthropic Messages request body) and
`gemini.generate_content` (Gemini GenerateContent request body; its model and whether it streams
come from the request path, so they are in the request's `model` and `stream`).

**Thinking suffix.** A client may name a thinking setting after the model name, in brackets:
`gpt-5(high)`, `claude-sonnet-4-5(16000)`. Core takes the suffix off `model` (and off the model
in `native.body`) and puts it in `options.thinking_suffix`: a level (`minimal`, `low`, `medium`,
`high`, `xhigh`, `max`), `none`, `auto`, or a token budget (a whole number; `0` is `none`). The
extension applies it to its upstream request in place of any reasoning or thinking settings the
request has, also to a native body it sends unchanged: as the upstream's own effort or thinking
settings for the model, and a budget as a budget where the upstream takes one, otherwise as the
level it falls in (up to 512 tokens `minimal`, 1024 `low`, 8192 `medium`, 24576 `high`, more
`xhigh`). An extension that ignores it serves the model without the suffix's setting.

**Service tier and verbosity.** Since 0.28, `options.service_tier` is the service tier the client
asked for and `options.verbosity` how long an answer it asked for; absent means the client named
none, and the upstream's own default applies. A service tier is `auto`, `default`, `flex`,
`priority`, `scale` or `ultrafast`, or another value the client named, as it wrote it. Core reads
each client format's own word for a tier into these: OpenAI's `fast` stays `fast`, and is the
same tier as `priority`; Messages' `standard_only` is `default`, its `auto` is `auto` and its
`speed: "fast"` is `priority`; Gemini's `standard` is `default`. Verbosity is `low`, `medium` or
`high`, from Chat Completions' `verbosity` and Responses' `text.verbosity`. These fields leave
`origin.raw`: the request's kept fields no longer hold `service_tier`, `verbosity`,
`text.verbosity`, Messages' `speed` or Gemini's `serviceTier` when core could read them into the
options. An extension builds its upstream request from them only where it knows its upstream takes
the same setting (a third-party upstream may refuse a field it does not list), and reports the rest as
dropped losses at the client's field. It never raises what the
client pays: a paid tier is sent only when the client asked for that tier or its equivalent, and
`auto`, `default`, an absent tier and any value the upstream's format does not name are never
sent as `priority` or as a faster mode. A body sent as the client wrote it (`native.body`) already
holds them. An extension below 0.28 does not get them: core leaves them out of `options`, lists
each as a dropped loss in the reply's translation report, and refuses the request when its
`drop_policy` is `reject`.

**Candidate count.** Since 0.35, `options.candidate_count` is how many candidate replies the
client asked for, from Chat Completions' `n` or Gemini's `generationConfig.candidateCount`; absent
means the client named none. It is set only for a whole number of 1 or more: any other value stays
in `origin.raw` as the client wrote it. The field leaves `origin.raw` when core reads it, so an
extension that builds its upstream request from `origin.raw` alone no longer sends it. It builds
the request from the option where it knows its upstream takes the same setting (Chat `n` on a
model that takes it, `generationConfig.candidateCount` on a Gemini model that takes it), and
otherwise reports a count above 1 as a dropped loss at the client's field (`n` or
`generationConfig.candidateCount`). A count of 1 is the default and needs no report. A body sent as
the client wrote it (`native.body`) already holds it. Later candidates reach the client in the
reply as `candidate` events ([Events](#events)). An extension below 0.35 does not get the option:
core puts the count back where the client wrote it in `origin.raw` (`n` or
`generationConfig.candidateCount`), so a same-format body still carries it and an encoder for
another format reports it as dropped itself. Only when core cannot put it back does it list the
count as a dropped loss in the reply's translation report, and refuse the request when its
`drop_policy` is `reject`.

**Top-k and response modalities.** Since 0.69, `options.top_k` is the number of most likely
tokens the client asked to sample from, and `options.response_modalities` the kinds of output it
asked for, from Gemini's `generationConfig.topK` and `generationConfig.responseModalities`; absent
means the client named none. `top_k` is set only for an integer literal of 1 or more, and
`response_modalities` only for a list of non-blank strings, as the client wrote them (Google
spells them `TEXT`, `IMAGE` and `AUDIO`): anything else stays in `origin.raw` as the client wrote
it. An extension whose upstream names modalities in its own spelling converts them itself and
reports the ones it cannot send. Both leave `origin.raw` when core reads them, so an extension that builds its upstream request
from `origin.raw` alone no longer sends them. It builds the request from the options where it
knows its upstream takes the same setting (`top_k` and `modalities` on a Chat Completions upstream
whose own API reference documents them, `topK` and `responseModalities` on Gemini), and otherwise
reports them as dropped losses at the client's field (`generationConfig.topK` and
`generationConfig.responseModalities`). A body sent as the client wrote it (`native.body`) already
holds them. An extension below 0.69 does not get the options: core puts them back where the client
wrote them in a Gemini `origin.raw`, so a same-format body still carries them and an encoder for
another format reports them as dropped itself. Only when core cannot put them back does it list
each as a dropped loss in the reply's translation report, and refuse the request when its
`drop_policy` is `reject`.

**Web search tool.** Since 0.29, a tool with `type: "web_search"` is a canonical provider-hosted
web search tool, read from Responses (`web_search`, `web_search_preview*`), Messages
(`web_search_*`), Chat Completions (`web_search_options`, at `origin.path: "web_search_options"`)
and Gemini GenerateContent (`googleSearch`). The client's original tool stays whole in `origin`
(`origin.format`, `origin.path`, `origin.raw`), and `tool.web_search` holds the canonical settings
more than one format can say:

| `tool.web_search` field | Meaning |
| --- | --- |
| `max_uses` | Optional integer: maximum number of searches the model may make. |
| `allowed_domains` | Optional list of strings: domains search results are limited to. |
| `blocked_domains` | Optional list of strings: domains excluded from search results. |
| `user_location` | Optional object of approximate location fields: `type`, `country`, `city`, `region`, `timezone`. |
| `search_context_size` | Optional string: search context size (such as `low`, `medium`, `high`), carried between OpenAI Chat Completions and OpenAI Responses. |
| `disabled` | Optional boolean: true when the client explicitly asked for no live web search (such as Responses `external_web_access: false`). |

An extension below 0.29 does not receive `type: "web_search"` or `tool.web_search`: core converts
every `web_search` tool in `tools` to `type: "native"` with its `origin` unchanged, except an
`openai.chat` `web_search_options` tool (`origin.format: "openai.chat"` and
`origin.path: "web_search_options"`), which core removes from `tools` and restores into the
request's top-level `origin.raw` under `"web_search_options"`, so the extension gets the request
in its 0.28 form.

**Code execution tool.** Since 0.30, a tool with `type: "code_execution"` is a canonical
provider-hosted code execution tool, read from Responses (`code_interpreter`), Messages
(`code_execution_*`) and Gemini GenerateContent (`codeExecution` / `code_execution`). Chat
Completions has no code execution tool. The client's original tool stays whole in `origin`
(`origin.format`, `origin.path`, `origin.raw`); no provider-specific settings (containers, file
IDs, memory limits, network policies, cache control, defer loading, strict, allowed callers) are
shared across formats, so an encoder carries only the tool itself and reports every setting its
target lacks as a dropped loss.

Since 0.30, `options.tool_choice.mode` may also be `"code_execution"`, read from Responses
`{"type": "code_interpreter"}` and Messages `{"type": "tool", "name": "code_execution"}` when the
request defines a matching code execution tool. An encoder maps it where its target can force the
code tool (`{"type": "code_interpreter"}` on Responses, `{"type": "tool", "name": "code_execution"}`
on Messages) when the code tool is sent, and drops it with a loss otherwise or when the target has
no way to force it.

An extension below 0.30 does not receive `type: "code_execution"` or `tool_choice.mode: "code_execution"`:
core converts every `code_execution` tool in `tools` to `type: "native"` with its `origin`
unchanged, restores a Responses `tool_choice` back into the request's top-level `origin.raw` under
`"tool_choice": {"type":"code_interpreter"}` (clearing `options.tool_choice`), and restores a
Messages `tool_choice` back to `mode: "tool"` with its `name` (defaulting to `"code_execution"`),
so the extension gets the request in its 0.29 form.

**Translation report.** The extension reports in the reply's `response.start` how it built its
upstream request: `response.translation` with `from`, `to`, `passthrough` (true when the client's
body went upstream rather than a body rebuilt from `items`) and `losses`, each with `kind`
(`approximated`: carried in a different form; `dropped`: left out), `path` (in the client's body)
and `detail`. A passthrough body can still lose something: an extension that repairs it for its
endpoint, as Codex does with a response's history, reports what the repair changed. Everything not
listed was preserved. Core logs the losses, together with what the reply had that the client's
format cannot hold.

### Native-only calls

Since 0.27. The parsed request (`items`, `tools`, `origin`) repeats the content of `native.body`,
and an extension that sends `native.body` upstream needs only the body. Such an extension may say
in describe that it parses the body itself,
and with which version of core's parsers: `native_parser`, an integer (`format.ParserVersion` in
`format`, which the format packages raise whenever a parser makes something else of a body it
already read). Core sends a `generate` call's request without its parsed form, with the call's
`native_only: true`, when all of these hold:

- the extension's `native_parser` equals core's own parser version, so both parse the body into
  the same `items`, `tools` and `origin`. An extension whose parser version differs,
  older or newer, gets full calls; 0 or absent means it does not parse;
- `native.format` is `openai.chat`, `openai.responses`, `anthropic.messages` or
  `gemini.generate_content`;
- `native.body` is the body core parsed the request from, or that body with its top-level `model`
  renamed for the account (except in `gemini.generate_content`, where a `model` member of the body
  is part of the request's `origin`). A body core changed in any other way, such as taking a
  [thinking suffix](#the-request) off its model, goes in a full call;
- `native.body` is valid UTF-8 (a frame's JSON would replace an invalid byte in the parsed form's
  text, so the extension's parse could differ).

Such a request has no `items`, `tools` or `origin`. Its other fields are as in any call, and they
are core's, not the body's: `model` (which core may have renamed), `stream`, `options`, `native`,
`drop_policy` and `caller`. On `native_only`, the extension parses `native.body` with core's
parser for its format (the `format` packages; for `gemini.generate_content` with the
request's `model` and `stream`), takes `items`, `tools` and `origin` from the result and keeps
the call's other fields. The Go SDK does this before the handler runs (`nativeonly.Parse` in `sdk/protocol/nativeonly`),
so a handler gets the same request as from a full call, except that an extension whose
`sdk.Extension.SendsNative` lists the call's `native.format`, because it sends that body upstream as it
came, gets no `items`, `tools` or `origin` and the SDK does not parse the body. `count_tokens` and
`endpoint` calls and session turns always carry the full request.

## Events

Events are modelled on the stream parts of Vercel's Language Model Specification and on the
streaming events of Open Responses: the reply is a sequence of output items, each opened, filled
with deltas and closed, then one terminal event.

| Type | Fields | Meaning |
| --- | --- | --- |
| `response.start` | `response`: `id`, `model`, `created` (Unix seconds), optional `format`, `raw`, `translation` and `headers` (0.34) | First event. `model` is the model that actually served the request. `format` names the upstream format the reply came from (for example `openai.chat`); `raw` is a JSON object of the upstream's reply-level fields that have no place in the model (for example `system_fingerprint`). `translation` is the translation report (above). `headers` (0.34) holds the upstream's documented rate-limit response headers by lower-case name (at most 32 entries, each value at most 256 bytes with no control characters); only explicit vendor-documented rate-limit headers are carried, and only values of a shape the vendors document: a non-negative integer (OpenRouter's reset is milliseconds since the Unix epoch) or exactly `-1`, an RFC 3339 time or a duration such as `1s`, `6m0s` or `17ms`, never cookies, tokens or other text. An all-digit ID cannot be told from a number, so it is carried. Since 0.50, `headers` on an `openai.responses` reply also holds the Codex usage-limit headers the Codex CLI reads: each limit family's window headers, named `x-codex`, then up to 8 parts of lower-case letters and digits each after a `-`, then `-primary-` or `-secondary-` and `used-percent`, `window-minutes` or `reset-at`, at most 96 bytes in all (for example `x-codex-primary-used-percent` or `x-codex-bengalfox-secondary-reset-at`); and `x-codex-credits-has-credits`, `x-codex-credits-unlimited`, `x-codex-credits-balance` and `x-codex-rate-limit-reached-type`. Their values are checked by name: a used percent is a non-negative decimal of at most 4 digits and 4 decimals; window minutes and reset times (Unix seconds) are non-negative integers that fit a signed 64-bit integer; the two credit flags are `true` or `false` in any ASCII case, `1` or `0`; the balance is a non-negative decimal of at most 10 digits and 4 decimals; the reached type is one of `rate_limit_reached`, `workspace_owner_credits_depleted`, `workspace_member_credits_depleted`, `workspace_owner_usage_limit_reached` and `workspace_member_usage_limit_reached`. A limit family's name is the one part of these headers that is not a fixed word, so core drops a window header in which a piece of the account's secrets overlaps the family name, as it removes them from values. Free-text Codex headers, such as a limit's name or a promotion message, are never carried. Core drops these names from an extension that reports below 0.50, forwards them only to `openai.responses` clients, and a core below 0.50 drops them. Since 0.60, `headers` on an `anthropic.messages` reply also holds Anthropic's plan-limit headers, which Claude Code reads from a subscription's replies: `anthropic-ratelimit-unified-` then `status`, `reset`, `representative-claim` or `fallback`; `5h-`, `7d-` or `7d_oi-` then `status`, `reset`, `utilization` or `surpassed-threshold`; or `overage-` then `status`, `reset`, `utilization`, `surpassed-threshold`, `disabled-reason` or `in-use`. Their values are checked by name: a reset is a Unix time in seconds or an RFC 3339 time, a utilization or surpassed threshold is a non-negative decimal of at most 4 digits and 10 decimals, and every other value is a lower-case word of at most 64 letters, digits and underscores (such as `allowed`, `allowed_warning`, `rejected`, `five_hour` or `org_level_disabled`). Other `anthropic-ratelimit-unified-` headers, such as `upgrade-paths`, are not carried. Core drops these names from an extension that reports below 0.60, forwards them only to `anthropic.messages` clients, and a core below 0.60 drops them. When the cap of 32 applies, these names come before the per-minute ones. Core forwards to a client only headers documented for that client's format, with a value of those shapes; any other value is dropped. The conformance kit refuses an extension that sends any other header or value. |
| `item.start` | `index`, `item`: `kind` (`message`, `reasoning`, `tool_call`), for tool calls `call_id` and `name`, and for a `reasoning` item of an `openai.chat` reply `reasoning_field` (0.65) | Opens output item `index`. `reasoning_field` is `reasoning` or `reasoning_content`, the field the upstream's reply carried the reasoning in; leave it out when the reasoning did not come in one (it came in think tags or `reasoning_details`) or the reply is not a Chat one. Core gives a Chat client the reasoning under that field, so the client sends it back under the name the upstream reads, and `reasoning_content` when the field is absent. |
| `text.delta` | `index`, `delta` | Text for an open `message` item. |
| `reasoning.delta` | `index`, `delta` | Reasoning text for an open `reasoning` item. |
| `tool_input.delta` | `index`, `delta` | A fragment of the argument string for an open `tool_call` item. |
| `item.end` | `index`; for a reasoning item, optional `opaque`: `format` and `data`; for a message item, optional `citations` (0.31): list of `{url, title?, start_index?, end_index?}` | Closes item `index`. `opaque` is the provider's opaque record of the reasoning, which it needs back to continue from it (for `anthropic.messages`, the thinking block's signature; for `openai.responses`, the reasoning item's `encrypted_content`). A client format with a place for it carries it: a Responses client gets a thinking signature as the reasoning item's `encrypted_content`, and a Messages client gets a Responses reasoning item's encrypted content as the thinking block's signature when it is OpenAI's (a `gAAAA` blob) or tagged. An extension whose upstream speaks Responses but is not OpenAI tags its `openai.responses` data `<tag>#<blob>`, the tag being 1 to 32 lower-case letters, digits or hyphens (the xAI extension tags Grok's `grok`): a Messages client gets the tagged signature, which Anthropic and Gemini do not take for their own and which an extension sending a Messages thinking block to any other upstream (Claude, Devin, Kimi, openai-compatible) drops and reports as a loss, and a Responses client gets the blob untagged. An `openai.chat` opaque is tagged the same way, its blob the unpadded base64url of the reply's `reasoning_details` entries as a JSON array: the openai-compatible extension keeps OpenRouter's (tag `openrouter`) and no other host's, a Messages client gets it as the thinking block's signature, and a Responses client does not get it. When the client replays that item or block, the request builder for the provider's format turns it back into the provider's own; a Responses request built for a tag sends only signatures with that tag, without it, and a Chat request built for a tag joins the signatures with that tag in an assistant turn back into its message's `reasoning_details`. `citations` (0.31) holds web citations attached to the message item's text: each entry has an `http` or `https` `url`, optional `title`, and optional half-open `[start_index, end_index)` range in Unicode code points (runes) from the start of the message item's text. One reply holds at most 4 MiB of citations (`llm.MaxCitationBytes`, counting each entry's `url`, `title` and 64 bytes of overhead, on its `item.end` events together), and, apart from them, 4 MiB of sources on `finish`; an extension leaves out the rest and reports them as a dropped loss. |
| `media` | `media` (0.33): `{kind, media_type, data}` | One image or audio part generated by the model, carried on its own event so each part fits a single protocol frame. `kind` is `image` or `audio`; `media_type` is one well-formed image or audio type from core's list (`image/png`, `image/jpeg`, `audio/wav` and the like; never `image/svg+xml`, and no type with text after the subtype); `data` is non-empty valid base64 up to 24 MiB per part and 96 MiB total per reply (parts beyond those limits or with unsafe/invalid data are dropped with a loss rather than failing the reply; an event whose `raw` also holds the part, and so would not fit one frame, is sent as `native` instead, with a loss). A part of a streamed upstream also has to fit one server-sent event (128 MiB), or the stream ends with an error. When core collects a reply to send whole to a Gemini client and the reply passes 128 MiB, core leaves out the last media parts, with a loss, until it fits. Core ignores `media` from an extension below 0.33 (turning an event with `raw` into `native`). |
| `candidate` | `candidate` (0.35): `{index, kind, item?, delta?, call_id?, name?, media?, finish?}` | One step of a candidate reply after candidate 0 (`index >= 1`). `kind` is `text.delta`, `reasoning.delta`, `tool_call.start`, `tool_input.delta`, `tool_call.end`, `media`, or `finish`. Candidate 0 stays on the top-level item, delta, media and finish events unchanged so consumers that show one candidate never mix later candidates into candidate 0. Usage stays on the terminal `finish` event alone. Core ignores `candidate` from an extension below 0.35 (turning an event with `raw` into `native`). A candidate count on a request to an extension below 0.35 goes back into `origin.raw` where it can; see [Candidate count](#the-request). |
| `native` | `raw` | Upstream data that has no place in the model, in the reply's `format`. For `openai.chat` it is `{"choices": [...]}`: choices after the first, as the upstream sent them, or `{"audio": ...}` for audio metadata chunks. For `openai.responses` and `anthropic.messages` it is an upstream stream event the model has no event for (for example `response.in_progress`, or `ping`, `message_delta` and a thinking block's `signature_delta`). For `gemini.generate_content` it is a stream chunk that produced no other event. |
| `finish` | `finish`: `reason`, `raw_reason`; optional `usage`; optional `sources` (0.31): list of `{url, title?}`; optional `code_executions` (0.32): list of `{code?, language?, output?, failed?, files_omitted?}`; optional `search_queries` (0.48): list of strings | Terminal: success. `sources` (0.31) lists the `http` or `https` web sources returned by the upstream's hosted web searches in this reply. `search_queries` (0.48) lists the queries those searches ran, in order, each trimmed and not empty, without repeats; they share the 4 MiB of sources, each counting its bytes and 64 bytes of overhead. `code_executions` (0.32) lists the completed server-side code execution runs in this reply (code or command, optional language, text output, whether it failed, and whether non-text outputs such as files or images were omitted). One reply holds at most 4 MiB of runs (`llm.MaxCodeExecutionBytes`), and one run's code at most 1 MiB (`llm.MaxCodeExecutionCodeBytes`), streamed or not. A last record with only `files_omitted` set is not a run: it stands for runs the reply had that are not in the list, because they passed either limit or had no result the extension could read (a call with no result, a result in an unknown shape, a run still in progress, or an outcome the upstream left unspecified). `llm.CodeRuns` adds it once, and a client format reports it as a dropped loss. pluxy's provider extensions read a whole (not streamed) upstream reply up to 128 MiB, the same for a `generate` call, a token count and an [`endpoint`](#endpoint) call, and answer a larger one, or one whose `Content-Length` says so, with an `upstream` error rather than passing on part of it. `finish` carries the whole upstream body in `raw` when the reply is not streamed or the upstream sent it in one event, and that body already holds the sources and runs; when `raw`, `sources` and `code_executions` together would pass the frame limit less 1 MiB, the extension leaves out the runs first (keeping the one `files_omitted` record) and then the sources, with a loss; it leaves out neither when `raw` alone passes that limit, since `raw` then goes in [`raw.part`](#events) events (0.49). `search_queries` counts with the sources here and is left out with them. |
| `error` | `error` (below) | Terminal: failure. |
| `raw.part` | `delta` (0.49) | A piece of the `raw` of the next event that is not a `raw.part`: `delta` is a JSON string holding the next piece of that `raw`'s JSON text, at most 4 MiB. Only on a call or turn with `raw_parts`, for an event whose `raw` would not fit one frame with it. Core joins the pieces in order and gives the text to that event as its `raw` before anything else reads the event, removing secrets from the whole of it; no client sees a `raw.part`. That event has no `raw` of its own, and the joined text must be valid JSON. Core ends the call with `extension_protocol` when a `raw.part` comes on a call without `raw_parts`, the event after the pieces has its own `raw`, the joined text is not valid JSON, or the connection ends after pieces with no event to take them; and with code `upstream` when the joined text passes 128 MiB, the most core collects for a reply it sends whole. |

`response.start`, `finish` and `error` may also carry `account_quota` (0.51), the serving account's
quota as the reply showed it, and `account_quota_at`, when the extension read it: see
[Quota from replies](#quota-from-replies).

Any event may carry `raw`: the upstream data it came from, for diagnostics. `raw` must be valid
JSON; upstream bytes that are not JSON go in as a JSON string. Core writes upstream data back
only to a client that speaks the reply's `format`: the `response.start` fields, `native` events
and the usage `raw` (so fields such as a vendor cost survive); other clients do not get it.

For `openai.responses` and `anthropic.messages`, every event of a streamed reply carries the
upstream stream event it came from in `raw` (an `error` carries it in `error.raw`), and the `finish`
of a non-streamed reply carries the whole Response or Message object. A client in that format gets
those upstream events and that object unchanged; events an extension adds itself (such as closing an
item the upstream left open) carry no `raw` and are not written to it. When an `anthropic.messages`
upstream sends its reply whole, on a call the client streams (`request.stream`) each event before
`finish` carries in `raw` the stream event it stands for, so a Messages client gets the stream of
that Message; on a call the client does not stream, the `text.delta`, `reasoning.delta` and
`tool_input.delta` events carry no `raw`, so the reply's text crosses once beside the Message on
`finish`.

For `openai.chat`, a `tool_call`'s `item.start` carries the call's `extra_content` in `raw`, as
`{"extra_content": ...}`, when the upstream sent one with the call's first delta (its `item.end`
carries one sent later): Gemini's OpenAI-compatible API puts a call's
thought signature there (`extra_content.google.thought_signature`), and a Gemini client gets it back
as the call part's `thoughtSignature`.

For `gemini.generate_content`, each upstream chunk (a whole GenerateContentResponse) rides in the
`raw` of the first event it produces, or of a `native` event when it produces none; a non-streamed
reply's body rides on `response.start`. A Gemini client gets those chunks unchanged, thought
signatures included. Gemini streams end when the upstream closes them, so `finish` comes at the end
of the stream and carries no `raw`; `finish.raw_reason` keeps Gemini's finish reason (`SAFETY`,
`RECITATION`, `MAX_TOKENS` and the rest stay distinct), and a blocked prompt finishes with reason
`content_filter` and the block reason as `raw_reason`.

Ordering rules, which core enforces and the conformance kit checks:

- The first event is `response.start` or `error`.
- Item indexes start at 0 and go up by one with each `item.start`.
- A delta's `index` names an open item of the matching kind.
- A `native` event carries `raw`; it may come anywhere between the first and the terminal event.
- Every opened item is closed before `finish`. Items may interleave (for example, parallel tool
  calls).
- Nothing follows the terminal event.
- `raw.part` events (0.49) are not counted by these rules: each run of them belongs to the event
  that follows it, which may be `response.start` or the terminal event.

An extension that breaks a rule fails the call: core ends it with an `extension_protocol` error.

Finish reasons: `stop`, `length`, `tool_calls`, `content_filter`, `other`. `raw_reason` keeps the
upstream's own value.

Usage, in `finish.usage`; a field that is absent was not reported, which is different from zero:

| Field | Meaning |
| --- | --- |
| `input_tokens` | All input tokens, including cached ones. Gemini's `promptTokenCount` already includes its cached tokens; its tool-use prompt tokens count here too. |
| `output_tokens` | All output tokens, including reasoning. Gemini counts `thoughtsTokenCount` apart from `candidatesTokenCount`; this is their sum. |
| `cached_input_tokens` | Input tokens read from a cache. |
| `cache_write_input_tokens` | Input tokens written to a cache. Anthropic counts cache reads and writes apart from its `input_tokens`; `input_tokens` here is their sum. |
| `cache_write_1h_input_tokens` | Since 0.62, and only from an extension that reports `protocol_minor` 62 or more: the part of `cache_write_input_tokens` written to a one-hour cache, which Anthropic prices at twice its input price and a five-minute write at 1.25 times; the rest of the writes are five-minute ones. Anthropic reports it as `cache_creation.ephemeral_1h_input_tokens`. Absent when the upstream does not split its writes by duration. |
| `reasoning_tokens` | Output tokens spent on reasoning. |
| `cost_usd` | What the upstream itself says the request cost, in US dollars (from 0.64). Report it only when the upstream states a cost in dollars; an upstream that states one in another unit, or none, leaves it out. Core records it as the request's cost instead of working one out from a price, and ignores a negative, unreadable or implausibly large value. |
| `raw` | The upstream's usage object, unchanged. |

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
| `code` | One of the codes below. |
| `message` | Human-readable; safe to show to the client. Never include credentials; core removes the account's secrets from it (see [Secrets](#secrets)). |
| `status` | The upstream HTTP status, when there was one. |
| `provider_code` | The upstream's own error code, when there was one. |
| `retryable` | True only when the upstream certainly did not run the request (it was refused), so trying again, on this account later or on another account, is safe. Two exceptions, where the request went out and the upstream may have run it: a timeout before any reply byte ([Timeouts](#timeouts)), and a request the Go SDK wanted to send again but got no new connection for. For `login` and `refresh` calls, see [Errors in login and refresh calls](#errors-in-login-and-refresh-calls). |
| `scope` | What the failure is about: `request` (this request alone: it is bad, or the upstream's reply to it failed, such as a 2xx stream that ended before the reply finished; nothing is held against the account, model or endpoint, except an `account_closed` error, below), `credential` (this account), `model` (this model on this account), `endpoint` (the upstream endpoint). A rate limit or quota is `model` unless the provider says it covers the whole account, such as a subscription's used-up usage window; core holds back only the model for a plain 429. When `scope` is absent, core takes `model` for `rate_limit`, `quota` and `not_found`, `credential` for `auth`, `permission` and `account_closed`, and `endpoint` for `upstream`, `unavailable` and `extension_timeout`. |
| `retry_after_ms` | When the upstream said to try again, in milliseconds from now. In Go, `sdk.RetryAfter` turns a `Retry-After` header (seconds or an HTTP date) into this value, and `sdk.RateLimitRetryAfter` falls back, for a `rate_limit` 429 without a usable `Retry-After`, to the reset headers OpenAI (`x-ratelimit-reset-*` durations) and Anthropic (`anthropic-*-reset` RFC 3339 timestamps) document. Those give when a limit is fully replenished, an upper bound, and are used only for a limit whose `remaining` header is `0` and when nothing better is given. |
| `raw` | The upstream's error body, as the extension got it. Core removes the account's secrets from it before passing it on, as from `message`. |
| `usage` | Usage the upstream reported before the failure, in the same form as `finish.usage`; absent when it reported none. A reply that fails partway may still have cost tokens. |
| `quota_window_minutes` | Since 0.6. For code `quota`: the length, in minutes, of the usage window that is used up, when the upstream said (such as 300 for a five-hour window). Core passes it on in its usage-limit reply (`routing.quota_response_mode: usage-limit`). |
| `dropped` | Since 0.16. Only on a refusal under the request's `drop_policy` `reject`: the paths of the request's parts the upstream's format cannot carry, as the translation's losses name them. Core tells such a refusal from an account that cannot serve the call by it (see [`count_tokens`](#count_tokens)). |
| `headers` | Since 0.34. Documented upstream rate-limit response headers on an error reply (such as a 429), by lower-case name, subject to the same explicit allowlist, value checks and bounds as `response.start`'s `headers`, the Codex usage-limit headers (0.50) and Anthropic's plan-limit headers (0.60) included. Core removes the account's secrets and their pieces from them, drops a Codex window header in which one overlaps the family name, and forwards only headers documented for the client's format. |

Codes an extension sends:

| Code | Use for |
| --- | --- |
| `invalid_request` | The upstream rejected the request itself. |
| `auth` | The credential was refused. |
| `permission` | The credential is valid but not allowed this request. |
| `account_closed` | Since 0.20. The provider closed, suspended or deactivated the account, or refused it for a breach of terms. It counts toward taking the account out whatever its `scope`: three refusals of the account in a row take it out. When `retryable` is true, the request moves on to sibling accounts as any retry-safe account failure does, unless `scope` is `request` (the refusal is about this request's content): then it stops there. |
| `not_found` | The model or resource does not exist upstream. |
| `rate_limit` | Too many requests; try again later. |
| `quota` | A usage allowance is used up. |
| `unsupported` | The extension does not support what was asked. |
| `upstream` | The upstream failed (for example a 5xx). |
| `unavailable` | The upstream could not be reached. |
| `cancelled` | The call was cancelled. |
| `internal` | A bug or unexpected state in the extension. |
| `extension_timeout` | Since 0.23. The extension's own upstream timer cut an attempt before any response byte arrived: send status 504, scope `endpoint` and retryable. Core knows a timeout only by this code, so its rule that a second timeout at one upstream ends the request there applies only to errors that carry it; the Go SDK sends it itself (see [Timeouts](#timeouts)). |

Codes core produces itself: `extension_crashed` (the connection ended without a terminal event),
`extension_protocol` (the extension broke a rule above), `extension_unavailable` (the extension is
not running), `extension_timeout` (since 0.23, the extension sent nothing at all for longer than
[alive frames](#alive-frames) allow; for any extension, a `login`, `refresh`, `models`, `check` or
`quota` call ran past core's limit for it, see [Timeouts](#timeouts)). The Go SDK also sends it
with status `504` for an attempt its own [timeout](#timeouts) cut before any response byte.

An error may come after other events, for example when the upstream stream breaks halfway. Core
then reports it to the client in the client's stream format; it never retries once bytes have
reached the client.

## Login and refresh

Core owns the record of every account added by login: it stores the credential, with a version,
and decides when to renew it. The provider owns the protocol: how to sign in, and how to turn an
old credential into a new one, and, since 0.52, how to make a [lease](#lease) of one. An extension
that signs in to accounts lists `login` and `refresh` in `operations` (and `lease` when it makes
leases), and its ways of signing in in `login_methods`:

```json
"login_methods": [
  {"method": "device", "kind": "device", "label": "Device code"},
  {"method": "browser", "kind": "browser", "label": "Browser"},
  {"method": "api_key", "kind": "api_key", "label": "API key", "inputs": [{"name": "api_key", "label": "API key", "secret": true}]}
]
```

| Field | Meaning |
| --- | --- |
| `method` | Names the method in a login call. Unique within the extension. |
| `kind` | `api_key` (the user enters a key), `browser` (the user opens a URL and signs in: OAuth authorization code with PKCE, [RFC 7636](https://www.rfc-editor.org/rfc/rfc7636)) or `device` (the user enters a code on another device: [RFC 8628](https://www.rfc-editor.org/rfc/rfc8628)). |
| `access` | Since 0.67, optional, and only from an extension that reports `protocol_minor` 67 or more: `subscription` (the account the method adds is a plan paid by the month) or `key` (a key whose use is paid per request), whichever way the user enters it: a token pasted like a key can still be a subscription's. Core shows it in `pluxy account methods` and the panel groups the ways to add an account by it; a method that does not say, or says another value, is grouped by its `kind` and name. It does not set the account's routing: that follows the `kind` of the credential the login returns ([Accounts](#accounts)), so a method that says `subscription` should return an `oauth` credential. |
| `label` | For people. |
| `inputs` | What the user enters when starting the login: `name`, `label`, `secret` (hide it), `optional`. |
| `about` | Since 0.71, optional, and only from an extension that reports `protocol_minor` 71 or more: one or two sentences for people on what the method is for and how it differs from the extension's other methods, up to 300 bytes (core drops a longer one). The panel shows it under the label; without it, the panel describes the method by its `kind`. |
| `more` | Since 0.71, optional, as `about`: `true` marks a method most people never need, such as one that copies a sign-in made elsewhere. The panel lists it under the other ways to add an account. |
| `file` | Since 0.47, optional: the method also takes a credential file, which core reads with [`login_file`](#login_file) before it logs in. `import` names the management route that takes the file (`vertex` is `POST /vertex/import`), `input` is the method's input that gets the file's content, and `options` are values the route takes beside the file (its form fields or query parameters of the same names). |

### `login`

```json
{"type": "call", "id": "c-9", "op": "login", "account": {"id": "work", "settings": {...}}, "login": {"method": "device", "input": {}}}
```

`login.input` holds what the user entered for the method's `inputs`. The reply is a stream:
any number of `login.prompt` frames, then exactly one terminal frame, `login.done` or `error`,
after which the extension closes the connection.

```json
{"type": "login.prompt", "prompt": {"kind": "device", "user_code": "WDJB-MJHT", "verification_uri": "https://example.com/device", "expires_in": 900}}
{"type": "login.done", "grant": {"credential": {"kind": "oauth", "access_token": "...", "refresh_token": "...", "expires_at": 1767225600}, "label": "user@example.com"}}
```

A prompt tells the user what to do; a later prompt replaces an earlier one. Its fields:

| Field | Meaning |
| --- | --- |
| `kind` | `browser` (open `url`), `device` (open `verification_uri` and enter `user_code`) or `input` (enter `inputs`). |
| `message` | For people. |
| `url` | For `browser`. |
| `user_code`, `verification_uri`, `verification_uri_complete` | For `device`, as RFC 8628 section 3.2 names them. |
| `expires_in` | Seconds the prompt stays valid. |
| `inputs` | What the user may send back, with the same fields as a method's `inputs`. An input marked `optional` is one the login can end without. A browser prompt usually takes the address the browser was sent back to, for when the extension's own callback cannot be reached (the browser is on another machine than core): optional while that callback listens, since the login can end there, and required when it does not. |

While a login runs, core may send `login.input` frames on the same connection with what the user
entered for the last prompt; nothing else follows the call frame:

```json
{"type": "login.input", "input": {"redirect_url": "http://localhost:1455/callback?code=...&state=..."}}
```

Since 0.9, a login grant may also carry a `settings` object of non-secret,
extension-specific account settings. It must never hold a secret: secrets belong in
`credential`. The extension validates and normalises these settings before returning them.
When adding an account, core merges the grant's settings with those supplied by the caller:
caller-supplied properties win, including explicit `null`; nested objects are replaced as a
whole. On a login to an existing account, core adds each of the grant's settings that the
account's settings do not have, and changes none they already have, explicit `null` included. A
grant without settings leaves the caller's settings as they are.
Core validates grant settings at the extension boundary: `null` is treated as absent; any
other value must be an object with an encoded size of at most 8192 bytes. A non-object or oversized
value fails the login with `extension_protocol`. Caller settings must be an object or
absent (`null` also means absent); `POST /accounts` refuses a non-object with `invalid_request`
before starting a login. Like a grant's `identity`, core uses grant settings regardless of
the extension's reported minor version, an exception to the general minor-version rule.

Since 0.72, core keeps the connection open after `login.done` until it has decided on the grant,
then sends one last frame, `login.end`, and closes it:

```json
{"type": "login.end", "login_end": {"state": "failed", "code": "same_account", "message": "this sign-in is for account ..."}}
```

`state` is `done`, `failed` or `cancelled`; a failed login has the `code` and `message` of the
management API's login error, such as `same_account` (the sign-in is for an account core already
has) or `different_account`. An extension that serves a page to the person's browser, as the SDK's
callback listener does, can wait for it (at most 10 seconds) to tell the person how the sign-in
ended. An extension needs nothing else from it: it may close the connection after `login.done`
as before, and core sends the frame only to an extension that reports 0.72.

`login.done` carries the `grant`: the new `credential`, a `label` naming the account for people (not
secret) and, since 0.5, its `identity`: the upstream account the credential signs in to, as an
object of the fields the provider knows it by, such as `{"email": "user@example.com", "account_id":
"..."}`. Identity is not secret, has at most 16 fields, and each name and value is a non-empty
string (names up to 64 bytes, values up to 512). Core stores it with the account. On a new login to
an existing account, every field of the stored identity must be in the new grant's identity with the
same value, letter case aside; otherwise core refuses the login and keeps the old credential. Report
the fields that tell two accounts apart: for a provider whose users can belong to several
workspaces, both the user and the workspace. An account stored without an identity is checked by
`label` instead, when both have one: the last label a grant for it carried (none when no grant
carried one; for an account imported from a credential file, the file's e-mail), never a name a
person gave the account, which core shows in place of the grant's. An account stored before core
kept the two apart is checked by its old label, whoever gave it. A grant with an identity that
breaks these bounds fails the login with `extension_protocol`. A refusal (the user denied access,
the code expired, the key was refused) is an `error` with code `auth`. Closing the connection
cancels the login: stop polling and release any callback listener. A login may wait for a person for
a long time; core ends it after 15 minutes.

The provider does the protocol work: generating and checking the PKCE verifier and `state`,
polling the token endpoint at the interval it gave (and slowing down on `slow_down`), and talking
to its own callback. Core never sees a verifier or an authorization code, only the credential.

### `login_file`

Since 0.47. Core reads a credential file for a login method with `file` before it logs in, to learn
which account the file adds, without the extension signing in or reaching the network. Core sends it
only to an extension that reports `protocol_minor` 47 or more and lists `login_file` in
`operations`.

```json
{"type": "call", "id": "c-12", "op": "login_file", "login": {"method": "service_account", "input": {"service_account": "{...}", "location": "us-east1"}}}
```

`login.input` holds the file's content under the method's `file.input`, and each option the person
gave under its name. The reply is one frame, then the extension closes the connection:

```json
{"type": "login_file.result", "file": {"id": "vertex-my-project", "settings": {"vertex": {"project": "my-project", "location": "us-east1"}}, "label": "my-project (sa@my-project.iam.gserviceaccount.com)", "reply": {"project_id": "my-project", "email": "sa@my-project.iam.gserviceaccount.com", "location": "us-east1"}, "auth_code": "invalid_service_account"}}
```

| Field | Meaning |
| --- | --- |
| `id` | The ID of the account the file adds; required, at most 1024 bytes. Core refuses an ID that is not a valid account ID as it refuses one a person gives. |
| `settings` | A new account's settings: an object of at most 8192 bytes that never holds a secret (core refuses settings that hold a piece of the method's secret inputs). |
| `label` | Names a new account for people; at most 512 bytes. |
| `reply` | What core adds to its reply to the import, by name: at most 16 fields, names up to 64 bytes, values up to 512. Not secret. |
| `auth_code` | The code of core's reply when the login refuses the file's credential (an `error` with code `auth`): a 400 whose message starts with the code's words, as `invalid service account: ` does for `invalid_service_account`. A lower-case letter followed by at most 63 lower-case letters, digits and `_`. |

When an account by that ID exists and belongs to the extension, core calls `login_file` again with
`account`: its `id`, `settings` and a `credential` holding only its `kind`. The extension answers
again (the settings, label and reply for that account, such as the location it already has), or
refuses. Core then logs in with the method: a login to the existing account, or to a new one with
`id`, `settings` and `label`, whose input is the file's content under `file.input`.

To refuse a file, answer an `error` with code `invalid_request`: its `provider_code` is the code of
core's reply (default `invalid_request`), and `status` 409 makes the reply a 409, for a file that
conflicts with the existing account. Core removes the method's secret inputs from the result and
from an error, and from the program's output while the call runs, as for a login, and treats a result that breaks these bounds as `extension_protocol`.

### `refresh`

```json
{"type": "call", "id": "c-12", "op": "refresh", "account": {"id": "work", "settings": {...}, "credential": {...}}, "refresh_reason": "scheduled"}
```

Since 0.56, and only to an extension that reports `protocol_minor` 56 or more, `refresh_reason` says why
core renews the credential, for a provider whose token endpoint takes the reason: `scheduled` (the
time core renews it at has come: its `refresh_at`, or an earlier one for a sign-in it
[shares](#lease)), `expiry` (its `expires_at` is within 5 minutes or past), `rejected` (the upstream
refused it) or `manual` (someone asked for a renewal through the management API). A renewal already
running when another reason comes up carries the reason of the one that started it. An extension that
does not know the value treats it as absent.

The reply is one frame: `refresh.done` with the renewed credential, whole (core replaces the
stored one with it; keep the old refresh token when the provider did not send a new one), or an
`error`:

```json
{"type": "refresh.done", "grant": {"credential": {"kind": "oauth", "access_token": "...", "refresh_token": "...", "expires_at": 1767229200}}}
```

| Failure | Report |
| --- | --- |
| The provider refused the grant itself (OAuth `invalid_grant`): only a new login helps. | Code `auth`, scope `credential`, not retryable. Core marks the account as needing a new login and sends no more refreshes for it on its own. Until the credential's `expires_at` passes, requests keep using its `access_token`; one with no `expires_at`, or one whose refresh core sent because the upstream refused that `access_token`, is held at once. |
| The request never reached the token endpoint (connection refused, host name not found, TLS handshake failed). | Code `unavailable`, scope `endpoint`, retryable. Core keeps the credential and tries again later. |
| The token endpoint answered 5xx, or the request was sent and then failed (the connection was reset or timed out, or the reply could not be read). | Code `unavailable` (or `upstream`), scope `endpoint`, not retryable, with `retry_after_ms` when known. Core keeps the credential and tries again later. |
| The token endpoint rate limited the call (429). | Code `rate_limit`, retryable, with `retry_after_ms` when known. Core keeps the credential and tries again later. |

Core sends at most one refresh per credential at a time. A request waits for that call unless the
credential has an `access_token` and an `expires_at` still to come; then the request uses it and the
refresh runs alongside. It applies the result only if the stored credential has not changed since
the refresh began (a new login, a removal); otherwise the result is discarded. A refresh call is
never cancelled because a client stopped waiting (a provider that rotates refresh tokens, [RFC 9700
section 4.14](https://www.rfc-editor.org/rfc/rfc9700#section-4.14), may already have retired the old
one): only core shutting down, or the call running past its minute (see [Timeouts](#timeouts)), ends
it. A core that is stopping starts no refresh, and before it stops its extensions it waits up to 8
seconds for the refreshes already running, so a credential renewed then is saved. When saving the renewed credential fails, core uses it anyway and saves it again later; while
core runs, it never sends the old refresh token again. If core stops before a save works (a crash,
or a last save at shutdown that fails), the old credential is what is on disk, and the next start
treats it as below.

Before it sends a refresh, core notes in the account's record that a renewal is out. A reply that
says the request never reached the token endpoint (`retryable` true), or an extension that was not
running, clears the note; so does a new credential or a refusal. Any other failure (a 5xx, a request
that failed after it was sent, a call that ran past its minute or was cut off by core stopping)
leaves it, since the provider may have spent the refresh token; so does a core that stops while the
call runs. While the note is there and the credential has an `access_token` whose `expires_at` is
more than 2 minutes away, or that has no `expires_at`, core keeps using that access token and does
not renew on its own until 2 minutes before `expires_at`, or at all without one (a provider that spent the refresh token
refuses it, and some then revoke the whole sign-in, access token included). An upstream that
refuses the access token still renews, once 5 minutes have passed since the failed call, and a
person asking for a renewal renews at once. The note is kept on disk with the credential, so a
restart keeps to it; when it cannot be saved, core keeps it in memory, sends the refresh, and saves
the note as it saves a renewed credential.

Core renews a credential at its `refresh_at` (on the first request after it; a home renews the
sign-ins it can lend with no request, [link.md](link.md#sign-ins-kept-fresh)), before
first use when it is an `oauth` credential with no `access_token` (core does not send one on a
request while the extension can renew it; a renewal that returns one counts as giving a credential
already due), and when the upstream refuses it with an `auth` error (once per request). After a
renewal that failed in a way that may pass (a refresh that ran past its minute is one), core waits 5
minutes (or the `retry_after_ms` given) before renewing automatically again; after one that gave a
credential already due for renewal, 30 seconds. An extension never refreshes on its own.

### `lease`

Since 0.52. A lease is a credential that makes calls on an account and nothing else: it cannot
renew or re-create the sign-in it came from. Core asks for one to let a core on another device use
the account while only the core that holds the sign-in renews it. Core sends `lease` only to an
extension that reports `protocol_minor` 52 or more and lists `lease` in `operations`.

```json
{"type": "call", "id": "c-14", "op": "lease", "account": {"id": "work", "settings": {...}, "credential": {...}}}
```

The account carries the stored credential, whole. The reply is one frame: `lease.done` with the
lease, or an `error`.

```json
{"type": "lease.done", "grant": {"credential": {"kind": "oauth", "access_token": "...", "expires_at": 1767229200, "data": {"account_id": "..."}}}}
```

A lease:

- has the stored credential's `kind`, so the account stays in the same pool;
- holds what `generate`, `count_tokens`, `endpoint`, `models`, `check`, `quota` and sessions need to
  make calls on the account, and an extension's every operation works with it in place of the
  stored credential;
- never holds a `refresh_token`, a `refresh_at`, or anything else that renews or re-creates the
  sign-in, such as a client secret, a service-account key, a login token or an ID token the
  provider trades for an API key (OpenAI's does). Build it from the fields calls read (an
  allow-list), never by removing the ones you know of from the stored credential, so that a field
  the stored credential gains later stays out of leases;
- has `expires_at` when its access token stops working, when that is known.

Answer from the stored credential, without reaching the provider, unless the provider can mint a
token for calls only (a service account's access token, a downscoped token); then the lease holds
that token and its `expires_at`. A lease holding a minted token should have more than 20 minutes to
live, because the core that lends it asks for the next one 15 minutes before it expires. Never
start a sign-in or spend a refresh token to make a lease.

| Failure | Report |
| --- | --- |
| The credential cannot be leased (a sign-in with no access token, or a kind the extension does not lease). | Code `unsupported`, scope `credential`. The account stays on the core that holds it. |
| Minting a token failed. | As for [`refresh`](#refresh). |

Core refuses a `lease.done` whose lease has another kind, holds neither `api_key` nor
`access_token`, or holds a `refresh_token`, a `refresh_at` or the stored refresh token anywhere in
it, as `extension_protocol`. In Go, `sdk.CallOnly` builds a lease from the stored credential and
the `data` a type of the extension's own lists, and the SDK refuses a lease core would refuse.
`sdk.LeaseKey` leases an API key with the address `sdk.BindKeyAddress` recorded on it, so a lease
of a key checked at a gateway is sent only there too.

### Errors in login and refresh calls

For a `login` or `refresh` call, `retryable` is true only when the provider certainly did not run
the request: it never reached the provider, or, for a `refresh`, the provider refused it with a 429.
Send `retryable: true` for the first only when you are sure of it: the connection was refused, the
host name was not found, the TLS handshake failed, or anything else went wrong before the first
byte of the request was written. A request that was written may have run, so these are not
retryable: a 5xx answer, a connection that was reset or timed out after
the request was sent, and a reply that could not be read or understood. Keep the code and scope you
would use otherwise (for example `unavailable` with scope `endpoint`) and set `retryable` false.
For a `refresh`, a 429 stays retryable, with `retry_after_ms` when the provider said how long: the
provider refused to run the request. For a `login`, a 429 is an answer like any other: set
`retryable` false and keep `retry_after_ms`, and the person starts the sign-in again
(`sdk.APIKeyLogin` does this).

A login that polls for the user (the device grant) polls again after a poll that failed before the
request was sent, after a 429 or a 5xx answer (waiting the interval, or `Retry-After` when that is
longer, at most 5 minutes), and after `authorization_pending` and `slow_down`, which work as RFC 8628
says. It goes on until the user approves, the code's lifetime is over, or the call is cancelled. It
stops with the error when the provider refuses the grant for good (`invalid_grant` and the like),
when it answers anything else that is not a success and that the provider does not use for "not
approved yet", or when a poll failed after it was sent and no answer came back: that one is
`unavailable` and not retryable (`sdk.PollDevice` does this).

In Go, `sdk.TrackSend` wraps a request and tells you, after it failed, whether any of it was
written.

## Sessions

Since 0.1. A **session** is a run of requests that needs the same upstream connection, on the
same account, for its whole life: one local connection, one account, one request (a **turn**) at
a time. For example, a Responses WebSocket keeps the previous response in memory for that socket
only (with `store: false`, nothing else holds it), so the next request names it with
`previous_response_id` and sends only the new input.

Core opens sessions only with an extension whose describe lists `session` in `operations` and
reports `protocol_minor` 1 or more.

### Opening a session

```json
{"type": "call", "id": "c-21", "op": "session", "account": {...}, "session": {"format": "openai.responses"}}
```

| Field | Meaning |
| --- | --- |
| `session.format` | The kind of session: the request format of its turns, whose upstream state the session holds. The only kind is `openai.responses` ([below](#openairesponses-sessions)). |

The extension answers with one frame:

- `{"type": "session.ready"}`: the session is open. The extension may connect to its upstream now
  or at the first turn.
- An `error` event, after which it closes the connection: it will not hold this session. Code
  `unsupported` with scope `credential` means this account does not take sessions (for example,
  its settings turn the upstream WebSocket off); core then sends the same requests to that account
  as separate `generate` calls and keeps the conversation itself. Any other error fails the
  request that needed the session.

### Turns

```json
{"type": "session.turn", "account": {...}, "request": {...}}
```

Core sends a turn and reads its reply as for a `generate` call: events under the same ordering
rules, ending in one `finish` or `error`. Core sends the next turn only after the last one's
terminal event: once it has read that event, a turn it sends is never refused. A `session.turn`
that arrives before the extension has started to write that event breaks the protocol: the Go SDK
ends the session, cancelling the running turn and closing the connection. One that arrives while
the extension is writing that event is held as the next turn, and its `Turn` starts only once the
write has finished and the previous `Turn` has returned. A turn's `error` ends that turn, not the
session.

| Field | Meaning |
| --- | --- |
| `account` | Always the account the session opened with (the same `id`). Its `credential` is the newest one core holds, which may have been renewed since the session opened: use it for any new upstream connection. A connection already open stays as it is. |
| `request` | A model request, as for `generate`. A turn may continue the session's previous response; for `openai.responses`, `native.body.previous_response_id` names it and `items` hold only the new input. A turn that continues nothing carries the whole conversation. |
| `capture` | Since 0.13: true when core asks for the turn's [upstream capture](#upstream-capture), as for `generate`. |
| `payload` | Since 0.15: the [payload rules](#payload-rules) that apply to the turn, as for `generate`. Absent: none. |
| `alive` | Since 0.23: true when core takes [alive frames](#alive-frames) on the turn, as for `generate`. |
| `raw_parts` | Since 0.49: true when core takes [`raw.part`](#events) events on the turn, as for `generate`. |

Core removes every credential the session has carried, in all the forms listed under
[Secrets](#secrets), from every event of every turn.

### Interrupts

```json
{"type": "session.interrupt", "raw": {"type": "response.interrupt", "response_id": "resp_1", "mode": "discard_partial_items"}}
```

While a turn runs, core may send `session.interrupt` with the client's own control message in
`raw`, in the session's format. Core sends it only when it targets the running turn's response
(the `id` in the turn's `response.start`). The extension passes it to the upstream and carries on
with the turn: whatever the upstream sends back (an acknowledgement, a `response.incomplete`)
arrives as the turn's events. Nothing answers the frame itself. An extension whose upstream cannot
be interrupted ignores it.
An interrupt that arrives after the turn's terminal event has been written (the turn ended as
core sent it) targets no running turn, and the extension ignores it. The Go SDK passes every other
interrupt, including one that arrives while the terminal event is being written, to the session's
`Interrupt`, once each and in the order core sent them, while the turn's `Turn` runs. Interrupts
still waiting when `Turn` returns target a response that has ended, and are dropped. It keeps
reading the connection while interrupts wait, so it sees core close it; more than 16 MiB of
waiting interrupts ends the session, and so does an `Interrupt` call still running 10 seconds after
its turn's `Turn` returned.

### Ending a session

- Core ends a session by closing the connection: when the client disconnects, when the extension
  generation is replaced (an idle session at once, one with a running turn after that turn), and
  at shutdown. A running turn is cancelled, as when core closes a `generate` call; the extension
  then closes its upstream connection.
- The extension may end a session by closing the connection between turns. Core then treats the
  session as gone: a later turn that continues it fails without reaching the extension, and one
  that continues nothing opens a new session.
- When the upstream connection is lost, the extension keeps the session. A turn running at the
  time ends with an error; a later turn that continues a response held on the lost connection
  fails before any other event (for `openai.responses`, as described below); a turn that
  continues nothing connects to the upstream again, on the same account.

A session holds its extension generation like a running request, so core never moves it to
another account, another extension or a newer generation: no credential changes account halfway
through a conversation whose state lives upstream. A crash or stop of the program ends the session.

Liveness: the extension checks its upstream connection itself (for example, a read deadline between
upstream messages), which stands in for a time limit on the session. The local session
connection needs none: either end sees the other go when the connection closes.

### `openai.responses` sessions

The upstream is a Responses WebSocket (`/v1/responses`, as in
[OpenAI's WebSocket mode](https://developers.openai.com/api/docs/guides/websocket-mode)). Each turn
is a Responses request: `native.format` is `openai.responses` and `native.body` is the client's
`response.create` message. The extension sends it upstream as one `response.create` text message,
after applying the turn's [payload rules](#payload-rules) to it.

- `previous_response_id` and `generate` pass through as the client sent them, unless a payload
  rule changes them; the response a turn continues is the `previous_response_id` of the message
  as it goes out, after the rules. A warmup (`generate: false`) is answered like any turn.
- Every upstream message the turn receives is one event with the message in `raw`, as for a
  streamed Responses reply ([Events](#events)); messages the model has no event for travel as
  `native` events.
- An upstream `error` message or `response.failed` ends the turn with an `error` event carrying
  the message in `error.raw`; codes and scopes are chosen as for the same failure over HTTP.
- A connection lost during a turn ends it with an `error`: code `unavailable`, status 502,
  `provider_code` `upstream_websocket_lost`, not retryable (the upstream may have run the turn).
- A turn whose upstream will not take a WebSocket (the Codex extension counts an answer of 400,
  404, 405, 426 or 501 to the upgrade) fails before any other event with an `error`: code
  `unsupported`, scope `credential`, `provider_code` `upstream_websocket_refused`. Core then closes
  the session and answers that turn, and the client socket's later turns on that account, as it
  does for an account that takes no sessions. Any other error of a session turn is that turn's
  failure.
- A turn that continues a response the session no longer holds (its connection was lost) fails
  before any other event with an `error`: code `invalid_request`, status 409, scope `request`,
  `provider_code` `previous_response_not_found`. The client must send the whole conversation again,
  without `previous_response_id`.

Core serves the client side, `GET /v1/responses` upgraded to a WebSocket, and pins one client
socket to one session. Turns on an account that takes no sessions go out as separate `generate`
calls, each carrying the whole conversation so far: core keeps the earlier input and output and
removes `previous_response_id`.

## The attach connection

Since 0.39. A program whose describe lists `attach` in `operations` gets its package's settings:
the values of the schema in the manifest's `config`, which people set in the panel or with
`PATCH /extensions/{id}/config` ([management-api.md](management-api.md)). Right after `describe`,
before any other call, core opens one more connection and sends:

```json
{"type": "call", "id": "c-2", "op": "attach", "generation": 3, "settings": {"greeting": "hello", "token": "sk-..."}}
```

| Field | Meaning |
| --- | --- |
| `settings` | Every setting, as one object by the names of the schema's properties: the stored value, or the property's `default` when none is stored. Properties with neither are left out. Values the schema marks `writeOnly` are included, and are secret (below). A text property whose name says it is a secret (`api_key`, `client_secret`, `password`, `access_token`, ...) and that has no `enum` counts as `writeOnly` whether or not the manifest says so, and core adds `"writeOnly": true` to the schema it serves. A change must give a `writeOnly` value of at least 8 bytes. `{}` when the manifest has no `config`. |
| `generation` | The config revision core started the program for, for logs. |

The extension answers with one frame, within the deadline the handshake and `describe` keep to:

```json
{"type": "attach.ready"}
```

or with an `error` event (see [Errors](#errors)) when it cannot work with these settings. Core
then does not use the program: a new package or config revision is refused, as when `describe`
fails, and the version that runs keeps serving; a restart that fails this way counts as a crash.

The connection stays open while the program runs. Every frame on it carries a `type`, and every
frame core sends carries an `id`, unique among the frames and calls core sends that program, so
that later versions can send calls both ways on the one connection and match each reply to its
call. In 0.39 core sends one kind of frame, each time the package's settings change:

```json
{"type": "configure", "id": "c-9", "settings": {"greeting": "bonjour", "token": "sk-..."}}
```

It holds all of the settings, as in `attach`, and has no reply. Core sends these frames in order,
and leaves out one that a newer one replaced before it was sent, so the last frame the extension
has read always holds the current settings. An extension skips a frame whose `type` it does not
know; core does the same with frames from the extension, and logs the first one.
Since 0.42 the connection also carries [events and host calls](#events-and-host-calls), and since
0.44 core's [`ui.data`](#uidata) calls for a piece's data.

Core closes the connection when it stops the program, and when a new version takes the program's
place (the old program finishes its running calls, as under [Shutdown](#shutdown), but gets no more
settings). When the extension closes the connection, or sends a frame core cannot read (longer than
the frame limit, or not JSON), core counts it as a crash: it kills the program and restarts it
after the backoff, and the new program gets the current settings in its `attach`. The same happens
when the extension does not take a frame core sends within 1 minute, the limit of a `check` or
`quota` call (see [Timeouts](#timeouts)). A program that keeps crashing is quarantined, as under
[Shutdown](#shutdown).

A program that lists `attach` is stopped for having no calls like any other (`idle_stop_ms` in
[config.md](config.md#extensions)), and core closes its connection then; that is not a crash. A
settings change while it is stopped does not start it: the next call starts it, and its `attach`
holds the settings as they are then.

Core never logs settings. It removes the values of `writeOnly` settings that are 8 bytes or longer (a change must give at least 8 bytes; a shorter value stored before that rule is not removed),
and the secrets its rules find in settings by their names (as in an account's `settings`, see
[Secrets](#secrets)), from the extension's stderr and stdout lines and from its replies to calls,
also after a change replaced them. A call's replies, a session turn's and a login's are cleaned of
every secret core has sent the program, also one sent while the call runs, from the moment core
sends it, in the same places core cleans of an account's secrets (see [Secrets](#secrets)): the
events' error text and upstream fields, a login's prompts, diagnostics, and the pieces of a body
passed through, and a tool call's name, like its call ID. Generated text is the reply itself and
is passed on as it is, as are a login grant's label and identity. A body piece that core has already sent on to the
client before the change cannot be taken back, and the bytes core still held back of a secret cut
across pieces go through the new secret's check.
Still never write them in either.

In Go, set `sdk.Extension.Configure`: the SDK then lists `attach`, calls `Configure` with the
settings of the `attach` call and then of the `configure` frames, one at a time, and answers
`attach.ready`. When several frames arrive while `Configure` runs, it next gets only the newest.
It keeps reading the connection while `Configure` runs, and ends `Configure`'s context when the
connection closes. An error from the first call is sent as the error event; an
error from a later call is logged and closes the connection, so core restarts the program. The SDK
also lists `attach` when `Events` or `Attached` is set ([below](#events-and-host-calls)), or
`Pieces` ([UI pieces](#uidata)); without `Configure` it answers `attach.ready` at once.

## Events and host calls

Since 0.42 the [attach connection](#the-attach-connection) carries two more things: the events core
publishes, to a program whose package listens to them, and calls the program makes into core, which
core answers. Both go to programs that report `protocol_minor` 42 or more and list `attach`.

### Listening to events

A package lists the event types its program wants in `contributes.events`:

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
| `pieces.changed` | The [pieces](#ui-pieces) in some slots change; `slots` lists those slots | none |
| `ext.<package>.<event>` | A package emits one of its own events with `events.emit`, such as `ext.acme/quota-alerts.running_low` | none |

The data of each type is the same as on the management event stream
([management-api.md](management-api.md#events)), except that `request.finished`, `account.changed`
and `quota.updated` reach a package without `name` and `account_name`, which can be an e-mail
address, `request.finished` also without `device_name`, the name a person gave a device, and
without `error`, the message the client was sent, and `account.changed` without `reason`, both of
which can quote a provider's error. Core refuses a package that lists a type it does
not know, a type twice, or a type whose permission is not in `permissions`. A package that lists
events keeps its program running while it is enabled (it is not stopped for having no calls), and
core refuses to load it when its program's describe does not list `attach` or reports a
`protocol_minor` below 42.

Core sends each event as one frame, with no reply:

```json
{"type": "event", "id": "c-12", "event": {"id": 118, "type": "quota.updated", "at": "2026-12-01T09:30:00Z", "data": {"account": "alpha-1", "provider": "test/alpha", "fetched_at": "2026-12-01T09:30:00Z", "quota": {"plan": "Pro", "limits": [{"id": "five_hour", "label": "5-hour limit", "used_percent": 85, "resets_at": 1764590400}]}}}}
```

| Field | Meaning |
| --- | --- |
| `event.id` | The event's number on core's bus, rising; the same event has the same number for every listener. |
| `event.type`, `event.at`, `event.data` | What happened, when (UTC), and its data. |
| `event.lost` | How many events of the listed types this program missed just before this one. |

Events come in the order core published them. Core never waits for a listener: it keeps up to 1024
events for each program, and drops what does not fit, counting it in the next event's `lost`; it
sends nothing while the program is not running, so a program that starts reads what it needs with
host calls. Credentials and the text of requests are never in an event. An account's `reason` in
`accounts.list` is the `action` of its health as `GET /accounts` shows it (`sign_in`, `new_key`,
`edit_config`, `check_provider`, `wait`, `turn_on`, `check_home`, `allow_paid_usage`, `install_extension`, `enable_extension` or `check_extension`), a code and never a provider's
message; it is left out when the account needs nothing from a person. The message
itself (the health's `why`) goes to the management API only.

### Host calls

A program calls core by sending a `host` frame on its attach connection, at any time after its
`attach.ready`:

```json
{"type": "host", "id": "h-7", "method": "notify", "params": {"title": "Running low", "body": "alpha-1 has 15% of its 5-hour limit left.", "tone": "warn"}}
```

Core answers each call with one frame that repeats its `id`, holding either `result` or `error`:

```json
{"type": "host.result", "id": "h-7", "result": {"id": "n-3"}}
{"type": "host.result", "id": "h-8", "error": {"code": "permission_denied", "message": "acme/quota-alerts did not list the permission usage.read, which usage.query needs"}}
```

The `id` is the program's own: 1 to 64 bytes of UTF-8, different from every other call of the
program's that has not been answered; core skips a call with any other `id`, noting it in its log.
Results may come in any order. A program may have 16 calls waiting, each counted until core has
queued its result and finished its work on it; core answers a 17th at once with `rate_limit`. Core sends
results as the program reads them: while the program does not read, core queues at most 64 events
and results (4 MiB, or one larger frame) and stops reading the program's calls. Core gives each call a time
limit (one minute; five minutes for `generate`), after which it answers `unavailable`, and when the
connection closes it abandons the calls it has not answered. Core refuses `notify` params over
16 KiB, and `events.emit` params over 16 KiB more than the data's limit, with `too_large` without
reading them. Calls refused for a missing permission, an unknown method, too many waiting or params
over these sizes do not count toward the rate limits below. A program that starts with core waits
for its calls' results until core has started.

| Method | Permission | Params | Result |
| --- | --- | --- | --- |
| `state.get` | none | `key` | `found`, and `value` when found |
| `state.put` | none | `key`, `value` (any JSON) | nothing (`{}`) |
| `state.delete` | none | `key` | `found` |
| `state.list` | none | `prefix` (optional) | `keys`, sorted |
| `accounts.list` | `accounts.read` | `provider` (optional, a package ID) | `accounts`: each with `id`, `public_id`, `label`, `provider`, `kind`, `state`, `until`, `reason` (the code above, not the provider's message), `disabled`, `priority` and `quota_only` (`true` for an account core never sends a request to), as `GET /accounts` shows them, and never a credential |
| `quota.get` | `quota.read` | `account` (optional) | `readings`: the last quota reading core holds of each account (or the one), each with `account`, `public_id`, `label`, `provider`, `fetched_at`, `source` (0.51: `check` when core read it from the provider, `reply` when a reply showed it) and `quota` as in [`quota`](#quota); core reads nothing new for the call |
| `quota.refresh` | `quota.read` | `account` | Since 0.46. One reading, read from the account's provider for the call, with the fields of a reading of `quota.get` |
| `quota.history` | `quota.read` | `account`; `since` and `until` (optional, Unix seconds) | Since 0.51. `readings`: the readings core kept of the account, oldest first, with the fields of a reading of `quota.get`, as `GET /accounts/{id}/quota/history` gives them |
| `accounts.models` | `accounts.read` | `account` | Since 0.46. `models`: the account's models as `GET /accounts/{id}/models` lists them, each with the provider's fields of a [model](#models) (`id` and those the provider gives, except `native`), `names` (the names core serves it under) and `excluded` (true when the account's settings leave it out), and never a credential |
| `usage.query` | `usage.read` | `since`, `until` (RFC 3339 times), `model`, `provider`, `account`, `key_id`, `failed`, `after` and `limit` (up to 1000, 100 when left out or 0), each optional | `events` (usage records, as `request.finished` carries them but without `account_name` and `device_name`, which can be an e-mail address or a name a person gave a device, and without `error`, which can quote a provider), `next` and `more`, as `GET /usage/events` pages them |
| `notify` | `notify` | `title` (one line, 1 to 120 characters), `body` (up to 1000 characters), `tone` (`info`, `good`, `warn` or `bad`; `info` when left out), `account` (optional, the account it is about) | `id` |
| `generate` | `generate` | `request`, a [request](#the-request) in core's model, or since 0.46 one with only a native body (below); `account` (optional) to send it to that account only (an account that only shows its quota fails with code `not_found`) | `account`, `provider` and `model` that served it, `text` (the reply's text), `finish` (its finish reason) and `usage` |
| `routing.reset` | `routing.write` | `account` | `cleared`: how many cooldowns core lifted |
| `events.emit` | none | `event` (1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter), `data` (any JSON, up to 64 KiB) | nothing (`{}`) |

- **State** is the package's own: a key is 1 to 256 bytes of UTF-8 with no control characters, a
  value up to 1 MiB of JSON, and a package holds at most 10,000 keys and 64 MiB. Core writes each
  change to disk before it answers, keeps the state while the package is turned off and across
  upgrades, and deletes it with the package.
- **Notifications** show in the panel and the app, and on the management event stream as a
  `notification` event naming the package. Core keeps the last 100 (`GET /notifications`).
- **`generate`** goes through core's routing like a client request: to the model's accounts, or
  only the named one, with retries and cooldowns as usual; it is not streamed to the program, and a
  failure comes back as the request's own error (such as `quota`). Its usage record names the
  package in `package`. Of the [hooks](#hooks), only `attempt` hooks run for it, and only another package's that list no `formats`; none of the calling package's own hooks runs for it. Of
  `request.native.headers`, with or without `items`, core keeps only those it would take from a client's request in the native body's format (the ones
  [`native`](#the-request) lists; none for other formats), drops one whose value holds a control
  character other than tab, and of two spellings of one name keeps the one that sorts first byte by
  byte (`Anthropic-Beta` before `anthropic-beta`).
- **`generate` with a native body**: since 0.46 `request.items` may be empty when `request.native`
  holds a client body in `openai.chat`, `openai.responses`, `anthropic.messages` or
  `gemini.generate_content`. Core parses `native.body` as it parses a client's request in that
  format: `model`, `stream`, `items`, `tools`, `options` and `origin` come from the body (for
  `gemini.generate_content`, whose body holds neither, `model` and `stream` come from the request,
  and `model` is required). It keeps `native`, with its headers kept as above, so a provider that
  speaks the format sends the body upstream unchanged ([native-only calls](#native-only-calls) apply
  as to a client's request). A `request.model` given with the body wins over the body's, as the model of a
  client's request does: core routes by it and puts it in the body's `model`. A thinking suffix on
  the model, as in `m(high)`, comes off the model and the body's `model` and sets the request's
  thinking, as for a client's request. An `openai.chat` body with a `prompt` and no `messages` is
  a `/v1/completions` body: core parses it as that route does, into a chat whose one user message
  is the prompt. A body that does not parse fails with `invalid_request` and the parser's message.
- **`quota.refresh`** reads the account's quota as `GET /accounts/{id}/quota` does: core starts
  the account's provider when it is not running, waits at most 30 seconds for the reading, records
  it for routing and publishes it as `quota.updated`. The provider's error comes back with its code
  and message but without its raw data, as `generate`'s does; an account whose provider reads no
  quota fails with `unsupported`.
- **`routing.reset`** lifts an account's cooldowns, as `pluxy account clear` does. It does not
  turn on an account a person turned off, nor one its provider closed.
- **`events.emit`** publishes `ext.<package>.<event>` with the package's ID, to listeners that list
  it and on the management event stream.

Core removes the secrets it holds for the program (its accounts' credentials and the package's
secret settings, by the rules of [Secrets](#secrets), which leave a settings secret shorter than 8
bytes in text) from a notification's text and an emitted event's data before it publishes them.

Errors have the shape of an [error event's](#errors) `error`, with these codes:

| Code | When |
| --- | --- |
| `permission_denied` | The package's `permissions` do not list what the method needs. |
| `invalid_request` | A parameter is missing, of the wrong type, or out of its range. |
| `not_found` | The `account` names no account. |
| `too_large` | A state value, the package's state, an event's data, or a call's params are over their limit. |
| `rate_limit` | More calls than the method allows (below), counting the calls core refuses for their params' values or their account, or 16 calls waiting; `retry_after_ms` says when to try again when core knows. |
| `unsupported` | Core does not know the method, or, for `quota.refresh`, the account's provider reads no quota. |
| `unavailable` | Core cannot answer now: usage statistics are off (`usage.query`), or the call passed its time limit before core started or answered. |
| `internal` | Anything else. |

`generate` also fails with the codes of a client request's errors, and `quota.refresh` and
`accounts.models` with those of the provider's.

Each package may call each method this often, with bursts of the second number:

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
`Attached`. `conformance.Run` checks a program against a fake core, `conformance.Core`, that sends it events
and answers its calls (`Target.Events`, `Target.Calls`).

## UI pieces

Since 0.44 a package can add pieces to the pages of the panel and the desktop app: a number, meters,
a list, a chart or labelled values, which the UI draws with its own components and theme in named
places on its pages, called slots. A piece declares its slot and the shape of its data, and its data
comes from core or from the package's program. Core checks the data against the declared shape and
its limits before the UI shows any of it, so a piece cannot break a page.

### Declaring pieces

A package lists its pieces in `contributes.pieces`:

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
| `slot` | Where the piece goes, from the [slots](#slots) below. |
| `id` | 1 to 64 characters from `a-z`, `0-9`, `_` and `-`, starting with a letter or digit, unique in the package. |
| `title` | One line of at most 80 characters. Required. |
| `summary` | Optional: one line of at most 300 characters. |
| `shape` | `stat`, `meters`, `list`, `chart` or `annotations` ([shapes](#shapes)). |
| `source` | Where the data comes from: `program` (when left out), `counter`, `quota.account`, `quota.pool` or `quota.history` ([sources](#sources)). |
| `counter` | With source `counter` only, and required with it: which of the package's counters. |
| `label` | With source `counter` only: the label core gives the counter's numbers, at most 80 characters (`today` when left out). |
| `refresh_seconds` | How long core keeps the piece's data before it reads it again, 5 to 86400 (60 when left out). |

Core refuses a package with more than 32 pieces, a field it does not know, two pieces with the same
`id`, a piece whose fields do not fit the table above or its source's rules, and a
`pieces_version` other than `0` or with no pieces.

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

The params say which account or request a piece is shown for; a program gets them in
[`ui.data`](#uidata).

### Sources

| Source | Shapes | Data |
| --- | --- | --- |
| `program` | any | The package's program answers a [`ui.data`](#uidata) call. Needs `protocol` and `programs`. |
| `counter` | `stat`, `chart` | Core's count of what the package's own rules or hooks did: as a `stat`, today's count; as a `chart`, one point a day for the last 7 days. `counter` is `rule_matches` (rule matches) or `rule_refusals` (requests its rules refused), which need `contributes.rules`, or `hook_refusals` (requests its hooks refused), `hook_timeouts` (hook calls past their budget) or `hook_overloads` (hook calls that found no free connection), which need `contributes.hooks`. |
| `quota.account` | `meters`, in `account.detail` only | The account's quota windows, from the last quota reading core holds. |
| `quota.pool` | `meters` | The pooled quota totals across accounts. |
| `quota.history` | `chart`, in `account.detail` only | How the account's limits filled and reset over the last 30 days, from the quota readings core keeps. |

A package with only core-sourced pieces runs no program for them.

### Shapes

A piece's data is one JSON object with the fields of its shape and no others, at most 256 KiB. A
field is either left out or of its type: `null` is refused anywhere, also for an optional field. Text
is one line (no control characters). A `tone` is `neutral`, `good`, `warn`, `bad` or `info`;
themes give tones their colours, and data never carries colours.

| Shape | Fields |
| --- | --- |
| `stat` | One number: `value` (a number, required), `label` (required, at most 80 characters), and optionally `unit` (at most 16), `delta` (a number, the change to show beside the value) and `tone`. |
| `meters` | `items` (required, and may be empty): at most 200 bars that fill toward a limit, with the fields of a quota window. Each has `label` (required, at most 80 characters), and `used_percent` (0 to 100) or `used` (0 or more) with `limit` (above 0); `unit` (at most 16), `resets_at` (when it empties, in Unix seconds) and `tone` are optional. |
| `list` | `items` (required, and may be empty): at most 200 entries, each with `title` (required, at most 80 characters), `detail` (at most 300), `badge` (at most 32), `tone` and `href`, a place in pluxy's UI starting with `#/`, at most 512 bytes with no spaces. |
| `chart` | `kind` (`line`, `bar` or `area`), optionally `unit` (at most 16 characters), and `series`: 1 to 4, each with `label` (required, at most 80) and `points`, at most 500 pairs `[t, v]` of exactly two numbers, `t` in whole Unix seconds. |
| `annotations` | `items` (required, and may be empty): at most 200 labelled values about one thing, such as a request, each with `label` (required, at most 80 characters), `value` (required, at most 300) and `tone`. |

The panel and the app draw a `line` or `area` chart against time, with the value under the pointer
or the arrow keys and a table of its numbers. A line breaks where readings stop for much longer than
around them. When the first point is more than a day before now, the chart offers the last 24 hours
and 7 days, 30 days once it is more than a week before now, and All once it is more than 31 days. It
opens on 7 days, or on the shortest of these that holds the newest point.

### `ui.data`

Core asks a program for the data of a piece it gives with a `ui.data` frame on its
[attach connection](#the-attach-connection), carrying an `id` of core's, the piece, and the params
of its slot (left out in a slot with none):

```json
{"type": "ui.data", "id": "c-14", "piece": "remaining", "params": {"account": "alpha-1"}}
```

The program answers each with one frame that repeats its `id`, holding either `result`, the piece's
shape and data, or `error`, with the shape of an [error event's](#errors) `error`:

```json
{"type": "ui.data.result", "id": "c-14", "result": {"shape": "meters", "data": {"items": [{"label": "5-hour limit", "used_percent": 85, "resets_at": 1764590400}]}}}
{"type": "ui.data.result", "id": "c-15", "error": {"code": "unavailable", "message": "the store is not open yet"}}
```

- Core sends `ui.data` only to a program that lists `attach` and reports `protocol_minor` 44 or
  more, and only for a piece its manifest declares with source `program`. For any other program
  the call fails in core with `unsupported`, saying the program does not serve piece data; for
  any other piece, with `not_found`. A program answers `not_found` for a piece it does not have.
- A stopped program is started for the call, as for any other, and is not stopped for having no
  calls while one waits.
- Answers may come in any order. Core waits at most 10 seconds for each, the program's start
  included, and then fails the call with `unavailable`; it keeps at most 16 `ui.data` calls waiting for one program, and fails
  the next at once with `rate_limit` without sending it; when the connection closes, every waiting
  call fails with `unavailable`. Core skips an answer whose `id` it is not waiting for (one it
  never sent, one it already has, or one past its limit), noting the first in its log; such an
  answer is not a crash.
- A `result` that is not an object of exactly `shape` and `data` (`null`, a field missing or one
  more) fails the call with `extension_protocol`. Core removes the secrets it holds for the program,
  as from a host call's params, from the data and the error's message, and cuts the message to 300
  characters.
- Core checks `shape` against the declared shape and the data against the [shapes](#shapes) and
  their limits; it does not show data that fails.

In Go, `sdk.Extension.Pieces` maps each piece's `id` to a handler that returns a
`protocol.Stat`, `Meters`, `List`, `Chart` or `Annotations`; the SDK then lists `attach`, runs
each call's handler on a goroutine of its own, fills in `shape`, answers `not_found` for a piece
not in the map, and answers a handler's error or panic as an error (code `internal` unless it is an
`*llm.Error`). `protocol.CheckPiece` checks data against a shape. `conformance.Run`'s `pieces`
check asks the program for each piece the manifest says it gives, with the params of its slot, and
checks each answer comes within the limit, in the declared shape, and passes `protocol.CheckPiece`,
and that a piece the manifest does not declare is answered `not_found`.
[`examples/pieces`](../examples/pieces) is a program with one `home.card` piece.

## Hook connections

Since 0.41. A program whose package declares [hooks](#hooks) lists `hook` in `operations`. Core
opens a hook connection with a call frame and no reply:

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
| `request` | The client's request, without its content: `id`, the same on every call about one request; `entry`, where it came in (`generate`, `count`, `endpoint` or `websocket`); `format`; `model` and `stream` once core has parsed the body (a request transform runs before that); `client`, its `User-Agent`; `size`, the body's length in bytes; and `headers`, by lower-case name, leaving out every header whose name is about authentication and the client key's headers. |
| `account` | For an `attempt` hook: the account's `id` (as `GET /accounts` lists it), `provider` (the ID of the package that serves it) and `model`. Never a credential. |
| `fields` | The parts of the request the hook declares in `fields`, by name. |
| `events` | For a `reply` hook: the reply's [events](#events), in order; the last call about a reply ends with its terminal event. Core keeps each call within one frame: an event whose `raw` would not fit reaches the hook without it. |
| `body_bytes` | For a `request` transform: the length of the client's body, which follows as one raw frame. |

A raw frame is a 4-byte big-endian length and that many bytes, with no JSON around them, under the
same frame limit as any frame (see [Framing](#framing)); its length must be the announced one.

The program answers with one frame, followed by a raw frame when `body_bytes` is above 0:

```json
{"type": "hook.result", "id": "c-5", "action": "refuse", "status": 403, "code": "prod_key", "message": "This request holds a production key."}
```

| Field | Meaning |
| --- | --- |
| `action` | `continue` for a hook that lets the request on unchanged (every observe hook answers it, with nothing else); `replace`, from a request transform, with the new body; `refuse`, from a gate, with no body or headers. |
| `status`, `code`, `message` | A refusal's: a status from 400 to 599, the program's own error code (optional), and a message for the client of 1 to 1000 characters. |
| `headers` | From an attempt transform, with `continue`: upstream headers for this attempt by name, where an empty value removes the header. |
| `body_bytes` | With `replace`: the length of the new body, which follows as one raw frame. It must not be empty. |

Core keeps up to 32 hook connections open to a program and opens one when the program starts. A
call waits up to its budget for a free connection, behind at most 256 others, and fails when none
frees up; once sent, it has its full budget for the answer. Core closes a connection whose call ran
past its budget, whose answer it cannot read, or whose answer is for another call, and opens a new
one when it needs it. The program may close a connection to say a call failed; it should log why
on stderr. A call core could not send, because the program had closed that connection, is sent once
more on another. Core removes the package's secret settings from a refusal's message, as from any reply.

In Go, set `sdk.Extension.Hooks` to a handler for each hook id. The SDK lists `hook`, serves each
connection's calls in order and connections at once, and ends a handler's context when the call's
budget has passed, the connection closes or the program shuts down. A handler answers with
`sdk.Continue()`, `sdk.Replace(body)`, `sdk.Refuse(status, code, message)` or
`sdk.SetHeaders(headers)`; an error, a panic or a nil result is logged and closes the connection,
which core counts as the hook failing.

## Route calls

Since 0.43. A program whose package declares [routing](#routing-strategies-and-virtual-models)
lists `hook` and `route` in `operations`. Route calls travel on the program's [hook
connections](#hook-connections), the same pool hooks use, one call at a time on each, each answered
before core sends the next. A strategy's call:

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
| `preview` | Since 0.55, set only to `true`: see [Previews](#previews). |
| `budget_ms` | How long core waits for the result from when it sent the call. Past it, core closes the connection and routes without the answer. |
| `strategy.model` | The model the accounts are asked for: the client's, or the current step's of a chain or a virtual model. |
| `strategy.reason`, `strategy.failed` | `first` for the request's first account; `retry` after an attempt failed, with `failed`: that attempt's `model`, `account` and `code`. |
| `strategy.request`, `model.request` | The client's request without its content, as a [hook call](#hook-connections)'s `request`. |
| `strategy.candidates` | The accounts core would choose between now, always at least two: the highest priority of the step, not cooling down, not at their concurrency limit and not tried yet by this request. Each has `id` (its public ID, as replies and hooks name it), `provider`, `kind` (its credential's kind), `model` (its name upstream), `priority`, `weight`, `active` (requests it serves now) and, when core has a quota reading, `plan`, `plan_tier`, `limits` (as a [quota](#quota) result's) and `quota_at` (when it was read, Unix seconds). Never a credential. |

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

A session is the client key, the model name and the session key core uses for [session
affinity](config.md) (the session ID the client sends, or the one core derives from the conversation). Core keeps a session's
`state`, `previous` and `failed` for an hour after its last request, and at most 10 000 sessions.
A token count (`count_tokens`) is routed too, but does not change what core keeps.

The program answers with one frame:

```json
{"type": "route.result", "id": "c-9", "order": ["acc_77d0b3c1", "acc_1f0c9e2a"], "valid_ms": 1000}
```

```json
{"type": "route.result", "id": "c-12", "targets": ["claude-sonnet-5-5", "claude-opus-5-5"], "state": {"model": "claude-sonnet-5-5"}}
```

| Field | Meaning |
| --- | --- |
| `order` | A strategy's: candidate `id`s, best first. Core ignores IDs it did not send and puts the first one it knows first; an order with none fails. Candidates left out are not chosen by the strategy. |
| `valid_ms` | A strategy's, optional, 0 to 5000: core reuses the order for this strategy and model without asking again for that long, as long as the candidates are the same. |
| `targets` | A virtual model's: 1 to 8 real model names in the order to try. Core drops a repeated one, and fails the call when any names a chain or a virtual model, or when none is a model an account serves. |
| `state` | A virtual model's, optional: any JSON value of at most 16 KiB, which core keeps for the session and sends back as `model.state`. |
| `error` | Set when the router could not decide: core counts the call as failed and falls back. |

A `route.result` frame is at most 64 KiB, and a name in `targets` at most 256 bytes; core fails a
call whose answer is longer. Core removes the package's secret settings
from an `error`, as from any reply.

In Go, set `sdk.Extension.Strategies` and `sdk.Extension.VirtualModels` to a handler for each id.
The SDK lists `hook` and `route`, takes route calls on the same connections as hooks, and ends a
handler's context when the call's budget has passed. A strategy answers `&sdk.StrategyResult{Order,
Valid}`, a virtual model `&sdk.VirtualModelResult{Targets, State}`; an error, a panic or a nil result
is answered as `error`, and the connection stays open. A preview reaches the same handler with
`Preview` set on the call. `pluxy ext new --kind router` writes a package
with one of each, and the conformance kit sends each router a few calls and checks the answers.

### Previews

Since 0.55, core may send a route call with `"preview": true`, to show what the router would
answer now without a request: `pluxy route` and `GET /route` ask for a dry run this way. A preview
asks a strategy for the first account of a request (`reason` `first`), and a virtual model as for
the next request of a session (with its `reason`, `previous`, `failed` and `state`) or of no
session. It carries an empty `request` and no `prompt`. The program answers it as it would answer
the same call for a request, and must not change any state it keeps because of it. Core keeps
nothing of the answer: no `state`, no order for `valid_ms`, and the call counts toward no counter
or breaker of the router. Core sends previews only to a program that reports 0.55 or later; a
program that keeps no state of its own needs no change to answer them.

## Commands

Since 0.45 a package can add commands that run on core's machine, for people at a terminal and for
agents: each is a name, a one-line summary and an optional usage line, and its program does the
work. A package declares them in `contributes.commands`:

```json
"contributes": {"commands": [
  {"name": "example-count", "summary": "Counts to a number, one line at a time.", "usage": "[--slow] [--json] [n]", "timeout_seconds": 600}
]}
```

| Field | Meaning |
| --- | --- |
| `name` | 1 to 64 characters from `a-z`, `0-9` and `-`, starting with a letter and not ending with `-`; unique in the package. |
| `summary` | Required: one line, at most 300 characters. |
| `usage` | Optional: one line, at most 200 characters: the arguments that follow the name. |
| `timeout_seconds` | Optional, 1 to 3600 (600 when left out): how long a run may take, counted from when core sends the call. Core ends a run that passes it. Starting an idle program before the call has its own limit, as for any first call. |

At most 32 commands a package. A package with commands is not resident: core starts its program on
the first run, keeps it running while any run lasts, and stops it when it has been idle, as it does
a provider's. A program that runs commands lists `command` in describe's `operations`, reports a
`protocol_minor` of 45 or more, and lists the names of the commands it runs in `commands`. Core
refuses to load a package whose manifest declares a command its program does not list, also when it
starts the program later from a check it kept.

Core opens one connection for each run and sends one call:

```json
{"type": "call", "id": "c-9", "op": "command", "command": {"name": "example-count", "args": ["--slow", "3"], "tty": false}}
```

`args` are the words after the command's name, passed on unchanged: flags such as `--json` and
`--help` are the command's own, and core reads none of them. There are at most 256, each at most
16 KiB and 64 KiB together, and each is valid UTF-8. `tty` is true when the output reaches a
person's terminal, so the command may use colour and progress; it is false for a run with `--json`
and for any run whose output goes to a file, a pipe or a panel. A run has no input: a command never
waits for an answer from a person, so what it needs comes in its arguments (a flag such as `--yes`
takes the place of a question).

The program answers with frames:

| Frame | Meaning |
| --- | --- |
| `{"type": "command.out", "text": "1\n"}` | Text the command writes to its standard output. |
| `{"type": "command.err", "text": "..."}` | Text it writes to its standard error. |
| `{"type": "command.exit", "code": 0}` | The end: the exit code, 0 to 255 (0 when `code` is absent). Exactly one, the last frame of a run. |
| `{"type": "error", "error": {...}}` | The last frame instead of an exit, when the program cannot run the command at all: an [error](#errors) such as `unsupported` for a name it does not run. |

`text` is UTF-8, at most 64 KiB a frame (the SDK splits a longer write); core ends a run with
`extension_protocol` when a frame is longer, when an exit code is outside 0 to 255, or when it gets
a frame of another type. Core passes each frame on as it arrives, holding back only text that could be the start of a
secret, so a person sees the output as the command writes it. After the last frame the program closes the connection. A connection that ends
with no `command.exit` and no `error` is a failed run (`extension_crashed`), never an exit 0.

Closing the connection is the cancel: core closes it when the person cancels the run (Ctrl-C, Stop)
and when the run passes its `timeout_seconds`, which core reports as `extension_timeout` naming the
limit. The program stops the command's work and closes its end. Core removes the secrets it gave the
program (its accounts' credentials and the package's write-only settings) from the text before it
passes it on, also a secret cut between two frames.

How a client runs a command and reads its output is in [management-api.md](management-api.md#commands).

In Go, set `sdk.Extension.Commands` to a `sdk.CommandHandler` for each name:

```go
Commands: map[string]sdk.CommandHandler{"example-count": func(ctx context.Context, cmd *sdk.Command) error {
	fmt.Fprintln(cmd.Stdout, "hello")
	return nil
}}
```

`cmd.Args` and `cmd.TTY` are the call's, and `cmd.Stdout` and `cmd.Stderr` are writers that are safe to
use from several goroutines and fail once the run has ended. `ctx` ends when core closes the
connection. A nil error exits 0; `sdk.Exit(code)` exits with that code and writes nothing; any other
error is written to standard error as `<name>: <error>` and exits 1; a panic is written the same way
and exits 1. The SDK lists `command` and the names in describe, and answers a call for a name it does
not have with an `unsupported` error. The conformance kit does not run the declared commands, since
they may have effects: it checks that describe lists them, that the program answers a name it does
not run with an error or a non-zero exit, and that it still answers after runs cancelled by closing
the connection. `examples/count` is a complete package.

## Payload rules

Since 0.14. Core's config may hold payload rules (`payload`; see [config.md](config.md)):
fields to set, fill in or remove in the JSON body an extension sends upstream, for the requests
they name. Core works out which rules apply to a `generate`, `count_tokens` or `endpoint` call, or
(0.15) a session turn, and sends them, and only them, in the frame's `payload`:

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
| rule `models` | When the rule applies: when the conditions of any entry hold on the body. Core has already matched each rule's model names, `protocol` (the extension's [`payload_channel`](#what-a-provider-declares)), `from-protocol` and `headers` to the call, so an entry holds only conditions on the body, and `{}` always holds. |
| model `match` | A list of objects of path to value: each path's value must equal its value (as decoded JSON, so `1` equals `1.0`). |
| model `not-match` | The same, but no path may equal its value. |
| model `exist`, `not-exist` | Lists of paths that must hold a value that is not `null`, or must not. |

A path is a list of parts joined by dots: a key (`\.` for a dot in it), an array index, or a
query that picks the first element of the array before it that matches (`#(name=="apply_patch")`)
or every one (`#(type=="message")#`). A query is terms `key==value` or `key!=value`, joined by
`&&` and `||` (`&&` binds tighter), where key is a dotted path of plain keys and value is a JSON
string, number, `true` or `false`. Core refuses at config load every path outside this and every
raw value that is not JSON, so an extension may skip any it cannot apply.

Rules:

- Apply them to the body of each upstream HTTP request the call makes whose `Content-Type` is
  `application/json` or a `+json` type and which has no `Content-Encoding`, after everything the
  extension does to the body, and once: a request the extension sends again is built afresh and
  gets them again; a body that has had them never gets them twice. Leave every other body as it
  is (protobuf, forms), and a body that is not a JSON object or array.
- A session turn's rules apply to the message the extension sends upstream for the turn (for
  `openai.responses`, the `response.create` message), once, after everything the extension does to
  it. A message that is no turn, such as the client's interrupt, gets none. A turn is one
  message: connecting the upstream socket for it makes no second one, so the rules apply once per
  turn.
- Paths are relative to the model request. An extension whose body carries the request inside
  another object applies them inside it: if an extension's body is
  `{"project": ..., "request": {...}}`, its rules apply inside `request`.
- In this order, checking each rule's conditions on the body as it is when the rule's turn comes:
  `default`, then `default-raw`, each rule in order, each of its params in sorted path order,
  writing a value only where the body has none and no earlier default wrote one (the first
  default wins); then `override`, then `override-raw` (the last write wins); then `filter`. A
  default writes where the body the extension built has no value: a field the extension filled
  in itself counts as present.
- A query that matches nothing names nothing to write or remove. Writing a path creates what it
  needs: the objects on the way that are missing (in place of a value on
  the way that is neither an object nor an array) and, for an index past an array's end, `null`
  elements up to it.

Core sends `payload` on a `generate`, `count_tokens` or `endpoint` call only to an extension whose
describe reports `protocol_minor` 14 or more, and on a `session.turn` only to one that reports 15
or more. A call or turn that rules apply to on an older extension it fails itself with
`unsupported` (scope `credential`), so routing moves on and the request never leaves without them;
a refused turn does not end its session.

In Go, `sdk.Upstream` applies them to each request made with the handler's context, with the
engine in `github.com/stdotwork/pluxy/sdk/payload`; `sdk.WithPayloadRoot` on a request's
context names the object that holds the request. A session handler passes the message it sends
for a turn, made with the turn's context, to `sdk.ApplyPayload`, once, on the final message. A
message it sends as an HTTP request through `sdk.Upstream` already gets the rules there, so it
must not pass that message to `sdk.ApplyPayload` too: they would apply twice. The SDK refuses a
call or turn that carries rules when the process has created no `sdk.Upstream` transport, as it
does a call with a [proxy](#proxy).

## Upstream capture

Since 0.13. The extension reports what it sent upstream and what came back, for core's request logs
(`logs.request_log`; see [config.md](config.md)). Core asks for it with `"capture": true` on a
`generate`, `count_tokens` or `endpoint` call frame, or on a `session.turn` frame, only while its
config writes every request to a request log (`logs.request_log`), and only to an extension whose
describe reports `protocol_minor` 13 or more. A call without it records nothing and sends nothing
more. Other operations (`login`, `refresh`, `models`, `check`, `quota`, and the `session` call that
opens a session) never carry it.

For a call with `capture`, the extension records each upstream HTTP request the call makes, and
each WebSocket handshake, with what came back, and sends one `diagnostic` frame before the call's
terminal event (`finish` or `error`):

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
| `upstream` | The call's upstream exchanges, in the order their requests were sent. At most 2: when the call made more, its first and its last. |
| `upstream_left_out` | How many exchanges between those two were left out. Absent: none. |
| exchange `request` | The request as it was sent: after everything the extension, the account's [`headers`](#headers) and the call's [payload rules](#payload-rules) did to it. |
| exchange `response` | What came back. Absent when no response came, with `error` saying why. |
| exchange `error` | Why the request got no response, such as a connection that was refused. |
| `time_ms` | When the request was sent, or the response's headers arrived, in Unix milliseconds. |
| request `method`, `url` | The HTTP method and the whole URL, without its user name and password and with the values of secret query parameters (below) replaced by `[redacted]`. A query that does not parse (a bad percent escape, a `;`) is replaced whole by `[redacted]`. |
| `headers` | The headers, an object of name to a list of values, as sent or received: at most 16 KiB of them (below). |
| `headers_left_out` | How many header lines did not fit in `headers`. Absent: none. |
| response `status` | The HTTP status. |
| `body` | The body as text (bytes that are not UTF-8 arrive as U+FFFD): all of it, or, when it is longer than 128 KiB, its first 32 KiB. |
| `body_end` | When the body is longer than 128 KiB: its last 96 KiB. Absent otherwise. |
| `body_size` | The body's full length in bytes. For a response: how much of it the extension had read when it sent the frame. |
| `body_stopped` | Since 0.17: true when the body was not read to its end: the extension stopped reading it (such as after the first MiB of an error, or at a stream's last event), a read failed, or the frame was sent first. Absent: read to its end, or sent by an extension older than 0.17. |

Rules:

- Remove secrets before sending them: the value of every header and query parameter whose name
  is about authentication (the rule under [Headers](#headers)) becomes `[redacted]`, keeping an
  authorization scheme such as `Bearer [redacted]`. Core also removes the call's credential, its
  proxy's password and its secret header values from everything in the frame, in all the forms
  listed under [Secrets](#secrets), as from every event.
- Keep at most 16 KiB of header lines per request and per response: each line (one value of one
  header) counts its name, its value and 3 bytes, so a header list has a count bound too (at
  most 5,461 lines). Take the names in sorted order; a line that does not fit is left out, and
  `headers_left_out` counts the lines left out.
- Record a request body as it is sent and a response body as the extension reads it, keeping only
  its start and its end: never hold a whole stream, delay the request to read its body first, or
  delay a piece of a reply to record it. What the extension had not read when it sent the frame is
  not in it. Set `body_stopped` on a body whose reader did not see its end, however the read
  stopped, unless every byte of a body of known length was read (a transport can send a request
  body's last byte, and get the upstream's answer, before its last read sees the end). A body known
  to have nothing to read is read to its end; the Go SDK treats only a body the transport gives as
  `http.NoBody` that way. Don't mark a response with neither a length nor chunked encoding whose
  connection closes early: it cannot be told from one that ended there.
- Leave out credential traffic the call makes for itself whose secrets core does not know, such
  as trading a key for an access token: core removes only the account's own secrets.
- A WebSocket handshake is an exchange: the `GET` request and the `101` response's status and
  headers, with no body. The messages on the socket are not captured. A turn that uses a socket an
  earlier turn opened makes no exchange, and a socket opened by the `session` call itself, before
  any turn, is not captured.
- A `diagnostic` frame is not an event and takes no part in the ordering rules. Send at most one
  per call or turn, at any point before its terminal event.

Core writes each exchange into the request's log, between the client's request and its reply. It
ignores a `diagnostic` frame on a call it did not ask to capture, keeps at most two exchanges per
request log (the first and the last, across every account a request tried), and holds what an
extension sends to the bounds above whatever it sent: a body longer than 128 KiB is cut to its
start and end, and at most 16 KiB of header lines are logged, with a line counting the rest. Where
a body is cut, it also drops the bytes beside the cut that could be the start or the end of a
credential cut in two. A `body` and `body_end` with nothing left out between them are one text:
core redacts them as it does an [endpoint](#endpoint) body's pieces, so a credential in one of the
forms it removes that is cut between them is removed, and logs them joined. Where a body has
`body_stopped`, its last bytes may be the start of a secret cut off where the read stopped: core
drops a run of 4 bytes or more at its end that starts a form of the credential, and the log leaves
out what could be the start of a secret of its config as on the start's side of a cut, with its
window reaching back no further than the last line break, and ends the body with a line saying it
was not read past there. An extension older
than 0.17 never sets `body_stopped`, so where its read of a body stopped, the logged body can keep
the start of a secret at its end. From the body of a reply whose status is 400 or more,
or of every reply when the call or turn ended in an error, core also removes the pieces of the
account's secrets (see [Secrets](#secrets)); it holds the `diagnostic` frame until the terminal
event says which.

In Go, `sdk.Upstream` does all of this for each client it wraps, for requests made with the
handler's context; a request made with `sdk.Uncaptured(ctx)` is sent the same way but not
recorded.

## Alive frames

Since 0.23. A model can think for minutes while its upstream sends only bytes that carry no reply,
such as keep-alive comments. The extension then sends `alive` frames, and core relies on them to
tell a quiet call from one that stopped answering.

Core sets the call's `alive` (or the turn's) only for an extension that reports `protocol_minor`
23 or more. During such a call or turn, when upstream bytes arrive (response headers or any body
bytes, on HTTP or on an upstream WebSocket) and the extension has sent core no frame for 10
seconds, it sends one:

```json
{"type": "alive"}
```

An `alive` frame carries nothing else and may come at any point before the terminal event, never
after it. It is not an event: it does not count in the event order, and core never passes it on to
a client. The Go SDK sends it for every request made through `sdk.Upstream`; an extension that
makes upstream requests another way sends it itself, or reports a lower minor version.

Since 0.38 the extension also sends one `alive` frame when the first response headers of a call
arrive, whatever the time since its last frame, unless it has sent a frame already. Core in turn ends a call on
which it has received no event and no frame at all for the call's `header_ms` plus 5 seconds
(since 0.38; it takes no such limit from an extension below 0.38, and none when `header_ms` is
`0`). The 5 seconds are for the extension's own work before its first upstream request (decoding the call, building the request); the upstream's wait for
headers is inside `header_ms`. After its first event or `alive` frame the call has the limit below.

Core ends a call or turn on which it has received nothing at all, no event and no frame, for as
long as the SDK may wait on the upstream plus 60 seconds (see [Timeouts](#timeouts)): for a
streamed request the longer of the header and idle limits, since nothing reaches core before the
upstream's headers, and for one that is not streamed the longest of the header, idle and total
limits. It ends the call or turn with the error code
`extension_timeout` and logs a line that names it. Before the reply has started this is a
retry-safe failure, so core can move the request to another account, as with an upstream timeout;
after, it ends the reply with that error. A limit it waits on that is off (`0`) counts as one hour:
a healthy extension sends a frame at least every 10 seconds while upstream bytes arrive, so only an
upstream that sends no byte at all for an hour, or an extension that has stopped working, reaches
it, and one hour is six times the longest default limit (`total_ms`, 10 minutes). An account that
needs a longer silent wait sets the limit instead of turning it off; core then waits that long. An
extension below 0.23 gets no deadline: it cannot promise alive frames.

## Versioning

The version in the handshake (`0`) is the major version: core and the extension must share it.
Changes that keep every extension working (new optional fields; new operations, frames and event
types that core uses only with an extension that says it supports them) keep the major version and
raise the minor version: this document is version 0.72. An extension reports the minor version it
implements in describe's `protocol_minor`, and core uses what a minor version adds only with an
extension that reports it (and, for an operation, lists it in `operations`). Any other change needs
a new major version, and core keeps speaking old versions for a while. One payload follows another
document instead: the usage record of `request.finished` and `usage.query` is the management API's
usage record ([management-api.md](management-api.md#usage)), and gains the optional fields that API
gains without a new minor version, so a package ignores fields it does not know there as everywhere.
The record of a request a linked device served carries `device`, the device's core id, which is not
a name and so reaches a package; `device_name` is left out for a package, as `account_name` is. The
fields are optional, so they carry no `Since` mark: a package that reads a usage record must allow
for either.

| Version | Adds |
| --- | --- |
| 0 (0.0) | `describe`, `generate`, `login`, `refresh`. |
| 0.1 | [Sessions](#sessions): the `session` operation and its frames; `protocol_minor` in describe. |
| 0.2 | [Token counting](#count_tokens): the `count_tokens` operation. The request's `options.thinking_suffix`. |
| 0.3 | [Model lists](#models): the `models` operation and its `models.result` frame. |
| 0.4 | [Account checks](#check): the `check` operation and its `check.result` frame. |
| 0.5 | [Quota](#quota): the `quota` operation and its `quota.result` frame. A login grant's `identity`. |
| 0.6 | An error's `quota_window_minutes`. |
| 0.7 | [Endpoint calls](#endpoint): the `endpoint` operation. |
| 0.8 | The request's `caller`. |
| 0.9 | A login grant's optional `settings` object. |
| 0.10 | Quota's optional `plan_ends_at`. |
| 0.11 | The account's optional [`proxy_url`](#proxy). |
| 0.12 | The account's optional [`headers`](#headers). |
| 0.13 | [Upstream capture](#upstream-capture): the call's optional `capture` and the `diagnostic` frame. |
| 0.14 | [Payload rules](#payload-rules): the call's optional `payload`. |
| 0.15 | The `payload` of a [session turn](#turns). |
| 0.16 | An error's `dropped`. |
| 0.17 | A captured body's `body_stopped` ([upstream capture](#upstream-capture)). |
| 0.18 | A model list's `from` ([`models`](#models)). |
| 0.19 | A [quota](#quota) limit's `feature`. |
| 0.20 | Error code [`account_closed`](#errors). |
| 0.21 | A manifest's optional `title`, `summary` and `kind`, and a [registry index](#registry-index) package's optional `title`, `summary`, `kind` and `tier`. No call or frame changes. |
| 0.22 | The account's optional [`timeouts`](#timeouts). |
| 0.23 | [Alive frames](#alive-frames): the call's and turn's `alive` and the `alive` frame; core's `extension_timeout`. |
| 0.24 | A model's `capabilities` ([`models`](#models)). |
| 0.25 | A [tool result](#the-request)'s `content` parts and `is_error`. |
| 0.26 | A [tool choice](#the-request)'s `allowed` tool list. |
| 0.27 | [Native-only calls](#native-only-calls): describe's `native_parser` and the call's `native_only`. |
| 0.28 | The request's `options.service_tier` and `options.verbosity` ([the request](#the-request)). |
| 0.29 | The canonical `web_search` tool (`tool.type = "web_search"` and `tool.web_search`; [the request](#the-request)). |
| 0.30 | The canonical `code_execution` tool and its forced choice (`tool.type = "code_execution"` and `tool_choice.mode = "code_execution"`; [the request](#the-request)). |
| 0.31 | Canonical web search citations on message `item.end` (`citations`) and search sources on `finish` (`sources`; [Events](#events)). |
| 0.32 | Canonical code execution results on `finish` (`code_executions`; [Events](#events)). |
| 0.33 | Canonical output media events (`media` event and `media` field; [Events](#events)). |
| 0.34 | Upstream rate-limit response headers on `response.start` (`response.headers`) and `error` (`error.headers`; [Events](#events), [Errors](#errors)). |
| 0.35 | Multi-candidate request count (`options.candidate_count`) and candidate reply events (`candidate` event and `candidate` field; [Events](#events)). |
| 0.36 | Gemini embedding endpoint formats (`gemini.embed_content` and `gemini.batch_embed_contents`; [`endpoint`](#endpoint)). |
| 0.37 | The quota result's `plan_tier` ([`quota`](#quota)); [manifest version 2](#manifest-version-2) with `requires`, `permissions` and `contributes` (themes), and a [registry index](#registry-index) package's `kinds` and the `any` platform. Only `plan_tier` changes a frame. |
| 0.38 | [Alive frames](#alive-frames) at the first response headers, and core's first-frame limit. |
| 0.39 | [The attach connection](#the-attach-connection): the `attach` operation, the call's `settings` and `generation`, and the `attach.ready` and `configure` frames. |
| 0.40 | An account [header](#headers) with an empty value, which removes that header; [rules](#rules) (`contributes.rules` and `contributes.rules_budget_ms`, kind `rules`), which core runs itself and which change no call. |
| 0.41 | [Hooks](#hooks) (`contributes.hooks`, kind `hook`) and [hook connections](#hook-connections): the `hook` operation, the `hook.call` and `hook.result` frames, and raw frames. |
| 0.42 | [Events and host calls](#events-and-host-calls): `contributes.events` (kind `listener`), the attach connection's `event`, `host` and `host.result` frames, and the permissions they check. |
| 0.43 | [Routing strategies and virtual models](#routing-strategies-and-virtual-models) (`contributes.routing`, kinds `strategy` and `virtual_model`) and [route calls](#route-calls): the `route` operation and the `route.call` and `route.result` frames on hook connections. |
| 0.44 | [UI pieces](#ui-pieces): `contributes.pieces` and `contributes.pieces_version` (kind `piece`), the attach connection's `ui.data` and `ui.data.result` frames, and the `pieces.changed` event. |
| 0.45 | [Commands](#commands): `contributes.commands` (kind `command`), the `command` operation, describe's `commands`, and the `command.out`, `command.err` and `command.exit` frames. |
| 0.46 | The [host calls](#host-calls) `quota.refresh` and `accounts.models`, `generate` with a request that has only a native body, the [hook](#hooks) field `native`, and `formats` on every hook. |
| 0.47 | [What a provider declares](#what-a-provider-declares) in describe: `catalogue`, `payload_channel`, `model_lists` and `keeps_lite_output`; a login method's `file` and the [`login_file`](#login_file) operation with its `login_file.result` frame. |
| 0.48 | Web search queries on `finish` (`search_queries`; [Events](#events)). |
| 0.49 | Events larger than a frame: the `raw_parts` of a `generate` call and a [session turn](#turns), and the [`raw.part`](#events) event. The Go SDK's splitting of long deltas and body pieces ([Framing](#framing)) needs no version. |
| 0.50 | The Codex usage-limit headers in `response.start`'s and `error`'s `headers` on an `openai.responses` reply (`x-codex-` window, credit and reached-type headers; [Events](#events)). |
| 0.51 | [Quota from replies](#quota-from-replies): `account_quota` and `account_quota_at` on `response.start`, `finish` and `error`; the [host call](#host-calls) `quota.history`, and `source` on a quota reading. |
| 0.52 | [Leases](#lease): the `lease` operation and its `lease.done` frame. |
| 0.53 | A model's `native` entry and a model list's `native_format` ([`models`](#models)). |
| 0.54 | What a provider declares about its credentials: describe's `credential`, with the `data` members that are not secret and its upstream's public key prefixes ([What a provider declares](#what-a-provider-declares), [Secrets](#secrets)). |
| 0.55 | Previews: `preview` on a [route call](#route-calls). |
| 0.56 | A refresh call's `refresh_reason` ([`refresh`](#refresh)). |
| 0.57 | Banked resets: a quota reading's `resets` and the `use_reset` operation ([Banked resets](#banked-resets)). |
| 0.58 | `status` and `headers` in an endpoint reply's `response.raw` ([`endpoint`](#endpoint)). |
| 0.59 | `endpoint_formats` in [what a provider declares](#what-a-provider-declares). |
| 0.60 | Anthropic's plan-limit headers (`anthropic-ratelimit-unified-` status, reset, window and overage headers) in `response.start`'s and `error`'s `headers` on an `anthropic.messages` reply ([Events](#events)). |
| 0.62 | `cache_write_1h_input_tokens` in `finish.usage` ([Events](#events)). |
| 0.63 | A quota limit's `paid` and `note` ([quota](#quota)). |
| 0.64 | `cost_usd` in a reply's usage ([Events](#events)). |
| 0.65 | `reasoning_field` on a reasoning `item.start` ([Events](#events)). |
| 0.66 | A model's `native` entry in the `codex.models` format ([models](#models)), and with it the `entry` of each model in a [`codex.models`](#codexmodels) call. |
| 0.67 | A login method's `access` ([Login and refresh](#login-and-refresh)). |
| 0.68 | `token_prefixes` in `credential` ([`describe`](#describe)). |
| 0.69 | `options.top_k` and `options.response_modalities` ([Top-k and response modalities](#the-request)). |
| 0.70 | A call that is not streamed carries no `header_ms` on the last attempt routing has, unless the account or `routing.timeouts` sets it ([Timeouts](#timeouts)). |
| 0.71 | `about` and `more` on a login method ([Login and refresh](#login-and-refresh)). |
| 0.72 | The `login.end` frame, after `login.done` ([Login and refresh](#login-and-refresh)). |

