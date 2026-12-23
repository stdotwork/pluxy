# Decisions

Choices made while building pluxy that change what a person sees or what pluxy is allowed to do.
Each entry says what pluxy does and why. The original pull request numbers link to the commits
that merged them. [product.md](product.md) describes where pluxy is going. This page records the
decisions that the code reflects today. The linked docs describe the exact behaviour.

## Port

pluxy's default port is 7589, so a new config listens on `127.0.0.1:7589`, or on the next free port
when that one is taken. 8317 is CLIProxyAPI's port; 7589 is not in `/etc/services` and is not a
common development port. An existing config keeps its `listen` address. Pull request [#1532](https://github.com/stdotwork/pluxy/commit/958406c7222545f60365caea0040906a07012e37).

A port change takes effect at once. When core opened its own listener and the new port is free, core
opens the new address, closes the old one and lets running requests finish. When it cannot (a program
handed core its socket, or the port is in use), the address waits for `pluxy restart`. Coding tools
still set up for the old address are listed, and one command (`pluxy tool connect --all`) or the
panel's "Update tools" button updates them. pluxy does not rewrite those tools by itself, because it
edits another program's files only when asked. Pull request [#1547](https://github.com/stdotwork/pluxy/commit/de8737f7d4b0fa8b66c9f10c1f0310143c19e46a).
See [config.md](../config.md#a-first-config) and [management-api.md](../management-api.md).

## Quota keys

A quota key is a third kind of key, next to client keys and the management key. It works on
`GET /v0/quota` and nowhere else: every other client route and the management API answer it with 401.
Outside tools such as T3 Code read pluxy's quota with one, so they never hold a key that can spend.
The route is on the client API, not the management API, so a tool on another computer can read quota
without `management_allow_remote`. It is built from readings core already holds and never calls a
provider. Quota keys are their own list in the config, not a flag on client keys, so no client-key code
path (routing, usage, lockout, redaction) can reach one by mistake. Pull request [#1523](https://github.com/stdotwork/pluxy/commit/e1fee4e5d574bf54c69610f4a5d3d1ce0d6b87ed).
See [management-api.md](../management-api.md#quota-for-outside-tools).

## Agent keys

An agent key is a fourth kind of key. It works on `POST /mcp`, where core serves its agent tools
over MCP's Streamable HTTP transport, and nowhere else: the other client routes and the management
API answer it with 401, and `/mcp` takes no other key. A coding agent on another computer, or in a
sandbox that cannot run `pluxy mcp`, adds pluxy as an HTTP MCP server with a key that can do what an
agent needs and no more: the tools about accounts and requests that only read. `set_client_model`
is left out because it changes coding tools on core's computer, and `clients` because it scans that
computer, which an agent elsewhere does not need. `request_detail` leaves out the request and reply
bodies, the client's address and its headers, so the prompts, the replies and who asked stay with a
caller on core's computer, and `refresh_quota` reuses a reading less than a minute old, so an agent
cannot make core ask a provider on every call. The route is on the client API, as `GET /v0/quota` is, so a
remote agent needs no `management_allow_remote`; core answers each tool through its own management
routes in the same process, so `pluxy mcp` and `/mcp` answer alike. Agent keys are their own list in
the config, as quota keys are, so no other key's code path reaches one by mistake, and they belong
to one pluxy: a home does not share them with its devices. `/mcp` keeps no session and opens no
stream, since no tool streams. OAuth, which the MCP specification describes for HTTP servers, is left
out: it would need an authorization server in core for a key the person can give by hand. Pull
request [#1850](https://github.com/stdotwork/pluxy/commit/431e47fc86e8835aa7fee47c78d9d93be8f71677). See [management-api.md](../management-api.md#agent-tools-over-http).

## Paid usage and failover

**Paid usage is held back.** `spend_paid_usage` is off by default, and pluxy never turns on paid
credits or overflow billing by itself ([product.md](product.md#core-or-extension)). Once an account's
plan limits for a model are used up, pluxy leaves the account out of routing until they reset, unless
that account allows paid usage. The paid overflow it holds back is Codex credits and spend limit,
xAI's pay-as-you-go and prepaid balance, and Claude's Extra Usage. The providers bill these
automatically once the plan runs out, so a provider that keeps serving is a provider that keeps
charging. The account shows as exhausted, with the fix "allow paid usage". When every account for a
model is held, the client gets a usage-limit reply with the reset time. The first request that shows
the plan is used up may already have been billed, and xAI may bill for about a minute until its
balance is read again. Pull request [#1544](https://github.com/stdotwork/pluxy/commit/c16c76a9bbccc69e63293c8870ab86ae1c0398f0).

**What counts as a reason to try another account.** A request moves to another account of the same
provider, or to the next step of a fallback chain, only when the upstream cannot have run it:

- A 503 or 529 (an overloaded upstream) is safe to retry on every provider.
- A timeout before the first byte is safe to retry, up to two per upstream, and then the request moves
  to the next step of a fallback chain. A Codex WebSocket turn counts as silent when its first message
  does not arrive within `header_ms`.
- An HTTP 200 stream whose first event is an error (Anthropic, OpenRouter and xAI do this) is handled
  as the same status would be. pluxy holds a stream's start and keep-alive events, for at most 5
  seconds, 48 events or 1 MiB, until content arrives, so the error comes first and nothing is
  duplicated for the client.
- Any other 5xx is not retried, because the upstream may have run the request and billed for it. The
  request ends there; only a model pool tries the account's next member.

Pull requests [#1520](https://github.com/stdotwork/pluxy/commit/2a09bca726ff6b15419839ddd33aa86d2e85dfc0) and [#1545](https://github.com/stdotwork/pluxy/commit/85a849b86e0b39f919e4308b044a284d5dd99adc). See [config.md](../config.md) (`timeouts`, `max_provider_attempts`,
`spend_paid_usage`).

## Coding tools

**A tool's default model comes from its own provider.** Every coding tool sees the whole pool, so
"the first matching name" can pick another provider's model. Instead, a tool takes its best match from
the models its own provider serves: Claude Code and Claude Desktop from `pluxy/claude`, Codex from
`pluxy/codex`, Grok Build from `pluxy/xai`, Gemini CLI from `pluxy/gemini`. Only when that provider
serves no chat model does the pool rule apply, and the tools with no provider of their own (OpenCode,
Pi and the rest) always use it. The provider comes first even where another provider's model would
rank higher. Pull request [#1549](https://github.com/stdotwork/pluxy/commit/0ca452554eb5fb351ec2709e59f20e647d11c396).

**A tool with no provider of its own starts on the main provider's best model.** The pool rule used to
take the first chat model by name, which could be any provider's smallest or oldest model. It now keeps
to the provider whose chat models the most accounts serve, and takes that provider's most capable model
by its name: a top-tier word (such as `opus` or `pro`) first, a small-tier word (such as `mini` or
`flash`) last, then the newest version. A person who pays for one provider most is most likely to want
to start there. See [management-api.md](../management-api.md).

**Connect refuses a model pluxy does not serve.** `pluxy tool connect --model` and the paste text
answer 422 before writing anything, for every tool, because a tool started on an unserved model fails
on every request. The exception is the aliases a tool resolves itself: Claude Code's `best`, `opus`,
`sonnet`, `haiku`, `fable` and `opusplan`, with or without `[1m]`. Pull request [#1601](https://github.com/stdotwork/pluxy/commit/5200bcd9915893cd6fe204096362bbc7df83d690).
See [management-api.md](../management-api.md).

## Settings

A setting has one name, its `config.json` key, in the same unit on every surface: the management API,
`pluxy settings` and the panel. The old CLIProxyAPI-style names are refused with an error that names
the new one, or the closest name. One schema in core (`GET /settings/schema`) describes every
setting, and all three surfaces read it, so a setting cannot be added to one and missed by another.
Pull request [#1540](https://github.com/stdotwork/pluxy/commit/9b8130ed349994e6315d6a260e835b82ff3e30cf). See [config.md](../config.md).

## Quota wording

The same quota and usage read the same in the CLI, the panel, the tray and the API docs:

- Quota is always the share left, written "N% left". Fields such as `used_percent` keep their meaning
  in the API.
- An API key kept aside beside subscriptions is counted as "kept aside", never as serving, and the
  pooled figures count only the accounts in a provider's serving pool.
- One set of status words, and one 7-day window (the 168 hours before now).
- Amounts are written the same way: money with two decimals, "left" for what remains.
- A paid budget is not the plan's quota. The single figure per account (the CLI's QUOTA column and
  the tray's glance) skips paid limits, so an account at 63% of its plan with Extra Usage on reads
  "63% left", not the budget's share. `pluxy account quota` and the quota API still list every limit.

Pull requests [#1541](https://github.com/stdotwork/pluxy/commit/fa91a103b539893fab71131f8bfe585daa7fc16e), [#1572](https://github.com/stdotwork/pluxy/commit/843a18be72bde14975a43549734661630178569d) and [#1598](https://github.com/stdotwork/pluxy/commit/5b1f103f294f1eab38e85aa2f2cb4b360bd2bd34). See [cli.md](../cli.md).

## Secrets stay with their address

A kept secret (an API key, headers, an OAuth token, an outbound proxy's password) never follows an
account's address. When an item's `base_url` or `proxy_url` changes scheme, host or port, its secrets
are not carried over: a config write that keeps a placeholder there is refused, and an account edit
must send the secrets again. Otherwise a holder of the management key could point an account at their
own server and receive its credentials. The same holds for the global `proxy_url`: moving it to
another proxy is refused while an account that inherits it keeps a secret and uses a plain `http://`
upstream, since the new proxy would see the secret in clear text. An `https://` account only passes
through a proxy as a tunnel, so it does not block the move. Pull request [#1533](https://github.com/stdotwork/pluxy/commit/7b581c219d185e9b730e2de575c68c23b3ef0143).
See [management-api.md](../management-api.md).

## The CLI reads no `config.json` from the current folder

Without `--config`, every `pluxy` command uses the config in pluxy's home. A `config.json` in the
current folder is read only when `--config` names it, because a repository someone else controls can
carry one that points pluxy at their address. When the CLI skips a folder file that looks like
pluxy's, it says so and says how to use it. Keeping the lookup for files you own was rejected: a
cloned repository is yours too. Pull request [#1553](https://github.com/stdotwork/pluxy/commit/46b17fb1c3bb84809d18592101d032f6c9701e52). See [cli.md](../cli.md).

## Updates

**Release tags.** A tag such as `v0.1.0` or `v0.1.0-rc.1` names both a pluxy release and a
version of the Go module at the repository root. Extension authors can pin the SDK to that
version. The installer, archive names and container tags use the version without the leading
`v`. A future v2 of the Go module would need a [major version suffix](https://go.dev/ref/mod#major-version-suffixes)
on its module path and on imports, such as `github.com/stdotwork/pluxy/v2/sdk`.

**Self-update.** `pluxy update` installs a newer release only when its signature checks against the
release key and its archive against the signed checksums; anything else is refused and nothing is
installed. The old files are kept, and `pluxy update --rollback` puts them back. Core restarts in
place on the socket it already holds, so no connection is refused. pluxy refuses to update itself,
and says why, when it is a source build, installed by a package manager (Homebrew, Nix, Snap,
Flatpak, Scoop, Chocolatey, WinGet or a system folder), the desktop app's core (the app updates it),
a core on a socket another program handed it, or in a container. Until the release workflow ships a
release key, every update is refused. Pull request [#1555](https://github.com/stdotwork/pluxy/commit/9da7f0518b197cf6054fcb9730b158ef6975593d).

**The daily check is on by default and installs nothing.** `update.check` asks GitHub once a day
which release is latest and shows it in the panel and `GET /update`. It is on because someone who
never learns that a fix is out is worse off ([product.md](product.md#core-or-extension)). Installing
stays a click or a command. It runs only where pluxy can update itself.
See [cli.md](../cli.md#pluxy-update) and [config.md](../config.md#update).

**Updates migrate old state.** When core starts, state an earlier pluxy wrote is carried forward and
logged as `migrate:`, instead of being set aside or ignored. For example, an earlier connect record
of Claude Code or Codex is handed to the tool's add-on, so disconnect still restores the tool's
file. A file written by a newer pluxy is left alone. The desktop app keeps one previous build for
rollback. Pull request [#1563](https://github.com/stdotwork/pluxy/commit/06fa420462224bfe2df9fe600da5fe1bce3927a0).

## Agent tools

Coding agents reach pluxy through `pluxy mcp`, a small MCP server inside the `pluxy` program, as
well as through the CLI. It runs only while a coding tool that was set up to use it is open, and
core does not change: each of its tools calls the management route the matching `pluxy` command
calls and shapes the reply, so the CLI and the agent tools stay one surface and a fix to one reaches
the other. The server is its own package, which core also serves over HTTP
([Agent keys](#agent-keys)). It is not an extension, because
an extension cannot read from standard input or answer on core's address, and it is not a route in
core, because a local server needs neither a port nor a new key: on core's computer it uses core's
local key, as the CLI does, so a coding tool's config never holds a secret, and an agent gains
nothing it could not already do by running `pluxy`.

The tools answer what an agent needs while it works: quota left and when it resets, the models it
can ask for, which accounts would serve a model and why the others are left out, which requests
failed and why, and which coding tools are connected. Agents may read, read an account's quota
again, change the model a coding tool starts with, and pin their own session to an account (see
[Session pins](#session-pins)); turning accounts off, settings, keys and extensions stay with the
person. The set is small on purpose, since each tool's description costs
the agent context, and a request's log leaves out the prompts unless asked. The server speaks the
current protocol revision and the earlier ones that start with `initialize`, because coding tools
move to new revisions at different times. Agents on other computers reach the tools that only read
over HTTP, with a key of their own ([Agent keys](#agent-keys)). See [cli.md](../cli.md#pluxy-mcp).

Connecting Claude Code, Codex, OpenCode, Pi, Gemini CLI or Kilo CLI adds `pluxy mcp` as its MCP server by default, since a connected
tool's agent should not need setting up by hand; the person can leave it out or turn it off alone.
Its read-only tools are allowed in the tool's own permission settings so the agent is not asked for
each, while the tools that change something (`set_client_model`, `pin_session`, `unpin_session`) still ask, and the entry is only the command, so no secret is
written. OpenCode gets the form both OpenCode 1 and 2 read, and its own 2.x form only where the file
already uses it, so a file never gets a section the installed version would not read; Pi has no
setting to ask before a tool runs, so it runs them all. A tool stays `unsupported` until its
MCP entry and its read-only pre-approval have both been seen working in the tool itself. See
[management-api.md](../management-api.md#agent-tools).

The entry names the absolute path of the `pluxy` program, which the desktop app's core changes with
each update (and removes the old copy of), so core checks at start, and again once it knows an
address it was given port `0` for, that each tool's entry names the program and arguments it runs
with now, and moves it when it does not (logged as `migrate:`). A start that finds nothing to move
writes nothing and starts no add-on.

The desktop app's own pages for Claude Code, Codex, OpenCode and Pi connect the tool with the app's
copy of the add-on, not through core's connect, because the app keeps the tool's key in its vault and
asks the person in a native window before the tool gets it. Their agent tools still go through core,
so one record names the entry and core can move it after an update: the page asks core to add them
once its own connect succeeded, and to take them out before it disconnects. Core accepts this for a
tool it did not connect when the tool's settings point at it, installs its own copy of the add-on for
it, and keeps a record of the agent tools alone, so `connected_by_pluxy` keeps meaning that core can
undo the connection. Core publishes `client.changed` when a tool is connected, disconnected or its
agent tools change, so the panel and the app show a change made from the CLI or the other window
without waiting for focus.

T3 Code runs agents of its own and lists their MCP servers in its settings file, so the Outside
tools connect adds the same server there as well (on a first connect, with a switch of its own
after), written as carefully as T3 Code's quota source, and its disconnect takes both out.

## Session pins

Session affinity keeps a conversation on the account routing first picked and moves it once when
that account goes out; nobody chooses the account. A pin lets the person, or the agent for them,
choose it: "keep this session on my work account", or on the account with the most quota left. While
a session is pinned, each of its requests for a model the account serves goes to that account alone,
as a request naming it in `X-Pluxy-Account` would, so an agent can get what that header gives
without setting headers on its own tool's requests. A request for a model the account does not
serve (a subagent on another provider) routes as usual, so a pin never breaks a session; so does
every request while routing cannot see the account at all (it was removed, its provider is turned off,
not installed or not running, or it is lent from another home and still waits for its provider).
While the account cannot serve a model it serves, the request fails rather than moving, as a header
pin does, and the error names the pin and how to end it, because a pin that quietly moved would not
be a pin. A sub-session that names a pinned parent follows the parent's pin unless it has its own.

A pin is routing state, not config: it is kept in memory beside the affinity bindings, at most
10 000, and it ends with an unpin, when its account is removed, when core restarts, or once the
session has sent no request for `routing.session_affinity.ttl_ms`, so it never outlasts what
affinity would keep. Pins are keyed by the session key the request path already reads, across
client keys and models, and are set through the management API, `pluxy session pin` and the agent
tools `pin_session` and `unpin_session`, which ask before they run. Those tools find the calling
session from what the coding tool gives its MCP server: Codex and OpenCode send it with each tool
call, and Claude Code sets `CLAUDE_CODE_SESSION_ID` when it starts the server, which goes stale after
`/clear`, so the tool says how to pass the new one. See [cli.md](../cli.md#pluxy-session-pin-session-account).

## Installers ask first

An installer turns on nothing that runs on its own or changes the person's environment unless they
choose it. Opening pluxy at sign-in, keeping it running in the background, adding it to `PATH` and a
Desktop shortcut are off until chosen in the Windows setup program, as ticks on its choices page and
as flags for a silent run. `install.sh` starts a background service only with `--service`, or when a
person at a terminal answers yes; with no terminal the answer is no. The Start menu shortcut is the
one choice ticked by default. The first-run setup likewise detects what is on the computer and offers
the common choices, ticked when something was found, and the person confirms. Pull request [#1564](https://github.com/stdotwork/pluxy/commit/4b226a95d59308eb52af8627b72e3cc38379cf76) and
the installer work before it ([#455](https://github.com/stdotwork/pluxy/commit/27a10d0a0b1dd301aabb09ddaaef0ee73a1f0ddd), [#1166](https://github.com/stdotwork/pluxy/commit/b78ec98692a249756632eeb2cfef4882c95af28a)). See [install.md](../install.md).

## Codex API-key accounts

An OpenAI API key under Codex is sent the request the client wrote, not shaped like a ChatGPT
subscription. [corpus.md](corpus.md) records which fields this changed and how the corpus pins them.
Pull request [#1525](https://github.com/stdotwork/pluxy/commit/f40fd20a73f6b33b87034b4b4b8c77d8843d4b39).

## A continuation is never answered without its earlier turns

A Responses request that names `previous_response_id` goes only to an account that can continue a
stored response: an OpenAI-compatible account on a Responses wire, an OpenAI API key under Codex,
an xAI API key, or a Kimi or Meta account, which pass it to their own Responses API. Every other
account refuses it before calling its upstream, so routing tries the next account, and when none
can, the client is told to send the whole conversation. Before, a Claude, Gemini or ChatGPT
account, among others, dropped the field and answered only the new turn, as if the conversation had
just started. xAI API keys now send the field to xAI, which keeps responses. A Grok sign-in
refuses, because nobody has checked whether Grok's CLI proxy keeps them. See
[protocol.md](../protocol.md).

## Callers core cannot tell apart share one count that a right key does not clear

Core counts wrong keys per caller address. Behind a root proxy on the same machine, such as Tailscale
Serve, each caller is counted by the address the proxy names, and all of them are also counted
together, 50 to a block. With Tailscale in userspace networking, every tailnet device reaches core
from `127.0.0.1`; the wrong keys of those core cannot name (below) go on that shared count. A right key does not clear a shared count, since that would give a guesser 49 more tries
after every legitimate call. Instead the count forgets one wrong key every 36 seconds, the rate the
30-minute block allows anyway. A wrong key the count still holds is not counted again, so a device
retrying a stale key blocks nobody. One device sending new wrong keys faster than that can keep every
device Tailscale passes on blocked; that is the price of not letting peers guess without limit.
Pull request [#1835](https://github.com/stdotwork/pluxy/commit/4dc23d5df6ded0b1188708883328e680f65c44f2). See [management-api.md](../management-api.md#where-a-call-comes-from).

## Core asks tailscaled which device a call it passed on came from

In userspace networking, `tailscaled` records which tailnet address each connection it passes on to
`127.0.0.1` came from, and its LocalAPI's `whois` names the device to any local user. So core asks
it, over its socket, at most once per connection that it gets an answer for, and counts a named call at the device's tailnet address,
as it counts any other machine. Core trusts the answer only from a `tailscaled` run as root or as
core's own user: any program can take that name, and one of another user could name any address,
a new one per connection, and so guess without limit. Running `tailscale whois` per connection was rejected: a program per
connection. Each `whois` that finds no device holds `tailscaled`'s main lock for about 180 ms, so
core asks one question at a time, waits at most a second, and asks nothing for 5 seconds after one
fails. A call core cannot name stays on the shared count, so a device that makes lookups fail gets
only what that count already allowed, besides its own five. Pull request [#1844](https://github.com/stdotwork/pluxy/commit/b5221797bdf9311c420c57b1b89b8e54a2470d02). See
[management-api.md](../management-api.md#where-a-call-comes-from).

## A connection tailscaled passes on is no trusted proxy's

`trusted_proxies` trusts a proxy by its address, and a proxy on the same machine is at `127.0.0.1`.
With Tailscale in userspace networking, or behind `tailscale serve --tcp`, `tailscaled` passes a
tailnet device's connection on to `127.0.0.1` with the bytes the device sent, so with `127.0.0.1`
listed, the device's own `X-Forwarded-For` named the client: it could claim this machine and pass the
remote-management switch, or claim a new address per call and guess keys without a block. Core
cannot tell such a connection from one of Tailscale Serve's HTTP proxy, which writes a true
`X-Forwarded-For`: `tailscaled` holds both. So a connection core sees `tailscaled` hold is never a
trusted proxy's, and its call is handled as any call Tailscale passes on with a forwarding header.
The cost: behind Serve, core shows `127.0.0.1` rather than the device, though a root `tailscaled`
still has its callers counted one by one by the root proxy rule. Trusting the header only when
`tailscaled`'s `whois` names no device was rejected: a device that makes the lookup fail would be
trusted again. Pull request [#1856](https://github.com/stdotwork/pluxy/commit/cd30c9e7c6ab31b5398267e91567569898da5297). See [management-api.md](../management-api.md#where-a-call-comes-from).

## A home shows where a device connects from, not where its forwarding header says

Behind a root proxy on the same machine, core counts each caller's wrong keys by the last address in
`X-Forwarded-For` (pull request [#1835](https://github.com/stdotwork/pluxy/commit/4dc23d5df6ded0b1188708883328e680f65c44f2)), and a home also showed that address for a device and its
link request. Through a raw forward run as root (`tailscale serve --tcp`) or a `tailscaled` in
userspace networking, the device writes that header itself, so its link request could show any
address, the person's own laptop's included, beside the match phrase they check. Core cannot tell
those connections from Tailscale Serve's, so a home now shows the client address core uses
everywhere else: the connection's (`127.0.0.1` behind a proxy on the home), the device `tailscaled`
names, or what a proxy in `trusted_proxies` names. The cost: devices that come through the home's
Tailscale share are listed at `127.0.0.1`, not at their tailnet address, and at most 4 of their link
requests wait at once, so one device that reaches the share can hold all 4 while linking is open, and
the home cannot show which device it is. Keeping the tailnet address soundly needs a share target only
Tailscale Serve's HTTP proxy reaches (a socket or a secret path of core's own), which changes how the
share is set up; it is left for later. Showing the header's address marked as unchecked was rejected: the device
still picks it. The per-caller wrong-key counts behind a root proxy stay: a device that names a new
address on each call gets no more than the 50 tries the proxy's shared count allows, and without
them one device's 50 wrong keys would block every device behind the proxy. Pull request [#1860](https://github.com/stdotwork/pluxy/commit/ff28169ab1fae518ff96c36728b37bb20343703b). See
[link.md](../link.md#addresses-the-home-gives).
