# Architecture

How pluxy is built today: where each part lives, how a request flows, and where the tests and fakes
are. It describes the code as it is, not where it is going; [design/product.md](design/product.md)
is the direction. Paths and commands are from the repository root unless another
folder is named.

## Folders

| Folder | What it holds |
| --- | --- |
| `cmd/pluxy` | The `pluxy` program: `serve` runs core, every other command calls the management API |
| `cmd/pluxy-pack` | Packs extensions into release archives and a registry index (`-out <dir>` writes `<dir>/bundled/index.json`; `-clients <programs>` or `-clients build` also packs the `client` coding-tool add-ons from `coding-tools` into `<dir>/bundled/`, `-core` also builds core stamped with the index digest and packs the coding-tool add-ons unless `-clients` is given (`-core-archive <version>` then writes core, its `bundled/` and the notices as `pluxy-<version>-<os>-<arch>.tar.gz`, which `install.sh` installs), `-sign-file <file>` signs any file such as a release's `SHA256SUMS`, and `-app-tools <programs>` packs `coding-tools` into `<dir>/app-tools/index.json`) |
| `cmd/pluxy-bench` | The latency and memory benchmark; `-check` is the CI budget check |
| `cmd/pluxy-commentcheck` | The CI check that fails a change adding a comment `AGENTS.md` does not allow (`make comment-check`) |
| `internal/` | Core's packages (below) |
| `sdk/llm` | The request and event model that core and extensions share |
| `sdk/format/` | One package per client API format: `openaichat`, `openairesponses`, `anthropicmessages`, `geminigenerate` |
| `sdk/protocol` | The extension protocol's frames, and secret redaction |
| `sdk` | The Go SDK for writing an extension |
| `extensions/` | The provider extensions (`antigravity`, `claude`, `codex`, `devin`, `gemini`, `kimi`, `meta`, `openai-compatible`, `xai`), Secret guard (`secret-guard`), a package of rules with no program, Quota alerts (`quota-alerts`), a listener with a Home card, Ollama Cloud (`ollama-quota`) and Z.ai (`zai-quota`), quota readers that share `quotereader`, Quota history (`quota-history`), a chart piece for each account's page with no program, and Keep the prompt cache warm (`cache-keeper`), a hook and listener program with a Home card that can also start accounts' usage windows early, with an account piece for them; its planner is `cache-keeper/windowstart` |
| `management` | The management API's Go types and client |
| `sdk/quotereader` | What the quota-reader extensions share, with a fake upstream for their tests in `quotereadertest` |
| `sdk/wirecase` | Case-insensitive checks of media types, auth schemes, URL schemes, hosts and header names |
| `sdk/bounded` | `bounded.ReadAll`: reads a body up to a limit and reports a larger one |
| `internal/openaiapi` | The forwarding of OpenAI's embeddings, audio and `openai.rest` calls that the `codex` (API keys) and `openai-compatible` extensions share: each passes its base URL, key header, client and error mapping |
| `internal/geminiembed` | The checks on Gemini embedContent shapes and the reply writer that the `gemini` and `openai-compatible` extensions share |
| `internal/span` | `span.FromMillis`: checks millisecond settings against `span.Max` (30 days) so huge or negative values do not wrap |
| `sdk/conformance` | The extension conformance kit |
| `tests/corpus` | The differential test corpus ([design/corpus.md](design/corpus.md)) |
| `tests/e2e` | End-to-end tests that build and run core and extensions |
| `examples` | Example extensions (`oauth`, `scripted`, `pieces`, `auto`, `weekly-pacing`, `count`) |
| `ui` | The UI kit (`ui/kit`) and the web panel build (`ui/panel`) |
| `desktop` | The desktop app: the UI kit in a Tauri 2 window, with Rust in `desktop/src-tauri` |
| `coding-tools` | A separate cargo workspace of native programs the desktop app runs on demand |

## Core

Core is one Go process. Its packages under `internal/`:

| Package | What it does |
| --- | --- |
| `server` | Client API handlers (`server.go`, `responses_ws.go` for Responses over WebSocket), client key checks and lockout, config parsing (`config.go`), request logs, keep-alive, usage metering, the management HTTP routes (`manage.go`), and `POST /mcp`, which checks an agent key and hands the message to `mcpserver` (`mcp.go`) |
| `manage` | The management API's routes for core's state, packages, models and the event stream (`manage.go`, `events.go`), and the helpers every management handler uses to read a request and write a reply (`http.go`). It reaches core through the `Core` interface it declares, and does not import `core` |
| `events` | Core's event bus: `Publish` hands an event to every subscribed stream, each with a queue of 1024; an event a full queue cannot take is dropped and counted in the `lost` of the next one the stream gets. A listening package's subscription (`SubscribeKept`) is not ended when a management key change disconnects the management streams |
| `core` | Wires everything together and implements the management API: it builds the `manage` routes (`management.go`) and adds the other groups itself (`manage*.go`), publishes `package.changed`, `account.changed`, `quota.updated`, `config.changed`, `core.started`, `request.started`, `request.finished`, `pieces.changed`, `device.asked`, `devices.changed`, `link.changed` and `client.changed` on the bus (`packageevents.go`, `accountevents.go`, `configevents.go`, `requestevents.go`, `pieceevents.go`, `link.go`, `clientevents.go`), UI pieces: the pieces routes (`managepieces.go`), the cached program answers and core's own sources (`pieces.go`, and `quotahistorychart.go` for the quota history chart) and the suggestions from registries (`suggestions.go`), setup and coding-tool connect, which runs the tool's add-on from `coding-tools` through `host.AppTool` (`setup*.go`, `setup_connect.go`), first config (`firstconfig.go`), package updates and rollback (`updates.go`, `rollback.go`), config watching and reload (`watch.go`), and the host calls of package programs, with their rate limits and the kept notifications (`hostcalls.go`) |
| `contrib` | The contribution registry each config revision carries: the steps extension contributions add on the request path, by phase (the body as it arrives, the parsed request, each attempt on an account, the reply's events). With nothing contributed it is nil, and the request path does one nil check per phase |
| `rules` | Packages' rules ([protocol.md](protocol.md#rules)): checks and compiles them, runs request rules on a body in pieces under the package's time budget with a breaker, reply rules on text deltas with hold-back, and attempt rules on upstream headers; one pass finds the candidates of all of a package's request rules |
| `route` | Routing: account choice (`pick.go`, `route.go`), session affinity (`affinity.go`), fallback chains (`chain.go`), cooldowns and health (`health.go`, `exhausted.go`), model lists (`models.go`), packages' strategies and virtual models (`routers.go`) |
| `routers` | Packages' routing strategies and virtual models: their manifest entries, budgets, breakers and counters |
| `commands` | Packages' commands: their manifest entries and limits ([protocol.md](protocol.md#commands)). A run is `Managed.Command` in `host/command.go` (a stream of events from the program, scrubbed of held secrets); core resolves the package and caps a package at 8 runs (`core/commands.go`), and `manage/commands.go` streams it to the client |
| `host` | Starts and supervises extension programs and talks to them over the protocol (`managed.go`, `host.go`); hands extensions their credentials (`credentials.go`); also runs desktop-app tool programs for core (`apptool.go`, `apptool_vault.go`) |
| `cred` | Credential store and single-flight token renewal (`store.go`, `manager.go`, `login.go`) |
| `packages` | Registries, package install and the install record (including `client` coding-tool add-ons, whose platform archive and app program are verified at install without starting them), with the version kept for rollback (`previous.go`), update offers (`update.go`) and the staging journal that repairs an install an older core did not finish (`journal.go`) |
| `usage` | Usage events in memory and daily files on disk |
| `logfile` | `main.log` rotation and the logs folder size cap |
| `configdoc` | Edits the config file in place (JSON or YAML) and redacts its secrets |
| `legacy` | Reads a CLIProxyAPI `config.yaml` and auth files into pluxy's config |
| `cpa` | Finds CLIProxyAPI setups on this machine and the program running each (processes, from `/proc` on Linux and the kernel's process table on macOS, user services, launch agents, EasyCLIProxyAPI's folder), for setup and the switch from CLIProxyAPI (`core/setupswitch.go`) |
| `catalogue` | An embedded models.dev snapshot for context lengths; `go generate ./internal/catalogue` rewrites it from `https://models.dev/api.json`, or from the address or file `PLUXY_MODELS_DEV_URL` names |
| `extconfig` | Extension settings: their schema and store |
| `pkgstate` | Packages' own state for the `state.*` host calls: one file per key under `packages/.state/<publisher>/<name>/`, written atomically, with each package's key count and size kept in memory; deleted with the package |
| `uipiece` | UI pieces as a manifest declares them: slots, sources, counters and the checks of a declaration |
| `quotasource` | The reply of `GET /v0/quota` (`server/quota.go`), for outside tools such as T3 Code: accounts' last quota readings in T3 Code's HTTP quota source format, built from what core holds and never read from a provider; T3 Code's setup is `core/setupquotasource.go`, and its agent tools entry (`mcpServers.pluxy`) `core/setup_t3codemcp.go` |
| `quotastore` | Accounts' quota readings on disk: the last one of each in `state/quota.json` and a history in `state/quota-history.jsonl` (30 days, 64 MiB, at most one reading per 5 minutes per account plus every change of plan, limits, reset or used-up state), written in the background |
| `daycount` | Packages' daily counters behind their UI pieces (rule matches and refusals, hook refusals, timeouts and overloads): per local day, the last 8 days, saved to `state/counters.json` at most every 10 seconds; deleted with the package |
| `pages` | Serves extension pages on a separate origin |
| `panel` | Embeds the built web panel (`internal/panel/dist`, built by `go generate ./internal/panel`) and serves it: files with a content hash in their name are cached for a year, `index.html` and any other file are revalidated by ETag. Each file of 1 KiB or more that gzip makes at least a tenth smaller is compressed once, on its first request, and that copy, with an ETag of its own, goes to a browser whose `Accept-Encoding` allows gzip |
| `gzipped` | Gzip for core's own replies: whether a request's `Accept-Encoding` allows gzip (`Accepted`), the panel's compressed copies (`Compress`), and `JSON`, which the management routes reply through: it compresses a JSON reply once it reaches 1 KiB, and sends a smaller one, any other type and anything flushed before then as it is |
| `mediatype` | The one table of the media types core serves files with, by extension, for the panel and extension pages |
| `home` | Finds pluxy's home folder |
| `toolenv` | Where each coding tool keeps its settings: the variables it reads (`CODEX_HOME`, `CLAUDE_CONFIG_DIR`, `XDG_CONFIG_HOME`, `PI_CODING_AGENT_DIR`, `HERMES_HOME`, `GROK_HOME` and the others), their values from the `tools.env` setting first and core's environment second, and `Folder`, the folder of a tool as the tool resolves it. Detection and the add-ons' environment (`core/setup_toolenv.go`) use it; each coding-tool add-on repeats the same rule for its own tool |
| `thismachine` | Whether a host is this computer: `IsLoopback` (`localhost`, a loopback IP, also bracketed or IPv4-mapped) and `Has` (that, or an IP address of one of this computer's network interfaces; names are not looked up). Every Go check uses it, and a lint flags hand-written ones |
| `link` | A home and its devices ([link.md](link.md)): on a home, the devices file, link requests and each device's WebSocket, served under `/v0/link/` (`home.go`, `homehttp.go`); on a device, its link file and the connection to its home (`node.go`); the home's client and quota keys, sent as hashes and kept on the device (`homekeys.go`, which core turns into the keys the client API takes beside the config's, `server/sharedkeys.go` and `core/homekeys.go`); the settings the home manages, kept on the device the same way (`homesettings.go`, both through `fromhome.go`), which core lays over the device's config at each load and turns into the extensions it installs (`core/homesettings.go`, `core/lentprovider.go`); a device's own sign-in moved to its home, which the home keeps and lends back (`move.go`), the device's usage records, queued in its outbox until the home acknowledges them and stored on the home tagged with the device (`usage.go`, and `core/deviceusage.go`, which picks the fields a device shares and checks them on the home). Both sides read the connection's messages through one loop that hands each type to its handler (`wire.go`), and keep their files through `store.go`. Core makes both at start (`core/link.go`); a core that is neither answers 404 under `/v0/link/` and writes nothing beyond why its last link ended |
| `network` | The ways other computers reach core, one `Method` each (`network.go`): its state, what to fix, core's addresses through it, the other machines it sees and its own detail, whether it encrypts traffic to an address, and whether it is core's own listener reached directly (`Direct`); a `Sharer` also shares core through it, with the options the method takes, and says what it shares (`Shared`), and a `RecentStatuser` can answer from a recent reading. `Local` (`local.go`) is the network this computer is on, from the address core listens on and the interface addresses (`link.HomeAddresses`); the Tailscale method is in `tailscale`. `core/network.go` makes them at start (and, for `pluxy uninstall` while core is stopped, from the config's `state` folder alone: `core.Shares`, `core.UnshareStopped`), serves them as `GET /network` and `POST`/`DELETE /network/{method}/share`, and gives a home's devices their addresses, each share first, then ranked by kind with the direct method's last (`Methods.ForDevices`), and finds the homes on the machines the methods see for `GET /link/homes` (`homes.go`, `FindHomes`: each one's `/.well-known/pluxy`, at the address the method gave) |
| `tailscale` | The Tailscale network method (`method.go`), through Tailscale's installed `tailscale` program (`PLUXY_TAILSCALE`, else on `PATH`, else where Tailscale installs it; `tailscale.go`): reads `tailscale status --json` (`status.go`) and `tailscale serve status --json` (`serve.go`) under one time limit, one read at a time shared by the calls that arrive meanwhile, and turns a failure into a problem with its fix, never Tailscale's raw output (`problem.go`). On macOS it tells whether that Tailscale runs as root, so core sees each device behind `tailscale serve`, from the app's bundle id or root's `tailscaled` socket (`macinstall.go`); on Windows, whether the `Tailscale` service runs as LocalSystem (`internal/server/connowner_windows.go`). It shares core with `tailscale serve --bg` (`share.go`), keeps the route it set in `state/tailscale-share.json` so it changes only that one (a route that was there before is recorded as adopted and left in place on unshare, until core forwards it to a new address; the record is written before `tailscale serve` runs, so a share that fails partway stays pluxy's), and checks it every 30 seconds to put it back and follow a renamed machine |
| `service` | Core as the user's background service, behind `pluxy service install` and the other service commands (`cmd/pluxy/service.go`), through one `Manager` (`manager.go`). On Linux a systemd user service: writes and reads the unit `pluxy.service` (`unit.go`), and runs `systemctl --user`, `loginctl` lingering and `journalctl` (`systemd.go`). On Windows a sign-in task in Task Scheduler (`task.go`, `task_windows.go`), and on macOS a launch agent, `dev.pluxy.core`, that launchd loads at sign-in (`agent.go` writes and reads its plist, `launchd.go` runs `launchctl`); both run `pluxy service run`, which starts core again whenever it stops and writes `logs/service.log` (`supervise.go`) |
| `private` | Files and folders only the user can read, on Unix and Windows, the atomic file write (`Write`, `WritePath`), and the read (`Open`, `ReadFile`) that on Windows neither fails nor holds up a write while core replaces the file |
| `secretshapes` | The table of secret shapes both redactors are tested against, and `NeverLeaks`, the never-leaks property the redaction tests share: seeded random secrets at random places in random text, cut at random points, checked absent from each output; and `ScrubLeaks`, the classes of text `scrub` is known to leak from, with examples: a shape property lets a secret through only when its place in the text is in one of them |
| `scrub` | Removes secret values (tokens and keys by shape, labelled values) from provider error text and keeps its words |
| `tokenest` | Core's own token count estimate |
| `proxyurl`, `upheader` | Validation of outbound proxy URLs and upstream headers |
| `lint` | Source lints run as `go test` (`make lint`): each flags a hand-written form that has a shared helper, against an allowlist that may only shrink |
| `hooks` | Packages' [hooks](protocol.md#hooks): their manifest entries and checks, budgets, breakers and counters; the calls go through the hook connections in `host/hookpool.go` |
| `breaker` | The breaker that rules, hooks and routers share: it opens after 5 failures within a minute, stays open 30 seconds, then lets one trial call through |
| `resources` | Which account holds each file, upload, batch, stored response, video and Gemini file, each kind with its lifetime (`server/bindings.go`); `core/bindings.go` keeps it in `state/bindings.json` |
| `nostart` | Marks work that may use an extension program only while it runs and must not start it (background work), and the `not_started` refusal such work gets |
| `mcpserver` | The MCP server behind `pluxy mcp` and core's `POST /mcp`: JSON-RPC handling for each protocol revision, the tool list and every tool, which call the management routes the matching CLI commands call (`server.go`, `tools.go`), and the Streamable HTTP transport, which checks the headers against the body (`http.go`). Over `/mcp` core answers the tools through its own management handler in the same process (`core/mcp.go`); agent keys are made and removed by `core/managelistedkeys.go`, which also serves quota keys |
| `accountview` | How the CLI and the MCP tools word an account's access, health, fix and quota left, so both say the same |
| `buildinfo` | The version, commit and build time a release stamps into the program, with Go's build information as the fallback, and the bundled registry index's digest |
| `casefold`, `jsonscan`, `jsonerr` | Helpers: Unicode case folding, a JSON reader that accepts exactly what `encoding/json` accepts, and readable messages for JSON type errors |
| `untar` | The one tar.gz unpacker, shared by package installs and self-update: it keeps every entry inside the target folder, takes only files and folders, never replaces an entry, and caps the decompressed stream, the entry count and the context |
| `testenv`, `tracked` | Test helpers, and a test that no built program is tracked in git and every script is marked executable |

State lives beside `config.json`: `credentials/`, `packages/`, `usage/`, `logs/` and `state/`
([config.md](config.md) lists them).

## The path of one request

1. `internal/server/server.go` receives the request, checks the client key, and parses the
   body into an `llm.Request` (`sdk/llm/llm.go`) with the `ParseRequest` of the client's format in
   `sdk/format/<format>/request.go`.
   Gemini clients are served under both `/v1beta` and `/v1`; a model and its method are split at
   the last colon, a stream asked for without `alt=sse` is one JSON array as Google sends it, and
   `models.go` answers a Google client's model list in Google's shape, a page at a time, and an
   Anthropic client's in Anthropic's (see the Claude notes below).
   `geminirest.go` serves Gemini's account-bound resources (cached contents, files, batches,
   Interactions by id, operations) as `gemini.rest` endpoint calls, and remembers the account that
   holds each in the store `bindings.go` keeps (below), so later calls on it are pinned there, as
   are generate, count and Interactions requests whose `cachedContent`, `fileData.fileUri` or
   `previous_interaction_id` names one. These calls and requests, and every Interactions request, go
   only to accounts of extensions whose payload channel is `gemini`: another extension's account
   cannot be relied on to use the name, so its reply says nothing about who holds the resource. A
   Gemini account serves Interactions when its `interactions` setting is true; unset, a Gemini API
   key serves them and a Vertex AI account does not (`extensions/gemini/main.go`). On
   `/v1`, the paths both Gemini and OpenAI have (`/v1/files`, `/v1/batches` and their ids) go to
   `gemini.rest` for a Google client and to `openai.rest` for any other. `geminirest.go` also serves
   Google's file uploads, multipart and resumable: core answers a resumable start with an upload URL
   of its own and sends each chunk to the account and Google URL that the URL's id stands for, which
   `geminiuploads.go` keeps apart from the store.
   An image or file the client names by an https URL goes to a Gemini upstream as `fileData` with
   its media type (told from the URL's extension or the file's name), only where the upstream
   fetches the URL itself: the Gemini API and Vertex AI at Google's own hosts (public or signed
   URLs, 15 MB per file, <https://ai.google.dev/gemini-api/docs/file-input-methods>). A video URL
   from Chat (`video_url`) or Responses (`input_video`) goes the same way, and a YouTube URL as
   `video/mp4`. Core never fetches a client's URL. Any other Gemini upstream, Antigravity included,
   and a URL whose type cannot be told, is a dropped loss.
   Before parsing, and again after, the request passes the revision's contribution registry
   (`internal/server/contributions.go`): the body step may edit or refuse the body, so the parsed
   request, the native body and the request log all come from the edited one; the step after parsing
   sees the parsed request and may refuse it, but does not change it. The same holds for
   `count_tokens`, the provider endpoints and each Responses WebSocket turn. Packages' request
   rules (`internal/rules`) are body steps; their reply rules edit the reply's text events
   before any tap sees them, and their attempt rules change each attempt's upstream headers.
   Packages' program hooks (`internal/hooks`) are steps too: a request transform is a body
   step after the rules, gates and observers run after parsing, attempt hooks before each attempt,
   and the reply tap after the reply's edits. Core calls them over the program's pool of hook
   connections (`internal/host/hookpool.go`).
2. `internal/server/route.go` hands it to `internal/route` (`Router.Generate`), which
   picks an account, tracks cooldowns and decides every retry. Extensions never retry on their own.
3. `internal/host/managed.go` makes sure the account's extension is running and sends a call
   frame (`sdk/protocol/protocol.go`) over a local socket.
4. The extension (`sdk/sdk.go` calls its handler, for example in
   `extensions/openai-compatible/main.go`) sends the upstream request through `sdk.Upstream`
   (`sdk/upstream.go`), which applies the account's proxy, headers and payload rules.
5. The extension streams `llm.Event` frames back; core redacts secrets and writes the client reply
   with the client format's `NewStreamWriter` or `NewAggregator`.

Once any part of a reply has reached the client, nothing is retried.

A Responses request whose last input item is `compaction_trigger` (the Codex CLI's remote
compaction v2) is a compaction in the same call as a turn. Accounts whose upstream takes it as it
came (Codex, an OpenAI-compatible account on the Responses wire) get it unchanged. For the others,
the OpenAI-compatible (Chat wire), Claude, Gemini, Antigravity and xAI extensions call
`sdk.CompactionTurn` (`sdk/compaction.go`) first: it runs the extension's own
`/v1/responses/compact` handler on the request without the trigger and writes that reply as a
Response whose one output item is a `compaction` item (`sdk/format/openairesponses/compaction.go`).
xAI does not take the trigger on `/v1/responses`, so its handler posts the request to xAI's
`/v1/responses/compact`, and xAI's own compaction item goes to the client as it came. The other
handlers ask the model for a summary (Antigravity through its normal generate call, with the
Codex CLI's summarizing prompt added), and their item carries the summary after the
`pluxy.compaction.v1:` prefix; `ParseRequest` gives it back as a user message when the client sends
it in a later request, to any account.

## Extensions

An extension is a separate program core starts. Today every extension program is a provider: it takes a
model request, calls one kind of upstream, streams the reply back, and may sign in to accounts and
renew their credentials. The protocol is [protocol.md](protocol.md). Core starts each extension with
a cleared environment (`PATH`, the protocol's variables, `TZ` when core has it, and `SYSTEMROOT` on Windows) and gives it
only its own accounts' credentials; it is not a sandbox. The extension's stderr goes to core's
stderr, each line prefixed with the package ID, not to `main.log`.

A package is a folder with `pluxy-extension.json` (for example
`extensions/openai-compatible/pluxy-extension.json`). Core installs packages from a registry, a
registry URL, a GitHub release, a git repository, a folder or an uploaded package file, all through
one pipeline in `internal/packages`: `pluxy-pack` builds the bundled registry, and core never
installs or fetches anything until asked, except that a package installed from the bundled registry takes the files a new build comes with at that build's first start (`internal/core/bundledrefresh.go`), that with `packages.update_check` on it reads the registries once a day and, with `packages.auto_update` also on, installs the updates a verified signer vouches for, and that, unless `models.catalogue_refresh` is turned off, it re-reads the models.dev catalogue when its saved copy is over a day old. Before unpacking, core checks a registry's archive against
the size and SHA-256 its index pins, every download has a deadline and a size cap, and core refuses to start a package whose files changed since install.
A registry's index may be signed (`index.json.sig`, Ed25519); core gives each package a trust tier
from the signature, the keys it trusts and the bundled registry's digest stamped into the build
(`internal/packages/sign.go`, `registry.go`), keeps the tier on the install record, installs an
unverified package only when the request says a person agreed, and disables installed packages an
index revokes ([protocol.md](protocol.md#trust-tiers)). A new release must start and answer
its handshake before core switches to it; the old one finishes its requests, and its files stay as the package's previous version.
Core keeps one previous version per package. `pluxy ext rollback` and a rollback after a quarantine within 10 minutes of an install switch back to it through the same steps as an install (`internal/core/rollback.go`); a revocation is recorded on it (`internal/core/trust.go`). `state/updates.json` holds the last update check (`internal/core/updates.go`). An install never moves an installed copy: a copy of the same version goes in a folder of its own, named in the install record, and core removes the old folder once its program has exited. Core's start reads the journals older cores wrote beside a copy they set aside, and puts back a copy such an install left aside (`internal/packages/journal.go`).
A package can also be installed as a trial (`internal/core/trial.go`): its files go under the
packages folder's `.trial`, its record lives only in memory and is never written to
`packages.json`, and core deletes `.trial` when it stops and when it starts. Keeping a trial copies
its files out of `.trial` and saves its record. A trial's stderr lines are also published on the
event bus as `package.log`, which `pluxy ext dev` follows; a package that is not on trial pays
nothing for this. Reinstalling one package swaps only that package: every other extension whose
files are unchanged keeps its process.
Core checks a package when it is installed, upgraded, turned on or its files change: it hashes the
files, starts the program for its handshake and `describe`, stops it, and keeps the result with
each file's size, modification time, inode and (on Linux and macOS) change time in
`state/extensions.json` (`internal/host/checked.go`). A package that is turned off is checked the same
way whenever the record holds no check of its current files (it was installed, updated or replaced while off; one whose check fails is tried again when core
starts or its files change, and a revoked one is never run), so a turned-off quota reader stays one; turning the package on checks it
again. A core that starts with that record starts no provider and hashes no program: it runs a provider on the first call that needs it, and
hashes its files again only when one of those changed. A first-use start that finds changed files
or another `describe` is refused until the config changes and core checks the package again. Background work never starts a stopped provider: account
checks keep their results in `state/checks.json` and run again only for a new or changed account or
one signed in again,
model lists are kept in `state/models.json` and refreshed while their provider runs (a request
routes by the lists core has; only when no account it can use serves its model, or its chain's
first step, does it wait for the first reads under way, and when no account serves the model at
all it also reads the due lists of stopped providers once), and quota
readings are taken while it runs; a block on an account is checked while its provider runs or a
request met the block within the last check interval. The extension host enforces this where it starts programs:
background work first holds a running provider (`Managed.Hold` in `internal/host/managed.go`),
which keeps it from an idle stop until the work is done without counting as use; every call
made under that hold, the renewal of an expired credential included, fails instead of starting a
program that is not running (a renewal refused so counts as never sent, so the next request renews), and the early renewal of a credential still valid is left to the next
request (`internal/nostart`). The kinds that must answer at once (hooks, listeners, routing strategies and virtual models) start
with core. Routing strategies and virtual models answer route calls on the same hook connections as
hooks (`internal/host/hookpool.go`); `internal/routers` holds their budgets, breakers and
counters, and `internal/route/routers.go` asks them: a strategy for the pick among the free
accounts of the highest priority (after session affinity), a virtual model for the real models a
request runs through as its fallback chain, with what it returned kept per conversation. A listener's program gets the events its manifest lists and makes host calls into core over
its attach connection (`internal/host/hostcalls.go`, [protocol.md](protocol.md#events-and-host-calls));
core answers them in `internal/core/hostcalls.go`. A crashing extension
restarts with backoff and is quarantined after repeated crashes; an idle one is stopped
([config.md](config.md) has the numbers). A program that takes its package's settings gets them over
its attach connection (`internal/host/attach.go`) when it starts and on each change. `pluxy serve -safe-mode` starts none.

A package with manifest version 2 can also contribute data, today only themes, and a package with
nothing but data contributions has no program: core reads and checks its contributions
(`internal/host/contributes.go`), keeps them in the active snapshot while the package is enabled,
and starts no process for it. Package themes are served beside the stored ones
(`internal/core/managethemes.go`). The guide for package authors is
[extensions.md](extensions.md).

Each provider extension has its own folder in `extensions/`, with its upstream quirks in code
and a test fake beside it (see [Test fakes](#test-fakes)). Facts that hold across providers:

- Every upstream HTTP client, including login, refresh and WebSocket handshakes, is wrapped with
  `sdk.Upstream`, created before `sdk.Serve` runs. `TestExtensionUpstreamClients`
  (`sdk/upstream_clients_test.go`) enforces it.
- `sdk.NewClient` builds that client: the standard transport wrapped by `sdk.Upstream`. It follows
  a redirect only to the same origin (scheme, host without regard to case, and port, with 80 and 443
  as the defaults), and for a request whose context carries a key's address (`sdk.WithKeyAddress`)
  only under that address. A redirect it refuses is not followed and the 3xx reply is returned, which
  `sdk.StatusError` reports; going past 5 same-origin redirects is an error. `sdk.NoRedirects()`
  makes it follow none, for login and token requests. Every provider extension and
  `examples/oauth` build their clients with `sdk.NewClient` (Claude's login and token requests
  use its one client, which follows same-origin redirects). Codex's token renewal and sign-in code
  exchange have no time limit of their own beyond the sign-in's or the call's, so a renewal the token
  endpoint answers slowly, after it already rotated the refresh token, is not lost.
- `sdktest.CrossOriginRedirects` runs a credentialed client against a server that redirects to
  another port, to another host on the same port (127.0.0.2) and from https to http on one host and
  port, and fails if the credential arrives there.
- `sdk.Redact(ctx, secret)` registers a secret a handler derived during a call. Before it writes a
  frame, the SDK removes the registered secrets and the call's credential (a session turn's also the
  session's, without the `data` members the `sdk.Extension`'s `Credential` declares public), with
  `protocol.NewRedactor`, from what core's redactor covers in every `Stream` event
  (error text and codes, raw data, response and call IDs, usage and the like; the deltas of
  generated events are left as they are, those of candidate events are not), from every
  error a handler returns, and from `Stream.Body` pieces, including a secret cut between two pieces
  and one registered after the piece that carried it, while that piece is still held back. Gemini
  registers the Vertex AI access token it gets for a service account key this way.
- `sdk.RetryAfter` reads an upstream's `Retry-After`: seconds, fractions of a second or an HTTP
  date, at most `sdk.MaxRetryAfter`. For a 429 whose code is `rate_limit`, `sdk.RateLimitRetryAfter`
  falls back to `sdk.RateLimitReset` when `Retry-After` is absent or unusable. That reads the
  documented provider reset headers (OpenAI's `x-ratelimit-reset-*` Go durations, Anthropic's
  `anthropic-*-reset` RFC 3339 timestamps). They say when a limit is fully replenished, an upper
  bound on the wait, so a reset counts only for a limit whose paired `remaining` header is `0`
  (the latest of those); with none at `0` it gives no wait and core's own backoff applies. Quota
  and billing refusals keep to `Retry-After`. Unparseable, non-positive and past-`sdk.MaxRetryAfter`
  values are ignored.
- `limitkind.Of` (`sdk/limitkind`) reads an upstream error's text and says whether it is a rate
  limit, a used-up quota or neither. `sdk.StatusError`, the provider extensions and the stream
  decoders use it where the upstream names no code of its own; the decoders also map an error's
  type and code (`sdk/format/internal/streamerror`), so a request-caused error does not cool an
  endpoint. `sdk.RefusesModel` reads a 403's message the same way, so a refusal of one model rests
  that model and not the account.
- `sdk.StatusError` turns an upstream's non-2xx reply into the `*llm.Error`, with an option to
  refine it for one upstream. It reads the error as an object, the first element of an array (as
  Google's OpenAI-compatible endpoint sends it) or a string, and a 429 with no wait in its headers
  waits for the `retryDelay` of a Google `RetryInfo` in the error's details. `sdk.ReadStatusBody`
  reads a body the same way. An error returned as `*llm.Error` sets its
  code, `Retryable`, `Scope` and `RetryAfterMS`; any other error is sent as `internal`, or
  `cancelled` when the context ended.
- `sdk.RelayStream` reads an upstream's SSE body, sends the events a format package's stream
  decoder makes of it, and ends at the terminal event. A broken body, a decoder error and a prompt
  too long for the model each end it with the error core expects. `sdk.ReportLosses` logs the
  decoder's reply losses, and `sdk.StreamFailures` ends the stream with `sdk.StatusError`'s error
  when an OpenAI Responses or Anthropic `error` frame or a `response.failed` frame arrives, or a frame with no `type`
  whose `error` is an object (the error frame of Gemini, Cloud Code and OpenAI Chat Completions).
  The status is the error's numeric code, else the one its code or type names (`overloaded_error`
  is 529, `rate_limit_exceeded` 429), else 502; `sdk.StreamFailuresAs` builds the error with the
  extension's own classifier instead, so a failure in a stream counts as the same status over HTTP
  would. With either, `sdk.RelayStream` holds a stream's start and its progress and keep-alive
  events (`sdk.StartOfReply`) until its first content, for at most 5 seconds, 48 events or 1 MiB (`sdk/relay.go`), so such a failure that
  comes before any content is the attempt's first event and keeps its retryability; after an event
  was sent it is not retryable. Antigravity, Claude, Codex, Gemini, Kimi, Meta, OpenAI-compatible
  and xAI relay their streams with `sdk.RelayStream`; Antigravity and Meta pass `sdk.StreamFailures`, and Claude, xAI and
  OpenAI-compatible pass `sdk.StreamFailuresAs`.
- `sdk.APIKeyLogin` signs in with an API key: it trims the key, probes the provider with a request
  the extension builds, and returns the credential. The probe is sent with the call's context and a
  30 second limit (`sdk.KeyTimeout`). Every error leaves with the key removed, including one the
  extension's own screen or classifier returns, and is retryable only when the probe was never
  sent. The API key sign-ins of Gemini, Kimi and xAI use it. Gemini checks a Gemini API key against the
  model list, and a Vertex AI express mode key with a `countTokens` request, the cheapest call express
  mode serves.
- `sdk.DecodeSettings` reads an account's settings JSON for an extension's `readSettings` (invalid
  JSON is an `invalid_request` error on the credential), `sdk.BaseURL` cleans a `base_url` setting (the
  space around it and the slashes at its end; each extension then strips its own path suffix), `sdk.ClampPercent` and `sdk.FirstNonBlank`
  are the small helpers the quota code shares, and `sdk.ModelListLog` is the one-line log Claude,
  Codex, Gemini and xAI write when an account's model list cannot be read, once per failure.
- `sdk.BindKeyAddress` records on an API key the address its sign-in checked it against, when that
  is not the provider's own, and `sdk.BoundKey` reads it back. `sdk.KeyAt` refuses a URL outside it,
  and `sdk.WithKeyAddress` with `sdk.KeyRedirect` keeps redirects inside it. The Claude and Codex
  extensions send such a key only under that address, whatever the account's settings later say,
  and refuse the call when its `base_url` names another.
- `sdk.PollDevice` runs the polling half of a device-code login: it polls again after a 429, a 5xx
  or `authorization_pending`, slows on `slow_down`, ends on a terminal OAuth error such as
  `invalid_grant` whatever the status, on any other error reply, or when the code's lifetime is
  over, and sends each poll with the call's context. It removes the device code from every error,
  and the approving reply's `access_token`, `refresh_token` and `id_token` from the error the
  extension's grant step returns. An error that held a secret, in its text or in an error it wraps,
  is replaced by one that wraps nothing. Codex's, Kimi's and xAI's device sign-ins poll with it; Codex
  takes 403 and 404 as "not approved yet", as the official Codex client does.
- `sdk.LoginRefused` is the `auth` error on the credential that a sign-in ends with when the
  provider refuses it, and `sdk.RandomString` makes a sign-in's PKCE verifier, state and nonce.
- `sdk.ListenCallback` runs the browser half of an authorization-code sign-in: it listens on
  127.0.0.1 for the redirect, on the first of the extension's ports it can take (0: any free port),
  before the extension builds the authorize URL with its `RedirectURI`. `Await` prompts with the URL
  and waits for the redirect or a pasted address, whichever comes first, answers another sign-in's
  redirect with a 400, asks again after a paste that is not this sign-in's result, and closes the
  listener when it returns. `sdk.CallbackPorts` reads a method's `callback_port` input. The Codex,
  Claude and Antigravity browser sign-ins use it.
  `examples/oauth` uses all three; the provider extensions other than Gemini, Kimi and xAI still
  carry their own copies of the API key helper, and all but Codex, Kimi and xAI their own copies of
  the device-code helper.
- A `check` handler never generates, and a quota read never spends from the plan.
- A login's identity must tell upstream accounts apart: core refuses a later sign-in to the same
  account as someone else.
- Claude's Anthropic-only features (token counting, service tier, web search and code execution
  carried from other formats) apply only when `base_url` is an `https` URL on `api.anthropic.com`: the scheme and host in any letter case, port 443 or none, any path, and no user name or password.
- Claude takes each model's limits, capabilities and deprecation time from the account's
  `GET /v1/models`. A model whose entry leaves out image input, PDF input, structured outputs or
  thinking is listed with no capabilities of the account's own, since the protocol cannot say
  "unknown"; tool use, which Anthropic does not report, is true whenever capabilities are given. A
  translated request that sets no output limit gets the pulled `max_tokens` as its default, then
  the built-in list's (`extensions/claude/models.json`). The pulled limits are held in memory:
  after the extension restarts, the built-in list applies until core asks for the list again.
  Each pulled model also carries Anthropic's own entry (the protocol's `native`), from which core
  answers an Anthropic client's `GET /v1/models` (`internal/server/models.go`): Anthropic's
  `capabilities`, `lifecycle`, `deprecated_at`, `retires_at` and `line` as listed, except `batch`,
  which is unsupported since core serves no Message Batches API. Every Claude list (the built-in one
  too) is marked `native_format`, since Claude requests pass through untranslated and only Anthropic
  can say which thinking types a model takes: a Claude model without Anthropic's entry gets
  `capabilities: null`; models that pluxy translates get capabilities built from the protocol's, with
  what it cannot say marked unsupported, once their account's list has been read (`null` before). That
  list is newest first and pages with `limit` (default 20, at most 1000), `after_id` and
  `before_id`, and filters by `lifecycle` (default active and deprecated).
- Each row of the OpenAI model list carries, besides `context_length` and `max_output_tokens`,
  `supported_reasoning_levels` (the model's reasoning levels, when it has any) and
  `input_modalities` (the listed ones in lower case, else `text` and `image` for a model that takes
  images, else `text` when pluxy knows the model's capabilities), which tools that discover models
  from the list read, such as Oh My Pi (`internal/server/models.go`).
- The Grok CLI (a `grok-shell` User-Agent) gets the OpenAI model list with the fields it reads
  itself: `api_backend` `responses`, `context_window` from the model's context length, and
  `reasoning_efforts` from its reasoning levels (`internal/server/models.go`). The desktop
  app's Grok Build setup (`coding-tools/grok-setup`) writes the same keys into the CLI's
  `config.toml`.
- The Codex client catalog (`GET /v1/models?client_version=`) is built from the model entries a
  ChatGPT-subscription account's own list gives (`codex.models` entries, kept in the saved model
  list and found by `Router.NativeEntries`); the Codex extension renames them, orders them, trims
  reasoning levels and points `upgrade` at a served name (`extensions/codex/client_models.go`).
  Core adds an entry of its own for every other chat model the pool serves (Claude, xAI, Antigravity
  and the rest), built from the served metadata in `internal/server/codexcatalog.go`, so the
  catalog is the whole pool with or without a Codex account; the Pi adapter reads the same catalog.
  A model with no entry (an API-key account's, or while a list is unread) falls back to the
  hand-refreshed copy (`extensions/codex/client_models.json`, from `codex_client_models.json`
  in the router-for-me/models repository). The Codex version the extension sends upstream (the
  model list's `client_version` and the User-Agent) is the account's `codex_client_version` when set,
  else the newest version a Codex client sent through pluxy since the extension started (its catalog
  request's `client_version` or its `version` header), never older than the one the extension was
  built with; a version with another major number, or more than 50 minor versions past the built-in
  one, is ignored (`extensions/codex/clientversion.go`). The extension's per-model service tiers, verbosity and
  reasoning clamp read the account's own entry (`supported_reasoning_levels`, `service_tiers`,
  `support_verbosity`, kept in the extension's memory per account each time its list is read) and
  fall back to that copy for a field the entry lacks or gives in a form the extension cannot read, a
  model with no entry, or an account whose list is unread; a restarted extension (it stops after ten
  idle minutes) is in that last case until core reads the list again. Connecting Codex (core's connect and the app's
  Codex page, both through the same add-on) points Codex's built-in provider at core with
  `openai_base_url` and, when a model list is given, a top-level `model_catalog_json` file built from
  the models core serves (`coding-tools/codex/src/config.rs`); it turns `auth.json` to API-key mode
  (`coding-tools/codex/src/auth.rs`) and leaves `model_provider` alone, so Codex lists and resumes
  the sessions made before.
- A Codex account's routing list is read from its upstream: a ChatGPT subscription's from the
  backend's `/models`, an API key's and a Sign in with ChatGPT account's from `GET /models` under
  its `base_url` (`https://api.openai.com/v1` by default). An API key's list keeps the ids whose name
  does not mark a model the Responses API cannot serve as text (audio, realtime, moderation, legacy
  completions, images, video, Chat Completions search), plus the image models the extension serves
  and the upstream's embedding, speech and transcription models. A Sign in with ChatGPT account's list is the account's ChatGPT catalog, keeping
  the entries marked `"visibility": "list"` and no image models
  (`extensions/codex/models.go`). When the read fails, the list is the built-in
  `extensions/codex/models.json`. An account's `models` setting names
  the models itself instead.
- A Codex account that signs in with an OpenAI API key also serves embeddings, speech,
  transcriptions, translations and `openai.rest` (files, uploads, batches, stored responses) the
  way an OpenAI-compatible account does: `internal/openaiapi` holds that forwarding, and
  both extensions call it with their own base URL, key header and error mapping
  (`extensions/codex/openaiapi.go`). A ChatGPT subscription and a Sign in with ChatGPT account
  refuse those formats with a retryable, credential-scoped `unsupported` error.

## Translation

Core and provider extensions share the Go code in `sdk/format/`. Start there to change how
core parses a client request or how an extension translates it for an upstream.

`sdk/llm/llm.go` defines the shared model (`Request`, `Item`, `Part`, `Event`). Each format package in
`sdk/format/` has `ParseRequest`, `EncodeRequest`, `NewStreamDecoder`, `NewStreamWriter` and
`NewAggregator`. A field one format cannot carry is reported as an `llm.Loss`, never dropped
silently; `drop_policy` decides whether a loss refuses the request. URL schemes, data URLs and media
types are matched case-insensitively through `sdk/wirecase` and `sdk/format/internal/media/media.go`. When parser
output changes for an existing body, raise `ParserVersion` in `sdk/format/format.go`
(`TestParserVersion` fails until you do): an extension that parses the body itself declares the
parser version it was built with, and core sends it the client's body only while the versions
match. Before a request goes to an account, core reads the model's `input_modalities` from the account's
model list (not the models.dev catalogue, whose name matching is looser). When they are listed and
do not name `image`, it removes the request's image parts, a tool result's included, putting a
short note in place of an image that would leave a turn or a tool result empty, and sends the
request without the client's own body (`internal/route/modalities.go`). Each image is a
dropped loss, so `drop_policy` `reject` refuses the request for that account (a retryable
`unsupported` error) and routing may try another that takes images; a model with no listed
modalities, or an account that names its `models` itself, gets its images.

## Routing, accounts and usage

- A model name is served by one pool: one provider, and one kind of credential within it. The
  provider is that of the model's highest-`priority` account. The kind is the account's
  `credential.kind` (`oauth` for a sign-in, `api_key`, or an extension's own): the kind of the
  provider's highest-priority account; at equal priority a sign-in or an extension's own kind comes
  before an API key, and an account with no credential last. Without a fallback chain, a request
  falls back only to another account of the same pool, so a subscription out of quota never moves a
  request to an API key. A chain step that names no accounts or kind picks its pool the same way;
  chains (at most 8 steps) are the only way to cross providers, and a step that names a `kind` (any
  kind an account has, such as `oauth`, `api_key` or Gemini's `service_account`) or accounts the
  only way to cross kinds; a `kind` step without a provider still takes one provider's accounts.
  A request that names no model (Codex's search, a Gemini Interactions agent) may go to any
  provider, but to one kind of each.
- An account's `models` may give one name several upstream models, a model pool
  (`internal/route/pool.go`). Each routing target is one account and upstream model, so
  blocks, cooldowns, tried attempts and session bindings are per member; `choose` picks the
  account as for any name and then the member, ranking a pooled account by the member it would
  send. The turn is read when ranking and taken when sending; when an overlapping request took it
  meanwhile, the request takes the next one, so overlapping requests take different turns. The member tried first moves on by one for each request sent to that account that session
  affinity did not place (`State.poolTurn`, per account, rotation key and requested name, in
  memory; the name keeps its thinking suffix only when a name the request matched is written with
  it, `routedName`, and session affinity keys on the same name); a request placed by affinity walks on from its bound member. After a retry-safe failure the attempt loop tries the same account's next free member
  before choosing again (`call.stay`); a block on the whole account leaves no member free, so the
  request moves to other accounts. An endpoint-scoped upstream error on a member, which is not retry-safe, blocks
  that member alone and moves only to the account's next free member (`call.poolOnly`); a
  request-scoped one (such as a 2xx stream that ended before the reply finished) blocks nothing and
  ends the request. `Plan` lists the members as lines of their own.
- A `quota_only` account (and every account of a quota reader, a provider package whose program
  reads quota and does not generate) is never a candidate: `Router.routed` and `inService` in
  `internal/route/route.go` leave it out of every pick, chain step, strategy, model list and
  background quota read, while quota reads on demand and account checks still reach it. `GET /route`
  and a chain step that names it show it in `left_out` as `quota_only`.
- `GET /route` (`Router.Plan` in `internal/route/explain.go`) answers what a request would do
  without sending one, through the request path's own functions: name matching (`Account.lookup`),
  targets (`stepTargetsWhy`), the free-now check (`standing`) and the pick (`topTier`, `whyChosen`,
  a preview of the rotation). A matching or filtering rule changed for requests changes the plan
  with it; `TestPlanIsTheOrderARequestTries` runs both side by side. With a session it reads the
  session's binding without changing it (`affinity.peek`), and it asks a package's strategy or
  virtual model only with a preview route call (`routers.Router.PreviewOrder`, `PreviewTargets`),
  which counts nothing, moves no breaker and keeps no order or session state.
- Session affinity keeps a conversation on one account, per client key and model, for 1 hour after
  the last request; it is on by default in a JSON config. The session key is the first of the
  headers `X-Claude-Code-Session-Id`, `Session-Id`, `Session_id`, `X-Session-Id`,
  `X-Session-Affinity`, `Thread-Id` (Codex), `X-Grok-Conv-Id` (xAI's conversation header), then the body's `prompt_cache_key`, the `session_id` inside Claude Code's
  `metadata.user_id`, `session_id`, `sessionId`, `conversation` and `conversation_id` (`sessionKey`
  in `internal/server/route.go`); its parent is the header `X-Parent-Session-Id`, else Claude
  Code's `parent_session_id`. A request with none that carries a reply gets a key derived
  from the start of its system prompt, its messages up to the first reply, and that reply
  (`internal/route/conversation.go`), so requests that open with the same examples share one.
  A request with none and no reply yet is not bound: the routing strategy places it, and it leaves
  a hint (one per opening, the latest wins, at most 10 000) where the chat's next request starts.
  A conversation with no binding of its own, or whose bound account cannot serve, tries in this
  order the account of its parent session (Claude Code's `parent_session_id` after `/clear`, a
  Kilo Code subagent's parent), of its opening's hint (derived keys only), and of the conversation
  whose earlier request ended with two items it carries (a compacted chat that keeps its recent
  turns); the first that can serve wins. The bound account is used while it can serve; otherwise
  the conversation moves and is bound where it was served. Token counts follow the bindings but
  never change them.
- A session pin (`internal/route/pins.go`, kept in `State` beside affinity, at most 10 000)
  names the account for every request whose sent session key (before a derived key) is pinned,
  else whose parent session is, across client keys and models. `Router.Generate` looks the pin up
  (`call.sessionPin`) and moves its expiry to `ttl_ms` after this request. `call.attempts` drops a
  pin whose account the router does not have, and routes as for an `X-Pluxy-Account` header with
  the account's public ID only when `Router.pinServes` finds the request's model, or a virtual
  model's choice, among the account's `models` or last model list; otherwise `call.route` runs the
  request again without the pin, reusing the router's answer. Any failure of a pinned request ends
  it with the pin named (`call.pinNote`). `Router.Plan` decides with the same `pinServes` for
  `GET /route` with a session, and the reply's `session_pin` says whether it applies. Core
  drops pins of accounts that are gone after each reload and each change of signed-in accounts
  (`State.RetainPins`, called from `Core.publish` and `Core.accountsChanged`); the routes are in
  `internal/core/manageroute.go`.
- Blocks on an account or model with more than 30 seconds left, and bans, are saved in
  `state/routing.json` and read back at start; endpoint blocks are not saved. A ban is an account
  routing took out after three refusals in a row (`internal/route/takeout.go`), with its class
  (sign-in or provider) and the evidence. It ends with a new sign-in, removal or
  `pluxy account enable`, a renewed credential (sign-in class only, `Core.credentialChanged`), or when
  a scheduled try finds the account works (`internal/route/bancheck.go`); a usage reading with
  room ends a quota block early
  (`applyReading` in `internal/route/check.go`).
- A provider extension puts what a reply showed of the account's quota on the reply's events
  (`account_quota`, with `account_quota_at`, when it read the upstream's headers); `host` takes it
  off the event (`replyquota.go`) and core merges it into the account's last reading unless that
  reading is newer (`NoteReplyQuota` in `internal/route/lastquota.go`) and keeps it
  (`internal/core/quotareadings.go`, `quotastore`). Core reads an account from its
  provider only when its reading is missing, older than `quota_refresh_ms`, past a window's reset,
  or long without a check (`readDue` in `internal/route/running.go`).
- A person turns an account set in the config off and on through the same `PATCH /accounts/{id}` as any
  account; core keeps those IDs in `state/turned-off.json` (`internal/core/turnedoff.go`) and
  holds each as a login account's turned-off record is held.
  The same `PATCH` changes the rest of such an account by writing its entry in the config file
  (`internal/core/configaccounts.go`): `configdoc`'s `SetAccount` splices the changed members
  into a JSON file and leaves every other byte as it was.
- A failure before the reply starts moves to another account only when the extension marks it
  retry-safe. The Codex extension holds a stream's `response.created` and `response.in_progress`,
  over HTTP and on its upstream WebSocket alike, until its first content, for at most 5 seconds
  (counted on the WebSocket from sending the request) or 48 events
  (`extensions/codex/bootstrap.go`), so an overload, rate limit or used-up quota the upstream
  sends inside a stream it has opened reaches core before anything else and moves to another
  account, as does one that arrives after the 5 seconds when nothing was sent yet. Claude, xAI and
  OpenAI-compatible hold their streams the same way through `sdk.RelayStream`, so an overload or
  rate limit sent as an error event before any content moves on as its HTTP status would. A WebSocket
  client sees `response.created`, and can interrupt, only once the hold ends. A Responses
  WebSocket keeps the whole conversation even while its turns run on an upstream WebSocket
  (`internal/server/responses_ws.go`), so routing only prefers the client socket's account
  (`route.Request.Prefer`): while that account is busy and not blocked the turn is refused as busy
  rather than moved, and a turn the account refuses before any content moves to another account
  over HTTP with the whole conversation. A fresh `response.create` after an upstream WebSocket turn
  starts the kept conversation again, as the upstream does. When a turn served on an upstream
  WebSocket leaves a conversation past 24 MiB, the request body limit, core drops its copy and the
  socket's later turns are pinned to that account. A 401 on a sign-in
  account first renews the credential and retries once, unless its provider already refused to
  renew it. A prompt over the context window fails that request alone and blocks nothing.
- A provider whose upstream keeps failing is paused (`internal/route/pause.go`): after
  `routing.pause_provider_after` failures in a row across the accounts that send to the same
  upstream (an account's failures in one request count once until the upstream answers it, so a
  model pool counts as one account),
  they take no requests until a single request is let through to try it again, and one
  request makes at most `routing.max_provider_attempts` attempts that fail at a provider's upstream.
- A silent upstream or extension does not hold a request while another account is free. Before the
  first reply byte, each of these ends the attempt retry-safe, and a request moves on after a
  timeout, at most twice per upstream (then to its fallback chain's next step) and four times in all: `header_ms` (for a request that is not streamed too, when it is set or when routing could move the attempt on, `llm.Request.MayMoveOn`; on the Codex
  extension's upstream WebSocket, until the turn's first message, `sdk.SilentBeforeReply`), `idle_ms` when no
  body byte has arrived yet, `total_ms` when no response headers have arrived yet, and, for an
  extension that reports protocol minor 38, `header_ms` plus 5 seconds without any frame from the
  extension (`internal/host/watchdog.go`). The SDK sends the error of an attempt its own timer
  cut as `extension_timeout`, whatever the handler returned, so route counts it as a timeout. After
  the first byte nothing moves: the reply ends with the error.
- Replies carry `X-CPA-TRACE-ID` and, unless `routing.explain` is off, `X-Pluxy-Account`,
  `X-Pluxy-Provider`, `X-Pluxy-Model` and `X-Pluxy-Attempts`; errors carry `tried` and `left_out`.
- Credentials: `internal/cred`. One core holds a credentials folder at a time, through its
  `.lock` file. Requests keep using a credential that is due for renewal while it is still valid; a
  renewal the provider refuses outright marks the record `reauth_required` and stops automatic renewals,
  and requests keep using its access token until it expires, when core holds the account (`LastsUntil`,
  checked at least once a minute); when a 401 started that renewal, core holds the account at once and
  remembers, until it restarts, that the provider refused that token (`spent` in `manager.go`); a
  renewal refused with `account_closed` (the provider put the account on hold) marks the record
  `on_hold`, stops renewals, and holds the account at once as `banned`; a
  renewed credential whose save fails is used and saved again until the save works or core stops; a
  core that stops before a save works leaves the old credential on disk. A stopping core starts no
  renewal and waits up to 8 seconds for those already running before it stops the extensions
  (`FinishRenewals`), so a renewal the provider answers in that time is saved. Before each renewal core
  notes in the record (`renewing`) that one is out; while a note that got no clear answer stands,
  core keeps using the access token and sends the refresh token again only shortly before it expires
  ([protocol.md](protocol.md#refresh)).
  Usage: `internal/usage` (events and today's hourly totals in memory, one `usage/YYYY-MM-DD.jsonl` per UTC day,
  closed-day summaries in `usage/summary/`), metered in `internal/server/usage.go`. Today's hourly
  totals take today's file as append-only: core reads only its new end, so an earlier line rewritten
  in place, with the last line read left as it was, is not noticed until core restarts or the day ends. On a home,
  the records its devices send are added to the same store with the device's core id and name
  (`device`, `device_name`), so every read and day summary counts them and can filter by device;
  on a device, the store tells core of each record it adds (`OnAdd`), and core queues it for the
  home ([link.md](link.md#usage-a-device-sends-its-home)). Each
  record carries its time to first token (the meter notes the first output event that passes) and
  its cost, priced once when it is recorded (`internal/usage/price.go`) from the models.dev
  prices in `internal/catalogue` (`PriceFor`) and kept with the record, so day summaries and
  later reads sum stored costs and a price change never rewrites one. Token
  counts and WebSocket warmups are not recorded. The meter also runs, without storing, when usage statistics are off and a stream listens: `Generation.Finished` (set by core, `internal/core/requestevents.go`) then publishes each record as `request.finished`, and `Generation.Started` publishes `request.started` when the meter is made, after the body is parsed and before routing, and with no listener the request path does one nil check and one atomic load.
- Resources an upstream keeps for an account (files, caches, batches, background jobs):
  `internal/resources` remembers which account (and model) holds each one, by a kind and id
  the caller names, so later calls on it go to that account. A binding lasts its kind's lifetime or
  the expiry the upstream gave, and the least recently used of the 10,000 kept goes first. Core
  keeps the store in `state/bindings.json` (`internal/core/bindings.go`), saved within 2
  seconds after a binding is added, moves or goes, and at a stop, so a call after a restart goes to
  the right account first. A call that makes a resource sets `route.Request.Once`: routing then
  sends it to no other account, and not again, after an error that does not show the upstream left
  it undone.
  A video create with an idempotency key is answered once per client key, path and key
  (`internal/server/createonce.go`): a retry waits for or replays the first create's reply.
  Core binds OpenAI's files, uploads, batches, stored responses and videos
  (`internal/server/openairest.go`, the `openai.rest` endpoint) and the video jobs of the
  `xai.videos.*` endpoints (`internal/server/videos.go`), in one store with the machinery in
  `internal/server/bindings.go`: files, batches and responses are kept 30 days, uploads an
  hour and videos 24 hours. Gemini's cached contents, files, batches, operations and
  Interactions (`internal/server/geminirest.go`) are in the same store, each under a kind of
  its own and by its full name (`files/abc`); Gemini's files are kept 48 hours, the others until
  Google's reply gives an expiry or the store drops them, and a generate, count or Interactions
  request that uses one also teaches core the account that served it. xAI's jobs and OpenAI-shaped
  ones share one kind, so
  `GET /v1/videos/{id}` polls either, and an edit or extension that names a known `video.id` goes
  where that video is. The OpenAI-compatible extension serves the poll, edits and extensions
  through the same path as `openai.rest` (`extensions/openai-compatible/videos.go`). The xAI
  extension serves OpenAI-shaped videos in `extensions/xai/videos.go`. A call on
  a resource core does not know goes to each account in turn, and an account that answers that the
  resource is not its own is skipped without counting against it. A background Responses request
  goes as an `openai.rest` call, not a generate call, since core's Responses renderer cannot carry
  a queued response. `serve` in `internal/server/server.go` binds the id of a Responses reply
  when the account passed the client's body through and the client did not send `"store": false`.
  A Chat Completions or Responses request (and a Responses compaction or input token count) that
  names files or a `previous_response_id` core knows, all on one account, goes to that account
  unless the client names one; an OpenAI-compatible upstream that answers such a request 400 or
  404 naming one of its files or its previous response is skipped the same way. An account that
  cannot continue a stored response refuses a request naming `previous_response_id` in the SDK
  (`sdk.Extension.StoredResponses`, `sdk/sdk.go`) before its handler runs.
- Logs: `internal/logfile` and `internal/server/requestlog.go`. Request logs and every
  error path that can carry upstream text are redacted by `sdk/protocol/redact.go`; a new such path
  needs a redaction test against `internal/secretshapes/shapes.go` and its `NeverLeaks`
  property (`internal/secretshapes/neverleaks.go`). Provider error text is also
  scrubbed of secret shapes by `internal/scrub` where it enters core (`host.normalizeEvent`)
  and where core keeps or serves it (routing's summaries and saved state, saved sign-in refusals,
  `GET /logs`, notifications); a new place that keeps or serves it uses `scrub.Text`.

## The management API, the CLI, the panel and the app

The management API ([management-api.md](management-api.md)) is the one control surface. Routes are
registered in `internal/server/manage.go` (accounts and logins), `internal/manage` (core's
state, packages, models, the event stream and extension commands) and `internal/core` (`management.go`, which builds
the `manage` routes and calls the `manage*.go` files for the rest); types and the Go client are in
`management`. Management replies, and those of the link routes a home core serves, are written
through `internal/manage/respond`, and JSON request bodies read through it; usage import, theme
upload and file import read their own bodies, for their own size limits. `Management.route` hands each
management reply to `internal/gzipped`, which gzip-compresses JSON replies for a client that accepts it. Errors take the shape
management-api.md's Errors rule gives; `TestManagementErrorTable` checks each code the management
routes write is in its table (the link routes' codes are in link.md). The CLI ([cli.md](cli.md)) is in `cmd/pluxy`: `cli.go` holds the command table and its flags,
each command's code sits in the file of its area (such as `account.go`, `theme.go` or `usage.go`), and
how a command finds core is in `target.go`; `TestEveryRouteHasACommand` fails when a route has no
command. `pluxy mcp` (`mcp.go`) serves a few of those commands to coding agents as MCP tools over
standard input and output. The server is `internal/mcpserver`: it answers JSON-RPC messages for every
protocol revision it speaks (`Server.Answer`, and `Serve` for the standard-input loop) and runs each
tool by calling the management routes the matching command calls, through a `Management` caller
shaped like `management.Client.Call`, then shapes the reply; `Server.Offer` picks which tools are
offered. `mcp.go` finds core as every client command does (`target.go`), passes a caller backed by
`management.Client` and its environment, and words a tool's failure as the command's error. The tools
that act on the calling session (`pin_session`, `unpin_session`, `route`) take it from the tool call's
`_meta` (Codex's `sessionId`, OpenCode's `ai.opencode/sessionID`), else, when the client that started
the server named itself `claude-code`, from `CLAUDE_CODE_SESSION_ID` (`session.caller` in `tools.go`). `internal/mcpserver/server_test.go`
drives the server against a fake core, `cmd/pluxy/mcp_test.go` the program's flags and how it finds
core, and `tests/e2e/mcp_test.go` the program against a real one. Its tool names, which of them only
read and which of those core serves over HTTP are in `internal/agenttools`, which core reads too when a connect adds `pluxy mcp` to a coding tool
(`core/setup_agenttools.go`: the add-on's `agent-tools-apply` and `agent-tools-clear`). Text from a client or an upstream printed to a terminal goes through `writeEscaped` or
`writeEscapedText` (`TestForeignTextSitesTerminalEscaping`). `pluxy service install` runs core as a systemd
user service, on macOS from a launch agent, or on Windows from a sign-in task, through `internal/service`; the desktop app's "Keep pluxy running when the app is
closed" setting runs the same service commands (`background.rs` in `desktop/src-tauri/src`).
`pluxy uninstall` (`cmd/pluxy/uninstall.go`) puts the coding tools back through `POST /setup/clients/{id}/disconnect`, removes the
extensions through `DELETE /packages/{id}`, then removes the service or asks core to stop through `POST /stop`, deletes the config's
own folders, and last removes the program and link that `install.sh` placed, as the `install.json` beside the program lists them (`uninstall_program.go`); it runs in the `pluxy` program, not in core, since core cannot remove the folder it runs from.
`pluxy update` updates core from pluxy's signed releases through `internal/selfupdate`: it finds the install from the
running program (`install.json` from `install.sh`, or a folder unpacked from a release archive), reads the release GitHub
marks latest, checks `SHA256SUMS` against the release key that `install.sh` also holds (`TestReleaseKeyIsTheInstallers`
keeps the two equal) and the archive against it, and swaps the files in the install folder, the program last, keeping the
replaced ones in `previous/`. Each swap works in a `.pluxy-update-*` folder beside the program that holds a lock
while it runs, so two updates never touch the same install; one cut off half way is finished or undone when core next
starts (`selfupdate.Recover`) or before the next update. Core runs it behind
`POST /update` (`internal/core/selfupdate.go`), and its daily check behind `update.check`; when no core runs, the `pluxy`
command does the same itself (`cmd/pluxy/selfupdate.go`). Core then restarts in place (`cmd/pluxy/restart.go`): once no
request runs it stops, and runs the new program in its own process with the listening socket as `-listen-fd`
(`-own-listen-fd` when core opened it, so the new core still moves ports and restarts itself), and new connections wait in
the socket's queue instead of being refused. The update stays pending (`.pluxy-pending.json` beside the program) until the
new core has answered `/healthz` for a minute (`cmd/pluxy/trial.go`); a start that finds it still pending
(`selfupdate.Start`) puts the earlier version back, starts it, and records why in `state/self-update.json`.
The desktop app's "Remove pluxy from this computer" (`removal.rs` in `desktop/src-tauri/src`, also run by the
Windows uninstaller as `pluxy-app.exe --remove-pluxy`) runs `pluxy uninstall --yes --keep-data` on the pluxy the app
runs itself, then removes the keys and sign-in entry the app kept and deletes its own folders (on macOS
including `~/Library/WebKit/<bundle identifier>`, where WebKit keeps the window's web data).

The panel and the app are two builds of one UI kit, `ui/kit`, which calls the management API
through `ui/kit/api`. A read that several parts ask for in the same turn is one request
(`ui/kit/sharedReads.ts`). The panel (`ui/panel`) runs in a browser with the management key;
core embeds it and serves it at `/panel/`. The desktop app (`desktop`) runs the same kit in a Tauri
window: its webview never holds the management key, and the Rust side (`core_call` in
`desktop/src-tauri/src`) adds the key and sends only to `<core>/v0/management/...`. The app either
runs a core it installed (`cores.rs`, `managed.rs`), and then sends core's local key in place of the
management key (`ManagementKey` in `managed.rs`), connects to one on this computer, or connects to
a remote core over `https://`, plain `http://` over Tailscale, or a network the user marked trusted
(`conn.rs`). Plain `http://` counts as over Tailscale only to a machine on the tailnet (a peer in
`tailscale status --json`, read at most a second earlier, while Tailscale runs) from a computer with
a Tailscale network interface of its own (`tailnet.rs`); any other address in Tailscale's ranges is
a plain network's. A management key the user asks the app to keep for such a core goes to the system
keyring (`kept_key.rs`: Secret Service, Keychain or Credential Manager); where there is none the app
can use, it stays in the app's `connection.json`, readable by the user only, and the app says so.
The app shows the kit's Remote access page, where core shares itself on the tailnet
(`POST /network/tailscale/share`), so the share outlives the app. Where core runs on this computer,
the app adds its own Tailscale row to that page (`desktop/src/tailscaleSetup.tsx`): Tailscale's
state as the app's `tailscale` CLI reads it, and the step that fixes it (sign in, open the
Tailscale app, or a command to copy).
The kit follows core's event stream (`GET /v0/management/events`) through one
subscription per window (`ui/kit/events.ts`), opened once for every type a page follows
(`PAGE_EVENTS`; a type outside it opens the stream again), so pages reload when core reports a change
instead of polling: the panel reads the stream with `fetch` (`ui/panel/sse.ts`), the app through
`core_events_open` (`desktop/src-tauri/src/core_events.rs`), which adds the key as `core_call` does.
A browser allows six connections to one address over HTTP/1.1, so a panel tab closes its stream once
it has been hidden for 5 seconds, opens none while it starts hidden, and when shown opens one and
re-reads its page (`ui/panel/browserHost.ts`). The app keeps its stream while its window is hidden.
A new Tauri command goes in `command_names.rs`, `generate_handler!` in `lib.rs` and
`capabilities/main.json`; unit tests check the three agree. The app's tray icon, its menu and the
status line it shows are in `desktop/src-tauri/src/tray.rs`; the menu's remembered launches come
from `launcher.rs`. The tray's live lines (who needs the person, the pooled quota, extensions'
`tray` pieces) come from core's `GET /glance` and `GET /pieces?slot=tray`, worded in
`tray_lines.rs`; `panel.rs` tells a light desktop panel from a dark one so the tray shows the brand
icon that reads on it. On Linux the tray is a StatusNotifierItem of the app's own (tray-icon's
`ksni` backend), not libappindicator, so its tooltip shows.

Extension pages run in a sandboxed frame on a separate origin (`internal/pages`) and talk to
the UI through the page channel in `ui/kit/extensions/channel.ts`; they never receive the
management key. Themes are data (`ui/kit/theme/contract.ts` and `validate.ts`; built-in files
in `ui/themes/`). The UI reads every colour from a theme token: `ui/tests/colours.test.ts`
fails on a raw colour, and `ui/tests/terms.test.ts` fails on a term `ui/tests/terms.md`
bans.

The native programs in `coding-tools` (coding-tool setup, session readers, usage parsers, file
transactions) are started by the app per call over private pipes and stopped 30 seconds after the
last call. The app never links them. The [local build](../desktop/README.md#the-local-build)
runs on Linux x86_64, Windows x64 and macOS (Intel and Apple silicon). The
[release packages](install.md#the-desktop-app) target Linux amd64 and arm64.
An add-on gets one of core's three trust tiers (`desktop/src-tauri/src/device_admission.rs`):
verified when a publisher key the app trusts signed it (none in a plain build), "Comes with
pluxy" when the add-on list beside the app (`device_bundled.rs`), whose SHA-256 the build stamps
into the app (`PLUXY_BUNDLED_APP_TOOLS`), lists its archive, and unverified otherwise. Turning on
a verified or unverified add-on opens a native confirmation bound to the archive's digest; an add-on
that comes with pluxy turns on without one. Every start of an add-on's program checks its files
against the digests taken at install and refuses one that changed. `make app-local` builds an app
that carries the add-ons and their stamped list ([desktop/README.md](../desktop/README.md)).

## Tests

The build and test commands are in [AGENTS.md](../AGENTS.md). Where the tests are:

- Unit tests sit beside the code in each package.
- `tests/e2e`: builds `cmd/pluxy` and the extensions, runs them on random free ports in temporary
  folders. A port a test must name before the program binds it (in a config, or to restart on) comes
  from `testenv.FreePort`: outside the system's ephemeral ports, which port-0 listeners and outgoing
  connections take, and never the same one twice in a run. The panel's e2e tests skip when the panel is not built (`PLUXY_REQUIRE_PANEL=1` makes them
  fail instead).
- `sdk/conformance`: `conformance.Run` checks an extension against the protocol (handshake,
  streaming, media, errors); `conformance.BuildExtension` builds one for it.
- `tests/corpus`: replies compared with CLIProxyAPI's recordings ([tests/corpus/README.md](../tests/corpus/README.md)).
- `cmd/pluxy/docs_test.go` (`TestDocs`) and `internal/core/management_errors_test.go`
  check the docs against the code.
- `go run ./cmd/pluxy-bench -check` fails when added latency or memory passes the budgets in
  `cmd/pluxy-bench/budget.go`, which may be lowered but never raised. It also restarts a core
  with every provider installed and fails if any provider runs before a request, or if that core
  answers `/healthz` slower (the fastest of five starts of each) or idles heavier than the budgets
  allow beside a core with no packages.
  It reads `/proc`, so it runs on Linux only. Scenarios outside `-check`, run by name with
  `-scenarios`: `first-burst` (80 streams into a proxy started fresh for each run), `idle-burst` (the
  same burst after the provider was stopped for idling) and `large-reply` / `large-reply-translate`
  (the peak memory of each proxy process while it relays one non-streamed reply of `-reply-mb`
  MiB), and `claude-chat`, `claude-pass`, `claude-chat-throughput` and `claude-pass-throughput`
  (an agent-style conversation, sent as Chat or as Messages, through a core of its own that serves
  the Claude extension, streamed one at a time or unstreamed 16 at a time; `-proxy-model-claude`
  names the model). `-proxy-cmd` with `-proxy-url` lets the bench start another proxy, such as
  CLIProxyAPI, for the same scenarios.
  `-profile DIR` builds core and the OpenAI-compatible extension with a profiling file added through
  `go build -overlay` and writes their CPU and heap pprof files into `DIR`. The bench starts core
  with `PLUXY_BENCH_PROFILE` (the file name prefix of the profiles core writes), `PLUXY_BENCH_PROFILE_SECONDS`
  (how long the CPU profile runs; 10 when unset or not a positive number) and `PLUXY_BENCH_PROFILE_STOP`
  (a path whose appearance ends the profile early); a core built without the overlay ignores them.
- UI: `ui/tests` (unit) and `ui/e2e` (Playwright). App: `desktop/tests`, the Rust tests
  in `desktop/src-tauri`, and the native test in `desktop/native`.
- A change that touches files, permissions, processes or paths needs the platform runs (Windows,
  and macOS while macOS CI is on): label its PR `full-ci` ([ci.md](ci.md)).

### Test fakes

| Package | What it stands in for |
| --- | --- |
| `extensions/antigravity/agtest` | Google sign-in, Cloud Code's project, model, quota and generate endpoints |
| `extensions/claude/claudetest` | Anthropic Messages, models, profile and usage, and OAuth |
| `extensions/codex/codextest` | OpenAI PKCE, device and SIWC login, Codex Responses, and usage; runs outside a test too (`Start`), refuses one access token, and logs each request with a fingerprint of its token |
| `extensions/devin/devintest` | Devin sign-in, token and self API, and the protobuf chat endpoint |
| `extensions/gemini/geminitest` | Gemini API, Vertex AI, and Google service-account OAuth |
| `extensions/kimi/kimitest` | Kimi device-code OAuth and the Kimi Code API |
| `extensions/meta/metatest` | Meta device-code login, key minting, and Muse Responses |
| `sdk/quotereader/quotereadertest` | Ollama Cloud's balance and Z.ai's quota limit calls |
| `extensions/xai/xaitest` | xAI Responses, images, speech and transcription, embeddings, models, billing and profile, and Grok CLI sign-in |
| `examples/oauth/oauthtest` | A generic OAuth 2.0 provider (device, PKCE, refresh rotation) with chat and quota |
| `sdk/format/formattest` | Loads the corpus's client requests and recorded upstream replies for format tests, and runs the split-point and fuzz checks |
| `sdk/sdktest` | A refused connection, a server that hangs up, login error checks, a server that redirects to another origin, a login session run in the test's process, and free or held loopback ports |
| `sdk/wirecase/wirecasetest` | Re-cases the media types, encodings and auth schemes a fake upstream or test client sends; every provider fake above serves through it |
| `internal/tailscale/tailscaletest` | The `tailscale` program's `status --json`, `serve status --json`, `serve --bg` and `serve ... off` from a state file, with each failure Tailscale gives, and a log of the calls it got; a test's own binary runs as it (`New`, with `MainIfRunAsFake` in `TestMain`), and `tests/e2e/testtailscale` is it as a program |
| `sdk/testhost.go` | A host for running an extension in a test |
| `internal/service/servicetest` | `systemctl --user`, `loginctl` and `journalctl` for the background service, with hooks on start and stop |
| `tests/e2e/panelcore` | A real core with fake extensions, for the panel's Playwright tests and the app's tests. Its bundled packages carry the coding-tool add-ons, built with cargo, or packed from the programs in the folder `PLUXY_CLIENT_PROGRAMS` names (as `<goos>-<goarch>/<program>`) |
| `tests/e2e/tailnetlab` | A real tailnet in Docker: a headscale control server and Tailscale containers (`home` and `-devices N` devices, default 1), each running core with the real `pluxy/openai-compatible` extension, and a fake OpenAI-compatible upstream on the home. Run it from the repository root with `go run ./tests/e2e/tailnetlab` (`-keep` leaves it running until standard input closes); it builds the programs, shares the home with `pluxy network share tailscale`, links each device at the home's MagicDNS name, sends a request through each device on the account the home lends, restarts the home's tailscaled, removes the share by hand to see core put it back, and unshares; then it removes its containers, network and folder. It prints `tailnetlab: skipped:` and exits 0 where Docker, `/dev/net/tun` or the images are missing. On demand only, never in CI; headscale gives no HTTPS certificates, so the `https` share is tested only with the fake `tailscale` |
| `tests/e2e/linklab` | A home and `-devices N` device cores (default 2) with the real `pluxy/codex` extension against `codextest`, linked and signed in, on one machine; run it from the repository root with `go run ./tests/e2e/linklab` (`-prepare <folder>` builds the programs once, `-bin <folder>` uses them, `-without-codex 1,2` leaves the extension off those devices). It prints one JSON line (the fake's URL, a control URL, and each core's base URL, keys, config path and PID) and stops everything when its stdin closes. The control URL takes `POST /refuse` (refuse the current access token), `POST /ttl?seconds=N`, `GET /log`, `POST /home/stop` and `POST /home/start` |
| `tests/e2e/testext` | An extension with no upstream that reports its version and PID and has gated and silent streams |
