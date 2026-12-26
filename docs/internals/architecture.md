# Architecture

pluxy is a Go program, core, that serves OpenAI-, Anthropic-, Gemini- and Codex-compatible APIs and
forwards each request to an account through a provider extension: a separate program core starts.
The web panel and the desktop app are two builds of one UI kit, and both manage core only through
its management API. This page is the map: what each part does, the path of one request, the
constraints that span components, and where the tests and fakes are.

Topic pages: [routing](routing.md), [security](security.md), [coding-tool setup](coding-tools.md),
[home link](home-link.md) and [the differential corpus](corpus.md).

## Components

| Path | What it is |
| --- | --- |
| `cmd/pluxy` | The `pluxy` program. `pluxy serve` runs core; every other command calls core's management API. |
| `internal/` | Core's packages. |
| `sdk/` | What core and extensions share: the request and event model (`sdk/llm`), one package per client API format (`sdk/format/`), the extension protocol (`sdk/protocol`), the Go SDK for extensions, and the conformance kit (`sdk/conformance`). |
| `extensions/` | The extensions that come with pluxy: one provider per kind of upstream, plus quota readers, Secret guard, Quota alerts, Quota history and the prompt cache keeper. |
| `management/` | The management API's Go types and client ([README](../../management/README.md)). |
| `ui/` | The UI kit and the web panel, which core embeds ([README](../../ui/README.md)). |
| `desktop/` | The desktop app: the UI kit in a Tauri 2 window, with Rust in `desktop/src-tauri` ([README](../../desktop/README.md)). |
| `coding-tools/` | Native add-ons that set up coding tools and read their sessions and usage, in a Cargo workspace of its own ([README](../../coding-tools/README.md)). |
| `examples/` | Example extensions. |
| `cmd/pluxy-pack` | Packs extensions, the bundled registry, release archives and the app's add-ons, and signs release files. |
| `cmd/pluxy-bench` | The latency and memory benchmark, with the CI budget check. |
| `cmd/pluxy-commentcheck` | The CI check for the comment rule in [CONTRIBUTING.md](../../CONTRIBUTING.md#code-style). |
| `tests/e2e` | End-to-end tests that build and run core and extensions. |
| `tests/corpus` | The differential corpus ([corpus.md](corpus.md)). |

Core keeps its state beside `config.json`: `credentials/`, `packages/`, `usage/`, `logs/` and
`state/` ([config reference](../reference/config.md)).
Small state files go through `internal/keptfile`: it writes each one aside and renames it, keeps the
last good copy next to it (`-copy`), puts that back when the file is damaged, and keeps the damaged
file (`-damaged`). It never writes over a file it cannot read or that a newer pluxy wrote, and
`pluxy status` says what happened. Deleting the file starts it again. When `state/turned-off.json`
cannot be used, every account set in the config stays off. The home's `state/devices.json`
([home-link.md](home-link.md)) and `state/key-id.key` have a copy with rules of their own.

## Where to start reading

| To change | Start in |
| --- | --- |
| A client API endpoint | `internal/server/server.go`, then the file named after the endpoint in `internal/server` |
| How a request picks an account, retries or falls back | `internal/route/route.go`, `attempts.go` and `pick.go` ([routing.md](routing.md)) |
| Parsing a client request or translating it for an upstream | The format's package in `sdk/format/` |
| One provider's upstream behaviour | Its folder in `extensions/` and the test fake beside it |
| Starting and talking to extension programs | `internal/host/managed.go` |
| Installing, updating and trusting packages | `internal/packages` and `internal/core/updates.go` |
| A management route | `internal/core/management.go`, which registers the groups; accounts and sign-ins in `internal/server/manage.go`; core's state, packages and events in `internal/manage` |
| A CLI command | `cmd/pluxy/cli.go`, the command table; each command's code is in the file of its area |
| Credentials and token renewal | `internal/cred` |
| Usage records and costs | `internal/usage` and `internal/server/usage.go` |
| A home and its devices | `internal/link` ([home-link.md](home-link.md)) |
| Sharing core on a network, such as a tailnet | `internal/network` and `internal/tailscale` |
| Connecting a coding tool | `internal/core/setup_connect.go`, and the tool's add-on in `coding-tools/` ([coding-tools.md](coding-tools.md)) |
| Agent tools (MCP) | `internal/mcpserver` and `internal/agenttools` |
| A panel or app page | `ui/kit/pages/` ([ui/README.md](../../ui/README.md)) |
| The app's native side | `desktop/src-tauri/src` ([desktop/README.md](../../desktop/README.md)) |
| Self-update | `internal/selfupdate` and `cmd/pluxy/restart.go` |
| The background service | `internal/service` |

`internal/core` wires everything together and implements most of the management API. It is the
largest package; its files are named after the area they serve (`manage*.go` for route groups,
`setup*.go` for coding-tool setup).

## The path of one request

1. `internal/server/server.go` checks the client key and parses the body into an `llm.Request`
   (`sdk/llm/llm.go`) with the `ParseRequest` of the client's format.
2. Steps that packages contribute run on the request: rules and hooks may edit or refuse the body
   before parsing, and see or refuse the parsed request after it
   (`internal/server/contributions.go`). With nothing contributed, each phase costs one nil check.
3. `internal/server/route.go` hands the request to `internal/route` (`Router.Generate`), which picks
   an account and decides every retry. Extensions never retry on their own.
4. `internal/host/managed.go` makes sure the account's extension is running and sends it a call
   frame (`sdk/protocol/protocol.go`) over a local socket.
5. The extension (through `sdk/sdk.go`) translates the request and sends it upstream through
   `sdk.Upstream`, which applies the account's proxy, headers and payload rules.
6. The extension streams `llm.Event` frames back. Core redacts secrets and writes the client's reply
   with the format's `NewStreamWriter` or `NewAggregator`.

Once any part of a reply has reached the client, nothing is retried.

## Extensions

An extension is a separate program. A provider extension takes a model request, calls one kind of
upstream and streams the reply back; it may also sign in to accounts and renew their credentials.
Other kinds hook into the request path, listen to core's events, route requests, add UI pieces or
run commands. The protocol is in [the protocol reference](../reference/protocol.md), and the guide
for authors in [develop/extensions.md](../develop/extensions.md).

Core starts each extension with a cleared environment and gives it only its own accounts'
credentials. This limits what an extension sees by accident; it is not a sandbox. An extension's
stderr goes to core's stderr with the package ID in front of each line, not to `main.log`.

### Providers start on first use

A core that starts runs no provider and hashes no program. It runs a provider on the first request
that needs it and stops it after it idles. Hooks, listeners and routing strategies must answer at
once, so they start with core.

Background work never starts a stopped provider. Account checks, model lists and quota readings are
kept in `state/` and refreshed only while the provider runs. Background work holds a running provider
(`Managed.Hold` in `internal/host/managed.go`) so it is not stopped mid-task, and every call made
under that hold fails instead of starting a program (`internal/nostart`). New background work must
take the same hold, or an idle core starts every provider on a timer.

A crashing extension restarts with backoff and is quarantined after repeated crashes.
`pluxy serve -safe-mode` starts no extension.

### Packages and trust

Every install goes through one pipeline in `internal/packages`, whatever the source: a registry, a
GitHub release, a git repository, a folder or an uploaded file. Core installs and fetches nothing
until asked. The exceptions are a package from the bundled registry taking the files a new build
comes with, the daily update check when it is on, and the models.dev catalogue refresh.

- A registry index pins each archive's size and SHA-256, and core checks both before unpacking.
- A package's trust tier comes from its index's signature (`index.json.sig`, Ed25519) and its own entry
  there (`TierOf` in `internal/packages/registry.go`). Core installs an unverified package only when
  the request says a person agreed, and disables installed packages an index revokes
  ([when](../reference/packages.md#revocation)).
- Core hashes a package's files at install and refuses to start one whose files changed.
- A new release must start and answer its handshake before core switches to it. Core keeps one
  previous version for rollback.

A package with only data contributions, such as themes, has no program: core reads its
contributions and starts nothing.

### A package cannot hold up a request

Rules, hooks and routers run in the path of every request, so each has a time budget and says what
happens when it fails. One that fails 5 times within a minute is left out for 30 seconds, then tried
once (`internal/breaker`, shared by all three). Core never waits for an observe hook or a listener:
it queues a bounded number of calls and events and drops the rest.

Core runs rules itself, on every byte of every body, so a rule's pattern must start with fixed
characters. Core searches for those first, and a rule then costs by how often they appear, not by
the size of the body. Install times each rule on text made of its fixed start and refuses a slow one
(`internal/rules`).

### Rules every provider follows

- Every upstream HTTP client, including login, token renewal and WebSocket handshakes, is built
  with `sdk.NewClient` before `sdk.Serve` runs, and token requests with `sdk.NoRedirects()`. These
  clients follow redirects only to the same origin or not at all, so a credential never reaches
  another host. `TestExtensionUpstreamClients` refuses a client without `sdk.Upstream`, but accepts
  one that wraps it without a redirect policy.
- `sdk.Upstream` keeps one HTTP/2 connection per origin, because a warm one is faster than several cold
  ones, and opens more only while uploads are stuck, as they get on a link that loses packets
  (`sdk/spread.go`). The trigger is how long uploads take, not how many run: a count also opens cold
  connections on healthy links. It needs the kernel to hold little unsent data, which `sdk.NewClient`
  sets on Linux only, so other systems may notice stuck uploads later. Measure a change to it with a
  loss-based congestion control such as cubic: bbr hides the problem.
- Upstream errors become an `*llm.Error` through `sdk.StatusError`. Its code, scope and
  `Retryable` decide whether routing may try another account, so a provider must not invent its own
  mapping for a status the SDK already handles. `llm.RefusalOf` is the one list of what upstream refusals
  mean; add a new wording there.
- On Linux, `sdk.NewClient` closes a warm connection when data sent after a quiet spell is not
  acknowledged within about 10 seconds, or up to about 20 on a slow path (`sdk/unacked_linux.go`),
  so a request does not wait on a dead one. Do not replace this with `TCP_USER_TIMEOUT`: it closes a quiet
  connection after one lost keep-alive probe, and cuts uploads that would survive a short gap.
- `sdk.RelayStream` holds a stream's start and keep-alive events until the first content arrives,
  so an error the upstream sends inside a 200 stream reaches core first and can still move to
  another account.
- `sdk.WithGzipBody` and `sdk.WithZstdBody` compress large request bodies. Use them only for a host
  known to accept that encoding, never for a `base_url` someone set: today gzip for Anthropic's API
  and Google's own hosts, and zstd for ChatGPT subscriptions, for OpenAI's `/v1/responses`
  ([its docs](https://developers.openai.com/api/docs/guides/production-best-practices#compress-request-bodies)
  name no other endpoint) and for Grok sign-ins while xAI's `/settings` lists it in
  `accept_request_encodings`. OpenRouter and xAI's API-key host document no such support. A 415 proves the host refused the
  encoding before doing any work, so the request goes again uncompressed. A 400 does not, so it is
  never resent; until the host has accepted that encoding once, it only stops compressing for it.
- A secret a handler derives during a call is registered with `sdk.Redact`, which removes it from
  every frame the SDK writes.
- A `check` never generates, and a quota read never spends from the plan.
- A sign-in's identity must tell upstream accounts apart: core refuses a later sign-in to an
  account someone else already signed in.

### Renewing sign-ins

Core alone renews credentials (`internal/cred`), one renewal at a time per credential. Many providers
issue single-use refresh tokens, and some revoke the whole sign-in when a used one comes back, so a
renewal is never cut short because a client left, and a renewed credential that cannot be saved is
used anyway and saved later.

Before it sends a renewal, core notes in the account's record that one is out. A clear answer removes
the note: a new credential, a refusal, or a request that never reached the provider. Any other failure
may have spent the refresh token, so while the note is there core keeps using the access token it has
and does not renew on its own until 2 minutes before that expires. A person asking for a renewal, or an
upstream that refuses the access token, still renews.

## Translation

`sdk/llm/llm.go` defines the shared model (`Request`, `Item`, `Part`, `Event`). Each package in
`sdk/format/` has `ParseRequest`, `EncodeRequest`, `NewStreamDecoder`, `NewStreamWriter` and
`NewAggregator`. Core and the extensions use the same packages.

- A field one format cannot carry is reported as an `llm.Loss`, never dropped silently. The
  `drop_policy` setting decides whether a loss refuses the request.
- The one exception is the billing line Claude Code puts first in its system prompt. A provider that
  translates for an upstream other than Anthropic removes it with
  `anthropicmessages.WithoutBillingLine` and reports no loss, because with `drop_policy` set to
  `reject` a loss would refuse every Claude Code request.
- When the parser's output changes for an existing body, raise `ParserVersion` in
  `sdk/format/format.go`; `TestParserVersion` fails until you do. An extension that parses the
  client's body itself declares the version it was built with, and core sends it the raw body only
  while the versions match.
- Before a request goes to an account whose model list says the model takes no images, core
  removes the image parts (`internal/route/modalities.go`). Each image is a loss, so with
  `drop_policy` set to `reject` routing tries an account that takes images.

## Management API, CLI, panel and app

The [management API](../reference/management-api.md) is the one control surface: the CLI, the
panel, the app and the agent tools all go through it. Its types and Go client are in `management`.

- `TestEveryRouteHasACommand` fails when a management route has no `pluxy` command.
- `TestManagementErrorTable` checks that every error code the routes write is in the reference's
  error table.
- Text from a client or an upstream that the CLI prints goes through `writeEscaped` or
  `writeEscapedText`, so it cannot send terminal escape sequences
  (`TestForeignTextSitesTerminalEscaping`).

The panel runs in a browser with the management key; core embeds it and serves it at `/panel/`. The
desktop app's webview never holds the management key: the Rust side (`core_call`) adds it and sends
only to `<core>/v0/management/...`. For a core the app runs itself it uses core's local key instead.
When that core is a linked device, a second connection (`conn.rs`) shows the home's pages, with the
home's own management key. Both builds follow core's event stream (`GET /v0/management/events`) through
one subscription per window (`ui/kit/events.ts`), so pages reload when core reports a change instead of
polling. A hidden panel tab closes its stream, because a browser allows six HTTP/1.1 connections per
host and six open tabs would leave none for a seventh.

The app also ages its idle connections to core by the wall clock (`kept_connection.rs`), because the
clock `ureq` ages them by stands still while Linux and macOS sleep: a call after waking would wait
on a dead connection.

Extension pages run in a sandboxed frame on a separate origin (`internal/pages`) and never receive
the management key.

The native programs in `coding-tools` are started per call over private pipes, by the app or by
core (`internal/host/apptool.go`), and are never linked into either.

## Agent tools

`pluxy mcp` is an MCP server inside the `pluxy` program. Each tool calls the management route the
matching `pluxy` command calls and shapes the reply, so the CLI and the agent tools stay one surface.
Over HTTP, core serves the same server at `POST /mcp` for agents on other computers, answering
through its own management handler in the same process.

It is a command and not an extension or a core route for two reasons. A local server needs no port
and no new key: on core's computer it uses core's local key as the CLI does, so a coding tool's
config never holds a secret. And an agent gains nothing it could not already do by running `pluxy`.

The tool set is small on purpose, because each tool's description costs the agent context. Agents
read by default. Local management access with `--allow-changes` also permits changing the starting
model, session pins and pausing accounts. A remote agent key can opt into pauses alone.

## Rules that span components

- **One name per setting.** A setting has one name, its `config.json` key, in the same unit in the
  management API, `pluxy settings` and the panel. One schema in core (`GET /settings/schema`)
  describes every setting and all three read it, so a setting cannot be added to one surface and
  missed by another.
- **One way to word quota.** Quota is the share left ("63% left") everywhere. A paid budget is not
  the plan's quota, so the single figure per account skips paid limits. The CLI and the agent tools
  share their wording through `internal/accountview`; the UI's terms are in
  [ui/tests/terms.md](../../ui/tests/terms.md).
- **Nothing turns itself on.** pluxy never turns on paid usage, installs nothing unasked, and its
  installers turn on nothing that runs by itself or changes the person's environment unless the
  person chooses it. The daily update check is on by default because missing a fix is worse, but it
  installs nothing.
- **State moves forward.** When core starts, state an earlier pluxy wrote is carried forward and
  logged with a `migrate:` prefix, not set aside. A file written by a newer pluxy is left alone.
- **Today's usage file is append-only.** `internal/usage` keeps today's hourly totals in memory and
  reads only what was added to the file since. A record rewritten in place can leave those totals
  wrong until core restarts or the UTC day ends.
- **Checks of "this computer" go through `internal/thismachine`.** A lint flags hand-written
  loopback checks.

## Self-update

`pluxy update` installs a newer release only when `SHA256SUMS` checks against the release key and
the archive against `SHA256SUMS` ([release process](../operations/release.md)). It refuses, and says
why, for a source build, a package manager's install, the desktop app's core (the app updates it), a
core on a socket another program handed it, and a container.

Core restarts in place: it runs the new program with the listening socket it already holds, so new
connections wait in the socket's queue instead of being refused (`cmd/pluxy/restart.go`). The update
stays pending until the new core has answered `/healthz` for a minute (`cmd/pluxy/trial.go`); a start
that finds it still pending puts the earlier version back.

## Tests

Build and test commands are in [CONTRIBUTING.md](../../CONTRIBUTING.md); what CI runs is in
[ci.md](../operations/ci.md).

- Unit tests sit beside the code in each package.
- `tests/e2e` builds `cmd/pluxy` and the extensions and runs them on random free ports in temporary
  folders. A port a test must name before the program binds it comes from `testenv.FreePort`, which
  stays outside the system's ephemeral range and never repeats in a run. The panel's e2e tests skip
  when the panel is not built; `PLUXY_REQUIRE_PANEL=1` makes them fail instead.
- `TestRealToolsThroughPluxy` runs the real Claude Code and Codex against fake upstreams. It needs Linux
  and `PLUXY_REAL_TOOLS`, a folder that holds `claude` and `codex`, and skips without them.
- `sdk/conformance` checks an extension against the protocol (`conformance.Run`).
- `tests/corpus` compares replies with recorded CLIProxyAPI replies ([corpus.md](corpus.md)).
- `cmd/pluxy/docs_test.go` (`TestDocs`) and `internal/core/management_errors_test.go` check the docs
  against the code.
- `internal/lint` holds source lints run as Go tests (`make lint`). Each flags a hand-written form
  that has a shared helper, against an allowlist that may only shrink.
- New code that keeps or serves upstream text needs a redaction test ([security.md](security.md)).
- UI: `ui/tests` (unit) and `ui/e2e` (Playwright). App: `desktop/tests`, the Rust tests in
  `desktop/src-tauri`, and the native test in `desktop/native`.

`go run ./cmd/pluxy-bench -check` fails when added latency or memory passes the budgets in
`cmd/pluxy-bench/budget.go`, which may be lowered but never raised. It also fails if a core with
every provider installed runs any of them before a request. It reads `/proc`, so it runs on Linux
only. `-profile DIR` writes CPU and heap profiles of core and the OpenAI-compatible extension; the
bench passes `PLUXY_BENCH_PROFILE`, `PLUXY_BENCH_PROFILE_SECONDS` and `PLUXY_BENCH_PROFILE_STOP` to
the core it starts for that.

The models.dev snapshot in `internal/catalogue` is rewritten with `go generate ./internal/catalogue`,
from `https://models.dev/api.json` or from the address or file `PLUXY_MODELS_DEV_URL` names.

### Test fakes

| Package | Stands in for |
| --- | --- |
| `extensions/antigravity/agtest` | Google sign-in and Cloud Code |
| `extensions/claude/claudetest` | Anthropic Messages, models, usage and OAuth |
| `extensions/codex/codextest` | OpenAI sign-ins, Codex Responses and usage; also runs as a server outside tests (`Start`) |
| `extensions/devin/devintest` | Devin sign-in and chat |
| `extensions/gemini/geminitest` | The Gemini API, Vertex AI and Google service-account OAuth |
| `extensions/kimi/kimitest` | Kimi device-code sign-in and the Kimi Code API |
| `extensions/meta/metatest` | Meta sign-in and Muse Responses |
| `extensions/xai/xaitest` | xAI's APIs and the Grok CLI sign-in |
| `sdk/quotereader/quotereadertest` | The quota endpoints the quota readers call |
| `examples/oauth/oauthtest` | A generic OAuth 2.0 provider with chat and quota |
| `sdk/format/formattest` | The corpus's requests and recorded upstream replies, for format tests |
| `sdk/sdktest` | Broken connections, cross-origin redirects, login checks and loopback ports |
| `sdk/wirecase/wirecasetest` | Re-cases media types and auth schemes; every provider fake serves through it |
| `sdk/testhost.go` | A host that runs an extension inside a test |
| `internal/tailscale/tailscaletest` | The `tailscale` program, from a state file; `tests/e2e/testtailscale` is it as a program |
| `internal/service/servicetest` | `systemctl --user`, `loginctl` and `journalctl` |
| `tests/e2e/testext` | An extension with no upstream, with gated and silent streams |
| `tests/e2e/panelcore` | A real core with fake extensions, for the panel's and the app's tests. It packs the coding-tool add-ons with cargo, or from the folder `PLUXY_CLIENT_PROGRAMS` names |

Two labs run on demand, never in CI. `go run ./tests/e2e/linklab` starts a home and linked devices
on one machine against `codextest`. `go run ./tests/e2e/tailnetlab` builds a real tailnet in Docker
(headscale and Tailscale containers) and checks sharing and linking across it; it exits 0 with
`tailnetlab: skipped:` where Docker or `/dev/net/tun` is missing.
