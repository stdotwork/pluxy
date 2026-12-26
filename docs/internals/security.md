# Security

The trust boundaries in pluxy and the reasons behind them.

## Keys and what each reaches

| Key | Kept in | Reaches |
| --- | --- | --- |
| Client key | `client_keys` | The [client API](../reference/client-api.md): model requests, model lists, files and the like |
| Management key | `management_key`, as a bcrypt hash | The [management API](../reference/management-api.md); from another computer only with `management_allow_remote` |
| Core's local key | `state/local-management-key`, written at each start | The management API, from this computer only. The CLI and the desktop app use it, so a person on core's computer needs no key |
| Quota key | `quota_keys` | `GET /v0/quota` (limits and optional daily totals, including live updates) |
| Agent key | `agent_keys` | `POST /mcp` and nothing else |

Every route answers any other key with 401. The table assumes distinct keys: a client, quota or agent
key equal to the management key also opens the management API. Core accepts it with a warning.

**No lasting management key in clear.** The config holds only a hash and the local key goes at a clean
stop, so a copied or synced config does not open the management API, unless one of its client, quota or
agent keys is also the management key. It still gives away everything else in it: client, quota and
agent keys are in clear and work for anyone who has a copy and can reach core, so
[protect the config](../reference/config.md#folders-beside-the-config). The hash does not stop a
program that runs as the user either, such as an unverified extension: it can read the local key.

**Quota keys** exist so outside tools, such as T3 Code, can read quota without holding a key that
can spend. The route is on the client API, not the management API, so a tool on another computer
needs no `management_allow_remote`. It answers from readings core already holds and never calls a
provider.

**Agent keys** let a coding agent on another computer, or in a sandbox that cannot run
`pluxy mcp`, use the agent tools over HTTP. By default they reach only tools that read accounts and
requests. A key made with `--allow-pause` can also disable accounts across all tools. It cannot
enable accounts or change other settings. `set_client_model` and `clients` are left out because
they change or scan core's computer. `request_detail` leaves out request and reply bodies, the
client's address and its headers. `refresh_quota` reuses a reading less than a minute old, so an
agent cannot make core call a provider on every call. `/mcp` keeps no session and opens no stream.
OAuth, which MCP describes for HTTP servers, is left out: it would need an authorization server in
core for a key a person can give by hand. A home does not share its agent keys with its devices.

Quota keys and agent keys are lists of their own, not flags on client keys, so no client-key code
path (routing, usage, lockout, redaction) can reach one by mistake. The config refuses a key that is in
two of the three lists (`checkKeyLists` in `internal/server/config.go`). One equal to the management key,
in clear or hashed, gets only a warning.

## Secrets stay with their address

A kept secret (an API key, headers, an OAuth token, an outbound proxy's password) never follows an
account to a new address. When an item's `base_url` or `proxy_url` changes scheme, host or port, its
secrets are not carried over: a config write that keeps a redacted placeholder there is refused, and
an account edit must send the secrets again (`internal/server/managemove.go`,
`internal/configdoc/redact.go`). Otherwise anyone with the management key could point an account at
their own server and receive its credentials.

The same holds for the global `proxy_url`. Moving it is refused while an account that inherits it
keeps a secret and uses a plain `http://` upstream, since the new proxy would see the secret in
clear text. An `https://` account passes through a proxy only as a tunnel, so it does not block the
move.

Extensions keep the same rule for API keys checked against a custom address: `sdk.BindKeyAddress`
records the address a key was checked at, and the Claude and Codex extensions send that key nowhere
else, whatever the account's settings say later.

## The CLI reads no config from the current folder

Without `--config`, every `pluxy` command uses the config in pluxy's home. A `config.json` in the
current folder is read only when `--config` names it, because a repository someone else controls
can carry one that points pluxy at their address. A cloned repository is the person's own folder
too, so "only read files you own" does not help. When the CLI skips such a file, it says so and how
to use it.

## Extensions

Core starts each extension with a cleared environment and hands it only its own accounts'
credentials. This is not a sandbox: an extension runs as the user and can read the user's files.
That is why package trust matters:

- A registry index may be signed; core gives each package a trust tier from the signature, the keys it
  trusts and the package's entry, installs an unverified package only when a person agreed, and
  disables packages an index revokes.
- Core hashes a package's files at install and refuses to start one whose files changed.
- The desktop app gives its add-ons the same three tiers (`desktop/src-tauri/src/device_admission.rs`):
  verified, "Comes with pluxy" when the add-on list whose SHA-256 the build stamps into the app lists
  it, and unverified. A verified or unverified add-on needs a native confirmation bound to its
  archive's digest. Every start checks the add-on's files against the digests taken at install.

Upstream HTTP clients from `sdk.NewClient` follow redirects only to the same origin, so a credential
never reaches another host. `sdk.Upstream` alone sets no redirect policy.
`sdktest.CrossOriginRedirects` tests a client against the ways a redirect can leave the origin.

## Redaction

Four layers keep secrets out of what core writes and serves:

- **Known secrets.** The redactor in `sdk/protocol/redact.go`, which core and the SDK share, removes
  the call's credential, its secret settings and the secrets a handler registered with `sdk.Redact`
  from every frame an extension writes and from request logs, in JSON, URL and base64 forms and with
  nested escapes. In a body that arrives in pieces it holds back the end of a piece that could be the
  start of a secret, so a secret cut between two pieces is found.
- **Pieces of known secrets, in error text only** (`sdk/protocol/pieces.go`). Upstreams echo the first
  characters of a key they refuse. The rule also hits ordinary words that share 4 characters with a
  secret, so it never runs on a reply that succeeded.
- **Core's own keys, in error text only** (`internal/core/errorsecrets.go`). The keys and credentials
  in the config are removed from every provider's errors, also when the upstream cut them short with
  `…`. Those under 16 characters are left, since they could match ordinary words.
- **Shapes of secrets** (`internal/scrub`): tokens and keys by shape, and labelled values. It runs on
  provider error text where it enters core (`host.normalizeEvent`) and wherever core keeps or serves
  it, since that text can hold a secret core never knew.

A new path that can carry upstream text needs a redaction test against the shapes in
`internal/secretshapes/shapes.go` and its `NeverLeaks` property
(`internal/secretshapes/neverleaks.go`). A new place that keeps or serves provider text uses
`scrub.Text`.

## The desktop app and the management key

The app's webview never holds the management key. The Rust side adds it to each call and sends only to
`<core>/v0/management/...`. For a core the app runs itself, or one on this computer whose config it
finds, it uses core's local key and keeps no management key at all. It sends that key only to the
address the config names. A key the person asks the app to keep for another core, or for the home of a
linked device, goes to the system keyring; where there is none the app can use, it stays in the app's
`connection.json`, readable by the user only, and the app says so.

The app connects to a remote core over `https://`, over a network the person marked trusted, or over
plain `http://` through Tailscale. Plain `http://` counts as Tailscale only to a peer listed in
`tailscale status --json` from a computer with a Tailscale network interface of its own
(`desktop/src-tauri/src/tailnet.rs`). Any other address in Tailscale's ranges is treated as a plain
network's.

### Which pluxy gets the key

An address can pass to another pluxy: the server was set up again, or the address moved. So every new
connection the app opens to a core first asks it `GET /.well-known/pluxy`, on that same connection and
without a key (`desktop/src-tauri/src/core_identity.rs`). When the core ID is not the one that accepted
the key, the app closes the connection, sends nothing and says that a different pluxy answers there.
Calls, uploads, event streams, key rotation and the home's pages all go through this check. The app
keeps the core ID in `connection.json`. For a key kept by an older app, it notes the ID of the core
that accepts it next.

- The core ID is public. The check catches a different pluxy, not one built to pass for yours. Against
  that, use `https://` or Tailscale.
- A proxy that closes the connection after each reply leaves nothing to check on, so the app asks and
  then opens a second connection at once.
- A pluxy too old to name its core ID is used without the check.

A page names the connection it was made for on every call, upload and event stream. The connection's ID
(`connection` in the app's connection view) changes when the app signs in to another core, also at the
same address. The Rust side answers 409 `core_changed` to a call made for any other connection.

### Opening the panel signed in

The app and `pluxy panel` open the panel of the core on this computer without asking for a key. They get
a code from `POST /panel/codes` and open `/panel/#sign-in=<code>`, and the panel trades the code for
a session limited to this computer, which it keeps for that tab only. The code is after `#`, so the browser never sends it in a request, and
it works once, within a minute.

- Core gives a code only to a call that uses its local key. The local key outlives a rotation of the
  management key, so a management key must not be able to turn into it.
- `POST /panel/sign-in` takes no key, so core checks the caller instead: it comes from a loopback
  address, names a loopback `Host`, has core's own address as `Origin`, and its connection belongs to
  the user core runs as (`panelSignInRefusal` in `internal/server/manage.go`).

### Browser sessions

The panel trades a management key for an independent bearer token with
`POST /panel/sessions`. On first load it removes the management key older panels
saved in browser storage. A new session goes into session storage, or local
storage when remembered. Treat its token as a secret until expiry or sign-out.
Core keeps up to 64 sessions, ending the oldest when full, in memory and in
`state/panel-sessions.json`, readable only by its user, so they outlive a restart.
The file has each token’s SHA-256 digest, expiry and device details, and a bcrypt
hash that ties them to the management key: sessions of another key, and expired
ones, are dropped on load, and a file that cannot be read means signing in again.
Signing out cancels the session’s active requests and is saved before it is
confirmed. A session cannot issue another session
or a local sign-in code. Failed sign-ins keep the time, device type, reason and
client address in memory, never the attempted key.

## Who counts as this computer

Some calls, and core's local key, work only from core's own computer. A call counts as local when it
arrives from a loopback address or the address it arrived at, and carries no forwarding header
(`FromThisMachine` in `internal/server`). A proxy on the same computer that adds one therefore keeps
its callers from counting as local, and a raw TCP forward does not. Whether a host is this computer
is decided in one place, `internal/thismachine`; a lint flags hand-written checks.

### Connections tailscaled passes on

With Tailscale in userspace networking, or behind `tailscale serve --tcp`, `tailscaled` hands a
tailnet device's connection to core from `127.0.0.1` with the bytes the device sent, and no header.
Such a call must not count as local.

- **Core looks up who holds the connection (Linux).** A loopback connection held by `tailscaled`
  counts as passed on by a proxy. When core cannot see `tailscaled`'s connections (it runs as another
  user), connections from that user count as passed on; if that is core's own user, the `pluxy` command
  and the desktop app are refused where only this computer may call, so run `tailscaled` as another
  user.
- **Core asks tailscaled who it is (Linux).** `tailscaled`'s LocalAPI `whois` names the device behind
  a userspace connection, and core counts a named call at the device's tailnet address
  (`internal/server/tailnetpeer_linux.go`). Core trusts the answer only from a `tailscaled` that runs
  as root or as core's own user: any program can take the socket's name, and one run by another user
  could name a new address per connection and guess without limit. A `whois` that finds no device
  holds `tailscaled`'s main lock for about 180 ms, so core asks one question at a time, waits at
  most a second, and asks nothing for 5 seconds after a failure.
- **A connection tailscaled holds is never a trusted proxy's.** It arrives from `127.0.0.1` with the
  device's own `X-Forwarded-For`, which could claim any address. Core cannot tell it from Tailscale
  Serve's HTTP proxy, which writes a true header, since `tailscaled` holds both. So core never
  trusts the header on such a connection, whatever `trusted_proxies` lists. The cost: behind Serve,
  core shows `127.0.0.1` rather than the device.
- **A home shows where a device connects from, not what its header says.** Otherwise a device could
  make its link request show any address, including the person's own laptop, next to the match phrase
  they check. Devices that come through the home's Tailscale share are listed at `127.0.0.1`, and
  since at most 4 link requests wait from one address, one device that reaches the share can hold all
  4 while linking is open.

Core cannot see a `tailscaled` in another process namespace, behind `/proc`'s `hidepid`, or on macOS
and Windows. A Tailscale sidecar container that shares core's network namespace is such a case:
tailnet calls then count as local, and only the management key guards the API. Keep
`management_allow_remote` off there, and limit access with Tailscale's rules.

## Wrong keys

Core counts different wrong keys per caller address (`internal/server/lockout.go`). A blocked caller is
refused before its key is checked. A call with no key is never counted. A wrong key the count still holds
gets its 401 without counting again: a program that repeats one old key guesses nothing, and blocking its
address would stop everything else there. Core knows such a key by its digest, so it also skips the slow
bcrypt check.

| Caller | Blocked after | For | Cleared by |
| --- | --- | --- | --- |
| Another computer (IPv6 by /64) | 5 different wrong keys in a row | 30 minutes | A right key; forgotten after 2 hours without a failure |
| This computer, with a wrong management key | 5 different ones in a row | 10 seconds | A right management key |
| Everyone through a root proxy on this computer, and Tailscale calls with no device named, together | 50 different ones not yet forgotten | 30 minutes | Time only |

- Management keys, client keys, quota keys, agent keys and the panel's sign-in codes are each counted
  apart, so a client blocked for a wrong client key can still manage core. Wrong
  [link secrets](home-link.md#wrong-secrets) share the management keys' count.
- Behind a proxy on this computer that runs as root, such as Tailscale Serve, each caller is counted by
  the address the proxy names, and all of them are also counted together. A right key does not clear
  the shared count, since that would give a guesser 49 more tries after every legitimate call. Instead
  the count forgets one wrong key every 36 seconds, the rate the 30-minute block allows anyway. The
  cost: one device that sends new wrong keys faster than that can keep every device behind the proxy
  blocked.
- Behind a proxy on another computer that is not in `trusted_proxies`, every client shares the
  proxy's address, so one client's wrong keys block all of them.
