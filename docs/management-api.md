# Management API

The management API is the HTTP API that controls a running core. The web panel, the desktop app and
the `pluxy` command ([`docs/cli.md`](cli.md)) are clients of it and can do nothing it cannot. This
page is the reference for every call. The client API that coding tools use (`/v1/...`) is separate
and is not described here.

The Go types of every request and reply, and a Go client, are in
[`management/`](../management/README.md); core's handlers write the same types.

## Reaching the API

| | |
| --- | --- |
| Address | The `listen` address of the config (`server.host` and `server.port` in a `config.yaml`), with the path prefix `/v0/management`, for example `http://127.0.0.1:7589/v0/management/status`. With `tls.enable` on, use `https`. |
| Key | `Authorization: Bearer <key>` (the scheme in any letter case), where the key is the management key, or core's local key in a call from this machine (see [Where the key is kept](#where-the-key-is-kept)). The config's `management_key` (`management.secret-key` in a `config.yaml`) holds only a bcrypt hash of the key, which is not the key to send. `pluxy init` on a terminal shows a new key once, and `pluxy key rotate-management --show-key` makes one and shows it once. |
| Other machines | A call from another machine is refused with 403 `remote_disabled` before its key is read, unless the config sets `management_allow_remote` to `true`. The check covers the management API only: the client API (which needs a client key) and the panel's page (`/panel/`) are served to other machines whatever this setting says. The panel's own calls to the management API are management calls, so the check applies to them. |

```bash
curl -H "Authorization: Bearer $MANAGEMENT_KEY" http://127.0.0.1:7589/v0/management/status
```

A core always has a management key. A core started with no config file writes one, and so does
`pluxy init` without starting core: the config listens on `127.0.0.1` and has one client key and one
management key. A first start writes nothing, and says so, when pluxy's home has no config and the
desktop app keeps a pluxy of its own. A config with no management key is refused at start, with a
message that says how to add one.

### Where a call comes from

A call counts as from this machine when both hold:

- It arrives from a loopback address (`127.0.0.1`, `::1`), or from the very address it arrived at (a
  program on this machine calling core at a network address core listens on; a source that this
  machine's own network translation rewrites to that address, such as a Docker bridge on the host,
  counts too).
- It carries no header that a proxy adds when it passes a call on, unless core took the client from
  one of them. Those are `Forwarded`, `Via`, `CDN-Loop`, every header whose name starts with
  `X-Forwarded-` or `X-Original-`, and the client address headers `X-Real-IP`, `X-Client-IP`,
  `X-Cluster-Client-IP`, `True-Client-IP`, `CF-Connecting-IP`, `CF-Connecting-IPv6`,
  `Fastly-Client-IP`, `X-Azure-ClientIP`, `X-Azure-SocketIP`, `X-Envoy-External-Address` and
  `Tailscale-Funnel-Request`, in any letter case. A header with an empty value does not count.

The client address is the connection's. When the connection is from a proxy listed in
`trusted_proxies`, it is the client that proxy names in `X-Forwarded-For` or `X-Real-IP`, and that
client counts as this machine only when it is a loopback address. A connection that core sees
Tailscale pass on (below) is the exception, whatever `trusted_proxies` lists: `tailscaled` passes on
the headers a tailnet device sends, so they could name any address, `127.0.0.1` included, and core
takes no client from them. Such a call is handled as any other call Tailscale passes on with a
forwarding header (below). For a call through Tailscale Serve, core then shows `127.0.0.1`, not the
tailnet device, and where `tailscaled` runs as root it still counts wrong keys by the address Serve
names (the root proxy rule below). A call with any of those headers,
where core did not take the client from that header, does not count as from this machine, whatever
the header says. So a proxy on this machine that forwards calls from elsewhere does not open the API
to them, as long as it adds one of those headers. Apache, Caddy, Traefik, ngrok, Tailscale Serve and
Cloudflare do by default; nginx, HAProxy and a raw TCP forward (such as `tailscale serve --tcp` or
`--tls-terminated-tcp`, or an SSH tunnel) add none, and every call they pass on counts as from this
machine, except where core sees that Tailscale passed it on (below). That includes an SSH tunnel
(`ssh -L`) to a machine that runs Tailscale SSH: Tailscale SSH opens the tunnel's connection to core
from inside `tailscaled`, so on Linux a call through it counts as passed on, not from this machine,
wherever core sees that `tailscaled` hold it. Have such a proxy send `X-Forwarded-For` (in nginx,
`proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`).

Tailscale passes some calls from the tailnet on to `127.0.0.1` without a header. In userspace
networking (`tailscaled --tun=userspace-networking`, which Tailscale's container image uses by
default, Synology falls back to when it cannot make a TUN device, and ChromeOS's Linux container uses
by default), it passes every connection to this machine's Tailscale addresses on to `127.0.0.1` at
the same port, so a core that listens only on `127.0.0.1` is reachable from the tailnet there. In any
mode, `tailscale serve --tcp` and `--tls-terminated-tcp` pass their connections on the same way. On
Linux, core looks up who holds the other end of a loopback call's connection (in `/proc`). When that
is a program named `tailscaled`, whatever its flags, the call counts as passed on by a proxy on this
machine that core cannot tell callers apart behind (below): not from this machine, at `127.0.0.1`.
While a `tailscaled` runs whose open connections core can see, or one it cannot see that may use
userspace networking (below), two more kinds of loopback call count as passed on too: one whose
connection core cannot find at all (its program has closed it already), and any call while core
fails to list a `tailscaled`'s open files for a reason other than permission. Where core cannot see
a `tailscaled`'s open connections (it runs as root and core as another user, or as core's user with
a capability core lacks, such as `CAP_NET_ADMIN` given by its systemd unit), core goes by the user
instead, and only for a `tailscaled` that may use userspace networking (its `--tun` lists
`userspace-networking`, or it has no `--tun` and runs on Synology or in ChromeOS's Linux container): a connection opened by that user
counts as passed on, so while it runs, root's own calls to core do not count as from this machine,
and a proxy listed in `trusted_proxies` that runs as that user no longer names its clients (above).
When that `tailscaled` runs as core's own user, core's user's calls are the ones that stop counting as
from this machine: the `pluxy` command, and the desktop app, are then refused where only this machine
may call (403 `remote_disabled` with remote management off). Run such a `tailscaled` as another user,
or without the capability.
So behind a root `tailscaled` with a TUN device, when core runs as another user, a call through
`tailscale serve --tcp` counts as from this machine.

When a `tailscaled` that runs userspace networking passed a call on, and the call carries no
forwarding header, core asks that `tailscaled` which tailnet device the connection came from: the
`whois` of its LocalAPI, on the socket its `--socket` names, else on the default socket of its
system, as Tailscale picks it: the Tailscale package's on Synology, `/tmp/tailscale/tailscaled.sock`
on QNAP, `/perm/tailscaled/tailscaled.sock` on Gokrazy, and `/var/run/tailscale/tailscaled.sock`
elsewhere, or `tailscaled.sock` in its working folder on a system without `/var/run`. A
`tailscaled` whose `--tun` lists a TUN device before `userspace-networking` (Synology's default)
runs userspace networking only when it could not make that device, so core asks it only while no
network device of that name exists in its network namespace (`/proc/<pid>/net/dev`; when core cannot
read that, it asks). Any local user may ask,
and core checks that this `tailscaled` is the process listening on that socket and that it runs as
root or as core's own user. Any program can be named `tailscaled`, so the answer of one run by
another user, such as a `tailscaled` another user runs without root, is not trusted: its calls stay
passed on at `127.0.0.1`, as above. When core itself runs, inside a user namespace that leaves uids unmapped, as the user that
namespace shows every unmapped user as (the overflow uid in `/proc/sys/kernel/overflowuid`, 65534 by
default), another user's `tailscaled` looks like core's own, so core then trusts only root's. In a
user namespace that leaves any uid unmapped, a listener that reads as the overflow uid is never
trusted, root included when the host sets the overflow uid to 0. Core takes its namespace to leave
no uid unmapped only when the ranges in `/proc/self/uid_map` cover every uid from 0 to 4294967294,
as they do for a core in no user namespace: then nobody reads as the overflow uid, and root's
`tailscaled` is trusted whatever the overflow uid is. When core cannot read or parse `uid_map`, it takes
the namespace to leave uids unmapped. While core cannot read the overflow uid it trusts only
root's, and only in a namespace that leaves no uid unmapped. `tailscaled` knows
only the connections it passes on in userspace networking, not those of `tailscale serve --tcp` or
Tailscale SSH. When it names a device, the call is that device's, as if the device had called core
at a network address: core shows the device's tailnet address (its IPv4 one, when it has one), counts
its wrong keys on that address's own count (below), and answers it as another machine. Core asks
one question at a time and waits at most a second. When `tailscaled` names no device, or the
connection is gone by the time it answers, the call stays passed on at `127.0.0.1`, as above, and so
does every later call on that connection; when it names a device, later calls on the connection are
that device's without asking again. After a question that fails, core asks nothing for 5 seconds:
each time it finds no device, `tailscaled` holds its main lock for about 180 ms. A call made in those
5 seconds, or whose question waited a second for its turn, could not reach the socket because
`tailscaled`'s queue of new connections was full, or got no answer within a second, stays at
`127.0.0.1` too, and core asks again on that connection's next call. Calls that arrive on one
connection while its question is out wait for that question's answer.
Core finds no socket to ask, and every call stays at `127.0.0.1`, for a relative socket (a relative
`--socket`, or the default on a system without `/var/run`) when core cannot read `tailscaled`'s
working folder, as when it runs as root and core as another user.

Core does not see a `tailscaled` outside its own process namespace, or one hidden by `/proc`'s
`hidepid` option. The usual container setup is such a case: Tailscale in a sidecar container that
shares core's network namespace (Docker Compose's `network_mode: service:<tailscale container>`, or a
Kubernetes pod) passes tailnet calls on to core's `127.0.0.1`, and they count as from this machine.
There `management_allow_remote` does not stop tailnet devices, and five wrong management keys only
block for 10 seconds, so the management key alone guards the API: keep a long random one (as
`pluxy init` makes), keep `management_allow_remote` off so that callers reaching core any other way
are still refused, and limit which tailnet devices may reach core's port with Tailscale's access
rules. Core does not look on macOS or Windows, whose Tailscale apps give the machine a network
interface; there calls Tailscale passes on to `127.0.0.1` count as from this machine. Wherever core
does not see the `tailscaled` that passes calls on, or cannot tell which calls it passes on (a root
`tailscaled` with a TUN device while core runs as another user, for `tailscale serve --tcp`), do not
list `127.0.0.1` in `trusted_proxies`:
a tailnet device could then name any address in `X-Forwarded-For`, `127.0.0.1` included.

A proxy on this machine that runs as root, as Tailscale Serve and Funnel do where Tailscale runs as
root (tailscaled on Linux; on macOS the Standalone app and the open-source tailscaled, not the Mac
App Store app, which runs as the signed-in user; on Windows the `Tailscale` service, which runs as
LocalSystem), gets one more trust without `trusted_proxies`: core finds who opened the connection
(on Linux in `/proc/net/tcp` and `/proc/net/tcp6`, on macOS in the kernel's list of TCP
connections, the `net.inet.tcp.pcblist_n` sysctl, on Windows in the system's TCP table) and, when
that is root, counts wrong keys by the
last address in `X-Forwarded-For` (the tailnet device, or the Funnel caller), apart from the count of
calls that address makes to core directly. A program of any other user that sends the same headers does
not get that count. On Windows, where a program that is not an administrator's cannot see which
user runs another process, root means the process of the `Tailscale` service, while that service
runs as LocalSystem, or a process it starts from the service's own program file; any other program, LocalSystem's too, does not get
that count. `X-Forwarded-Proto: https` from any caller makes the address in setup snippets
`https://`, since it only upgrades the scheme.
Such calls still do not count as from this machine, and core takes that address only for those
counts and the log lines about them: it shows such a call at `127.0.0.1`, and a home lists a device or link request that comes
through such a proxy at `127.0.0.1` too ([link.md](link.md#addresses-the-home-gives)). Through a raw TCP
forward run as root (below), or a `tailscaled` in userspace networking, the caller writes that
header itself, so it could name any address, another device's included.

**Wrong keys.** Five wrong keys in a row from one other-machine client block that client for 30
minutes: every call, with any key, is 403 `blocked` with a `Retry-After` header before its key is
checked, and core logs a line naming the client. A right key clears the count. A count is forgotten
after 2 hours without a failure. An IPv6 client is counted by its /64 block. A call with no key at
all is 401 `unauthorized` and does not count. A call from this machine that sends core's local key is
never counted or blocked. Any other key from this machine is counted on a count of its own, and five
wrong ones in a row block that caller for 10 seconds (403 `blocked`, with `Retry-After: 10`), before
the key is checked, so guesses cost no more than one in two seconds; a right management key clears
that count. Every caller on this machine shares that one count, whatever loopback address it
uses. A wrong token on a home's link routes counts toward the per-address count of other-machine
callers above (30 minutes), from this machine too, and a right one does not clear it
([link.md](link.md#link-routes)); it does not count toward the 10-second count of this machine's
management calls. Wrong panel sign-in codes have a 10-second count of their own
([Opening the panel signed in](#opening-the-panel-signed-in)).
Behind a proxy on another machine that is not in `trusted_proxies`, every client has the proxy's
address, so one client's wrong keys block all of them. A Tailscale address (`fd7a:115c:a1e0::/48`)
is counted on its own, not by its /64, since each device of a tailnet has one there.

Wrong client keys on the client API are counted the same way, with the same numbers, but apart
from wrong management keys: a client blocked for wrong client keys can still manage core, and the
other way round. A blocked client's requests that carry a key are 429 in the client's own error format, with a
`Retry-After` header, and core logs a line naming the client (`client API: 5 failed client keys in
a row from ...`).
Wrong client keys that arrive through a proxy on this machine that core cannot tell callers apart
behind (one not in `trusted_proxies` and not a root proxy, above) are not counted, so one
caller cannot block every caller of that proxy. Put such a proxy in `trusted_proxies` to have its
callers counted one by one. Calls that core sees Tailscale pass on (above) are the exception, with or
without a forwarding header. One whose tailnet device `tailscaled` names (above) is counted at that
device's address, like a call from any other machine: five wrong keys block that device alone.
The rest are all counted together, on the count that the callers of a root proxy at the same
loopback address share (below), and so are their wrong management keys, on that count for
management keys. Core cannot tell the tailnet devices behind those apart, so it does not count them
one by one: 50 wrong keys of a kind from any of them block that kind of call, for 30 minutes, from
every device whose calls Tailscale passes on without a device named, and through a root proxy at
that address.

Behind a root proxy on this machine (above), each client is counted on its own, and all of them
together are counted too, on a count that a right key does not clear: the count forgets one wrong
key every 36 seconds instead, so callers cannot take turns guessing between right keys. 50 wrong
keys through that proxy that the count has not yet forgotten, from any mix of clients, block every
call through it for 30 minutes. Through a
raw TCP forward run as root, such as `tailscale serve --tcp`, what a caller sends arrives as it sent
it: a caller that sends `X-Forwarded-For` names its own address and is held to those 50 tries. A
caller that sends no forwarding header counts as from this machine, except through
`tailscale serve --tcp` wherever core sees `tailscaled` hold the connection (above): there it counts
as passed on, and its wrong keys go on the same count of 50.

### Where the key is kept

- **Only a hash in the config.** Core keeps a bcrypt hash (cost 10) of the management key in
  `management_key`, never the key itself. A key in clear in the file (from an older pluxy, from a
  `config.yaml`, or typed in by hand to get back in) still works: when core starts, or reloads the
  file, it writes the key's hash in its place, leaves the rest of the file as it was, and runs on
  the hash. When it cannot write the file, it logs a warning naming the file and the error, and runs
  on the clear key. A key longer than 72 bytes, the most bcrypt reads, stays in clear, with a
  warning. A `config.yaml` whose `remote-management.secret-key` is already a bcrypt hash (`$2a$`,
  `$2b$` or `$2y$`), as CLIProxyAPI writes it, is used as it is. Any value that starts with `$2`
  counts as a hash, never as a clear key: one core cannot check (another version, a cost outside 04
  to 31, or not 60 characters long) is refused at load, and core does not start on it, with a
  message that says to put a new key there in clear, which core then hashes. A document written with
  `PUT /config` gets the same treatment: a clear key in it is replaced by its hash before the file
  is written. Core reads the file again just before it puts the hash in place, and when another
  program has written it meanwhile, core keeps that write and hashes the key at the next reload; a
  write in the last instant before core's own still loses, as with any program that saves a whole
  file.
- **Checking a key.** Core checks a key against the hash with bcrypt once, then remembers a SHA-256
  digest of each key that matched, up to 64, until the hash changes; it never keeps the key itself.
  At most two bcrypt checks run at a time, so a burst of wrong keys cannot take every CPU. A call
  that waits 2 seconds for its turn is 503 `unavailable` ("core is busy checking management keys;
  try again") and does not count as a wrong key. Core's local key and keys already remembered never
  wait. A call from a blocked client is refused before its key is checked.
- **Core's local key.** At each start, before it serves, core writes a new random key to
  `state/local-management-key` beside its config, readable by your user only, and removes it at a
  clean stop. Core takes it as a management key only in a call from this machine, as above; from
  another machine it is a wrong key, counted like any other. It is never written into the config or
  logged, and a new management key does not change it. The `pluxy` command uses it when it is given
  no key and the config holds only a hash, and the desktop app uses it for the pluxy it runs itself.
  The panel holds it only when the app opened the panel signed in
  ([Opening the panel signed in](#opening-the-panel-signed-in)).
- **What this protects.** Apart from the two cases above where core keeps a key in clear (a key over
  72 bytes, a file core cannot write), no lasting key sits in clear in core's config or its `state`
  folder: a config that is copied, shared, synced, backed up or read by an AI agent does not let
  anyone in, and the local key stops working when core stops and works only from this computer. The
  desktop app's "Keep the key on this device", for a core it does not start, keeps that core's key
  in the system keyring, or, on a computer with no keyring the app can use, in clear in the app's
  own `connection.json`, readable by your user only. It does not stop a program that runs as you,
  such as the program of an unverified extension: that program can read the local key, ask the
  keyring for the key, or write a new key in clear into the config. Only an operating system sandbox
  would stop it.
- **Getting a key to type in.** `pluxy init` on a terminal shows the new key once. Otherwise
  `pluxy key rotate-management --show-key` on core's computer makes a new key and shows it once; it
  needs no old key, since it uses the local key.

## Rules every call follows

- **Bodies.** JSON in and JSON out, UTF-8. A body is read up to 1 MiB (4 MiB for
  `POST /accounts/import`, 256 KiB for a stored theme, and 512 MiB for the package file of
  `POST /packages/upload`); a larger one is 413 `invalid_request`. A call
  that takes no body ignores one. Times are RFC 3339, in UTC except `desired.at` and `active.at` in
  `GET /status`, which carry the server's own offset. Durations are whole milliseconds in fields
  ending `_ms`.
- **Unknown fields.** These calls refuse a field they do not know, and anything after the one JSON
  object, with 400 `invalid_request`: `POST /models/refresh`, `POST /config/validate`, `PUT /config`,
  `PATCH /settings`, `POST /setup/apply`, `POST /setup/skip`, `POST /setup/import`, `POST /setup/switch`,
  `POST /setup/switch/back`, `PUT /chains/{name}`, `PUT /theme`,
  `POST /client-keys`, `PATCH /client-keys/{id}`, `POST /quota-keys`, `PATCH /quota-keys/{id}`,
  `POST /agent-keys`, `PATCH /agent-keys/{id}`,
  `POST /setup/quota-source/{tool}/connect`, `POST /setup/quota-source/{tool}/agent-tools`,
  `POST /setup/quota-source/{tool}/disconnect`,
  `POST /management-key/rotate/commit` and `PATCH /accounts/{id}`. The other calls that read a JSON body ignore the fields they do not know.
  `PUT /themes/{publisher}/{name}` stores any valid JSON object.
- **Errors.** Every failure is `{"error": {"code": "...", "message": "..."}}` with the HTTP status that
  fits. `code` is stable; `message` is for a person. The error of an account's models, quota or test
  call may add `status`, `provider_code`, `retryable`, `retry_after_ms` and a few more members of the
  extension's error.

  | Status | Codes | Meaning |
  | --- | --- | --- |
  | 400 | `invalid_request` | The request does not parse, lacks a required member, or names a field or value the call does not take |
  | 400 | `file_required` | `POST /vertex/import` did not get a usable service account key: no file, or (with a code the provider names, such as the Gemini provider's invalid_json, invalid_service_account or project_id_missing) a file it refuses |
  | 401 | `unauthorized` | No key, or the wrong key |
  | 403 | `remote_disabled` | The call came from another machine while `management_allow_remote` is off |
  | 403 | `local_only` | A package source that core reads on its own machine (a folder, a path or a git URL) came from another machine, or `POST /stop` did; or a panel sign-in call did not come from this computer as [Opening the panel signed in](#opening-the-panel-signed-in) says |
  | 403 | `local_key_only` | `POST /panel/codes` came with a management key, not core's local key |
  | 403 | `blocked` | Too many wrong keys (for `POST /panel/sign-in`, wrong sign-in codes) came from the caller's address; `Retry-After` says for how long |
  | 404 | `not_found` | No such route, account, package, chain, key, log, theme, login, request, command, device, link request or network method; for `POST /vertex/import`, no installed provider that takes the file |
  | 405 | `method_not_allowed` | The path is a management route, but not for this method; `Allow` names the methods it takes |
  | 409 | `conflict` | The thing changed since it was read, or the change would leave core unusable (the last client key), or a command's name is declared by several packages, or an account lent by its home takes a reset use, or `POST /config/history/{id}/restore` of an account's version cannot be put back: the account was removed since (or removed and added again with the same ID), it is set in the config file now, or the version has another address (`base_url` or `proxy_url`) and the account holds a key, sign-in or other secret, which a restore never takes to another address |
  | 409 | `changed` | An install or update that carries `expect_sha256`: the folder, clone, uploaded file or registry release is no longer the one the gate showed; nothing was installed, and asking again returns the gate as it is now |
  | 409 | `busy` | `POST /accounts/{id}/resets/use`: a reset is already being used on that account; `POST /update` or `POST /update/rollback`: pluxy is already updating itself, another `pluxy update` is changing its files, or (when `restart` is `manual`) a new version is installed and waits for pluxy to start again, which only `POST /update/rollback` may undo |
  | 409 | `source_build`, `package_manager`, `desktop_app`, `container`, `supervised`, `layout` | `POST /update`, `POST /update/rollback` (and `POST /update/check` for `source_build`): this pluxy does not update itself, and `message` says why and what updates it ([Updating pluxy](#updating-pluxy)); `supervised` when core runs on a socket another program handed it (`-listen-fd` without `-own-listen-fd`), so that program starts and updates it |
  | 409 | `release_refused` | `POST /update`: the latest release's `SHA256SUMS` has no signature, is not signed by the release key (or this build holds none), or lists this computer's archive more than once; nothing was downloaded |
  | 409 | `no_build` | `POST /update`: the latest release has no archive for this computer's system and processor |
  | 409 | `no_previous` | `POST /update/rollback`: no earlier version is kept |
  | 409 | `in_config` | The account is set in core's config file, so the call cannot change it: it is signed in to, renewed and removed only there, and on a CLIProxyAPI `config.yaml` it changes only there |
  | 409 | `login_running` | A sign-in for that account is already running; `error.login` holds that sign-in's ID |
  | 409 | `same_account` | A file or key import is for an account core already stores under another ID (see [Sign-ins](#sign-ins)); nothing was added |
  | 409 | `link_closed` | `POST /link`: the pluxy at that address takes no link requests now ([link.md](link.md)) |
  | 409 | `code_ended` | `POST /link`: the join code is used up, ran out or was revoked ([link.md](link.md#join-codes)) |
  | 409 | `not_reachable` | `POST /devices/codes`: no other computer can reach this pluxy, so a join code would link none |
  | 409 | `logging_off` | `GET /logs` or `DELETE /logs` while logging to file is off |
  | 412 | `conflict` | A call that changes the config file sent an `If-Match` that names no version the file has now (see [Changing the config](#changing-the-config)), or `POST /config/history/{id}/restore` of an account's or the appearance's version sent an `If-Match` that is not the `now_hash` of what is in use now, or the `only_if` of `PATCH /accounts/{id}` no longer holds |
  | 413 | `invalid_request` | The body is larger than core reads |
  | 413 | `log_too_large` | A log file is larger than 2 MiB and `format=json` was asked for |
  | 422 | `invalid_config` | An extension's settings do not pass the checks its manifest declares, or `GET /config` found the config file does not parse |
  | 422 | `invalid_request` | An account test names no model, and the account lists none |
  | 422 | `refused` | Core checked the change and will not apply it; `message` says why; nothing was changed |
  | 422 | `unserved` | A fallback chain step names a model or account no account can serve |
  | 422 | `unsupported` | The extension that would answer does not take that account call; or the network method of `POST` or `DELETE /network/{method}/share` does not share |
  | 429 | `rate_limit` | A package already runs 8 commands, or two uploads without `allow_unverified` are already being read, or two git repositories are already being cloned to show their consent |
  | 409, 502, 504 | the method's problem code | `POST` or `DELETE /network/{method}/share`: the network method cannot make the change now, and `error.fix` says what fixes it; [Network](#network) lists the codes |
  | 500 | `internal` | Core could not finish the call, because of its own error rather than the request's |
  | 502 | `fetch_failed` | A package registry or archive could not be fetched |
  | 502 | `check_failed` | `POST /update`: pluxy's release site could not be asked for its latest release, or its `SHA256SUMS` could not be downloaded |
  | 502 | `home_unreachable` | `POST /link`: nothing answered at the home's address |
  | 502 | `home_refused` | `POST /link`: the home refused the link request for another reason (`message` gives the home's), or did not answer as a pluxy home |
  | 502 | `move_pending` | `POST /accounts/{id}/move-to-home`: the move was sent but the home did not confirm it; the account stays moving, unrefreshed, until the home confirms it on the next connect |
  | 502 | `account_closed`, `auth`, `cancelled`, `extension_crashed`, `extension_protocol`, `extension_timeout`, `extension_unavailable`, `internal`, `invalid_request`, `not_found`, `permission`, `quota`, `rate_limit`, `unavailable`, `unsupported`, `upstream` | An account call ended on an extension's or a provider's error, with that error's code; `POST /vertex/import` turns an `auth`, `invalid_request` or `internal` error into its own 400 or 500 instead |
  | 503 | `unavailable` | The program of the package that declares a command cannot start; or a home cannot read `state/devices.json` (the `/devices` calls); or core waited 2 seconds to check a management key while other checks ran (see [Where the key is kept](#where-the-key-is-kept)); or the request logs were still being written after 5 seconds (the request log routes); try again |
  | 503 | `extension_unavailable` | The extension that would answer an account's models or quota call, or an account test that must list models first, is not running |
  | 504 | `unavailable` | The service account login in `POST /vertex/import` did not finish in time |

- **Secrets.** No reply holds a credential, a client key, the management key or core's local key,
  except the reply that creates a client key, `POST /client-keys/{id}/reveal`, the replies that
  create a management key, and `POST /panel/sign-in`, which gives the panel core's local key
  ([Opening the panel signed in](#opening-the-panel-signed-in)). Account IDs and labels are
  shown.
- **Changes are whole.** A call that changes the config is applied completely or not at all, through
  the same steps as a config reload; requests already running finish on what they started with. See
  [Changing the config](#changing-the-config).
- **Compatibility.** `GET /status` has `management_api`, a number that goes up when a call changes in
  a way an older client would misread. Between such changes fields are only added. The web panel and
  the desktop app know the range of numbers they were built for (`MANAGEMENT_API` in
  `ui/kit/compat.ts`, whose upper end a test keeps equal to `APIVersion`), check it against
  `GET /status` while signed in, and show one notice naming the older side when it is outside: a
  `management_api` below the range, or none, means pluxy is older; above it means the page or app is.
  A change that raises the number needs the kit's range moved in the same change.
  Every reply that passed the key check also carries `X-Pluxy-Management-API` (the same number) and
  `X-Pluxy-Version` (core's version), so a client learns them from any call it makes anyway. The
  `pluxy` command reads them from its first reply and warns on standard error when the number is
  outside the range it speaks (`OldestAPIVersion` to `APIVersion` in `management/`); the
  Settings > About page of the desktop app names both numbers when they differ.

In the tables, `{id}` of a package is `publisher/name`, written as two path segments. A call's reply
is the JSON object named in its row; `204` means an empty reply.

## Core

### The index

`GET /v0/management/` replies `{"management_api": <number>, "routes": [{"method", "path"}, ...]}`: every call this core serves, by full path (a `{id}` in a path stands for the thing's ID), sorted by path and then method. It is written from the routes core registers, so it lists exactly what that core answers. It takes the management key like every call. There is no OpenAPI document: the request and reply shapes are in this page and in the Go types of [`management/`](../management/README.md), and nothing generates them from the code.

| Call | What it does |
| --- | --- |
| `GET /` | The index above |
| `GET /status` | Core's live state: `desired` (the newest config version core has seen, with `error` when it was refused) and `active` (the one serving), each with `revision`, `hash` and `at`; `notices`, the active config's notices and, while core runs a version it went back to by itself after an update, a notice saying so ([Updating pluxy](#updating-pluxy)) (left out when there are none; after core starts, the notice for a client key that is also the hashed management key comes once its bcrypt check has run, usually within a second); `extensions`, one entry per running generation with `id`, `version`, `generation`, `state` (`starting`, `active`, `idle`, `crashed`, `quarantined`, `draining`, `stopped`), `current`, `pid`, `restarts`, `crashes_in_a_row` (the crashes within the extension's `restart.stable_ms`), `last_error`, `retry_at` (when `state` is `crashed` or `quarantined`: the time core next tries to start it) and `active_requests`; `rules`, one entry per enabled package with [rules](protocol.md#rules): `package`, `budget_ms`, `breaker` (`open` while core has paused the package's request rules after repeated overruns, otherwise `closed`), `breaker_opened` (how often it opened) and `rules`, each with `package`, `rule`, `phase`, `on_error`, `runs`, `matches`, `refused`, `overruns` and `time_ms`, counted since the package was loaded (left out when no package has rules); `hooks`, one entry per enabled package with [hooks](protocol.md#hooks): `package`, its program's open, idle and waiting hook connections (`connections`, `idle`, `waiting`), and `hooks`, each with `hook`, `phase`, `mode`, `on_error`, `budget_ms`, `calls`, `passed`, `replaced`, `refused`, `timeouts`, `overloads` (calls that found no free connection in time), `errors`, `skipped` (not called while its breaker was open), `dropped` (observe calls not made, and reply events not sent, over the limit), `p50_ms` and `p99_ms` over its last 512 calls, `breaker` (`open` or `closed`) and `breaker_opened`, counted since the package was loaded (left out when no package has hooks); `routers`, one entry per enabled package with [routing strategies or virtual models](protocol.md#routing-strategies-and-virtual-models): `package`, `connections`, `idle`, `waiting`, and `routers`, each with `router` (its id), `kind` (`strategy` or `model`), `title`, `budget_ms`, `fallback` (a virtual model's fallback model), `reads_prompt`, `in_use` (a strategy: `routing.strategy` selects it; a virtual model: requests for its name reach it), `shadowed` (why a virtual model is not in use: another package has the name), `calls`, `decided`, `fallbacks` (requests core routed without its answer), `timeouts`, `overloads`, `errors`, `skipped`, `p50_ms`, `p99_ms`, `breaker`, `breaker_opened` and `last_error` (left out when no package has routers); `strategy`, when `routing.strategy` names a package's strategy: `name`, `installed` and `default` (the built-in strategy that routes while it is not installed); `safe_mode`; `first_run`; `version`, `commit` and `built` (the build, as `pluxy -version` prints it); `management_api`; `core_id`, this pluxy's id among a home and its devices ([link.md](link.md)); `listen`, the address core currently answers on; `listen_after_restart`, the address written in the config waiting for a restart (left out when none); `started_at`, when core last started or restarted; `can_restart` (`true` when `POST /restart` can restart core in place); and `link_requests`, the devices asking to link to this pluxy, as [`GET /devices`](#devices-and-home-link) lists them in `requests` (left out when none) |
| `GET /glance` | A one-glance summary for the desktop app's tray menu and status lines: `{"needs_you", "pools": [...]}`. `needs_you` counts accounts that are not turned off and need attention: their `health.state` is `needs_login`, `banned` or `broken`, their `state` is `reauth_required` or `on_hold`, or their `extension` is not running (quota-only accounts count too). `pools` lists each provider that has accounts in its serving pool (matching routing's highest-priority credential kind for that provider, leaving out kept-aside kinds such as API keys beside subscriptions, disabled accounts, quota-only accounts and accounts counted in `needs_you`) with a quota reading that reports at least one limit, sorted by `title` then `extension`: `extension` (the provider's ID), `title` (its manifest title, or the provider's display name when it has none), `accounts` (how many of those accounts it pools) and `limits` (overall limits across those accounts, or the tightest model group per window when all limits name models, leaving out feature limits and paid ones such as Claude's Extra usage, sorted by `left_percent` ascending then `id`), each with `id`, `label`, `left_percent` (the rounded mean share left, 0 to 100, with any non-zero remaining share rounding to at least 1%) and `resets_at` (the soonest future reset among accounts that have used part of the limit, in Unix seconds, left out when none). `link_requests`, left out when there are none, lists the devices asking to link to this pluxy, as `GET /status` does; `needs_you` does not count them |
| `POST /stop` | Asks core to finish its requests and stop: 202 `{"stopping": true}`, sent before core stops. Core stops its extensions and saves its state before it stops answering, so once it no longer answers it writes nothing more beside its config. Core does not start again by itself; a service manager that is set to start it again does, so a core that runs as a service is stopped through the service manager (`pluxy stop` does that). From another machine 403 `local_only` |
| `POST /restart` | Asks core to finish its requests and restart itself in place (the same process), which applies a pending address or TLS change: 202 `{"restarting": true, "listen": "..."}`, the address it will answer at, sent before core stops. With no such change, core keeps serving until no client request runs, for up to 2 minutes, and new connections then wait instead of being refused; `started_at` in `GET /status` changes once it has restarted. 409 `conflict` when core runs on a listener another program handed it (`-listen-fd`) and that program must restart it; 422 `refused` when the config file or its TLS does not load or the saved address cannot be opened, and core keeps running as it is |
| `POST /reload` | Reloads the config file now. 200 with the status when the new revision is active; 422 with the status when it was refused (`desired.error` says why), and the active revision stays |
| `GET /ui` | `{"pages_origin", "pages_error", "extensions": [...]}`. `extensions` lists each running extension that declares pages or settings, sorted by `id`: `id`, `version`, `permissions` (those its pages declare), `pages` (each `id`, `title`, `short`, `url`) and `config` (true when it declares settings). `pages_origin` is the origin of the separate listener that serves extension pages, and each page `url` is under it. It is `extension_pages.url` when set (refused when its host is on the same site as the call's `Host`); else `http://localhost:<pages port>` for a call made to `127.0.0.1` or `::1`, and `http://127.0.0.1:<pages port>` for a call made to `localhost`. For any other `Host` with no `extension_pages.url`, or a refused one, `pages_origin` is left out, the page `url`s are empty and `pages_error` says why |
| `GET /extensions/{id}/config` | `{"schema": ..., ...}`: the settings schema the extension's manifest declares, and their stored values. A text setting the schema marks `writeOnly`, or whose name says it is a secret (`api_key`, `client_secret`, `password`, ...) and that has no `enum`, never has its stored value returned: its name is in `set` and the schema served marks it `writeOnly` (a `default` the manifest gives it stays in the schema, as the manifest is public). 404 `not_found` when the extension is not running or declares no settings |
| `PATCH /extensions/{id}/config` | `{"values": {...}}`: changes those settings and replies as `GET` does. 400 `invalid_request` when `values` is missing; 404 `not_found` as for `GET`; 422 `invalid_config` when a value fails the schema, or a `writeOnly` text value is under 8 bytes (`null` clears one), and nothing is changed |

### Updating pluxy

Core updates itself from pluxy's releases on GitHub when it runs from an install it owns: one that
`install.sh` placed (an `install.json` beside the program), or a folder unpacked from a release
archive (the program with `bundled/` beside it). [cli.md](cli.md#pluxy-update) describes the steps
(`pluxy update` makes these calls) and [install.md](install.md#update-and-uninstall) the files.

| Call | What it does |
| --- | --- |
| `GET /update` | `{"version", "install", "check", "latest", "newer", "checked_at", "check_error", "previous", "installed", "restart", "task", "last"}`. `version` is the version running. `install` says whether core updates itself: `updatable`, and either `kind` (`installer` or `folder`), `dir` and `program`, or `reason` (one of the 409 codes below) and `why`, a sentence that says what updates it instead. `check` is the setting `update.check`. `latest` is the newest release the last check found, `newer` whether it is newer than the version installed (`installed`, else `version`), `checked_at` when that check ran and `check_error` why it failed (left out when it did not). `previous` is the version kept for `POST /update/rollback`, left out when none is kept. `installed` is the version of the program on disk when it is not the one running, as after an update when `restart` is `manual`: it runs once pluxy is stopped and started again (`POST /restart` restarts the program that runs now); left out otherwise. `restart` is how core starts a new version: `in_place` (in its own process, on the same socket), `service` (on Windows: core stops and its background service starts the new version) or `manual` (on Windows without the service: someone starts pluxy again). `task` is the update or rollback under way or last ended since core started: `action` (`update` or `rollback`), `from`, `to`, `state` (`installing`, `restarting`, `installed` when `restart` is `manual`, or `failed`), `error` and `started_at`. `last` is the last update or rollback that was installed, kept across restarts: `action`, `from`, `to` and `at`, and `reason` when core went back by itself because the new version stopped before it was confirmed (see below; `action` is then `rollback` and `from` the version it left) |
| `POST /update/check` | Asks for the latest release now, and replies as `GET /update` does, with `check_error` when it could not ask. A person's check runs even when `update.check` is off, and installs nothing. 409 `source_build` for a source build |
| `POST /update` | Asks for the latest release; when it is newer than the one running, starts installing it and replies 202 as `GET /update` does, with `task`. When nothing is newer, 200 as `GET /update`. Core downloads and checks the release, puts it in place and restarts into it; read `GET /update` to follow it, and `GET /status` for the version that runs once it is back. 409 with a `reason` code when core does not update itself, `release_refused` or `no_build` (nothing downloaded), `busy` while an update or rollback runs; 502 `check_failed` |
| `POST /update/rollback` | Puts back the version the last update replaced, keeps the current one in its place, and restarts into it: 202 as `GET /update` does, with `task`. 409 `no_previous`, a `reason` code, or `busy` |

The release site and its key are built into pluxy: the release GitHub marks latest at
`https://github.com/stdotwork/pluxy`, and its `SHA256SUMS` must be signed by the key `install.sh` holds.
An update downloads only the archive that file names for this computer, refuses one with another
SHA-256, and changes no file before both checks pass. A failed task leaves the install as it was.
An update cut off part way (core or the computer stopped mid-swap) is finished or undone when core
next starts, and before the next `POST /update` or `POST /update/rollback`. When a new version
does not start after an in-place restart, core puts the earlier files back, starts the earlier
version, and `last` stays as it was before the update. An update stays pending until the new core
has run and answered `/healthz` for a minute. When it stops before that, other than because it was
asked to, its next start puts the earlier files back and starts the earlier version, which logs
why once and keeps it in `last` with a `reason`; `GET /status` shows it in `notices` while that
version runs.
With `update.check` on (the default) core also checks once a day, from a minute after it starts
when the last check is more than a day old, keeping the result in `state/self-update.json`; a
check cut off by core stopping saves nothing. It never installs on its own. The daily check runs only when `install.updatable` is true, and never in
safe mode.

## Changing the config

These calls read and change the config file core runs on: the JSON config
([`docs/config.md`](config.md)) or a `config.yaml`. A change goes through the same steps as a reload:
core checks and prepares the new contents, and only when they are ready to serve does it write the
file and switch to them. The file is replaced in one step (a new file renamed over it, through a
symbolic link if the path is one). The new file keeps the old one's permissions: its mode, and on
Windows its access list. A refused change leaves the file and the running config as they were. When
another program writes the file while a change is being prepared, the change is dropped with 409
`conflict`, so that write is not lost.

Two writers (two panels, a panel and a script, or anyone and a hand edit of the file) can keep from
overwriting each other's change without seeing it. `GET /config`, `GET /settings`, `GET /client-keys`,
`GET /quota-keys`, `GET /agent-keys`, `GET /chains` and `GET /trusted-keys` send an `ETag` header: the version of the config file they show,
`"sha256:<hex>"` (`GET /config`'s is the file on disk; the others' the file as core last loaded it).
`PUT /config`, `PATCH /settings`, `POST`, `PATCH` and `DELETE` on `/client-keys`, `/quota-keys` and `/agent-keys`,
`POST /management-key/rotate` and `POST /management-key/rotate/commit`, `PUT` and `DELETE` on `/chains/{name}`, `POST`
and `DELETE` on `/trusted-keys`, `POST /setup/apply`, `POST /setup/import` and `POST /setup/switch`
take an `If-Match` header with one or more of those values,
and the replies of `PUT /config` and `PATCH /settings` send the new file's `ETag`. When the file on
disk is no longer a version `If-Match` names (another writer or a hand edit changed it, or it holds a
change core has not loaded yet), the call is 412 `conflict`, says which, and writes nothing; read
again and make the change on what is there now. An empty `If-Match` names no version, so it is 412
too. `If-Match: *` and a call without `If-Match` write whatever the file holds. A dry run of
`POST /setup/import` or `POST /setup/switch` writes nothing and does not check it. `POST /setup/apply`
and `POST /setup/switch` check `If-Match` before they start, since installing a pick or a switch's
own steps change the file. `POST /setup/switch/back` and the connect calls take no `If-Match`: each
changes only what it names (the address it put back, its own client key), in the file as it is when
it writes. The panel sends `If-Match` with a CLIProxyAPI import or switch it ran a dry run of first,
with the version it read before that dry run, and so does `pluxy switch cpa` once its plan is confirmed.
`base_hash` in the bodies of `PUT /config` and `PATCH /settings` does the same
with 409 `conflict`. The panel and the app send `base_hash` with each setting changed on their
settings and routing pages: when only other settings changed since they read, they send the change
again on the new version, and when the same setting changed, they show its new value and say the
change was not saved. Their config file editor sends `base_hash` too, and when the file changed it
saves nothing and asks you to refresh the file and make your edits again.

A change made with the structured calls (client keys, management key, settings, chains) writes the
file out again. A `config.yaml` keeps its comments and the order of its keys, and is written with
two-space indents and no blank lines; a JSON config keeps the order of its keys and its indent.
A call may send `X-Pluxy-Client` (`cli`, `panel` or `app`); the `pluxy` command, the panel and the app do, and config history records it.

Config history also keeps the settings of each account added by sign-in (each `PATCH /accounts/{id}`
that changes them) and the appearance (each `PATCH /appearance` and `PUT /theme` that changes it), so
those can be put back too. An entry's `kind` says which: `config`, `account` (with `account`, its ID)
or `appearance`. An account entry keeps `account` (its ID), `extension`, `added` (when the account was
added, which tells it from another added later with the same ID), `label` (when one was set),
`disabled`, `priority`, `weight`, `quota_only`, `spend_paid_usage`, `disable_cooling`,
`max_concurrency`, `request_retry`, `prefix`, `models`, `excluded_models`, `model_alias`, `proxy_url`,
`proxy_login`, `headers`, `timeouts` and `settings`, and never the account's credential: a header or a
setting that holds a secret is kept only as its placeholder ([Placeholders](#placeholders)), and a
`proxy_url` with a user name or password only as its scheme and host with `redacted@` for the login
(`proxy_login` is then true). The first change to an account or to the appearance also keeps how it
was just before, by `core`, so that change can be undone. 50 config versions are kept, and 50 entries
of the other kinds besides, so changing the look or an account often never pushes out a config
version. The other kinds are kept in `state/config-history/settings/`, apart from the config versions,
and are numbered from 1000000001 on, apart from the config versions' numbers: a pluxy from before they
were kept reads and counts only the config versions, numbers its own after them, and leaves the
other entries alone. An entry's number never changes. The two are listed together by time.
`PUT /config` writes the document as sent, except that a management key in clear in it is written as
its hash ([Where the key is kept](#where-the-key-is-kept)).

New client keys go to `access.api-keys` in a `config.yaml`, or to the root `api-keys` list when the
file has that list and no `access.api-keys`. A new management key goes to `management.secret-key`, or
to `remote-management.secret-key` when only that is there.

| Call | What it does |
| --- | --- |
| `GET /config` | `{"format", "hash", "content"}`: `format` is `json` or `yaml`, `hash` is the SHA-256 of the file as `sha256:<hex>`, and `content` is the file with each secret replaced by a placeholder such as `pluxy-redacted-4f1c...`. 422 `invalid_config` when the file does not parse |
| `GET /config/history` | `{"entries": [...]}`, newest first by `at` (by `id` when two have the same time): each `{"id", "kind", "account", "at", "by", "why", "hash", "sections", "current"}`, the last 50 versions of the config file that core ran, whoever changed them, and the last 50 versions of accounts' settings and the appearance (above). `by` is `cli`, `panel` or `app` (the program named by the `X-Pluxy-Client` header of the call), `api` (a call that names none of those), `file` (the file edited by hand and read again), `start` (the file core found at a start that is not the last one kept) or `core` (core itself, such as a setup step); `why` says what changed in plain words (`changed routing.strategy, usage.keep_days`, `added a client key`, `restored revision 3`); `sections` are the top-level keys that changed (for an account or the appearance, the settings that changed); `current` marks the version core runs, and for each account and the appearance the version in use now. A version is kept once core runs it, so a refused change is not there, and a change that leaves the file as it was is not either. They are in `state/config-history/`, with the client keys and the management key left out, and accounts' secrets as above |
| `GET /config/history/{id}` | One version: the entry with `format`, `content` (the version with its secrets replaced by placeholders, as `GET /config` shows them, and no client, quota or agent keys or management key) and `now` (the file core runs, shown the same way), for a client to show what restoring would change, and `now_hash`, the version of what is in use now that an `If-Match` on the restore names. An account or appearance entry has `format` `json`, and its `content` and `now` are its settings as kept; `gone` is true, and `now` empty, when the account was removed after the entry was kept (also when it was added again with the same ID since), or when it is set in the config file now. 404 `not_found` when no such version is kept, 400 `invalid_request` for an `id` that is not a number |
| `POST /config/history/{id}/restore` | Puts that version back as a new change. A config version goes through the same steps as `PUT /config`: core prepares it, and writes it only when it is ready to serve. The client keys, their labels, the quota and agent keys and the management key stay as they are now, so a restore never lets a removed key back in or locks out the key in use. An account version puts back that account's settings, and never changes or removes its credential or a secret: each secret header, setting and proxy password stays as it is now, and one that is not there now stays out, which `notes` says. An account lent by a home gets back only whether it is turned off. An appearance version puts back the theme, light or dark, plan badges, density and layout; a theme no longer installed stays as it is, which `notes` says. 200 `{"restored": <id>, "kind", "account", "changed": <bool>, "notes": [...]}`, `changed` false when it was already that version. For a config version: 409 `conflict` when the version is of the other file format, 412 or 409 as for `PUT /config` with `If-Match`, 422 `refused` when core refuses the file now. For an account or appearance version, `If-Match` names a `now_hash` from `GET /config/history/{id}`, and 412 `conflict` when the account or the appearance changed since; 409 `conflict` when the account was removed after the version was kept (one added again with the same ID is another account), when it is set in the config file now, or when putting the version back would move the account to another address (`base_url` or `proxy_url`) while it holds a key, a sign-in, or a secret header or setting, none of which a restore takes to another address (`message` says how to move it instead); nothing is changed |
| `POST /config/validate` | `{"content": "..."}`: checks a document as a reload would, without starting extensions or writing anything, with placeholders put back as `PUT /config` puts them. 200 with `{"valid": true, "notices": [...]}`, the `notices` being what a load logs (a `config.yaml`'s unsupported settings, a JSON config's unknown keys, weak or example client keys), or `{"valid": false, "error": "..."}` for a document core would refuse, including one with a placeholder where its secret is not (see [Placeholders](#placeholders)). A refused document is not a 4xx here; only a placeholder that matches no secret in the file now is 409 `conflict`. 400 `invalid_request` when `content` is missing |
| `PUT /config` | `{"content": "...", "base_hash": "..."}`: replaces the file with the document and applies it. 200 with the file as `GET /config` shows it. 409 `conflict` when `base_hash` is set and the file has changed since, or a placeholder's secret is no longer in the file; 422 `refused` when core refuses the document, naming the line where it can; a refused document writes nothing |
| `GET /routing/strategies` | `{"strategies": [...], "selected", "in_use"}`: core's built-in strategies, then those of the packages that are turned on, each with `id` (the value `routing.strategy` takes), `title`, `summary`, `built_in` or `package`, and `selected`. `selected` is the strategy the config names (core's default when it names none); `in_use` is the one routing uses, which is core's default while the selected package strategy is not installed or turned off |
| `GET /settings` | Every setting by its name in `config.json` ([below](#settings)), with the value in effect, and `hash` (the SHA-256 of the config file as core last loaded it, which the settings shown come from; it differs from `GET /config`'s `hash` while the file holds a change core has not loaded) |
| `GET /settings/schema` | `{"settings": [...]}`: each setting `GET` and `PATCH /settings` take, in the order they are listed below, with `name`, `type` (`boolean`, `integer`, `string`, `list` or `object`), `unit` (`ms`, `MB`, `days`, ...), `values` (the words a text setting takes), `min` and `max`, `default` (`null` for none), `restart` (`true` when a change is used only after a restart), `about` (one plain line) and `yaml` (the key in a CLIProxyAPI `config.yaml`; left out when such a file cannot hold it). A name with `<id>` stands for any package ID. On a device whose home manages a setting, it also has `home`, the home's name ([link.md](link.md#settings-a-home-manages)) |
| `PATCH /settings` | Changes the settings the body names, nested as in `config.json`, for example `{"routing": {"strategy": "fill-first", "max_wait_ms": 30000}}`, and replies with all settings as `GET` does. A setting left out stays as it is; `null` puts it back to its default (`null` for a group, such as `{"routing": {"timeouts": null}}`, puts back every setting in it). An optional `base_hash` (a `hash` from `GET /settings`) asks core to save only while the config file still has that hash: 409 `conflict` when it has changed since, including while the file holds a change core has not loaded (the message then says so, with the load's error when it failed), and nothing is written. On a device, 409 `conflict` for a setting its home manages (a `routing.` or `extensions.<id>.` setting), with a message that names the home and the setting, and nothing is written ([link.md](link.md#settings-a-home-manages)). 400 `invalid_request` for a value of the wrong type or out of range, and for a name that is not a setting: its message lists the settings with close names, or the new name of one that was renamed |

### Placeholders

`GET /config` replaces each secret with a placeholder. The rules go by key name and are the same in a
JSON config, in a `config.yaml` and in an account's `settings`:

- **Secret names.** A name is compared in lower case, whatever joins its words (`_`, `-`, `.`, a
  space, a capital letter) or nothing: `accessToken`, `access_token` and `accesstoken` are one name.
  Letters fold as core folds them when it matches a JSON key to a setting (`client_keyſ` is
  `client_keys`). A name ending in a number or in `value`, `pem`, `der`, `data`, `raw`, `b64`,
  `base64`, `hex`, `str`, `string`, `text` or `bytes` is read without that ending (`apiKey2`,
  `api_key_value`, `privateKeyPem`). The result is a secret name when it is `apikeys`,
  `managementkey`, `clientkeys`, `quotakeys` or `agentkeys`, or ends in `token`, `secret`, `secrets`, `password`, `passwords`,
  `apikey`, `secretkey`, `privatekey`, `secretaccesskey` or `passphrase`. Below any key named `settings` (an
  account's, in any letter case) and in the `settings` of one account or package on their own, a
  name is also a secret name when it is `authorization`, `auth`, `bearer`, `cookie`, `cookies`, `key`,
  `credentials`, `session`, `signature`, `jwt`, `sig`, `sas`, `pwd`, `passcode`, `code`,
  `codeverifier`, `pass` or `clientassertion`, or ends in `passwd`, `authorization`, `cookie`,
  `cookies`, `signature` or `jwt`. Elsewhere in the file those names show their values: `tls.key`
  is a file path and a trusted package key's `key` is a public key. `max_tokens`, `key_id` and
  `secret_name` are not secret names anywhere.
- **Below a secret name.** The value, or each item of its list, is a secret, and so is everything
  below it, however deep, also when a YAML alias leads there (as a value or as a key's name).
- **Credentials.** Everything in an account's `credential` except its `kind`.
- **Headers.** In any mapping whose name contains `header` (`headers`, `extra_headers`,
  `headers_override`): the values of headers about authentication (`Authorization`, `X-Api-Key`,
  cookies) or named like a secret.
- **URLs.** A URL with a user name, a password or a query, or with a parameter named like a secret in
  its fragment.
- **Copies.** A string secret of 8 bytes or more written again as a whole value elsewhere in the
  file is a secret there too.
- **Provider sections of a `config.yaml`.** The entries of the sections at the top of the file (the
  v8 `api-keys` mapping, such as `codex`, and the list sections such as `codex-api-key`) are read by
  these rules, and any other key of the v8 `api-keys` mapping is a secret name. A secret header value
  there that is written as a number, or with spaces around it, gets the placeholder of the header
  core sends (the text without the spaces).
- **Never secrets.** `true`, `false`, `null` and the empty string. A copy shorter than 8 bytes or not
  a string is shown, and so is a copy of a value that is secret only for being below a secret name
  (the `3` of `client_secret: {rotate_after_days: 3}`). Comments are shown as written.

A secret that is not a string has its type in its placeholder, so the number `1234` and the string
`"1234"` have different placeholders. Messages in replies never show a secret however short, except
a number shorter than 8 bytes that is secret only for being below a secret name.

A document read with `GET /config`, edited and sent back with `PUT /config` keeps its secrets: core
puts each placeholder back from the file as it is now. To change a secret, write the new value in its
place. A placeholder goes back only where its own secret is in the file now, so a secret is never
copied into another account, entry, header or setting. Where it would go elsewhere, core refuses the
document (422 `refused`), naming the line where it can. The rules:

- A placeholder goes back at the same key. In a list it goes back in the same item: an item is
  matched by its `id`, else its `name`, else by the secrets it holds, so items can be reordered. An
  item that holds a placeholder may not have its `id` or `name` twice, in any letter case. A list
  item that is a plain value may move within its own list only.
- A placeholder that is a copy of a secret goes back only where the file holds that copy now, and
  only while the document still holds the secret it copies. A copy whose key was renamed, that moved
  to another list item, or whose secret changed or was removed, is refused.
- An alias or merge key (`<<`) that reads a placeholder where its secret is not is refused, naming
  its line. So is a mapping key that is a placeholder, or an alias of one.
- A secret written with an explicit YAML tag (`!!int 0x1F`, `!!binary ...`) goes back with its tag.
- A placeholder that carries an anchor (an alias reads it) makes core write the document out again as
  it reads it, so quotes and spacing may change.
- An account or a provider entry whose address changes does not keep its secrets. The address is the
  scheme, host and port of an item's `base_url` (also in its `settings`, and any key whose name ends
  in `base_url`) and `proxy_url`, or of an entry's `base-url` and `proxy-url` in a `config.yaml`. When
  an item's address is not the one the file holds for it now (also when an address is added or
  removed), a placeholder anywhere in the item (its key, its headers, its `settings`) is refused
  (422 `refused`, naming the line), so a kept secret never goes to a new address: write the secret
  itself in the item, together with the new address. A placeholder moved into an item whose address
  differs from the one it came from is refused the same way. Another path, another letter case in
  the host, or the default port written out is not a change. The file's own top-level `proxy_url` is
  not an item's address.

A placeholder is accepted only while the file still holds that secret and core has not restarted
(placeholders are keyed hashes with a key core picks at start); otherwise the call is 409 `conflict`.

### Settings

A setting's name is its key in `config.json`, and its value is in the same unit as there. `GET
/settings/schema` lists every one, `pluxy settings list` prints them, and the panel's settings pages
show each name under its row. A `PATCH` takes the settings nested as in the file; a `GET` always
shows each one, with its default when the file does not set it, except where the table says
otherwise.

| Setting | Values |
| --- | --- |
| `routing.strategy` | `round-robin`, `weighted`, `fill-first`, `least-active` or `soonest-reset` (default; a CLIProxyAPI `config.yaml` stores `weighted` as `weighted-round-robin`), or a [package's strategy](protocol.md#routing-strategies-and-virtual-models) as `<package>/<strategy>`, which a `PATCH` takes only while a package that is turned on offers it (`GET /routing/strategies` lists them) |
| `routing.session_affinity.enabled` | `true` (default) or `false` |
| `routing.session_affinity.ttl_ms` | Milliseconds a quiet conversation keeps its account, 1000 to 30 days (default `3600000`). In a JSON config a `PATCH` of it is refused while session affinity is off |
| `routing.force_model_prefix` | `true`: an account with a `prefix` serves its models only under the prefix |
| `routing.max_attempts` | Most upstream tries per request, counting the first; `0` (default) is no fixed limit |
| `routing.max_accounts` | Accounts one request may try in a round; `0` (default) is no limit |
| `routing.max_wait_ms` | Milliseconds one request may wait for a blocked account, 0 to 30 days (default `0`) |
| `routing.request_retry` | Rounds a request may run after its first, 0 to 1000. `GET` shows `null` while the config leaves rounds to core's own rules; `null` in a `PATCH` sets that back |
| `routing.disable_cooling` | `true`: failures leave no cooldown |
| `routing.transient_error_cooldown_ms` | Milliseconds a failing upstream cools down: `0` (default) for core's own backoff, `-1` for none, up to 30 days |
| `routing.quota_response_mode` | `usage-limit` (default) or `retryable` |
| `routing.nonstream_keepalive_ms` | Milliseconds between the blank lines that keep a reply that is not streamed open, except while an attempt is in flight that another account could still take over from; `0` turns them off, up to 30 days (default `15000`) |
| `routing.pause_provider_after` | Failures in a row of one provider's upstream after which pluxy pauses it; `0` never pauses (default `5`) |
| `routing.max_provider_attempts` | Attempts one request makes in a round that fail at one provider's upstream; `0` is no limit (default `3`) |
| `routing.quota_refresh_ms` | Milliseconds an account's usage reading may age before core reads it again; `0` never reads it, up to 30 days (default `1800000`) |
| `routing.explain` | `true` (default): replies carry the `X-Pluxy-*` headers and the `pluxy` member of errors |
| `routing.timeouts.header_ms`, `routing.timeouts.idle_ms`, `routing.timeouts.total_ms` | Default upstream timeouts of every account in milliseconds, up to 30 days; `0` turns a limit off. `GET` shows only those the config sets (core's own are `60000`, `300000` and `600000`, and a request that is not streamed has no `header_ms` limit on its last attempt unless one is set) |
| `logs.to_file` | `true` or `false` (default) |
| `logs.max_total_size_mb` | Megabytes the log files may take; `0` (default) is no cap, up to `1048576` |
| `logs.request_log` | `true` or `false` (default) |
| `logs.error_logs_max_files` | How many error logs are kept; `0` keeps all, up to `1000000` (default `10`) |
| `usage.enabled` | `true` (default) or `false` |
| `usage.max_events` | Requests the usage record keeps in memory, 1 to `200000` (default `10000`) |
| `usage.max_age_ms` | Milliseconds the usage record keeps a request in memory, up to 30 days (default `86400000`) |
| `usage.keep_days` | UTC days of usage day files kept; `0` keeps everything, up to `1000000` (default `90`) |
| `models.catalogue_refresh` | `true` (default) or `false`: whether core refreshes the models.dev catalogue in the background |
| `models.prices` | Prices a person enters for models, in US dollars per million tokens: an object keyed by model name, each `{"input", "output"}` with optional `cache_read`, `cache_write` and `reasoning` ([config.md](config.md#models)). A `PATCH` replaces the whole object; `{}` or `null` removes it. A rate below 0 or above 1000000, a name given twice (case and a leading `models/` do not matter), or more than 1000 models is 400 `invalid_request`. `GET` always shows the object |
| `update.check` | `true` (default) or `false`: whether core checks once a day for a newer pluxy release ([Updating pluxy](#updating-pluxy)) |
| `packages.update_check` | `true` or `false` (default): whether core checks registries once a day for package updates and revocations |
| `packages.auto_update` | `true` or `false` (default): whether core installs verified package updates after the daily check |
| `tools.env` | Environment variables that say where a coding tool keeps its settings, for a core that does not see the shell the tools run in: an object of variable name to value, from `CLAUDE_CONFIG_DIR`, `CODEX_HOME`, `XDG_CONFIG_HOME`, `PI_CODING_AGENT_DIR`, `PI_CONFIG_DIR`, `OMP_PROFILE`, `PI_PROFILE`, `HERMES_HOME`, `GROK_HOME`, `GEMINI_CLI_HOME`, `CRUSH_GLOBAL_CONFIG` and `T3CODE_HOME` (see [Connect and disconnect a coding tool](#connect-and-disconnect-a-coding-tool) for what each moves). A value wins over core's own environment. It is an absolute path (`~/` is the home folder for `PI_CODING_AGENT_DIR` and `T3CODE_HOME`), except `PI_CONFIG_DIR`, a folder name inside the home folder, and `OMP_PROFILE` and `PI_PROFILE`, profile names; anything else is 400 `invalid_request`. A `PATCH` replaces the whole object; `{}` removes it. Only pluxy's JSON config can hold it |
| `drop_policy` | `report` (default) or `reject`: what happens to a request that would lose part of itself in translation |
| `token_count_estimate` | `true` (default) or `false` |
| `proxy_url` | The outbound proxy of every account without its own, shown with `redacted` in place of a user name and password; `""` removes it. Sending the value back as shown keeps the password. Moving it to another proxy (also by `PUT /config`, or `requests.proxy-url` in a `config.yaml`) is refused (422 `refused`, naming the accounts) while an account without a proxy of its own keeps a key or secret and uses a plain `http://` address, since the new proxy would see them in clear text; an `https://` account only passes through the proxy as a tunnel, so it does not stop the move |
| `trusted_proxies` | IP addresses and CIDR ranges of proxies in front of core. A listed proxy's `X-Forwarded-For` (or `X-Real-IP`) decides where a call comes from, so a proxy that forwards `127.0.0.1` makes its calls count as from this computer (see [Where a call comes from](#where-a-call-comes-from)): list only proxies you run. Core takes no client address from the `X-Forwarded-For` or `X-Real-IP` of a connection it sees `tailscaled` pass on. `[]` removes the key |
| `cors.allowed_origins` | Origins that may call the client API from a browser, each `scheme://host[:port]` or `"*"` ([config.md](config.md#cors)); `[]` removes the key |
| `extensions.<id>.model_alias`, `extensions.<id>.excluded_models` | Per extension ID (`publisher/name`): `model_alias` entries take `name` and `alias`, with optional `fork`, `display_name` and [`force_mapping`](config.md#force_mapping); `excluded_models` is a list of model name patterns. `GET` lists only extensions with either list set. A list sent replaces it, `[]` removes it, and `null` for an ID removes both |
| `payload` | The payload rules, all five lists at once; absent when there are none. `null` or `{}` removes them |
| `management_allow_remote` | `true` or `false` (default): whether the management API also answers computers other than the one core runs on. A change applies at once |
| `listen` | The address core serves on, as `host:port`; the host may be empty or `0.0.0.0` for every address. A new address must be an address and a port on a host this computer has (else 400). When core opened its own listener and the new port is free on this computer, core opens the new address, writes it to the file and closes the old one at once, and the coding tools that were set up for the old address show in `stale_clients` (409 `conflict` when the address cannot be opened). Otherwise (core runs on a listener another program handed it, or the new address is on a port core already answers on) the address is written to the file and used after a restart, which `POST /restart` does when `can_restart` is `true`; until then `GET` shows the running address as `listen` (the port core picked, for a config that listens on port 0) and the new one as `listen_after_restart`. It has no default, so `null` is refused |
| `tls.enable`, `tls.cert`, `tls.key` | HTTPS for `listen`. When `enable` would be `true`, `cert` and `key` must both be set and load as a certificate and key pair (else 400; relative paths are relative to the config file's folder); turning it off needs no files. A change is written to the file and used the next time core starts; until then `GET` shows the running TLS as `tls` and the new one as `tls_after_restart` |

`GET` also shows `from_this_computer` (`true` when the call came from the computer core runs on),
`hash`, `listen_after_restart`, `tls_after_restart`, `can_restart` (`true` when `POST /restart` can restart
core in place) and `stale_clients` (coding tools on core's machine that are not set up for the address core answers
on, each with `id`, `name`, `config`, `can_connect` and `connected_by_pluxy`; left out when none); a `PATCH`
that names one is refused.

A name that is not a setting is refused with the close names, such as `there is no setting
"routing.max_wait": did you mean routing.max_wait_ms?`. The names an earlier version took
(`routing.retry.max-retry-interval`, `observability.logs.logging-to-file`, `proxy-url`,
`model_names` and the others) are refused with the name that replaced them, and the unit when it
changed: `routing.max_wait_ms`, `routing.transient_error_cooldown_ms` and
`routing.session_affinity.ttl_ms` count milliseconds where those counted seconds or took a duration
such as `1h`.

In a `config.yaml` each setting is written to its CLIProxyAPI key, the `yaml` of `GET
/settings/schema`: when the file has only the older, top-level spelling of a key (such as
`max-retry-interval`), that one is changed. `routing.max_wait_ms` and
`routing.transient_error_cooldown_ms` are written in whole seconds there, so a value that is not a
whole number of seconds is refused with 409 `conflict`, and `routing.session_affinity.ttl_ms` as a
duration such as `2h`. A setting with no `yaml` cannot be written to a `config.yaml`: a `PATCH` that
sets it there is refused with 409 `conflict`, and `null` for it changes nothing there
(`extensions.<id>` uses CLIProxyAPI's own key names in such a file).

Window ignition moved out of core into the package Keep the prompt cache warm
(`pluxy/cache-keeper`): a `PATCH` that names `routing.ignition`, with any value and in either kind of
config, is refused with 400 `invalid_request`, and the message names the package and its settings.
Those change through `PATCH /extensions/{id}/config`. How core moves an old `routing.ignition` into
the package is in [`docs/config.md`](config.md).

What each setting does is in [`docs/config.md`](config.md).

## Client keys

A client key is what a coding tool sends to the client API. A key has an `id` (a keyed hash, stable
across restarts, kept with the key in `state/key-id.key` beside the config), a `masked` form and an
optional `label`.

| Call | What it does |
| --- | --- |
| `GET /client-keys` | `{"keys": [{"id", "masked", "label"?, "source"?}]}`. `masked` keeps a key's first and last two characters; a key shorter than 8 characters is hidden whole. On a device linked to a home, the home's keys follow its own, with `source` `home` ([link.md](link.md#keys-a-home-shares)) |
| `POST /client-keys` | Adds a random client key (`sk-` and 26 random characters). An optional body `{"label": "..."}` names it. 201 with `{"key": {...}, "value": "<the key>"}` |
| `POST /client-keys/{id}/reveal` | 200 with `{"key": {...}, "value": "<the key>"}`: the key itself, to point a tool at core with it. Like every management call it needs the management key and, unless `management_allow_remote` is on, a caller on this machine. Core logs that the key was shown, with its ID and the caller's address, never the key. 404 `not_found` for an ID no key has |
| `PATCH /client-keys/{id}` | `{"label": "..."}` names a key; `""` or `null` removes the name. 200 with the key as stored. 404 for an ID no key has; 422 `refused` when a `config.yaml` sets the label through a YAML alias or merge key (`<<`), which core cannot change in place |
| `DELETE /client-keys/{id}` | Removes the key and its label: 204. 404 for an ID no key has; 409 for the last key, since core refuses a config without client keys |

On a device, `POST /client-keys/{id}/reveal`, `PATCH` and `DELETE` of a key from its home answer
409 `conflict`, with a message that names the home; the same goes for its quota keys.

A label is trimmed, one line, at most 64 characters, and never a client key, a quota key, an agent
key or the management key (400 `invalid_request` otherwise). The labels are kept in the config file as `client_key_labels`,
keyed by the key's `id`; usage events record the label a key had at request time. `GET /config` shows
them, since labels are not secrets. A label edited into the file by hand that is not valid (not one
line of at most 64 characters), or that is a client key, a quota key, an agent key or the management
key, makes core refuse the file.

### Quota keys

A quota key reads the quota of pluxy's accounts and nothing else: core takes it only on
[`GET /v0/quota`](#quota-for-outside-tools). Every other client route answers it as a wrong client
key (401, counted toward blocking a client as any wrong key is), and the management API answers it
as a wrong management key. What a quota key sees: for each account that is turned on and has a
quota reading, its public ID, its label (or its name, often an email address, when it has no
label), its provider, its plan and its limits. It is for an outside tool, such as T3 Code, that shows quota but should
never spend or change anything. Quota keys are kept in the config file as `quota_keys`
([config.md](config.md)), apart from `client_keys`; their labels are kept with the client keys'
labels in `client_key_labels`, by the key's `id`.

| Call | What it does |
| --- | --- |
| `GET /quota-keys` | `{"keys": [{"id", "masked", "label"?, "source"?}]}`, as `GET /client-keys` lists client keys, with a home's keys on a device |
| `POST /quota-keys` | Adds a random quota key (`pq-` and 26 random characters). An optional body `{"label": "..."}` names it, as for a client key. 201 with `{"key": {...}, "value": "<the key>"}` |
| `POST /quota-keys/{id}/reveal` | 200 with `{"key": {...}, "value": "<the key>"}`. Core logs that the key was shown, with its ID and the caller's address, never the key. 404 `not_found` for an ID no quota key has |
| `PATCH /quota-keys/{id}` | `{"label": "..."}` names a quota key; `""` or `null` removes the name. 200 with the key as stored. 404 for an ID no quota key has |
| `DELETE /quota-keys/{id}` | Removes the key and its label: the tool that reads with it gets 401 from then on. 204. 404 for an ID no quota key has. The last quota key can go: a config needs none |

### Agent keys

An agent key reaches pluxy's agent tools over HTTP, at [`POST /mcp`](#agent-tools-over-http), and
nothing else: every other client route answers it as a wrong client key (401, counted toward
blocking a client as any wrong key is), and the management API answers it as a wrong management
key. It is for a coding agent on another computer, or in a sandbox, that cannot run
[`pluxy mcp`](cli.md#pluxy-mcp) on core's computer. Agent keys are kept in the config file as
`agent_keys` ([config.md](config.md)), apart from client keys and quota keys; their labels are kept
with the client keys' labels in `client_key_labels`, by the key's `id`. They belong to one pluxy: a
home does not share them with its devices. Like the client keys and the management key, they are
left out of the config history, and restoring a version keeps the agent keys in use now.

| Call | What it does |
| --- | --- |
| `GET /agent-keys` | `{"keys": [{"id", "masked", "label"?}]}`, as `GET /client-keys` lists client keys |
| `POST /agent-keys` | Adds a random agent key (`pa-` and 26 random characters). An optional body `{"label": "..."}` names it, as for a client key. 201 with `{"key": {...}, "value": "<the key>"}` |
| `POST /agent-keys/{id}/reveal` | 200 with `{"key": {...}, "value": "<the key>"}`. Core logs that the key was shown, with its ID and the caller's address, never the key. 404 `not_found` for an ID no agent key has |
| `PATCH /agent-keys/{id}` | `{"label": "..."}` names an agent key; `""` or `null` removes the name. 200 with the key as stored. 404 for an ID no agent key has |
| `DELETE /agent-keys/{id}` | Removes the key and its label: the agent that uses it gets 401 from then on. 204. 404 for an ID no agent key has. The last agent key can go: a config needs none |

## Management key

| Call | What it does |
| --- | --- |
| `POST /management-key/rotate/stage` | Makes a new management key and keeps it in memory only: one at a time (another stage replaces it), for 10 minutes, and not across a restart. The old key keeps working and the config file is not touched. The reply is the only place the new key is shown. Replies `{"value": "<new key>", "config": "<absolute path of the config file core runs on>"}` |
| `POST /management-key/rotate/commit` | `{"value": "<staged key>"}`: writes a bcrypt hash of the staged key to the config file and puts the key into use; the old key stops working. 204. The key already in use also answers 204 and changes nothing, so a commit sent again after a lost reply is safe. Any other value (wrong, replaced, older than 10 minutes, or staged before a restart) is 409 `conflict` and changes nothing |
| `POST /management-key/rotate` | A new management key in one step, its bcrypt hash written to the config file at once: the old key stops working as the reply is sent. Replies `{"value": "<new key>"}`. A reply lost on its way leaves the caller with neither key, so a caller that can should use the two calls above |

### Opening the panel signed in

The desktop app opens the web panel of the pluxy it runs itself already signed in, so the person is
not asked for the management key. No key goes into the address the browser opens: the app asks core
for a sign-in code, opens `http://127.0.0.1:<port>/panel/#sign-in=<code>`, and the panel takes the
code out of the address before it draws anything and trades it for core's local key. The code is
after `#`, so the browser never sends it to core, and it stops working once it is traded or after a
minute, whichever comes first. The panel keeps the key the way a sign-in without "Remember on this
device" keeps the management key, for that browser tab only, and the key stops working when core
stops. A key the browser remembered from an earlier sign-in is left as it is.

| Call | What it does |
| --- | --- |
| `POST /panel/codes` | Makes a sign-in code for the panel: `{"code": "<code>", "expires_at": "<time>"}`, the time a minute away. It takes only core's local key, the key the desktop app uses for the core it runs, and only in a call from this machine (403 `local_only` otherwise): a call with a management key is 403 `local_key_only`, because the local key the panel gets for a code outlives a rotation of the management key. Core keeps a SHA-256 digest of each code, never the code, in memory only, and at most 16 at a time: a seventeenth pushes out the oldest |
| `POST /panel/sign-in` | `{"code": "<code>"}` and no key: replies `{"key": "<core's local key>"}` with `Cache-Control: no-store`, and the code stops working. Core takes a code only from the panel of this core, opened in a browser on this computer: the call must come from a loopback address and from this machine as [above](#where-a-call-comes-from), name a loopback address or `localhost` as its `Host`, and carry an `Origin` that is this core's own address (`http://`, or `https://` with TLS on, then the `Host`); otherwise 403 `local_only`, which leaves the code as it was. Core also looks up which user owns the connection's socket (on Windows, the user of the program that opened the connection) and takes the code only when that is the user core runs as: a call from a program of another user, or one whose socket core cannot find (such as, on macOS and Windows, a client that closed its sending side after the request; on Linux such a socket still names its owner), or, on Windows, from a program whose user core may not read, is refused the same way, with a message that says which of the two it was (the other refusals say the call must come from the panel, in a browser on this computer). A code that is wrong, already traded or more than a minute old is 401 `unauthorized` and counts on a count of its own for sign-in codes, not on the count of wrong management keys ([Wrong keys](#where-a-call-comes-from)): five in a row block further sign-in codes from this machine for 10 seconds (403 `blocked`, with `Retry-After: 10`) and a right code clears the count. Calls with a key, core's local key included, are never blocked by wrong codes, and wrong keys do not block sign-in codes. No code at all is 401 and does not count |

## Setup

Core scans the machine it runs on and proposes what to install. Nothing is installed until asked.

`first_run` starts true on a core with no `state/setup.json` that has no installed packages, no
accounts and no credential files. Core keeps it in `state/setup.json`, and it stays true until
`POST /setup/done`. Core scans on its own only at a first run's start with no kept scan; otherwise
only on `POST /setup/scan`.

| Call | What it does |
| --- | --- |
| `GET /setup` | The last scan, at once (it is kept on disk): `first_run`; `scanning`; `scanned_at`; `found`; `picks` (see below); `pools` (see below); and `registries`, how many extension registries core reads (0 when it has neither a bundled registry nor any in `packages.registries`); `update_check`, the value of `packages.update_check`; and `update_check_asked`, true once setup has recorded an answer to the question whether core should check for updates (`POST /setup/apply` with `update_check`); and `skipped`, the setup steps a person chose to skip (`POST /setup/skip`), a subset of `switch`, `install`, `accounts`, `tools` in that order, `[]` when none; during the first run setup opens the first step that is neither done nor skipped, and after it the first step that is not done, skipped or not |
| `POST /setup/scan` | Looks again. Returns at once with `scanning: true`; read `GET /setup` until it is false (each probe has 4 seconds) |
| `POST /setup/apply` | `{"picks": ["pluxy/claude", ...], "allow_unverified": false, "consents": [{"id": "acme/themes", "version": "1.2.0", "expect_sha256": "..."}], "update_check": true}`: installs and enables each pick, as `POST /packages` does with `enable` set. Give at least one pick or `update_check`; with neither the call is 400 `invalid_request`. `update_check` (`true` or `false`) writes `packages.update_check` and records in `state/setup.json` that setup has asked; core applies it before the picks, and with it `picks` may be empty or left out. A request that names a provider pick also marks as passed over every provider pick that was `suggested` at that moment, is not installed and is not in the request (see `picks`). Picks that come with pluxy ([protocol.md](protocol.md#trust-tiers)) need no `allow_unverified`. `consents` agrees to install single unverified picks, each with the gate it showed: `id` (one of `picks`, at most one consent per id), `version` (the gate's `version`; optional, a valid version) and `expect_sha256` (the gate's `sha256`, 64 lowercase hex characters). A pick with a consent installs as `POST /packages` does with `allow_unverified`, `version` and `expect_sha256` set, so only the release the person was shown is installed; if its package has changed since the gate (the registry offers other files, a folder's contents differ), the pick's result is `error` with a message saying so, and nothing of it is installed. A pick without a consent installs as before, with the request's `allow_unverified`, which stays for older clients and is not tied to any digest. A consent that breaks these rules makes the whole call 400 `invalid_request` before any pick is installed. Replies `{"results": [{"id", "status", "package", "error", "gate"}]}`, one result per pick, `status` being `done`, `error`, or `unverified` with the `gate` of the consent gate (see `POST /packages`); one failure does not undo the others. When the call had `update_check`, the reply also has `update_check`, the value of `packages.update_check` now; `results` is `[]` when there were no picks |
| `POST /setup/skip` | `{"step": "install"}`: records that the person skipped a setup step, in `state/setup.json`, so setup does not open it again on a resume. `step` is one of `switch`, `install`, `accounts`, `tools`; any other value, an empty one or a missing one is 400 `invalid_request` with the valid names in its message. Skipping a step twice is not an error and records it once. Replies with the whole setup, as `GET /setup` does, `skipped` included |
| `POST /setup/done` | Ends first run: `{"first_run": false}` |
| `POST /setup/import` | Brings a CLIProxyAPI setup on core's machine across; see [Import](#import) |
| `POST /setup/switch` | Moves from a CLIProxyAPI setup on core's machine to pluxy: imports it, stops it and answers on its address; see [Switch from CLIProxyAPI](#switch-from-cliproxyapi) |
| `POST /setup/switch/back` | Undoes the switch; see [Switch from CLIProxyAPI](#switch-from-cliproxyapi) |
| `GET /setup/clients/{tool}/paste` | What to paste into a coding tool's config to point it at this core; see [Client paste text](#client-paste-text) |
| `POST /setup/clients/{tool}/connect` | Points a coding tool on core's machine at core; see [Connect and disconnect a coding tool](#connect-and-disconnect-a-coding-tool) |
| `POST /setup/clients/claude-code/models` | The models core would give Claude Code's tiers, start and subagent for the settings a caller read; see [Connect and disconnect a coding tool](#connect-and-disconnect-a-coding-tool) |
| `POST /setup/clients/{tool}/disconnect` | Puts back what `connect` changed and removes the key it made; see [Connect and disconnect a coding tool](#connect-and-disconnect-a-coding-tool) |
| `POST /setup/clients/{tool}/agent-tools` | `{"on": true}` or `{"on": false}`: adds pluxy's agent tools to a tool pluxy connected, or whose settings point at this pluxy, or takes them out; see [Agent tools](#agent-tools) |
| `POST /setup/sign-ins/{from}/use` | Moves a sign-in found on core's machine into pluxy and points its tool at core; see [Use a sign-in found on this computer](#use-a-sign-in-found-on-this-computer) |
| `POST /setup/clients/{tool}/test` | Sends one small request through core's own client API the way the coding tool would; see [Test a coding tool](#test-a-coding-tool) |

`found`:

```json
{
  "clients": [
    {"id": "claude-code", "name": "Claude Code", "installed": true, "version": "2.4.1",
     "config": "~/.claude/settings.json", "state": "not-configured"}
  ],
  "sign_ins": [
    {"provider": "pluxy/codex", "from": "codex", "label": "Codex is signed in on this computer", "movable": true}
  ],
  "imports": [
    {"kind": "cliproxyapi", "config": "~/cliproxyapi/config.yaml", "auth_dir": "~/.cli-proxy-api", "accounts": 7,
     "address": "127.0.0.1:8317", "running": {"pid": 4242, "unit": "cliproxyapi.service"},
     "last_import": {"at": "2026-11-20T08:30:05Z", "brought": 31, "changed": 3, "not_brought": 6}}
  ],
  "core": {"listen": "127.0.0.1:8317", "reachable_from_network": false, "os": "linux"}
}
```

`core.os` is the system core runs on (`linux`, `darwin` or `windows`), so a client can show a command in the
shell that system has. On `windows`, core names a file under the user's folder as `%USERPROFILE%\...`, in `config` here and in the
paths of the paste text and of `connect` and `disconnect`, where other systems have `~/...`.

`GET /setup` adds to each client `can_connect` (core can write its settings itself: every one of the
twelve, unless `refused` or `unchecked`) and `connected_by_pluxy` (core connected it and keeps the file as it
was); both are left out when false. It also adds `agent_tools`: `on` when core added `pluxy mcp` to the
tool ([Agent tools](#agent-tools)), whoever connected it, `off`, or `unsupported` for a tool core cannot add it to (all but
`claude-code`, `codex`, `opencode`, `pi`, `gemini-cli` and `kilo`).

`clients` lists twelve coding tools: `claude-code`, `codex`, `opencode`, `pi`, `omp`, `claude-desktop`,
`grok-build`, `hermes`, `gemini-cli`, `aider`, `crush` and `kilo`. Gemini CLI, Aider, Crush and Kilo CLI count
as installed when `gemini`, `aider`, `crush` or `kilo` is on core's `PATH` or in `~/.local/bin`. On macOS core also looks for each tool's program in `/opt/homebrew/bin` and
`/usr/local/bin`, whatever `PATH` it started with (an app opened from Finder or the Dock gives its core only
`/usr/bin:/bin:/usr/sbin:/sbin`), and its version check runs with those folders on `PATH`. Claude Desktop counts as installed when its app is found: `Claude.app` on macOS, and on
Windows its `Claude-3p` data folder, its MSIX package folder or its `AnthropicClaude` folder under
`%LOCALAPPDATA%`. A client's `state` is:

- `not-configured`. Core reads each tool's file through the tool's add-on (the program `connect` runs), so until that
  add-on is installed every tool reads `not-configured`, and `unchecked` while it is turned off, revoked or changed on
  disk or when it fails to run. A tool whose own folder does not exist yet (it has not run on the machine) reads
  `not-configured` too.
- `configured`: it points at this core, at core's address with its scheme and port. For a core
  listening on every interface such as `0.0.0.0`, a loopback address or an address of core's machine
  on that port also counts (such as the one the panel was reached by), of the listener's family (IPv4
  for `0.0.0.0`, IPv6 for `::`) or of either family when the listener takes both, as Go's does where
  the system allows it; `localhost` counts only then. When core's own address is not known, no address
  counts.
- `needs-update`: the tool's files hold pluxy's setup but it is not complete or not current. Two cases that look
  like something else: a Pi whose `settings.json` lists only the plugin folder an earlier pluxy named
  (`./pluxy-cliproxyapi-provider`), and an OpenCode file that holds `providers.pluxy` (OpenCode 2's own form of the
  provider), where `connect` refuses to write until it is removed.
- `refused`: a file the desktop app's writer for that tool would refuse to change (for a tool read
  through its add-on, the add-on's own refusal). The pick that would
  write that tool's config is not suggested.
- `unchecked`: a tool read through its add-on when the add-on cannot be run (see `not-configured`).
  Core cannot then say whether the tool points at this core.

`sign_ins` only says a sign-in exists; core reads no token from it until someone asks it to
[use the sign-in](#use-a-sign-in-found-on-this-computer). `movable` is true for a sign-in core can
take over that way (Codex's `~/.codex/auth.json`); Claude Code's is only pointed out. On macOS, Claude
Code keeps its sign-in in the Keychain, which core does not read, and writes `~/.claude/.credentials.json`
only when the Keychain refuses it. There core also counts Claude Code as signed in when its own config
(`~/.claude.json`, or `~/.claude/.config.json` when that exists) names the account it signed in with
(`oauthAccount`), and says so in the label: "Claude Code is signed in on this computer, in the macOS
Keychain, which pluxy does not read". Once a scan has run, `GET /setup` looks for these files again on
each call.

`imports` lists the CLIProxyAPI setups of the user core runs as: those a running CLIProxyAPI program
uses (its `-config`, or `config.yaml` in its working folder; on Linux and macOS), those a user service in
`~/.config/systemd/user` or a launch agent in `~/Library/LaunchAgents` (an XML property list) starts,
EasyCLIProxyAPI's folder named by its start-at-login entry, and
`~/cliproxyapi`, `~/CLIProxyAPI` and `~/.cli-proxy-api`. Only a config inside the user's home folder
counts, so a CLIProxyAPI that Homebrew installed and runs on its own config in Homebrew's `etc` folder is not listed. `accounts` is how many accounts an import would bring: one for each API key of the config's
provider sections and one for each sign-in in the auth folder (a Codex file that also holds a
ChatGPT sign-in has two). `address` is where that setup answers by its config (`:8317` is every network address).
`running` is there while a CLIProxyAPI program runs that setup, read again at each `GET /setup`:
its `pid`, the systemd `unit` it runs in (`system` when that is a system service), on macOS the
label of the launch agent that started it as `unit`, or the desktop `app` that started it. `switched` is there while pluxy has taken that setup's place (`POST
/setup/switch`): `at`, `address` and `before`, the address pluxy answered on before.

An import's `last_import` is there once core has brought that setup across (`POST /setup/import`
without `dry_run`): `at`, the time the last such import ended, and `brought`, `changed` and
`not_brought`, the number of rows in each list of its report. A row is a key of the config or a file of
the auth folder, so the numbers do not count accounts. Core keeps the record in `state/setup.json`,
by the config file's path.

`picks`, in the order to show them:

```json
[
  {"id": "pluxy/claude", "kind": "provider", "title": "Claude", "summary": "Claude subscriptions and API keys",
   "installed": false, "suggested": true, "because": "Claude Code is installed on this computer"}
]
```

`suggested` is true only for a pick that something found on the machine points to. A provider pick (an
account kind such as Claude or Codex) is pointed to by its tool being installed or by a sign-in found
there (`~/.claude/.credentials.json`, Claude Code's config on macOS, or `~/.codex/auth.json`); `because` says which ("Claude Code is
installed and signed in on this computer", "Claude Code is installed on this computer" or "Claude Code
is signed in on this computer"). A pick that sets up a tool, the add-on of any of the twelve tools
`connect` takes, is pointed to by the tool being installed (unless that tool's config is in state
`refused`). A machine where nothing was found gets the same list
with nothing suggested.

A provider pick the person passed over has `declined: true` and `suggested: false`, and no `because`.
It keeps its place in `picks`, so a UI can show it lower without moving the others. Core marks a
provider pick as passed over when `POST /setup/apply` names at least one provider pick and the pick was
`suggested`, not installed and not in that request. A pick named in a later request is no longer passed
over, and an installed pick is never shown as passed over. Picks that set up a tool are never passed over by a provider
pick, and a request with no picks (the update check alone) passes over nothing. Core keeps the list in
`state/setup.json`.

`pools` says how the accounts in service are grouped for routing (see [architecture.md](architecture.md#routing-accounts-and-usage)):
one entry for each provider extension and kind of credential among them, sorted by `provider`, then
`kind`; `[]` when there are no accounts in service.

```json
[
  {"provider": "pluxy/claude", "kind": "api_key", "accounts": ["claude-key-1", "claude-key-2"]},
  {"provider": "pluxy/claude", "kind": "oauth", "accounts": ["claude-a"]}
]
```

`accounts` are the account IDs in that pool, highest `priority` first and otherwise in the order core
lists accounts. `kind` is the account's `credential.kind` (`oauth` for a sign-in, `api_key`, or an
extension's own), and empty for an account with no credential. A pool with one account is one a second
account of the same kind would share the work with.

### Client paste text

`GET /setup/clients/{tool}/paste` replies:

| Field | Meaning |
| --- | --- |
| `tool` | The tool's canonical ID, whatever name the call used |
| `name` | The tool's name |
| `base_url` | The address a program uses to reach core: core's own, for a caller on core's machine, and the address the caller reached core by (from its `Host` header and whether the connection is TLS) for a caller on another machine |
| `key` | `<client-key>`, or with `key_id` `<client-key:ID (MASKED)>`: never a key's value |
| `files` | Each file to write: `path` (from the home folder) and `content` |
| `note` | What the files need besides themselves; left out when empty |
| `model` | The model the files name for the tool to start with; left out when no model was asked for and core serves none (the files then hold `<model-id>`) |
| `models` | The chat models core serves now that the tool can start with, to choose `model` from: embeddings, image, audio and other models that do not answer chat are left out, and so are names the tool cannot hold (for Claude Desktop, any but Claude model names) |
| `model_groups` | `models` by the extension that serves each, as `{"extension","models"}`, sorted by extension |

`{tool}` is the tool's ID (any of the twelve `connect` takes: `claude-code`, `codex`, `opencode`, `pi`,
`omp`, `claude-desktop`, `grok-build`, `hermes`, `gemini-cli`, `aider`, `crush`, `kilo`) or another name
for it (`claude`, `oh-my-pi`, `codex-cli`, `grok`, `hermes-agent`, `gemini`, `kilo-cli`, `kilocode`, or a
setup package's ID such as `pluxy/pi-setup`, with the `/` written `%2F`), in any letter case. Every
tool's text names a model: Claude Code's `model` and its three `ANTHROPIC_DEFAULT_OPUS_MODEL`,
`ANTHROPIC_DEFAULT_SONNET_MODEL` and `ANTHROPIC_DEFAULT_HAIKU_MODEL` settings, Codex's `model`, and the
model each other tool starts with. The text is what a first `connect` of the tool writes, for a tool
with no settings yet: for a tool that has some, merge it into them.

Optional query parameters:

- `key_id`: a client key ID from `GET /client-keys`; the placeholder then names that key.
- `model`: the model the tool starts with (trimmed, at most 240 characters of valid UTF-8, no control
  characters, else 400 `invalid_request`). It is a chat model core serves, else 422 `refused` ("pluxy
  does not serve ...: pluxy model list shows the models it serves"); for `claude-code` it may also be
  one of the aliases Claude Code resolves itself (`opus`, `sonnet`, `haiku`, `fable`, `best`,
  `opusplan`), and a served model or one of those with Claude Code's `[1m]` suffix. For
  `claude-desktop`, a served model whose name is not a Claude one (it holds none of `claude`,
  `anthropic`, `sonnet`, `opus`, `haiku`, `fable` and `mythos`) is 422 `refused` too, and the message
  says how to give it a Claude name: an alias on the account that serves it. Without `model`, core chooses the best match among the
  models `GET /models` lists (sorted by name): a model made for the tool (for Claude Code, one whose
  name holds `claude-opus`, `claude-sonnet` or `claude`; for Codex, `codex` or
  `gpt-`), else the most capable chat model (not an embedding, image, audio, speech, moderation or
  realtime model, and not one whose listed `generation_methods` name neither `generateContent` nor
  `streamGenerateContent`): a name with a top-tier word (`fable`, `opus`, `pro`, `max`, `ultra`,
  `large`) before one with none, and both before one with a small-tier word (`mini`, `nano`, `lite`,
  `flash`, `fast`, `haiku`, `small`, `tiny`, `micro`, `air`), then the highest version number. A tool with a provider of its own takes the best match among the models that
  provider's extension serves (Claude Code and Claude Desktop: `pluxy/claude`; Codex: `pluxy/codex`; Grok
  Build: `pluxy/xai`; Gemini CLI: `pluxy/gemini`), and only when that extension serves no chat model does it take the best match among
  all the models. OpenCode, Pi, Oh My Pi, Hermes, Aider, Crush and Kilo CLI have no provider of their own. Where core knows which
  accounts serve each model (connect and paste do; a name list alone does not), a tool that takes the best match among
  all the models first keeps to the provider whose chat models the most accounts serve (on a tie Claude, Codex, xAI,
  Antigravity, then the others by extension ID). When core serves no chat
  model, `model` is left out and the files hold `<model-id>`.

Errors: 400 `invalid_request` for a caller on another machine whose `Host` header core cannot use.
404 `not_found` for a tool core has no text for, and for a `key_id` core does not hold.

### Connect and disconnect a coding tool

`POST /setup/clients/{tool}/connect` points the tool, on core's machine, at core, with core's own
address, a client key made for the tool and the models the tool starts with, in one call: the panel's
and the desktop app's Connect buttons and `pluxy tool connect` all make it. `{tool}` is one of the
twelve `found.clients` lists. Core does not write the tool's files itself: it runs the tool's add-on,
the same program the desktop app runs to connect it (`pluxy/claude-code` for `claude-code`,
`pluxy/codex-setup` for `codex`, `pluxy/opencode`, `pluxy/pi-setup`, `pluxy/omp-setup`,
`pluxy/claude-desktop`, `pluxy/grok-setup` for `grok-build`, `pluxy/hermes-setup` for `hermes`,
`pluxy/gemini-setup` for `gemini-cli`, `pluxy/aider-setup`, `pluxy/crush-setup` and `pluxy/kilo-setup` for `kilo`),
on core's machine, as the user core runs as. The add-on keeps the files as they were, to put them
back.

- An optional JSON body takes `label` (names the key made for the tool, as `POST /client-keys` does;
  default: the tool's name) and `model` (checked like `paste`'s: trimmed, at most 240 characters of
  valid UTF-8, no control characters, else 400 `invalid_request`; a model core does not serve is 422
  `refused` before anything is written, with the same exceptions for Claude Code's aliases and the
  same message for Claude Desktop). For Claude Code, `model` is the
  model it starts with (its `model` setting); the models of its Opus, Sonnet, Haiku and Fable roles are
  not changed by it. Without `model`, the tool keeps the models it has, and a tool not yet pointed at
  pluxy (its file names no address, or another one, such as another proxy's) gets Claude Code's own models; for each role whose model core does not serve, it takes the
  nearest tier core does serve (Fable, Opus, Sonnet, Haiku in that order, the more capable tier on a
  tie), or, when it serves none of Claude Code's, the best match (see `model` of the paste call above). A model
  the settings file already names is kept unless `model` asks for another. Connecting Claude Code again (its
  file already points at pluxy, or at another address pluxy pointed it at) keeps each model core serves; a
  role's model core does not serve takes a served one by the same tier rule, and a start or subagent model
  core does not serve becomes the alias of its tier (`opus` for a name with `opus` in it) or the best
  match, each listed in the reply's `replaced`. When core serves no chat model, the models stay as they
  are. Every connect of Claude Code also lists, in its `/model` picker (the `modelPicker` setting,
  Claude Code 2.1.242 and later), each chat model core serves whose name holds neither `claude` nor
  `anthropic`, which Claude Code's own model discovery leaves out, labelled with its name and
  described as `<provider> via pluxy`. It keeps the picker rows the person wrote, replaces the rows an
  earlier connect wrote, and disconnect takes them back out. For Codex, `model` is any
  model core serves (422 `refused` when it serves none: "add an account first", or when it does not serve
  the one asked); without it, the tool keeps its model when core serves it or the file's own model catalog
  lists it, else core picks the best match, a model that `pluxy/codex` serves first.
  The model catalog file lists every chat model core serves, not only Codex's: a model of another provider
  (Claude, xAI, Antigravity and the rest) has an entry built from what core knows of it (display name,
  context window, reasoning levels up to `xhigh`, image input), and the models that do not answer chat have none.
- The tools with a model of their own to choose get one without being asked, from the models core
  serves that answer chat (not embeddings, images or audio): `model` if the body names one, else the
  model the tool's file already names while core serves it, else the best match, from the models of the
  tool's own provider first.
  `opencode`, `kilo` and `grok-build` also list the models they already list plus every model core serves,
  at most 256, each with the window and reasoning levels core knows (`grok-build`) or whether it takes
  attachments (`opencode` and `kilo`: by the model's input types, else by its name; they also get the
  model's `limit` when core knows both its context window and its longest reply, which Kilo needs to
  compact, `reasoning` when core knows the model's capabilities, and a `variants` entry setting
  `reasoningEffort` for each reasoning level, which the tools offer to switch between; values the
  file already has for other keys stay); `claude-desktop` keeps the
  rows it has and, with none, lists the Claude models core serves (at most 16), the best match first,
  because it takes only Claude model names (422 `refused` when core serves none and `model` names
  none: an alias on the account that serves a model gives it a Claude name). `pi`, `omp`, `hermes`, `gemini-cli`, `aider` and `crush` start with the one model (`crush` also finds the
  other models itself, from core's model list, and `gemini-cli` and `aider` take another one with their `-m` or
  `--model` flag; `gemini-cli` is given a Gemini model first when core serves one, and takes only names its
  `.env` file can hold: no spaces, quotes, `#`, `$` or `\`). For
  all but `codex`, a first connect when core serves no model and `model` names none is
  422 `refused` ("add an account first"), before anything is written.
- The files, in the home folder of the user core runs as: `claude-code` `~/.claude/settings.json`,
  `codex` `~/.codex/config.toml` and `~/.codex/auth.json`, `opencode` `~/.config/opencode/opencode.jsonc` (or
  `.json`), `pi` `~/.pi/agent` (`pluxy.json`, `settings.json`, `pluxy-models.json`, and pluxy's Pi plugin in `pluxy-provider`), `omp`
  `~/.omp/agent` (`models.yml`, `config.yml`), `hermes` `~/.hermes/config.yaml` (the active profile's
  folder when one is chosen), `grok-build` `~/.grok/config.toml`, `gemini-cli` `~/.gemini/.env` (its address, key and
  model as `GOOGLE_GEMINI_BASE_URL`, `GEMINI_API_KEY` and `GEMINI_MODEL`) and `~/.gemini/settings.json` (the API key sign-in, and
  `modelConfigs.customOverrides` that send the fixed Gemini models of Gemini CLI's helpers, such as its classifier, web search and
  chat compression, to a served model unless core serves the model and each one Gemini CLI may turn it into: the newest small model, such as one named `mini` or `flash`, of
  the provider of the model Gemini CLI starts with, else that model; the person's own override for one of those models is kept and
  wins), `aider`
  `~/.aider.conf.yml` (`openai-api-base`, `openai-api-key` and `model: openai/<model>`), `crush`
  `~/.config/crush/crush.json`, `kilo` `~/.config/kilo/kilo.jsonc` (or `.json`), `claude-desktop` its
  `claude_desktop_config.json` and gateway profile in `~/.config/Claude-3p` (the folders of macOS and
  Windows in `found.clients[].config`). When the tool's folder does not exist yet (the tool has not
  run on the machine), its add-on makes it, private to the user. Every other setting in the file stays as written;
  settings that would send another credential are taken out. A file connect writes is readable by its
  owner only, since it holds the key; disconnect gives it back the mode it had before, unless it was
  given another mode since.
- Codex keeps its built-in provider, so its earlier conversations stay listed and can be resumed:
  the connect sets `openai_base_url` to core's address and the model in `config.toml`, and turns
  `auth.json` to API-key mode with the tool's client key, keeping the ChatGPT sign-in it holds there
  (Codex then sends only the key). It refuses a `config.toml` that sets `cli_auth_credentials_store`
  to `keyring` (422 `refused`), which makes Codex ignore `auth.json`. A `[model_providers.pluxy]`
  table and `model_provider = "pluxy"` written by an earlier pluxy are taken out, and a disconnect
  puts both files back as they were.
- Each tool's folder is the one the tool itself reads, so a person who moved it is not connected in the
  wrong place: `files`, `config` and local `paste` snippets give the real paths, and detection, `GET /setup`, `test`, connect and
  disconnect all use them. The variables, each as its tool reads it:

  | Tool | Variable | Folder |
  | --- | --- | --- |
  | `claude-code` | `CLAUDE_CONFIG_DIR` | that folder, else `~/.claude` |
  | `codex` | `CODEX_HOME` | that folder, else `~/.codex` |
  | `opencode` | `XDG_CONFIG_HOME` | `opencode` inside it, else `~/.config/opencode` (on Windows too) |
  | `pi` | `PI_CODING_AGENT_DIR` (a leading `~/` is the home folder) | that folder, else `~/.pi/agent` |
  | `omp` | `OMP_PROFILE` (else `PI_PROFILE`; `default` or empty is no profile), `PI_CODING_AGENT_DIR`, `PI_CONFIG_DIR` | `<home>/<PI_CONFIG_DIR, else .omp>/profiles/<profile>/agent` when a profile is set, else `PI_CODING_AGENT_DIR`, else `<home>/<PI_CONFIG_DIR, else .omp>/agent` |
  | `hermes` | `HERMES_HOME` (a leading `~/` is the home folder) | that folder itself (no active profile is looked up), else `~/.hermes` (`%LOCALAPPDATA%\hermes` on Windows) and its active profile |
  | `grok-build` | `GROK_HOME` | that folder, else `~/.grok` |
  | `gemini-cli` | `GEMINI_CLI_HOME` | `.gemini` inside it, else `~/.gemini` |
  | `crush` | `CRUSH_GLOBAL_CONFIG`, `XDG_CONFIG_HOME` | `CRUSH_GLOBAL_CONFIG` itself, else `crush` inside `XDG_CONFIG_HOME`, else `~/.config/crush` (on Windows too) |
  | `kilo` | `XDG_CONFIG_HOME` | `kilo` inside it, else `~/.config/kilo` (on Windows too) |

  A value must be an absolute path (422 `refused` otherwise, naming the variable); a folder that does not
  exist yet is made, as `~/.codex` is. `claude-desktop` keeps its folder in the app's own place, and `aider` reads `~/.aider.conf.yml` in the home folder, which no variable moves. Core reads
  these from its own environment, and a core run as a service or by another program often does not have the
  shell's: the setting `tools.env` (`pluxy settings set`, or a `tools` object in `config.json`) names the same variables with the
  values to use, and wins over the environment, so the folder is the one the person confirmed, never a guess.
  Core passes these variables, and only these, to an add-on, and the desktop app passes them to the add-ons
  it runs on its own machine.
- Gemini CLI reads `~/.gemini/.env` only in a folder it trusts (it asks the first time it starts in a folder, and
  `~/.gemini/trustedFolders.json` lists the answers), and ignores the file in any other: there it asks for a sign-in
  instead of using core. Crush finds the models core serves by itself, from core's `/v1/models`, so its file lists none;
  a model picked inside Crush later is kept in Crush's own data folder and can take the place of the one connect wrote.
- When the add-on is not installed, core installs it from its bundled packages and turns it on; 409
  `conflict` when it cannot (the message names `pluxy ext install`), when the add-on is turned off
  (connect only: `disconnect` and taking the agent tools out run a turned-off add-on) or revoked (on a linked device whose home manages the add-on, the message says what to do there: usually to update it on the home, see [Settings a home manages](link.md#settings-a-home-manages)), when its files changed since it was
  installed, or when it cannot run with this core. An
  add-on that connect installed is removed again by `disconnect` (and by a connect that wrote
  nothing); one installed by hand stays. What the add-on keeps in `state/tool-data/` stays too.
- When the tool's file or its folder is a link, the add-on changes the file the link leads to,
  names that file in `files`, and keeps the link (on Windows it refuses a link).
- 404 `not_found` for a tool core has no add-on for. 422 `refused` for a file the add-on refuses (a
  link on Windows, a file that is not the tool's settings, a setting it does not recognise); then no file is
  written, and a key made for the connect is removed again. 503 `unavailable` when the add-on cannot
  be run (the key made for the connect is then removed again), and when it stops, is cancelled or
  answers in a way core cannot read after the call was sent: then whether it wrote is unknown, and
  the key stays.
- A tool an earlier pluxy connected (Claude Code or Codex, before connecting ran through add-ons) is
  carried over when core starts, and before a connect or disconnect of it if that comes first: core
  gives the add-on the copy of the file the earlier pluxy kept, installing the add-on from the packages
  that come with pluxy if it is not there, and replaces the old record (`state/tools/<id>.json`, or
  `state/tools/<id>.earlier.json` where an earlier core had set it aside) with a current one. Nothing is
  written to the tool's files, and a disconnect afterwards puts the file back as it was. 409 `conflict`
  when core cannot carry it over yet (the add-on cannot be installed or run, or the file the earlier
  pluxy kept is not one the add-on handles now); the record stays as it was, and core tries again at
  its next start.
- Pi connected by an earlier pluxy, under the names it used then (`cliproxyapi.json`,
  `cliproxyapi-models.json`, the provider `cliproxyapi` and the plugin folder
  `pluxy-cliproxyapi-provider`), moves to pluxy's names when core starts, once the add-on that comes
  with this core is installed, and at its next connect if that comes first: the add-on puts the old
  files back as they were before that connect (a file the connect made goes), removes the old plugin
  folder, and connects again with the same model and client key. `files` names both: the new files
  (`created` or `changed`) and the old ones (`removed`, or `restored` when the file was there before).
  A disconnect before the move puts the old files back the same way. Detection reports such a Pi as
  `needs-update`.
- A connect again keeps the client key the last connect made, while core still holds it.
- The body's optional `agent_tools` (`true` or `false`) says whether the connect also adds pluxy's agent
  tools ([Agent tools](#agent-tools)); without it, a first connect of `claude-code`, `codex`, `opencode`,
  `pi` or `gemini-cli` adds them and a connect again keeps them as they are. `true` for another tool
  is 422 `unsupported`, before anything is written.

`POST /setup/clients/claude-code/models` (`claude` too) tells a caller that reads and writes Claude Code's
settings itself, as the desktop app does, which models core would put there, and changes nothing. The body is
`{"settings": {...}}`, what the `pluxy/claude-code` add-on's `preview` reads back (400 `invalid_request`
without it; 422 `refused`, with the add-on's reason, when its `state` is `refused`; 404 `not_found` for any
other tool). The reply is `{"models": {"opus", "sonnet", "haiku", "fable"}, "startup_model",
"subagent_model", "replaced", "preselected"}`: the models a `connect` of that file would write by the rules
above, `replaced` as in `connect`'s reply (left out when none), and `preselected` (left out when none), the
Opus model core chose in place of Claude Code's own default names, for a file that is not yet `configured`.

`POST /setup/clients/{tool}/disconnect` runs the add-on to put back what `connect` changed: the file as
it was before the first connect when nobody changed it since (`restored`), else each setting the
connect changed, keeping the changes made since (`merged`); a file the connect made goes (`removed`).
The client key the connect made goes too, unless another connected tool sends it or it is the last
client key. For a tool core added only its agent tools to, because something else, such as the desktop
app's tool page, connected it, disconnect takes out those agent tools and leaves the rest as it is:
`client.state` stays `configured`. 409 `conflict` when core did not connect the tool, so it has nothing to undo (the message
says so, and, for a tool pointed at core by hand, which file to change to stop that), and
when the add-on keeps no copy of the files as they were (its state was lost or is for other files):
core then stops counting the tool as connected and
changes no file, and the client key stays until it is removed. Change the file by hand before
connecting again: a connect treats the file as it then is as the one to put back.

The reply to connect and disconnect has:

| Member | Meaning |
| --- | --- |
| `client` | The tool as `found.clients` lists it, read again |
| `files` | Each file: `path` from the home folder, and `change`: `created`, `changed` or `unchanged` for a connect (and `removed` or `restored` for a file a connect moved Pi away from); `restored`, `merged`, `removed` or `unchanged` for a disconnect |
| `key` | A connect's: the client key the tool sends, with `id`, `masked` and `label`, never its value |
| `key_made`, `key_removed` | Whether the call made or removed a client key |
| `model` | A connect's: the model the tool starts with (for Claude Code, the model of the role it starts with; for Claude Desktop, the first it lists); left out on disconnect |
| `replaced` | A Claude Code connect's: each model the file kept that core does not serve and what took its place, as `what` (`opus`, `sonnet`, `haiku`, `fable`, `startup` or `subagent`), `from` and `to`; left out when none was |
| `agent_tools_problem` | A connect's: why pluxy's agent tools could not be added, when the tool was connected without them; left out otherwise |

Core keeps a record of each connect, with the key it made, in `state/tools/<id>.json`, readable by
core's user alone; the add-on keeps the files as they were in `state/tool-data/<add-on ID>/`. Core logs
which files changed, never a key.

### Agent tools

A connect of `claude-code`, `codex`, `opencode`, `pi`, `gemini-cli` or `kilo` also adds [`pluxy mcp`](cli.md#pluxy-mcp) to the tool as its MCP
server `pluxy`, so the agent in it can ask pluxy about quota, models, routes and failed requests. The
entry is a command only, never a secret: the absolute path of the pluxy program core runs as, with
`mcp --config <the absolute path of core's config file>`, so the server reaches this core with core's
local key; a config whose port is `0` (core picks one at start) also gets `--url` with the address
core answers at now, which a restart can change, as it can the address connect wrote. The tools that
only read are allowed to run without asking; `set_client_model` is not, so the tool asks before it
changes a tool's settings, and neither are `pin_session` and `unpin_session`, which change routing.

- Claude Code: the server goes in `mcpServers` of Claude Code's user file, `~/.claude.json`
  (`$CLAUDE_CONFIG_DIR/.claude.json` with that variable set, or `.config.json` in Claude Code's folder
  where that older file exists, as Claude Code itself reads), as `{"type": "stdio", "command": ...,
  "args": [...]}`. Claude Code rewrites that file while it runs, so the add-on takes the lock Claude
  Code takes (`<file>.lock`, a folder; one older than 10 seconds counts as left behind), and waits up to
  10 seconds for it (503 `unavailable` after that). The tools that only read are added to
  `permissions.allow` in the settings file as `mcp__pluxy__<tool>`.
- Codex: the server is the table `[mcp_servers.pluxy]` in `config.toml` (`command`, `args`, and
  `default_tools_approval_mode = "prompt"`, since Codex would otherwise run a tool that changes
  something without asking), and each tool that only reads gets `approval_mode = "approve"` in
  `[mcp_servers.pluxy.tools.<tool>]`.
- OpenCode: the server is `mcp.pluxy` in OpenCode's config file (`opencode.jsonc`, or `opencode.json`
  where only that exists, in `$XDG_CONFIG_HOME/opencode`), as `{"type": "local", "command": [<program>,
  "mcp", "--config", ...], "enabled": true, "codemode": false}`, a form OpenCode 1 and OpenCode 2 both
  read (OpenCode 2 would otherwise leave the tools out of what it tells the model, reachable only through
  its `execute` tool, and OpenCode 1 ignores the setting). A file that already has OpenCode 2's own
  `mcp.servers` gets the entry there as `{"type": "local", "command": [...], "codemode": false}`.
  In `permission`, `pluxy_*` is `ask` and each tool that only reads is `allow` as `pluxy_<tool>`, after it,
  because the last matching rule wins; a file with OpenCode 2's own `permissions` list gets the same
  rules there as `{"action": "pluxy_<tool>", "resource": "*", "effect": "allow"}`. A `permission` that is
  one word (`"allow"`, `"ask"` or `"deny"`) is left as it is.
- Kilo CLI: as OpenCode 1: `mcp.pluxy` as `{"type": "local", "command": [...], "enabled": true}` and the
  `permission` rules `pluxy_*` (`ask`) and `pluxy_<tool>` (`allow`), in `kilo.jsonc` (or `kilo.json` where
  only that exists) in `$XDG_CONFIG_HOME/kilo`.
- Pi: the server is `mcpServers.pluxy` in `mcp.json` of Pi's agent folder (`~/.pi/agent`, or
  `PI_CODING_AGENT_DIR`), as `{"command": ..., "args": [...], "exposure": "direct"}`: Pi leaves a
  server's tools out of what it tells the model unless the exposure is `direct`. Pi has no setting that
  makes it ask before a tool runs, so there is nothing to allow, and `set_client_model` runs whenever the
  model calls it.
- Gemini CLI: the server is `mcpServers.pluxy` in `settings.json` (`{"command": ..., "args": [...]}`,
  with Gemini CLI's `trust` left off), and each tool that only reads has a rule with `decision =
  "allow"` in the policy file `policies/pluxy-agent-tools.toml` beside it (Gemini CLI's policy engine,
  which replaces its deprecated `tools.allowed`), so Gemini CLI asks before running any other. Taking
  the agent tools out removes the file, and the `policies` folder when it is left empty; a policy file
  edited since stays. Gemini CLI turns MCP servers off in a folder it does not trust, user-level ones
  included, until the person trusts the folder in it.

An entry `pluxy` the person had already is replaced, and comes back when the agent tools are taken
out. Taking them out removes only what was added and keeps every other change made since; a file
made for them is removed. `disconnect` takes them out with the rest of the connection.

The entry names the program core runs as, so when core starts from another path (the desktop app's core
changes folder with each update, and removes the old one) it runs the tool's add-on again for each tool
whose record names another program or other arguments, logs it as `migrate:`, and notes the new entry
in the record; a start with nothing to move writes no file and starts no add-on. A core started with
port `0` does this once it knows its address. The add-on of a tool must be installed for it; when it is
not, or refuses the file, the log says so and the entry stays as it was.

`POST /setup/clients/{tool}/agent-tools` with `{"on": true}` adds them to a tool pluxy connected, and
`{"on": false}` takes them out, leaving the connection and every other setting as they are. The reply
is the same as connect's, with `files` the files it changed (empty when nothing changed) and
`client.agent_tools` the new state. `{"on": true}` also adds them to a tool core did not connect whose
settings point at this core, as the desktop app's tool pages connect Claude Code, Codex, OpenCode and Pi
with the app's own copy of the add-on: core installs the tool's add-on from the packages that come with
pluxy when it is not installed, adds the agent tools, and keeps a record of them alone
(`agent_tools_only` in the record; `connected_by_pluxy` stays false). `{"on": false}` then takes them
out, removes the record, and removes the add-on when this installed it. `{"on": false}` runs the add-on even while it is turned off, as `disconnect` does; on a linked device that lacks an add-on its home manages, it is 409 `conflict` naming the home, as for `disconnect`. 400 `invalid_request` without `on`; 404 `not_found` for a tool
core has no add-on for; 409 `conflict` when core did not connect the tool and its settings do not point
at this core (connect it first), or its add-on is no longer installed; 422 `unsupported` for a tool other than `claude-code`, `codex`, `opencode`, `pi`, `gemini-cli` and `kilo`, or an
add-on too old to add them; 422 `refused` for a file the add-on refuses, as for connect. When a connect
cannot add them (an add-on too old, a file it refuses, a pluxy program run from Go's build cache, which
Go removes), the tool is still connected, and the reply's `agent_tools_problem` says why. The record in
`state/tools/<id>.json` notes the entry it added.

### Quota for outside tools

`GET /v0/quota` is on the client API, beside `/v1/...`, not under `/v0/management`: it is served
to other machines like the rest of the client API, whatever `management_allow_remote` says. It
takes only a quota key, sent as a client key is (`Authorization: Bearer <key>` or `x-api-key`); a
missing or wrong key, a client key included, is 401 (a client key is told that this route takes a quota key, made with `pluxy key quota add`); any other method is 405 with `Allow: GET, HEAD` and a JSON error. Wrong keys here are counted and blocked as
wrong client keys are ([Wrong keys](#where-a-call-comes-from)), on a count of their own: they never
block a client's requests, and a right quota key never clears a count of wrong client keys. It answers from the quota readings core already holds
([Quota readings](#quota-readings)) and sends nothing to any provider, so a tool may ask as often as
it likes. The reply is the HTTP quota source format of T3 Code ([Connect an HTTP quota
source](https://github.com/pingdotgg/t3code/blob/main/docs/user/usage.md#connect-an-http-quota-source)),
with `Cache-Control: no-store`:

```json
{
  "version": 1,
  "accounts": [
    {
      "id": "acc_4e26e0c2",
      "label": "Codex · work@example.com (Plus)",
      "windows": [
        { "id": "primary", "kind": "session", "label": "5 hours", "usedPercent": 41.3, "resetsAt": "2026-12-13T13:00:00Z" },
        { "id": "secondary", "kind": "weekly", "label": "Week", "usedPercent": 12, "resetsAt": "2026-12-18T09:00:00Z" }
      ]
    }
  ]
}
```

- `accounts` lists each account that is not turned off and whose last reading has a limit with a
  share used, sorted by `label`. `id` is the account's public ID; `label` is the provider's title,
  the account's label or name, and its plan in brackets when the reading names one.
- `windows` lists those limits (at most 32 per account): `id` and `label` as the reading has them;
  `usedPercent` from 0 to 100, from the reading's share used or else from its amounts, to one
  decimal; `kind` by the limit's window: `session` for a day or less, `weekly` for 6 to 8 days,
  `monthly` for 28 to 31 days, else `other`; `resetsAt` (RFC 3339, UTC) when the limit resets in
  the future. A limit whose reset has passed since the reading shows `usedPercent` 0 and no
  `resetsAt`. A limit with no share or amounts, or one marked unlimited, is left out.
- The reply stays under 1 MiB, the most T3 Code reads: accounts past that are left out.

`GET /setup/quota-source` replies `{"url", "tools"}`: `url` is the address of `GET /v0/quota` (core's
own for a caller on core's machine, else the address the caller reached core by, as
[Client paste text](#client-paste-text) gives it), and `tools` the outside tools core can set up on
its machine. Today that is T3 Code: `{"id": "t3code", "name", "installed", "connected", "settings",
"key", "problem", "agent_tools"}`. `installed` is true when T3 Code's state folder exists: `$T3CODE_HOME/userdata`,
or `~/.t3/userdata` when `T3CODE_HOME` is not set, in the environment core runs in or as the setting `tools.env` gives it. `connected` is
true when its `settings.json` there holds `usageLimitSources.pluxy` of kind `http`, at core's own
`/v0/quota` address, not turned off (`enabled` `false`; left out, it counts as on); `settings` is
that file's path, from the home folder; `key` is the quota key core made for it, with `id`,
`masked` and `label`, while it still exists; `problem` says why core could not read that file (T3
Code reads comments and trailing commas, core does not) or its own record of the connect, and is
left out when there is none; `agent_tools` is `on` when `mcpServers.pluxy` in that file is the entry pluxy
adds ([below](#agent-tools-in-t3-code)) and not switched off, else `off`. The call answers 200 with `url`
whatever the file holds.

`POST /setup/quota-source/t3code/connect` (also `t3-code`, in any letter case) makes a quota key
labelled `T3 Code` and writes the source into T3 Code's `settings.json`, as T3 Code's own Settings,
Providers, Usage providers, Add HTTP source would: `{"kind": "http", "label": "pluxy", "url": "<core's
own address>/v0/quota", "managementKey": "<the key>", "enabled": true}` under
`usageLimitSources.pluxy`. Every other setting in the file stays as it was. Core writes the file
in the folder a link in its path leads to, keeps an existing file's permissions, makes a new file
readable by your user only, and never changes the folder's permissions. When the file changes
between core reading and replacing it, core reads it again and tries once more. T3 Code reads the
file again when it changes, moves the key into its own secret store (leaving a mark in its place)
and starts reading quota at once. A connect again keeps the key it made while core still holds it,
turns a source that was turned off back on, and changes nothing when the file already holds the
same source. It replies `{"tool", "change", "key_made", "agent_tools_problem"}`, `change` being `created`,
`changed` or `unchanged`. The body's optional `agent_tools` (`true` or `false`) says whether the call also
adds pluxy's agent tools to T3 Code ([Agent tools in T3 Code](#agent-tools-in-t3-code)); without it, a
first connect adds them and a connect again leaves them as they are. When they cannot be added the quota
source is still connected, and `agent_tools_problem` says why (left out otherwise). 422 `refused` when T3
Code is not installed on core's machine (give it the address and a quota key by hand) or its
`settings.json` is not a JSON object core can change, such as one with comments. 409 `conflict` when `usageLimitSources.pluxy` is a source pluxy did not set up (core has
no record of a connect and it does not point at core's own address) or takes its key from one of
T3 Code's secret providers: core leaves it as it is. On any refusal no key is left behind. Core
keeps which key it made in `state/quota-sources/t3code.json`.

`POST /setup/quota-source/t3code/disconnect` takes `usageLimitSources.pluxy` out of T3 Code's
settings when it is pluxy's (core has a record of the connect, or it points at core's own
address), and removes the quota key the connect made, or the quota key the source holds. It takes
pluxy's agent tools out of T3 Code too ([Agent tools in T3 Code](#agent-tools-in-t3-code)). It replies
`{"tool", "change", "key_removed", "agent_tools_removed"}`, `change` being `removed` or `unchanged`,
`key_removed` true only when a key was removed, and `agent_tools_removed` true only when pluxy's own
MCP server entry was taken out. When the key cannot be removed, the call fails and core keeps its
record, so a disconnect again removes it. 409 `conflict` when there is nothing of pluxy's to take
out, including a source named `pluxy` that pluxy did not set up, which stays. Any other tool is 404
`not_found` on all three calls.

#### Agent tools in T3 Code

T3 Code runs coding agents (Claude, Codex, OpenCode, Cursor and the ACP agents; not Pi) and gives each session the
MCP servers listed in its `settings.json`, next to the ones the agent loads from its own files. Core adds
[`pluxy mcp`](cli.md#pluxy-mcp) there as `mcpServers.pluxy`, so the agents T3 Code runs can ask pluxy
about quota, models, routes and failed requests. This is separate from
[Agent tools](#agent-tools) of a connected coding tool, which write that tool's own files, and works for
an agent pluxy does not connect. The entry is written as T3 Code writes its own servers, `{"enabled": true, "transport": {"type": "stdio",
"command": "<the absolute path of the pluxy program core runs as>", "args": ["mcp", "--config", "<the
absolute path of core's config file>"], "env": []}}`, with
`--url <core's address>` added for a config whose port is `0`, as for a coding tool, and never a secret:
the server reaches this core with core's local key. T3 Code does not pre-approve a user server's tools,
so its agent's permission mode decides whether each runs, `set_client_model` included. T3 Code reads the file again when it is saved and starts the server in sessions that start after.

`POST /setup/quota-source/t3code/agent-tools` with `{"on": true}` adds the entry and `{"on": false}` takes
it out, each in one change to `settings.json` that keeps every other setting, handled as the quota source is:
core writes the file in the folder a link in its path leads to, keeps an existing file's permissions,
makes a new file readable by your user only, reads the file again and retries once when it changed
meanwhile, and refuses a file T3 Code would read differently (comments, trailing commas, `mcpServers` that
is not an object), which T3 Code would answer by falling back to its default settings. It replies
`{"tool", "change"}` as the other two calls do, `change` being `created`, `changed`, `removed` or
`unchanged`, and `tool.agent_tools` the new state. An entry T3 Code rewrote when it saved its settings, or one in the flat form other agents' configs use
(`{"command": ..., "args": [...]}`, with `enabled` or `disabled`), which T3 Code reads as its own, still counts
as pluxy's when it starts the same program with the same arguments, and an `on` again leaves it as it is;
one switched off in T3 Code (`enabled` `false`) is turned back on. The entry that counts as pluxy's is the one
that starts this program with these arguments, or the program and arguments core noted in
`state/agent-tools/t3code.json`, readable by core's user alone, when it added them. 400 `invalid_request`
without `on`; 404 `not_found` for another tool; 409 `conflict` when `mcpServers.pluxy` is an entry pluxy did
not add (on or off: core leaves it as it is) or core's own program cannot be started later (a pluxy run from
Go's build cache); 422 `refused` when T3 Code is not installed on core's machine or its `settings.json` is
one core refuses. An `off` when there is nothing of pluxy's to take out is 200 with `unchanged`.

The entry names the program core runs as, so when core starts from another path (the desktop app's core
changes folder with each update) it moves the entry to the program it runs now, with the coding tools'
entries and logged as `migrate:`, once it knows its address if it was given port `0`. An entry switched off
in T3 Code stays switched off, one the person removed stays removed, and one that is no longer pluxy's is left
as it is, with the log saying so.

### Agent tools over HTTP

`POST /mcp` serves pluxy's agent tools, the tools of [`pluxy mcp`](cli.md#pluxy-mcp), over MCP's
Streamable HTTP transport. It is on the client API, beside `/v1/...`, not under `/v0/management`:
it is served to other machines like the rest of the client API, whatever `management_allow_remote`
says. It takes only an [agent key](#agent-keys), sent as a client key is (`Authorization: Bearer
<key>` or `x-api-key`). A missing or wrong key is 401 with `WWW-Authenticate: Bearer realm="pluxy"`
(and `error="invalid_token"` when a key was sent) and a JSON-RPC error; a client key or a quota key
is told that this route takes an agent key, made with `pluxy key agent add`. Wrong keys here are
counted and blocked as wrong client keys are ([Wrong keys](#where-a-call-comes-from)), on a count of
their own: once blocked, a call from that address is 429 with `Retry-After`. Core does not run an
OAuth authorization server and publishes no protected resource metadata: the agent key is a bearer
token the person gives the agent's MCP settings by hand.

An agent key reaches the tools about pluxy's accounts and requests that only read: `status`,
`quota`, `refresh_quota`, `models`, `route`, `recent_requests` and `request_detail`. It does not
reach `set_client_model`, which changes a coding tool's settings on core's computer, `clients`,
which scans core's computer for coding tools and describes them, or `pin_session` and
`unpin_session`, which change how a session is routed. `tools/list` leaves them out, and a call of
one is the JSON-RPC error for an unknown tool (`-32602`).

- `request_detail` leaves out what stays with a caller on core's computer. The request log of a
  request keeps its sections and status lines, and each body (the request's, each upstream
  request's and response's, and the reply's) is replaced by its size, such as `[48 bytes left
  out]`; the `Client IP:` line and the `=== HEADERS ===` block are left out. It does not offer
  `include_bodies`, and a call that sends it is a tool error.
- `refresh_quota` asks the provider only when the account's last reading is more than a minute old
  (it sends `max_age=60s` to `GET /accounts/{id}/quota`), so an agent calling it in a loop does not
  reach the provider more than once a minute per account. `pluxy mcp` always asks.

Core answers each tool by calling its own management routes in the same process, as the matching
`pluxy` command would, never over the network, and only with `GET`: an agent key reaches no
management route but its tool's, and a tool's argument is only ever one part of that route's path
or query (an ID of `.` or `..` is refused). The routes see the call as coming from where the agent
is, as they would see a `pluxy` command run there.

- Every message is its own `POST` of one JSON-RPC request or notification, at most 1 MiB (413
  above that). A notification, or a response, is 202 with no body. A request is answered 200 with
  `Content-Type: application/json`, never a stream. Core keeps no session: it never sends
  `Mcp-Session-Id` and ignores one it is sent. `GET`, `DELETE` and every other method are 405 with
  `Allow: POST`.
- A request with an `Origin` header, whatever it names, is 403: a web page's request always has
  one, an MCP client sends none, and `/mcp` answers no CORS preflight. Comparing it with the `Host`
  would not stop a page whose name was rebound to core's address, which controls both. A request
  with no `Origin` is not a page's, but it is not made safe by that: the agent key is what guards
  the tools.
- A body that is not JSON is 400 with `-32700`; a batch, or any JSON that is not one object, is 400
  with `-32600`. Errors that come before a message is read have no `id`.
- The protocol version is the `MCP-Protocol-Version` header, or `2025-03-26` without it. A version
  core does not speak is 400 with `-32022` and the versions it speaks in `data.supported`: the ones
  `pluxy mcp` speaks.
- Under `2026-07-28` the headers must match the body: `MCP-Protocol-Version` the body's `_meta`
  `io.modelcontextprotocol/protocolVersion`, `Mcp-Method` the method, and for `tools/call`
  `Mcp-Name` the tool's name, as it is or as `=?base64?<the name in base64>?=`. A header that is
  missing, is sent twice, holds a character a header value may not, or does not match is 400 with
  `-32020` (`HeaderMismatch`) and the request's `id`; so is a body that names `2026-07-28` in its
  `_meta` while the header is missing or names an older revision. A method core does not have is 404
  with `-32601` under `2026-07-28`, and that error with 200 under the older revisions.

### Use a sign-in found on this computer

`POST /setup/sign-ins/{from}/use` (`from` as in `sign_ins`; today only `codex`) moves the sign-in a
tool keeps on core's machine into pluxy, so only one program renews it: two programs renewing one
single-use refresh token sign each other out. In order, core:

1. reads the file (`~/.codex/auth.json`: a regular file, not a link, of at most 1 MiB; 409 `conflict`
   otherwise, 404 `not_found` when it is gone, or when it is the one a connect turned to API-key mode,
   which holds a sign-in pluxy already took);
2. adds its account through the login method of an installed extension that takes the file (the
   Codex provider's `codex_cli`), as `POST /codex/import` does, and fails as that route does. When
   pluxy already has an account by that ID, the newer sign-in wins: pluxy's is kept when the account
   is active and turned on and pluxy got its credential after the file was last written; otherwise the file's replaces it.
   On a device, `{"only_here": true}` in the optional JSON body keeps the account here in both cases, and is
   refused with 409 `conflict` when the home already has the account or it is on its way there. A newer
   sign-in to an account whose `move-to-home` is still pending is refused the same way, as taking it would
   cancel that move: nothing changes, and the message says how to finish or cancel the move;
3. reads the file again; when the tool renewed the sign-in meanwhile, core takes the renewed one too. When the
   file is now signed in to another account, has an API key, is gone or cannot be used, core stops: it takes
   nothing more and leaves the file alone, and step 5 says where the account from step 2 goes;
4. [connects](#connect-and-disconnect-a-coding-tool) the tool to core, which leaves the file's
   ChatGPT sign-in in it but unused: the tool sends pluxy's key, and a disconnect puts the file back. When the file
   changed since step 3, core does not write it and starts again at step 3; it does the same when, right after the
   tool was connected, the file is not the one from step 3 with the tool's client key in it. It gives up when the
   file changed in each of three tries;
5. on a device, lets the account go to the home: a newly added one unless `only_here` is `true` or the person
   kept it here meanwhile, and one pluxy already had only if it was going there before. No account moves to the
   home before this step. When a step failed, or core stopped before this one, a newly added account stays on
   this pluxy, also when the call is made again, until someone sends it with `only_here` `false`; one pluxy
   already had still goes where it was going.

It replies 200 with `{"account", "connected", "problem", "note"}` once the account is in pluxy: `connected`
is what `connect` replies, `problem`, when a later step failed, says which and what to do (take the sign-in
again) or, when core stopped at step 3, what the tool changed to, whether its settings point at core already
and how to go on: take the other account, or connect the tool as it is now (`account` stays the one core
took first), and `note`, on a device, says where the account is when that may not be what was meant: it
stays there though `only_here` was not asked for, with how to send it to the home; it stays there as asked,
though core stopped at step 3; or a step failed and it still goes to the home, or was sent already, with how
to connect the tool then (unless `problem` says how to go on) and, before it was sent, how to keep the
account there. 404 `not_found` when core looks for no sign-in from `from`, 409 `unsupported` for
`claude-code` (on macOS its message says Claude Code keeps the sign-in in the Keychain, which pluxy does not
read, and to sign in to the Claude account in pluxy with `pluxy account add pluxy/claude` or the panel's
Accounts page), and 500 `internal` when core's home folder is not known.

### Test a coding tool

`POST /setup/clients/{tool}/test` sends one small, non-streamed request through core's own client
API, the way the coding tool would (with the tool's client key, its model and its API shape), and
reports what happened. The request is a real client request: it is routed, counted in usage and
shown in `GET /requests`. Core never sends the request to the address written in the tool's
settings file, so the client key never leaves core. A successful request shows that core
accepted it. Only a request from the tool can confirm that the tool can reach core.

- `{tool}` is any coding tool `found.clients` lists (`claude-code`, `codex`, `opencode`, `pi`,
  `omp`, `claude-desktop`, `grok-build`, `hermes`, `gemini-cli`, `aider`, `crush`, `kilo`) or an alias `GET /setup/clients/{tool}/paste`
  takes, in any letter case. Unknown tool: 404 `not_found`.
- Optional JSON body: `{"key_id": "<client key id>", "model": "<model name>"}`.
- **Saved connection.** With neither field set, the add-on must report a configured tool with
  an API address, a current client key and a starting chat model core serves for that tool.
  While core has a record of connecting the tool, it also compares a saved local address
  with its running listener. A mismatch returns 422 `invalid_request` before core sends a
  client request, even if the address belongs to a local forwarder. To test inside core
  without checking the address, supply `model` or `key_id`.
- **Key.** When `key_id` is given, core uses that client key (404 `not_found` when core holds no
  key with that ID). Otherwise the add-on returns a hash of the saved key. Core requires a match
  with a current client key, even when `model` is given (422 `invalid_request` for a missing or
  unknown key, 409 `conflict` for a missing add-on, 422 `refused` for a file it refuses).
- **Model.** When `model` is given, core checks its form as `paste` does (400 `invalid_request` when
  invalid); a model core does not serve is still sent, and the result reports the 404. Otherwise core reads the model from the tool's settings file through its add-on (Claude Code:
  `model`; its names `opus` and `best`, `sonnet` and `opusplan`, `haiku`, and `fable`, in any letter
  case, become `ANTHROPIC_DEFAULT_OPUS_MODEL`, `_SONNET_`, `_HAIKU_` or `_FABLE_` when that is set,
  and give no model when it is not; a trailing `[1m]` is dropped, as Claude Code does. Claude
  Desktop: the first model of its gateway profile, by the name it sends. Codex and the others:
  `model`.) Only a request with `key_id` can fall back to the best match as
  `GET /setup/clients/{tool}/paste` does when the file gives no usable model. When no model can
  be chosen, core returns 422 `invalid_request`.
- **Request.** `claude-code` and `claude-desktop` call `POST /v1/messages` (`api`: `messages`);
  `codex`, `pi`, `omp` and `grok-build`, which speak the Responses API, call `POST /v1/responses`
  (`api`: `responses`); `gemini-cli` calls `POST /v1beta/models/{model}:generateContent` (`api`:
  `gemini`); every other tool calls `POST /v1/chat/completions` (`api`: `chat`). The test has a 60-second limit and ends when the
  management call is cancelled.

Replies 200 `{"result": {...}}` whether the test request succeeded or not:

| Member | Meaning |
| --- | --- |
| `ok` | True when the client API answered with a 2xx HTTP status |
| `tool` | The tool's canonical ID |
| `api` | `messages`, `responses`, `gemini` or `chat` |
| `model` | The model asked for |
| `served_model` | The model that answered, when core knows it |
| `provider` | The AI service that answered, when routing chose one |
| `account`, `account_name` | The account that answered and its name, when routing chose one |
| `request_id` | The request's trace ID (its `X-CPA-TRACE-ID` reply header), to find it in Requests and the logs |
| `key_id`, `key` | The client key's ID and masked form as `GET /client-keys` shows it; never the key's value |
| `status` | The client API's HTTP status |
| `latency_ms` | Round-trip time in milliseconds |
| `reply` | The answer's text when `ok` is true, at most 200 characters |
| `error` | The error message when `ok` is false, at most 300 characters |

### Import

`POST /setup/import` with `{"config": "<path>", "auth_dir": "<path>", "dry_run": true}` reads a
CLIProxyAPI setup on core's machine and replies with the import report below.

- `config` is an absolute path (or starts with `~`). `auth_dir` defaults to the config's
  `oauth.auth-dir`. With `dry_run` nothing is written.
- The config's settings, client keys, API-key accounts, aliases and chains go into core's config
  file in one change, and the auth folder's accounts into its credential store. `listen` stays as it
  is, since it cannot change while core runs, and so does the management key (plain or a bcrypt
  hash), which is not brought: core keeps its own. A `server.tls` with `enable: true` is brought
  only when its certificate and key files load (reported as changed and saved for the next start when it differs from the TLS core runs);
  when they do not load, core keeps its own `tls` and reports why. A `management.allow-remote: true`
  is brought as `management_allow_remote`. An account or chain core already has, by ID or name, stays
  as it is.
- 400 `invalid_request` for a path that is not absolute or a file that cannot be read; 422 `refused`
  for a file core refuses (the message has the file's secrets taken out) or a credential store inside
  the auth folder; 409 `conflict` for an import that is not a dry run into a core that runs on a
  `config.yaml`.

```json
{
  "dry_run": true,
  "brought": [{"what": "auth file", "name": "codex-work@example.com.json", "as": "pluxy/codex account codex-work-example.com"},
              {"what": "routing.strategy"}],
  "changed": [{"what": "server.host", "from": "(not set: every interface)", "to": "127.0.0.1:8317",
               "why": "core keeps listening on 127.0.0.1:8317: listen cannot change while core runs",
               "keep_with": "\"listen\": \"0.0.0.0:8317\" in pluxy's config file, then restart core"}],
  "not_brought": [{"what": "auth file", "name": "gemini-user.json", "why": "..."}],
  "needs": [{"pick": "pluxy/codex", "why": "3 accounts need it"}]
}
```

Every key of the config and every file of the auth folder is in exactly one of `brought`, `changed`
and `not_brought`; an import whose report could not account for an item fails instead of dropping it.
As CLIProxyAPI does when it starts, core reads the `.json` files in the auth folder's subfolders too
(named by their path, such as `team/work.json`) and follows a file that is a symbolic link, but not a
link to a folder. An auth file becomes an account named after the file. Files at the top of the
folder are named first, so a file in a subfolder never changes the name of a file at the top; when
another file already has a file's name, its account's name ends in a few characters made from the
file's path. A file whose sign-in core already holds in another account is not brought, nor is one
whose account a switch back turned off under another name.
A key is named by its path in the file (`server.port`); a list is one key; a provider section's entry
is one key (`api-keys.codex[0]`) whose row names the accounts it became. Every `not_brought` row says
why. `needs` lists the provider packages the imported accounts need that core has not installed; core
installs nothing by itself.

### Switch from CLIProxyAPI

`POST /setup/switch` with `{"config": "<path>", "auth_dir": "<path>", "dry_run": true}` moves the
tools set up for a CLIProxyAPI setup on core's machine to pluxy without changing them. The config
must be inside the home folder of the user core runs as. In order, core:

1. checks the setup, as a dry-run `POST /setup/import` does;
2. installs and enables the provider packages the imported accounts need (a package no registry
   offers is skipped, and its accounts stay unused);
3. stops the CLIProxyAPI program that runs with that config: a user service is stopped and kept from
   starting at login, any other program is sent SIGTERM (SIGKILL after 10 seconds) once core has
   checked that the process ID still belongs to the program it found, and keeps that program's
   environment to start it again with. Core stops nothing else. A user service for the config that
   is not running is still kept from starting at login when it is enabled;
4. imports the setup, as `POST /setup/import` does, now that CLIProxyAPI no longer renews its
   sign-ins;
5. starts answering on the setup's address, as its config says (an empty host is every network
   address), without a restart: the address core answered on keeps working until core restarts. Core
   writes the address to `listen` in its config file, so it answers there after a restart too;
6. turns on again the accounts a switch back turned off, each first taking the sign-in from its auth
   file when CLIProxyAPI renewed it in the meantime.

An account shares a sign-in with CLIProxyAPI when it holds the same tokens as an auth file (Claude,
Codex, xAI, Antigravity and Kimi logins, and a Codex file's sign-in with ChatGPT part), whether it has
the ID the import gives that file or another one of the same provider, or when a switch back turned
it off. An account with the same ID but another
sign-in is left alone, and `advice` says so; so is an account a switch back turned off whose auth
file no longer holds its sign-in.

The reply:

```json
{
  "dry_run": false,
  "done": true,
  "address": "127.0.0.1:8317",
  "import": {"dry_run": false, "brought": [], "changed": [], "not_brought": [], "needs": []},
  "steps": [{"what": "stop CLIProxyAPI", "status": "done", "detail": "the user service cliproxyapi.service (PID 4242), which is also kept from starting at login"},
            {"what": "import", "status": "done", "detail": "13 brought, 2 set differently, 3 left out"},
            {"what": "answer on 127.0.0.1:8317", "status": "done", "detail": "where CLIProxyAPI answered, so tools set up for it reach pluxy"}],
  "advice": ["pluxy stops when this computer restarts. To keep it running, turn on \"Keep pluxy running when the app is closed\" under Where pluxy runs in the desktop app, or run: pluxy service install"]
}
```

A step's `status` is `done`, `would` (a dry run), `skipped`, `failed` or `undone`. When a step
fails, core puts back what the switch changed (it starts CLIProxyAPI again, stops answering on its
address and turns off the imported accounts that share a sign-in with it; the rest of the import
stays), the reply is still 200 with `done` false, and the failed and undone steps say what
happened. `advice` holds what the person should still do, such as turning off a desktop app's start
at login. A dry run changes nothing and reports the same steps, details and advice the switch
would, from the same plan: only what changes between the two calls (a registry that stops answering,
a program that stops on its own) can make the switch differ.

Refused with 409 `conflict`: CLIProxyAPI runs as a system service (the message gives the command
to stop it), several programs run the same config, another program answers on the address,
CLIProxyAPI serves HTTPS and core plain HTTP or the other way round, or pluxy already took over a
setup; with 400 for a path that is not absolute, not a file or not inside
the home folder. Stopping and starting CLIProxyAPI works on Linux only: on macOS and Windows a switch
that needs to stop it fails at that step, and says how to stop it yourself (on macOS, the `launchctl`
command for a launch agent).

`POST /setup/switch/back` with `{"dry_run": true}` undoes the switch, with the same reply: core
first reads the auth files it will write, and stops there if one cannot be read; answers on its old
address again (or on a free port of the same host when that one is taken) and stops answering on
CLIProxyAPI's; turns off its accounts that share a sign-in with CLIProxyAPI, so the two never renew
the same sign-in, and waits for renewals under way; writes the sign-ins it renewed since the switch
into CLIProxyAPI's auth files, keeping each file's other fields and a copy of the old file in
`state/cpa-switch-backup/`, and leaves alone a file whose sign-in changed since the switch (an auth
file that is a symbolic link becomes a plain file, as when CLIProxyAPI renews a sign-in, and the file
it pointed to stays as it was); and
starts CLIProxyAPI the way it ran and waits up to 15 seconds for it to answer and stay up. A user
service is started through systemd; a program, EasyCLIProxyAPI's core included, is started again
with the environment it had (with this session's `XDG_RUNTIME_DIR` and `DBUS_SESSION_BUS_ADDRESS`;
a switch recorded before pluxy kept that environment starts it with only the session's basic
variables, such as `HOME` and `PATH`), in a systemd scope of its own when a user manager runs, so that
it keeps running when pluxy stops or its service restarts. EasyCLIProxyAPI shows a core at its own
path as running and takes it over when the person presses Start or opens the app. A CLIProxyAPI
already running with that config is left as it is, and a user service the switch kept from starting
at login starts at login again. When it does not, `done` is false and `advice` says to
start it. When writing an auth file fails, core takes CLIProxyAPI's address back and turns the
accounts on again, so pluxy keeps its place until the switch back is tried again. A panel loaded over CLIProxyAPI's address loses its connection; `address` is where core answers now.
409 `conflict` when pluxy has not taken over a setup. Core keeps the switch in
`state/cpa-switch.json` until it is undone, and the accounts a switch back turned off in
`state/cpa-switch-back.json`.

## Packages and registries

A package is an extension (a provider or a client add-on) or a set of contributions, such as
themes, installed from a registry, a GitHub release, a git repository, a folder or a package file. A package with no program runs no process: enabling it makes its
contributions available, and disabling or removing it takes them away. A first start installs
nothing: every package, the bundled ones too, is installed by `POST /packages` or a setup pick.

| Call | What it does |
| --- | --- |
| `GET /packages` | `{"packages": [...]}`: the installed packages with `id`, `version`, `source` (where it was installed from: the `source` of its install, see below, with `kind` `file` for an upload and `commit` for a git clone; a URL's user name, password and query are hidden), `registry` and `url` (the registry and archive URL, for a registry install), `sha256` (of the archive, or of the copied folder's files), `enabled`, `installed_at`, `fingerprint` and `state` (see below), and `error` when `state` is `failed`; `trial` (`true` for a package on trial, see [Trials](#trials); left out otherwise); `tier` (`verified`, `bundled` or `unverified`, as it was when installed; [protocol.md](protocol.md#trust-tiers)), `signer` (the name of the key that vouched for a `verified` package) and `revoked` (why, when a registry revoked it; it is then disabled). From the installed manifest: `title` and `summary` when it has them, `kinds` (what the package adds: `provider` for a package whose program generates, `quota_reader` instead for one whose program reads quota and does not generate, as its program's `describe` says, which core reads by running the program once when the package is installed, updated, turned on or changed on disk, also while it is turned off unless a registry revoked it (`provider` for a package whose program declares nothing else, and after a run that failed, until core starts again or the package changes), `command` for one with commands, `theme` for one with themes, `client` for a coding-tool add-on; `[]` when the manifest cannot be read) and `contributions`, the number of each kind of contribution, such as `{"theme": 2}`; `permissions`, what the package asks to be allowed (its manifest's `permissions` and the permissions its pages declare, such as `config.read`; sorted, without repeats, `[]` for none or when the manifest cannot be read); `settings` (`true` when the manifest declares settings, so `GET /extensions/<id>/config` has a form to show; left out otherwise); and `reads_prompt` (`true` when the package declares a virtual model that is sent the text of each request, see `needs` in [protocol.md](protocol.md); left out otherwise). A package also has `pinned` (`true` when it is pinned; left out otherwise), `previous` (the version kept for rollback), `rolled_back` and `update`; see [Updates, pins and rollback](#updates-pins-and-rollback). `home` is the name of the home that manages the package, on a device linked to a home that has it installed (left out otherwise): the device refuses its enable, disable, remove, install, update, try, keep and rollback, and pin and unpin stay its own, except that a pin of another version than the device runs is refused ([Settings a home manages](link.md#settings-a-home-manages)) |
| `GET /registries` | `{"registries": [...]}`: each registry's `name`, `url`, `signer` and `official` (the key core trusts that signed its index, and whether it is pluxy's own), `key_id` (the key that signed it, trusted or not), `bundled` (its index is the one this build shipped with), and what it offers, `packages`, or `error` when it could not be read (a signature that does not match is such an error, and so is an older or unsigned copy of an index core has read signed; see [protocol.md](protocol.md#signed-indexes)) or the revocations it lists could not be recorded. A package has `id`, `title`, `summary`, `kind` (`provider`, `client`, `theme`) and `kinds` (every kind it adds; from `kind` when the registry lists no `kinds`) when its registry says them, `tier` (`verified`, `bundled` or `unverified`, as core works it out; [protocol.md](protocol.md#trust-tiers)) and `signer`, `suggest` (`setup` when setup offers it; the slots a registry suggests a package for show in `GET /pieces`), `slots` (the slots the registry suggests it for, `[]` for none), `permissions`, `reads_prompt` (`true` when the registry entry says the package declares a virtual model that is sent the text of each request, or in an index older than version 1 when `kinds` includes `virtual_model`; left out otherwise), `categories`, and `releases` (`version`, `protocol`, `platforms`, `requires_core`, and `revoked` with the reason for a revoked release; `platforms` is `["any"]` for a package with no program; `runs_here`, whether the checks core can make before downloading pass for this release on this computer, and `why_not`, in plain words which one does not, left out when `runs_here` is true: the release is revoked, needs a newer core, speaks a protocol core does not, has no archive for this computer, has an archive address core would not download from (only `https://`, or a path inside a local registry's folder), or is an app-only package core does not install or adds something this pluxy does not know; `runs_here` is not a promise that the archive installs, since its digest, size and contents are checked only when it is downloaded). Reading a registry applies its revocations ([protocol.md](protocol.md#revocation)) |
| `GET /trusted-keys` | `{"keys": [...]}`: the keys core trusts to vouch for packages, each `name`, `key` (the public key line), `key_id` and `official` (pluxy's own, built in) |
| `POST /trusted-keys` | Trusts a key: `{"name": "home", "key": "<public key line>"}`, the line `pluxy-pack -keygen` prints (the `.pub` file's two lines work too). Writes `packages.trusted_keys`. 200 with `{"key": {...}}`; 400 for a key that does not parse or a name that is not 1 to 32 lower-case letters, digits, `.`, `_` or `-`, or is `pluxy`; 409 when the name or the key is already trusted |
| `DELETE /trusted-keys/{name}` | Stops trusting a key, and forgets the signing times of the indexes core read signed by it. Packages already installed keep the tier they were installed with. 204; 404 for an unknown name |
| `POST /packages` | Installs a package; see below |
| `POST /packages/upload` | Installs a package file sent as the body; see below |
| `POST /packages/{id}/enable` | Starts the package and routes to its accounts. 200 with `{"package": {...}}`; 404 when it is not installed; 409 `conflict` when it is revoked; 422 `refused` when it did not start (it stays disabled) |
| `POST /packages/{id}/keep` | Keeps a package on trial: core copies its files out of the trial folder, saves its record and runs it from there, so it stays installed when core stops ([Trials](#trials)). 200 with `{"package": {...}}`, also for a package that is not on trial, which it leaves as it is; 404 when it is not installed; 422 `refused` when the copy does not start (the trial stays) |
| `POST /packages/{id}/disable` | Stops routing to it; requests already running on it finish, up to its drain timeout. Its files stay. 200 with the package |
| `GET /packages/updates` | The result of the last update check, from `state/updates.json`: `{"checked_at": "<time>" or null, "updates": [{"id", "installed", "version", "tier", "signer"}], "errors": [...]}`; see [Updates, pins and rollback](#updates-pins-and-rollback) |
| `POST /packages/updates/check` | Checks for updates now and replies as `GET /packages/updates`. It installs nothing |
| `POST /packages/{id}/update` | Installs the version the last check offered for the package, from the package's own source. Takes an optional body `{"allow_unverified": true, "expect_sha256": "..."}`. 200 with `{"package": {...}}`; 404 when it is not installed; 409 `conflict` when it is pinned or no update is offered for its installed version (check first); 409 `changed` when the release is no longer the one whose `sha256` the gate showed and `expect_sha256` names; 409 `unverified` with `gate` when the new release is unverified and the call lacks `allow_unverified`; 422 and 502 as for an install |
| `POST /packages/{id}/rollback` | Switches the package back to its `previous` version. 200 with the package, and `notice` when the previous version's index could not be read; 404 when it is not installed; 409 `conflict` when it has no previous version or the previous version is revoked; 422 `refused` when the previous version's files are missing or changed since it was installed, or it does not start |
| `POST /packages/{id}/pin` | Pins the package so no update is offered or installed for it. Takes an optional body `{"version": "...", "allow_unverified": true, "expect_sha256": "..."}` (`expect_sha256` as for `POST /packages`). 200 with the package; 404; 400 `invalid_request` for a `version` that is not valid; other errors as for an install |
| `POST /packages/{id}/unpin` | Lets the package be offered updates again. 200 with the package; 404 when it is not installed |
| `DELETE /packages/{id}` | Disables the package and removes its files, and those of its `previous` version, once its requests have finished, and the settings it kept (they stay when the config runs an extension with the same ID from `extension.manifest`, and under a `config.yaml` for the prompt-cache keeper; when the package is removed but its settings are not, the call fails with that said, and a second `DELETE` removes them) and the data it kept in core's `state/tool-data` folder (a coding-tool add-on whose tool is still connected keeps it, since it holds the settings that disconnecting puts back: the call fails with that said, and a second `DELETE` after the disconnect removes it). Its accounts stay. 204; 400 `invalid_request` when the ID is not `publisher/name`. With `?trial=true` it removes the package only while it is on trial ([Trials](#trials)), and is 409 `conflict` once it has been kept |

A package's `state` is `disabled`; the running extension's state (`active`, `idle`, `starting`,
`crashed`, `quarantined`); `active` for an enabled package with no program whose contributions are
loaded; `failed`, with `error`, when it is enabled but could not start or its contributions could not
be loaded; or `stopped` when it is enabled in safe mode, which loads no package.

**`POST /packages`** takes `{"source": {...}, "version": "...", "enable": true, "replace": false, "allow_unverified": false, "expect_sha256": "...", "trial": false}`.
`source` says where the package comes from; its `kind` is one of these:

| `kind` | Other members | Where core gets the package |
| --- | --- | --- |
| `registry` | `id` (required), `registry` | A configured registry: the one `registry` names, or else the first that lists `id`. |
| `url` | `url` and `id` (both required) | The registry index at `url`, once; the URL is not added to the config. An `https://` URL, or an absolute path on core's machine. |
| `github` | `repo` (`owner/name`, required), `tag`, `id` | The `index.json` asset of the GitHub release `tag` of `repo` (the latest release without `tag`), as `pluxy-pack` writes it, read from the release's download URL, with the archives it lists beside it. No GitHub API is used. `id` is needed only when the index lists more than one package. |
| `git` | `url` (required), `ref`, `id` | A shallow clone (`--depth 1`) of the git repository at `url`, of the branch or tag `ref` or the default branch, installed as a folder. Only `https://` URLs. |
| `folder` | `path` (required), `id` | The folder at `path`, an absolute path on core's machine, copied into the packages folder. |

The older form, `{"id": "pluxy/codex", "version": "...", "registry": "mine", "enable": true}`, is a
`registry` source and still works; a request gives either `source` or `id`, not both. Without
`version`, core takes the first release listed that runs here; for a `git`, `folder` or uploaded
package, `version` must match the manifest when it is given. When `source` has an `id`, the
manifest's `id` must be that one.

**The consent gate.** Core installs a package whose tier is `unverified`
([protocol.md](protocol.md#trust-tiers)) only when the call has `"allow_unverified": true`: a client
sets it after showing a person what the package is and what an unverified package can do. Without
it the call is 409 with `{"error": {"code": "unverified", ...}, "gate": {...}}`, and nothing is
downloaded or installed. `gate` has what core knows before downloading: `id`, `version`, `source`,
`title`, `summary`, `kinds`, `permissions` and `reads_prompt` (`true` when the registry entry says a virtual model reads your prompts, or in an index older than version 1 when `kinds` includes `virtual_model`; left out otherwise) from the registry entry, and `sha256` and `size` of
the archive core would install. For a `folder` source core reads the `pluxy-extension.json` at the
top of the folder (a regular file of at most 1 MiB; it does not follow a link) and, for an uploaded
package, the one at the top of the archive, and fills `id`, `version`, `title`, `summary`, `kinds`,
`permissions` (the manifest's `permissions` and the permissions its pages declare, sorted) and `reads_prompt` from
it; an upload's `sha256` and `size` are those of the file, and a folder's `sha256` is the digest of
the folder's contents: every file's path, mode and bytes (`.git` left out), which is also the `sha256` of the package once it is installed
(a folder has no `size`). A folder core cannot install (it has no manifest at its top, has more than 10000 entries or 512 MiB, holds a link that
leaves it or anything but files and folders), and a package file core cannot install (not a gzip-compressed tar, no manifest at its top, an entry that leaves it, a link or other special entry, two entries with one name, or more than 10000 entries or 512 MiB unpacked), get no gate: the call is 422 `refused` and says why, in the words an install would use. A folder install that carries `expect_sha256` is 409 `changed` when
the files core copies from the folder have another digest, a changed program as much as a changed manifest, and nothing is installed. When the manifest cannot be read or understood, the
gate has no `id`, `version`, `title`, `summary`, `kinds`, `permissions` or `reads_prompt` and the install itself reports the problem. For a `git` source, core makes a temporary shallow clone, reads its manifest and hashes its files the same way as a folder, sets `gate.source.commit` to the cloned commit, and removes the clone; a clone or hash failure is returned instead of a gate, and a `git` install carrying `expect_sha256` is 409 `changed` when the cloned files have another digest. `gate` also has `tier`, `key_id` when the index is signed by a key core does not trust, `signed_by` when a key core
trusts signed the index but its entry does not mark the package as verified, and `notice`, the text to
show, which says the program runs as the person and can read every account's sign-in and pluxy's
local key, which lets it manage pluxy. To install what the person saw, send the call again with `allow_unverified`, the
gate's `version` and `"expect_sha256"` set to its `sha256`: if the registry now offers other files,
the call is 409 `changed` and nothing is installed. Core also refuses a package whose manifest adds
other kinds, or asks for other permissions, than its version 1 registry entry lists, and, from an index of any version, one that reads the text of your requests when its entry does not say `reads_prompt` (in an index older than version 1, when it does not list `virtual_model`). A `git`, `folder` or uploaded package is
always `unverified`, so core answers 409 before installing it; for a folder core reads the folder to digest it, for a git source core reads a temporary clone and removes it, and for an upload core unpacks the file into its working folder with the checks an install makes, reads the manifest and removes it; none installs anything.
When an install is refused because of the package's manifest or files, the message
names the source the person gave (the folder, or "an uploaded package file"), not a folder core uses while it works.

**`POST /packages/upload`** installs a package file: the body is the archive (`.tar.gz`, as
`pluxy-pack` writes it), at most 512 MiB, and the query takes `id`, `version`, `enable`,
`replace`, `allow_unverified` and `trial` (`true` or `false`) with the same meaning as above, and `expect_sha256`, the
`sha256` the gate showed: core compares it with the digest of the file it receives before unpacking anything, and when the
file is another one the call is 409 `conflict` and nothing is installed; an upload is
always `unverified`, so without `allow_unverified=true` it is 409 `unverified` with the `gate` described above:
core receives the file (within the same limit), unpacks it into its working folder as an install does, reads its top-level `pluxy-extension.json`, writes
nothing outside its working folder, and discards both; the scan stops when the request ends. At most 2 such uploads are read at
once: another is 429 `rate_limit` before core reads its body, and can be sent again once one has ended. An upload with
`allow_unverified=true` is not counted. A file that is empty or too large is refused
as for an install, not given a gate. Core checks the archive as it checks a
registry's, except that no index pins its digest. A larger body is 413 `invalid_request`; an
unknown query parameter or a value that is not `true` or `false` is 400 `invalid_request`.

### Trials

With `"trial": true` (`trial=true` for an upload), the package is installed for this run of core
only. It goes through every step and check an install does, the consent gate included, and runs
like any other package, but `GET /packages` shows it with `trial: true`, its files are kept in the
packages folder's `.trial` folder, and it is never written to `packages.json`: when core stops it is
gone, and core deletes any trial files left over when it starts. `POST /packages/{id}/keep` turns
it into a normal install, and `DELETE /packages/{id}` removes it at once.

- A trial over an installed package of the same ID is 409 `conflict`, with or without `replace`:
  the trial would stand in for the installed copy until core stops. Remove the package first.
- Installing a package of the same ID again as a trial replaces the trial as an install replaces an
  installed version (`replace` is needed for other files at the same version), and only that package
  restarts. A normal install of the same ID replaces the trial with an installed copy.
- A trial's log lines (its program's stderr) are also sent as `package.log` events
  ([Events](#events)); a package that is not on trial sends none.

**Sources read on core's machine.** A `folder` source and a `url` source that is a path make core
read its own disk, and a `git` source makes it run the `git` program. Core takes these only from a
call that comes from its own machine ([Where a call comes from](#where-a-call-comes-from)), whatever
`management_allow_remote` says; from another machine they are 403 `local_only`, and the message
says to upload a package file instead. Registry, `https://` URL, `github` and upload installs work
from any machine the management API answers.

**Every source goes through the same steps.** Core resolves the source, fetches it, checks the
digest when the source pins one (a registry index does), unpacks the archive or copies the folder,
checks the manifest, stages the files in the packages folder and then switches to them as a config
change does. A check that fails leaves nothing installed.

- Downloads: an index must arrive within 30 s and be at most 8 MiB. An archive must arrive within
  10 minutes and have exactly the size its index lists, at most 512 MiB. Any download that sends no
  data for 30 s is stopped. A clone must finish within 5 minutes and stay under 1 GiB on disk and
  40000 files and folders, `.git` included. The error names the package and the limit.
- Archives: an entry with an absolute path, a `..` element or a backslash, a link of any kind,
  anything but a file or folder, or a folder entry that carries data is refused; so is an archive of
  more than 10000 entries or 512 MiB unpacked, with a further 40 MiB in all for the archive's own
  tar headers.
- Folders and clones: core copies files and folders, follows a link only when it stays inside the
  folder and points at a file, and refuses one that leaves it; it skips `.git` folders. The same entry
  and size limits apply. A folder without `pluxy-extension.json` at its top is refused.
- It installs the package but does not enable it, unless `enable` is `true`. A package that is
  installed and not enabled has `state` `disabled` and serves nothing. Installing another version of a
  package that is already enabled keeps it enabled, whatever `enable` says.
- When it enables the package and the package does not start, a package that was not installed before
  stays installed, disabled, and the call replies 422 `refused` with the package in the body.
- Installing another version of an installed package replaces it. When it is enabled, the new version
  starts before the old one drains, and when the new one fails to start the old one stays. Core keeps the old version's files and records the version as the package's `previous`; the version that was `previous` before is removed. Installing the same version again keeps `previous`.
- Installing a package that is installed from another source (another registry, URL, repository or
  folder, or an upload over any of them) is 409 `conflict` unless `replace` is `true`.
- Installing the same version again changes nothing when its files are intact; with `enable` it
  enables a disabled package. When the source now gives other files for an installed version (another
  digest), the call is refused (422 `refused`) unless `replace` is `true`; remove the package first,
  or replace it.
- 200 with `{"package": {...}}`, and `notice` when the package, once enabled, adds a virtual model another enabled package also adds: it names the other packages and the one whose model requests go to (the package whose ID sorts first; [protocol.md](protocol.md#routing-strategies-and-virtual-models)). `POST /packages/upload`, `POST /packages/{id}/enable` and `POST /packages/{id}/update` give the same `notice`. 400 `invalid_request` for a `source` that is not one of the kinds
  above or lacks a member it needs; 403 `local_only` as above; 404 `not_found` when no registry has the
  package, or the version or registry named is unknown; 409 `conflict` when the package is installed
  from another source; 422 `refused` for an invalid `id` or `version`, a package with no release for this
  platform, a missing `git` program, or an archive, folder or manifest that fails a check (nothing is
  installed); 502 `fetch_failed` when the index, archive or repository could not be fetched, or
  not within its time limit.

Package changes go through the same steps as a config change: core reads the config file, prepares
everything with the package change applied, and switches in one step, so a config file that does not
load also refuses a package change. One package change runs at a time. Replacing a version that is installed keeps its files aside until the change has gone through, and puts them back when it fails. Before it sets the files aside, core writes a journal beside them in the `.staging` folder of the packages folder. When core stops before the change is finished, it reads the journals at its next start and puts a set-aside copy back when the folder of the version the install record lists (as the installed or the `previous` version) is missing, or when the files in that folder differ from the record while the set-aside copy matches it. When a journal is missing or cannot be read, core reads the manifest of the copy set aside beside it and puts that copy back the same way when its id, version and fingerprint match the record; otherwise it keeps that staging folder, logs where it is, and starts. It logs each repair and never deletes a copy that matches the record.

### Updates, pins and rollback

**Checking.** `POST /packages/updates/check` reads every configured registry (the bundled one too) and the source index of each installed package that came from a registry URL or a GitHub release (for GitHub, the index of the latest release, whatever tag the package was installed from). It applies the revocations they list as `GET /registries` does, records the result in `state/updates.json` and replies as `GET /packages/updates` does. For a package installed from a registry, a registry URL or a GitHub release, the update is the first release its index lists (newest first) that runs here (its protocol, platform and `requires` core version fit, and it is not revoked), that is listed before the installed version, and whose version is higher than the installed one by [Semantic Versioning](https://semver.org/#spec-item-11) order (`MAJOR.MINOR.PATCH` compared as numbers; a pre-release such as `2.0.0-rc.1` is lower than `2.0.0`). When the index does not list the installed version, or either version is not of the `MAJOR.MINOR.PATCH` form, nothing is offered: core never offers an older version. Packages installed from git, a folder or a package file are never checked, and neither are pinned packages. A check replaces the result of the one before it; `errors` has a message for each index that could not be read or whose revocations could not be recorded, and the packages that came from it get no offer.

`GET /packages/updates` replies `{"checked_at": "2026-12-01T08:00:00Z", "updates": [{"id": "acme/themes", "installed": "1.0.0", "version": "1.0.1", "tier": "verified", "signer": "mine"}], "errors": []}`. `checked_at` is `null` before the first check. `tier` and `signer` (left out when empty) are the registry's trust for the offered release, as in `GET /registries`. An offer is listed only while the package is still at `installed`, is not pinned, and is not the version the package was rolled back from (`rolled_back.from`), so a version that crashed is not offered again; a newer release is. The offered version is also the package's `update` in `GET /packages`, under the same condition.

**Daily check.** Core reads no registry on its own unless `packages.update_check` is on ([config.md](config.md#packages)); the one exception is its bundled registry, read once at the first start of a new build so that packages installed from it take the files the build comes with ([extensions.md](extensions.md#packages-that-come-with-pluxy)). With the switch on, core checks once a day: at its start when the last check is more than a day old, then every 24 hours. It installs an update on its own only when `packages.auto_update` is also on, after one of these daily checks, and only for a package that is `verified`, with a new release `verified` by the same signer, that is not pinned. It installs only the release that check offered: core keeps the archive's `sha256` with the offer in `state/updates.json`, refuses an archive with another digest, and refuses a download whose index is no longer `verified` by the installed version's signer, logging why; the update then waits for a person. Core reads both switches again just before each install, so turning either off stops the installs that have not started. Everything else waits for a person to call `POST /packages/{id}/update`. A check a person asked for never installs. Neither runs in safe mode.

**Installing an update.** `POST /packages/{id}/update` goes through the same steps as `POST /packages` for the version the last check offered, from the package's own source, so the consent gate applies: an unverified new release is 409 `unverified` with `gate` unless the body has `"allow_unverified": true`. Send the gate's `sha256` as `expect_sha256` with it, as for `POST /packages`, so core installs only the release the person agreed to.

**Previous version.** When an install of another version commits, the package's `previous` is the version it replaced: `version`, `source`, `registry`, `url`, `sha256`, `fingerprint`, `tier`, `signer`, `revoked` and `installed_at`, as the package has them. Its `url` and `source` are redacted as the package's are. Removing the package removes the files of both versions.

**Rollback.** `POST /packages/{id}/rollback` switches to `previous` through the same steps as an install: when the package is enabled, the previous version must start before core switches to it, and when it does not start the current version stays. For a previous version installed from a registry, a registry URL or a GitHub release, core first reads that source's index (for GitHub, the latest release's) and applies the revocations it lists, as an install does, so a previous version revoked since the last check is refused with 409 `conflict`. When the index cannot be read, core still rolls back on the revocations it already knew of, since a rollback usually undoes a broken update, and says so in the reply's `notice` and in its log. Core then checks the previous version's files against the fingerprint recorded when it was installed. The package keeps its enabled and pinned state, gets `rolled_back` (`{"from": "1.0.1", "reason": "on request", "at": "<time>"}`, `from` being the version it left), and has no `previous` afterwards. Core removes the version it left once that version's requests have finished.

**Automatic rollback.** When an enabled package's program is quarantined after repeated crashes (`extensions.<id>.restart.quarantine_after` sets how many; [config.md](config.md#extensions)) within 10 minutes of the package's `installed_at`, and the package has a `previous` that no revocation core knows of covers, core rolls back on its own. It reads no index first, so a revocation published since core last read the package's index does not stop it. It records `rolled_back` with a `reason` that says how long after the install the quarantine came, how many crashes in a row there were and the last error. A package that has rolled back has no `previous`, so it never rolls back twice.

**Revocation of the previous version.** When an index core reads revokes the version a package keeps as `previous`, core records the reason in `previous.revoked` and does not roll back to it. A revocation core has not read yet is not known: a rollback a person asks for reads the index first, and an automatic one goes by the revocations core knows of.

**Pins.** `POST /packages/{id}/pin` pins the package: no check offers it an update and no update, by call or by `packages.auto_update`, installs one. With a `version` other than the installed one, core first installs that version from the package's own source, through the same steps and consent gate as an install (the call is 422 `refused` for a package installed from git, a folder or a package file, which hold only one version), and then pins. `POST /packages/{id}/unpin` takes the pin off.

## Accounts

An account is one way into a provider: a sign-in or an API key.

| Call | What it does |
| --- | --- |
| `GET /accounts` | `{"accounts": [...]}`: every account (see [Account fields](#account-fields)). The query `extension=<ID>`, `health=<state>` and `kind=<kind>` keep only the accounts that fit all of those given (`kind` is the credential's kind, `oauth`, `api_key` or an extension's own; `subscription` and `key` stand for `oauth` and `api_key`); one that fits nothing gives an empty list |
| `GET /accounts/{id}` | `{"account": {...}}`: one account, as `GET /accounts` shows it. 404 `not_found` for an ID no account has |
| `GET /login-methods` | `{"extensions": [{"extension", "methods"}]}`: how each extension core has loaded can add an account, from its kept `describe` reply, so its program need not run. A method has `method` (the name a sign-in call uses), `kind` (`browser`, `device` or `api_key`), `access` (`subscription` or `key`, as the extension declares it; absent when it does not), `label`, `about` (what the method is for, for people; absent when the extension does not say), `more` (`true` for a method most people never need) and `inputs`; each input has `name`, `label`, `secret` (the value is to be hidden as typed) and `optional` |
| `POST /accounts` | Starts a sign-in that adds an account, and replies 202 with `{"login": {...}}`; see [Sign-ins](#sign-ins). On a device the account then goes to the home by itself; `"only_here": true` keeps it on this pluxy, as it does in `POST /accounts/import` and, as a form field, in `POST /codex/import` and `POST /vertex/import` |
| `POST /accounts/{id}/login` | `{"method", "input", "login_proxy_url"}`: signs in again to an account added by a login, followed as a new sign-in is, and checked to be the same upstream account (see [Sign-ins](#sign-ins)). 409 `in_config` for an account set in the config; 409 `conflict` for an account lent by this pluxy's home; 409 `login_running`, with the running sign-in's ID in `error.login`, while a sign-in for the account runs |
| `PATCH /accounts/{id}` | Changes an account; see below |
| `DELETE /accounts/{id}` | Removes an account added by a login: 204. 409 `in_config` for an account set in the config; 409 `conflict` for an account lent by this pluxy's home (it goes when the link ends) |
| `POST /accounts/{id}/move-to-home` | On a device: moves this pluxy's own sign-in to its home, which keeps it and lends it back ([link.md](link.md#moving-a-sign-in-to-the-home)). `{"account", "account_here", "home": {...}}`: the ID the home keeps it under (another one when the home already has that account), the ID it has on this pluxy (its own when the home's ID is another account's here), and the home. 409 `conflict` when the account is lent by a home, turned off, waiting for a new sign-in (`reauth_required`), on hold with its provider, renewing or already has a move pending, when its `proxy_url` or a setting names this computer and the home is on another one, when this pluxy is not linked to a home, when its move was cancelled here (by a new sign-in or credential, or by linking to another home or becoming one) before it was sent (nothing was sent) or while it was on its way (the home keeps the copy it took, this pluxy keeps its own, and the message says so), or when the home refuses it with 409 (its message says why: another account there has the ID, it has the account turned off, or it does not run the account's extension; the sign-in stays here and refreshes again). 400 `invalid_request` when the home's address is plain `http` off this computer and tailnet, or when the home answers 400 `invalid_request`. 502 `home_refused` when the home's pluxy answers another 4xx (401, 403, 404 from a home too old to take moves, 413, or another with pluxy's error shape): it kept nothing, so the sign-in stays here and refreshes again. 502 `home_unreachable` when the home is not online (nothing moved). 502 `move_pending` when the move was sent but the home did not confirm it (no answer, a 5xx, an answer that cannot be read or that names no account): the home may have the account, so it stays moving here, unrefreshed, and the move finishes when the home confirms it on the next connect. 500 `internal` when the home took it but this pluxy could not save that on its own copy, which stays moving and goes on the next connect. 404 `not_found` for no such account: when it was removed here before the move was sent, nothing was sent; when it was removed while the move was on its way and the home took it, the home has it and lends it back |
| `POST /accounts/{id}/refresh` | Renews the account's credential now. 200 with `{"account": {...}}`. 409 `conflict` when the credential cannot be renewed (an API key, or an account lent by this pluxy's home) or the account is disabled; 404 for a broken account |
| `POST /accounts/{id}/cooldown/reset` | Forgets the cooldowns routing holds against the account; a ban stays. Replies `{"account": {...}, "cleared": n}` |
| `POST /accounts/{id}/resets/use` | Spends one of the account's banked resets (listed in `quota.resets` of [Quota readings](#quota-readings)), which resets some of its limits and cannot be undone; only a person asking here spends one, never routing. Takes `{"reset": "<id>", "request_id": "<optional>"}`: `request_id` is 8 to 64 bytes of letters, digits and `-` (core makes one when it is absent), the provider's idempotency key, so the same `request_id` never spends a second reset. Replies `{"outcome", "message", "request_id", "quota"}`: `outcome` is `used`, `already_used` (this `request_id` was spent before), `not_needed` or `unavailable` (the last two spent nothing). After `used` and `already_used` core forgets the cooldowns routing holds against the account, as `cooldown/reset` does, then reads its quota again, as `GET /accounts/{id}/quota` does, and returns it as `quota`; when that read fails `quota` is `null` and the reply is still 200. 400 `invalid_request` for no `reset` or a bad `request_id`, 404 for an unknown account, 422 `unsupported` when the account's extension cannot use resets, 409 `conflict` for an account its home lends (use the reset on the home), 409 `busy` while another `resets/use` call for the account runs, 503 when the account's extension cannot run. 502 with the provider's `error` means the outcome is unknown: the reply carries `request_id`, and sending the same one again retries safely. When the provider refuses the account's credential, core renews it and calls once more with the same `request_id`. A client that goes away does not stop a call already sent to the provider |
| `POST /accounts/{id}/test` | For a Claude OAuth subscription without a named model, asks for fresh quota (409 `conflict` if turned off). The result has `quota_check: true`, an empty `model`, and `limits` when available, in the same format as the quota endpoint. Here `ok` means the quota read succeeded. No message is sent and no sign-in ban is cleared. A token without usage access can fail this check even if it can send messages. With a named model or for other accounts, sends the account one small request, straight to its extension, leaving routing and cooldowns as they are, except that a test that works ends a `needs_login` ban routing put on the account (a `banned` one stays). Optional `{"model": "..."}`, named by its upstream name (what `GET /accounts/{id}/models` shows as the model's own ID), not by a name clients use (one ending in a [thinking suffix](config.md#thinking-suffixes) is sent as routing sends it); without one core takes the first model the account serves (422 `invalid_request` when it lists none). An account that only shows its quota (`quota_only`) takes no test request: 400 `invalid_request`. The request is `Hi`, with at most 16 output tokens. Replies `{"result": {"ok", "model", "served_model", "latency_ms", "reply", "finish_reason", "usage", "error"}}`; `ok` is false, with `error`, when the upstream refused |
| `GET /accounts/{id}/quota` | The account's plan and usage windows as its provider reports them: `{"fetched_at", "quota"}`. Each call asks the provider, unless it carries `max_age` (a duration such as `120s` or `5m`): then core answers with the reading it holds when that is no older, and when no window it showed has reset since, and asks the provider only otherwise (400 `invalid_request` for a `max_age` that is not a duration). A call with `max_age` also does not ask again an account whose provider said it has no quota (the 422 below), for as long as the account list shows its `no_quota`. The panel reads with `max_age=120s`. `quota` has `plan`, `plan_tier` (where the plan sits on a fixed ladder: `500`, `200`, `api`, `100`, `80`, `50`, `30`, `20`, `15`, `10`, `8`, `5`, `3` or `free`; absent when the provider does not say; a Claude subscription has `20` for Pro, `100` for Max, `200` for Ultra or `free`, and none for Team or Enterprise), `plan_ends_at` (Unix seconds), `limits`, `resets` (the account's banked resets, when it holds any: each `{"id", "label", "left", "expires_at", "usable", "reason", "clears"}`, spent with `POST /accounts/{id}/resets/use`) and `raw` (the provider's own replies, for what `limits` has no place for). Each limit has `id` and `label`, and of these what the provider gives: `used_percent`, `used`, `limit`, `remaining`, `unit`, `unlimited`, `resets_at` (Unix seconds), `window_seconds`, `models` (when the limit covers only some of the account's models) and `feature` (true for a limit on one feature of the plan, which core never holds the account or a model on). 422 `unsupported` for an account with no plan or balance to read (such as an API key of a provider that has plans, or an upstream with no quota endpoint) or whose extension reads no quota; for a turned-off account the call asks no provider: it replies with the last reading kept (`fetched_at` says when it was read), or 409 `conflict` when none is kept; 502, with the provider's code, when the provider refuses |
| `GET /accounts/{id}/quota/history` | The readings core kept of the account, oldest first: `{"account", "readings": [{"fetched_at", "source", "quota"}, ...]}`, each as `GET /accounts/{id}/quota` gives it but without `raw` (see [Quota readings](#quota-readings)). Takes `since` (an RFC 3339 time, or a duration back from now such as `24h` or `7d`) and `until` (an RFC 3339 time), as the usage calls do; at most the newest 5000. Reads nothing from providers. 400 `invalid_request` for a bad `since` or `until`, 404 for an unknown account |
| `GET /accounts/{id}/models` | `{"models": [...], "from"}`: the models the account serves, each with `names` (what clients ask for it by after the account's exclusions, aliases and prefix) and `excluded`. `from` is `account` (read from the provider), `extension` (the extension's built-in list), or left out when the config lists them. A turned-off account added by sign-in gives its last list, or 409 `conflict` saying it is turned off when core has none: core does not use a turned-off account's sign-in |
| `POST /codex/import` | Adds a Codex sign-in (its `auth.json`) as a Codex account, through the login method of an installed provider that takes such a file (the Codex provider's `codex_cli`; see [protocol.md](protocol.md#login_file)); 404 `not_found` when none is installed. Multipart form data with the file in the field `file`. The account's ID is `codex-`, the sign-in's email and the first 8 characters of its ChatGPT account ID (`codex-` and those characters alone without an email; each character other than a letter, a digit, `.`, `_` and `-` becomes `_`). A file that is not JSON is 400 `invalid_json`; one signed in with an API key, with no ChatGPT tokens, with no ChatGPT account, or made for another app is 400 `invalid_codex_sign_in`. Replies `{"status": "ok", "account", "email"}`, and `"move_cancelled": true` when the new sign-in cancelled the account's pending move to a home. The Codex CLI keeps renewing its own copy: [`POST /setup/sign-ins/codex/use`](#use-a-sign-in-found-on-this-computer) moves it instead |
| `POST /accounts/import` | Adds the accounts of one CLIProxyAPI credential file: `{"name": "<file>.json", "content": "<its text>"}`. Core reads no file of its own machine for it. `name` is a `.json` file name with no folder, and gives the account its ID. Replies `{"imported": [{"id", "extension", "ignored"}], "skipped": [...]}`: `ignored` lists the file's settings core does not support yet and the alias entries left out because an earlier one has the same alias, and `skipped` says why another account of the file was not added (a Codex file can hold two). 400 when nothing could be added: a `name` that is not a `.json` file name, a file that is not a JSON object, of a type the import does not take, with no token, or with routing fields the router refuses. 409 when every account was one core already has: the store or the config has the ID, a running sign-in will take it (letter case aside), the ID or its public ID is another account's, or another account already holds its sign-in. 413 for a file over 1 MiB. Neither the reply nor core's log holds anything of the file but the account IDs, the extension, the names of the settings it ignored, and the alias and model names of the alias entries left out; never a token |
| `POST /vertex/import` | Adds a Google service account key as a Vertex account, through the login method of an installed provider that takes such a file (the Gemini provider's `service_account`; see [protocol.md](protocol.md#login_file)); 404 `not_found` when none is installed. Multipart form data with the key in the field `file` and an optional `location` (a form field or a query parameter; a new account gets `global` without one). Importing a key whose account `vertex-<project>` exists keeps that account's location, and a different `location` is 409 `conflict`, as is an ID that another provider's account or a non-Vertex account holds, and a key that more than one installed provider's login method takes; an ID that a config account holds is 409 `in_config`. Replies `{"status": "ok", "account", "project_id", "email", "location"}` |

Calls that name an account by `{id}` take its ID. An account set in the config is signed in to and
removed only in the config: `DELETE`, `POST /accounts/{id}/login` and `POST /accounts/{id}/refresh` on one answer 409 `in_config`.
`PATCH` changes one as it changes any account (see below): core writes the change into the account's
entry in the config file, leaving every other byte of the file as it was, and loads the file at once.
`disabled` on a config account turns it off (`true`) or on (`false`, which also lifts its ban)
without touching the file. Core keeps the config accounts a person turned off in
`state/turned-off.json` beside the config, so they stay off across a reload and a restart; a reload
drops an ID the config no longer has, so an account removed and later added back starts on. The calls that change nothing about the
account (`cooldown/reset`, `test`, `models`, `quota` and `resets/use`) work on a config account as on any other.

An account lent by this pluxy's home ([link.md](link.md#accounts-a-home-lends)) is changed only on the
home: `DELETE`, `POST /accounts/{id}/login` and a `PATCH` of anything but `disabled` answer 409
`conflict`.

An account's credential goes only to the extension the account belongs to, the one that created it.

**`PATCH /accounts/{id}`** takes any of these members; a member left out stays as it is.

| Member | Meaning |
| --- | --- |
| `disabled` | `true` or `false` |
| `label` | The account's name for people: trimmed, one line, at most 64 characters (400 otherwise). `""` or `null` takes it away, which leaves the last label the provider gave the account (an imported credential file's e-mail address, for example), or none when it never gave one. An account with no provider's label on record treats its label as the provider's. An account set in the config has no label (its `id` is its name): 409 `conflict` |
| `only_here` | On a device, for its own account: `false` sends the account to the home by itself, and at once when an earlier try failed or the home has not confirmed one; `true` keeps it on this pluxy ([link.md](link.md#moving-a-sign-in-to-the-home)). 409 `conflict` for one the home has or may have already, and for `false` on a pluxy linked to no home |
| `only_if` | With `only_here` and no other field, `{"sign_in", "home"}`: make the change only while the account still holds the sign-in `sign_in`, as `GET /accounts` gave it, and, with `home`, while this pluxy is linked to the home of that core ID. Otherwise 412 `conflict`, and nothing is changed. An account sent to the home this way stays here when a later sign-in, import or API key does not prove to be the same account at the provider. A pluxy from before `only_if` refuses the call with 400 and changes nothing |
| `api_key` | A new API key for an account whose credential is an API key: it replaces the stored key. It is what a change of address carries (below). 400 `invalid_request` for an account that signs in another way, and for an account set in the config, whose key changes only in the file. 409 `conflict` for another key while the account's move to the home is pending: nothing changes; wait until the home confirms the move, then replace the key there, or, on a pluxy no longer linked to that home, sign in to the account again. Edits without a new key are accepted meanwhile, but can be lost when the move finishes ([link.md](link.md#moving-a-sign-in-to-the-home)) |
| `settings` | The extension's settings for the account, an object that replaces all of its settings (core passes them to the extension as they are); `null` removes them. A placeholder as `GET /accounts` shows it is accepted only where that secret is now: a list item may move within its list, a placeholder anywhere else is 400 `invalid_request`, and one that matches no secret the account's settings hold now (or that was made before core restarted) is 409 `conflict` |
| `priority`, `weight`, `quota_only`, `spend_paid_usage`, `disable_cooling`, `max_concurrency`, `request_retry`, `prefix`, `models`, `excluded_models`, `model_alias`, `proxy_url`, `headers`, `timeouts` | The account's routing fields, by their config names ([Accounts](config.md#accounts)); `null` sets one back to its default. `quota_only` `false` (or `null`) for an account of a quota reader is 400 `invalid_request`: its accounts only show their quota |

A name not in this table is 400 `invalid_request`. The change is checked as a whole first, so a bad
member changes nothing.

**A change of address.** When a `PATCH` changes the account's upstream address, the scheme, host or port
of its `proxy_url` or of a `base_url` in its `settings` (or any key of its settings whose name ends in
`base_url`), the secrets the account kept do not follow it. The call is refused with 400
`invalid_request` unless it carries each of them again: the key as `api_key`, and, for an account that
holds secret header values or secrets in its settings, `headers` and `settings` with the values
written out and no redacted placeholder in them (`null` takes one away). The secrets of `settings` are all of them, whatever their length. An account whose key its provider bound to the address it was added at (a Claude or Codex key) cannot move: the call is refused, saying to remove the account and add it again. An account that signs in with
OAuth, and an account set in the config (whose key is in the file), has no way to carry its key in a
`PATCH`: the call is refused, saying to sign in again (remove the account and add it again) or to
write the key out at the new address in the config (`PUT /config`). Placeholders in `headers` and `settings` go back as they do in the config
([Placeholders](#placeholders)); one that stands for no secret the account holds is 409 or 400. An
account's `proxy_url` sent back as `GET /accounts` shows it keeps its password.

For an account set in the config, a member whose value is the one the account has now is not
written; `null` or a default value removes the field from the entry. The account's `id`, `endpoint`
and `credential` (its key) change only in the file. The change is refused, and the file left as it
is, with 409 `in_config` when core runs on a CLIProxyAPI `config.yaml` (the account's `edit_in_file`
says so); with 409 `conflict` when the file on disk holds a change core has not loaded yet or could
not load (the reply quotes why), when core loaded a new config while the edit was being made, and
when the file no longer holds the account; and with 422 `refused` when the edited file would not load.

### Account fields

| Field | Meaning |
| --- | --- |
| `id` | The account's ID |
| `name` | What to call the account for people, always set: its `label`; else, for an account added by a login, the e-mail address its provider gave (the identity's `email`, or another identity field ending in `email`), else `API key …` and an API key's last 4 characters (keys of 20 characters or more); else its `id`. An account set in the config is named by its `id` |
| `public_id` | The short stable ID client replies name the account by, never an email address or a label: `acc_` and 8 hex digits, a keyed digest of the ID. An ID of that shape is its own `public_id`. The key is made at the first start and kept in `state/account-key` beside the config. `X-Pluxy-Account`, the header a request pins an account by, takes either ID |
| `source` | `config` for an account set in the config, `login` for one added by a login, `home` for one your home lends this device |
| `edit_in_file` | For an account set in the config whose fields `PATCH` cannot write, why: core runs on a CLIProxyAPI `config.yaml`, so they change only in that file. Absent otherwise |
| `extension`, `kind`, `state`, `label` | The provider's extension, the credential's kind (such as `api_key` or `oauth`), `state` of its credential (`active`, `on_hold` when the provider refused to renew the sign-in because it put the account on hold (core stops renewing it, and a sign-in does not lift the hold: the person appeals with the provider first; a refresh by hand or a new sign-in clears the state once the hold is gone), or `reauth_required` when the provider refused the grant itself, so only a new sign-in brings the account back; pluxy sends no more automatic renewals for it (a refresh by hand still works), and it still serves requests with its access token until `expires_at`, unless the renewal was tried because the provider refused that token: then it is held at once), and its label |
| `disabled`, `reason` | Whether a person turned it off (an account set in the config too: see `PATCH /accounts/{id}`); why it needs a new sign-in |
| `health` | The account's state in one word (below) |
| `priority`, `weight`, `quota_only`, `spend_paid_usage`, `disable_cooling`, `max_concurrency`, `request_retry`, `prefix`, `models`, `excluded_models`, `model_alias`, `endpoint`, `proxy_url`, `headers`, `timeouts` | Its routing fields. `proxy_url` and secret header values are shown with placeholders. `quota_only` is `true` for an account that only shows its quota, which every account of a quota reader does |
| `settings`, `settings_inexact` | An account added by a login shows its `settings`, each secret replaced by a placeholder, by the rule that everything below a secret key is a secret. `settings_inexact` is true when they hold a number a client that reads numbers as float64 would change when writing it back (such as `9007199254740993`) |
| `cooldowns`, `cooldown_until`, `last_error`, `last_error_at`, `active_requests` | What routing holds against it now, described below. An account that receives no requests (turned off, broken or waiting for a sign-in) has none |
| `check` | The result of core's last account check: `state` (`checking`, `ok`, `failed`, `not_checked`), `detail`, `error` and `at`. Absent while core has none |
| `quota` | `{"fetched_at", "source", "quota"}`, the last quota reading of the account ([Quota readings](#quota-readings)): `source` is `check` for a reading core asked the provider for (`GET /accounts/{id}/quota`, routing, a package), and `reply` for one a reply the account served showed, merged into the one before. Kept across restarts until the account is removed, and absent for an account never read. The list reads nothing from providers to fill it |
| `no_quota` | Why the account has no quota to read, when its provider said so on a recent read (core keeps that until 15 minutes after its next background quota read, `routing.quota_refresh_ms`); absent otherwise. A client need not ask `GET /accounts/{id}/quota` for an account that has it, which would answer 422 `unsupported` |
| `created_at`, `updated_at`, `version`, `expires_at`, `refreshable`, `renewal_error` | The credential's record for an account added by a login |
| `sign_in` | For an account added by a login, names the sign-in or key it holds. Another one follows each new sign-in, import or API key, also when the account keeps its ID and `created_at`; a renewal and a move to the home keep it. For `only_if` and `move_receipts` |
| `serves_until` | For an account added by a login whose renewal the provider refused (`reauth_required`) and that still serves requests with its access token, when that token expires and routing holds it. Absent otherwise |
| `moving` | For a device's own sign-in with a move to its home pending ([link.md](link.md#moving-a-sign-in-to-the-home)), `{"home", "since"}`: the home's core id and when the move started. Its refresh is paused until the home confirms the move. Absent otherwise |
| `only_here` | On a device, for its own account: `true` when it stays on this pluxy, `false` when it goes to the home by itself. Absent for a lent or moving account and on a pluxy linked to no home |
| `not_moved` | For an account with `only_here` `false`, why it is not at the home yet and, where a person can do something, what would fix it. The account works and renews here meanwhile ; for one with `only_here` `true`, that the home lends the same account too |

`health`:

```json
{"state": "exhausted", "until": "2026-11-19T17:00:00Z", "why": "usage window used up",
 "source": "provider", "next_check": "2026-11-19T12:15:00Z"}
```

| `state` | Meaning | Comes back |
| --- | --- | --- |
| `ok` | Serving | |
| `cooling` | A short block: a rate limit or a failing endpoint | When `until` passes, or a request succeeds |
| `exhausted` | A usage window ran out, or its plan limits are used up and paid usage it has at its provider is held back because its `spend_paid_usage` is off (`action` `allow_paid_usage`; [config.md](config.md#routing)) | At its reset (`until`), or sooner when a check or any usage reading finds it has room; a held account also when its `spend_paid_usage` is turned on |
| `needs_login` | The provider refused the sign-in or key: it refused to renew the sign-in, or refused requests three times in a row. After a refused renewal the account keeps serving until its access token expires (`serves_until`), and `why` ends with that time; when a refused request started the renewal, it is held at once | When the account signs in again or gets a new key; one routing took out also when its sign-in renews, when its settings are saved with a change, when a test (`POST /accounts/{id}/test`) works, or when a try at `next_check` works |
| `banned` | The provider closed or suspended the account, put it on hold (its `state` is then `on_hold`), or refused it (no credit, no access) three times in a row | When a check at `next_check` finds it works again, or when a person enables it or signs in again; an account on hold (`state` `on_hold`) comes back when a refresh by hand or a new sign-in works |
| `disabled` | Turned off by a person | When a person enables it |
| `waiting_for_home` | An account its home lends ([link.md](link.md#accounts-a-home-lends)) whose token ran out, or that the provider refused, before the home sent a new one | When the home sends a new one; after a refusal, also 5 minutes later, when the account is tried again |
| `no_provider` | An account whose extension does not run on this pluxy: not installed (for an account its home lends ([link.md](link.md#accounts-a-home-lends)), and not one core installs by itself), turned off, or failed to start. It covers a sign-in made here, an account in the config file and one its home lends, such as after `pluxy ext remove` (which leaves a package's accounts; a device installs the package of an account its home lends again by itself when it can). It shows before the account's other states: until the extension runs, nothing can serve the account. `why` says which, `action` is `install_extension`, `enable_extension` or `check_extension` | When the extension runs |
| `broken` | Its credential file cannot be read; `why` names the file | When the file is fixed or replaced and core restarts, or the account is removed |

`source` is `provider` when `until` is the provider's own word, `backoff` when core chose it, and
`unverified` when the provider named a time core does not believe (more than 8 days away, or when the
provider named the usage window's length, more than an hour past it, whichever bound is longer; a
window length over 31 days raises nothing); such a block is held 30 minutes and checked within 15.
When several blocks hold the account, an `exhausted` one decides, then the one that ends last.
`next_check` is when core next reads the account's usage from its provider; absent when no check is
due. For a `banned` account it is when core next checks whether the provider took the account back
(an hour after the ban, then 2, 4, 8, 16 and 24 hours after each failed check), and for a
`needs_login` account routing took out, when it next tries the sign-in (30 minutes after, then 1, 2,
4 and 8 hours after each failed try); see [config.md](config.md#routing). It is absent while the
account waits for a request to try it.

`failures` is the evidence of refusals in a row: `count`, `since` (the first), `last`, and the last
refusal's `code`, `status` and `said` (the provider's words, with each value that looks like a key
or token replaced by `[redacted]`, as [protocol.md](protocol.md#secrets) says). An `ok` account has it after one or two refusals; three take the account out. `action` is
the one thing that fixes the account: `sign_in` (sign in again), `new_key` (enter a new key),
`edit_config` (change the account's key in the config), `check_provider` (fix the account with its
provider, then turn it back on), `wait` (it comes back by itself, or clear its cooldown), `turn_on`,
`check_home` (the sign-in is on the home: check that the home is online, and fix the account there),
`install_extension`, `enable_extension` or `check_extension` (the extension a lent account needs is not installed, is turned off, or does not run: `pluxy ext install`, `pluxy ext enable` or `pluxy ext list`),
or `allow_paid_usage` (it comes back when its plan resets; turning on its `spend_paid_usage` lets the
provider bill its requests now).

```json
{"state": "needs_login", "why": "Invalid API key", "source": "provider", "next_check": "2026-11-19T12:30:00Z",
 "failures": {"count": 3, "since": "2026-11-19T11:58:10Z", "last": "2026-11-19T12:00:00Z", "code": "auth",
              "status": 401, "said": "Invalid API key"}, "action": "new_key"}
```

Each entry of `cooldowns` is one live block, latest end first: `scope` (`credential` for the whole
account, `model` with its `model`, `endpoint`, which covers every account that names the same
endpoint, or `provider`, a pause of every account that sends to an upstream that keeps failing; see
[Routing](config.md#routing)), `kind` (`rate_limit`, `quota` or `cooldown`, the last for failures that gave no reset
time), `until`, `backoff_level` (how far up the backoff ladder a block with no reset time from the
upstream is) and `error`, the failure that set it. `cooldown_until` is when the latest block that
covers the whole account (its credential, its endpoint or its provider; blocks on one model do not count) ends.
`last_error` and `last_error_at` are the failure of the latest-started attempt that set a block. They
are cleared when an attempt that started after it succeeds. A success from an attempt that started
earlier does not clear them, and a failure from an attempt that started before a success is not
recorded.

A `broken` account is one whose credential file cannot be read: core knows it only by the file's name,
so `extension`, `kind` and `state` are empty and `why` names the file and the error. It never serves a
request, `PATCH` on it is 404, and `DELETE` removes the file.

### Quota readings

Core holds one quota reading of each account: the last one it read from the provider (`source`
`check`), updated by each reply that shows the account's quota (`source` `reply`; the Claude and
Codex providers read it from their upstream's rate-limit headers and stream events). A reply
replaces only the limits it showed and keeps the plan and the others, so the list stays current for
an account that serves without pluxy asking the provider anything. A reply's reading is dated
(`fetched_at`) when its extension read the upstream's headers, and a reply read before the reading
core holds leaves that reading as it is. Core reads an account's quota
itself only when it has no reading, when a window the reading showed has reset, when the reading is
older than `routing.quota_refresh_ms`, or now and then for what replies do not show
([config.md](config.md)).

Readings are kept across restarts in `state/quota.json`, and a history of them in
`state/quota-history.jsonl` for 30 days and at most 64 MiB: at most one reading every 5 minutes for
each account (the newest of those 5 minutes), plus each one in which the plan, the set of limits, a
limit's reset or whether a limit is used up changed. A write that would take the file past 64 MiB
drops the oldest readings first, down to 56 MiB, and while writing fails core holds at most 64 MiB
of readings waiting to be written, dropping the oldest down to 56 MiB. The history holds values, times and the
limits' names only, never the provider's own replies (`raw`). Removing an account removes its
readings. `GET /accounts/{id}/quota/history` and the `quota.history` host call read it.

The API keeps each limit's own fields (`used_percent`, `used`, `limit`, `remaining`), but every place
that shows a reading, the panel, the tray and the CLI, shows the share left: 100 minus the share used,
to a whole percent, which is `0%` only when the limit is used up and at least `1%` while any of it
remains. Where accounts are pooled (`GET /glance`, the tray, Home's provider view), only the accounts
in a provider's serving pool count, the credential kind routing tries first; API keys kept aside
beside subscriptions, accounts turned off, quota-only accounts and accounts that need you are left
out.

### Sign-ins

A sign-in is a login in progress, started by `POST /accounts` or `POST /accounts/{id}/login`.

- `POST /accounts` takes `{"id", "extension", "method", "input", "label"}`, `settings` and the
  account's routing fields by their config names. `method` is a method from `GET /login-methods`;
  `input` holds the values the method asks for: a name the method does not list in
  `GET /login-methods` is 400 `invalid_request` naming it and the inputs the method takes, and
  nothing is sent to the provider (the same holds for `POST /accounts/{id}/login`). Without `id`,
  core makes one (`acc_` and 8 hex digits). An `id` that, or whose public ID, is another account's
  ID or public ID is 409 `conflict`; an account set in the config is 409 `in_config`. While a sign-in for that ID runs, it is 409 `login_running`, with that sign-in's ID in `error.login`. `extension` can be left out while only one runs. The call waits
  up to 10 seconds for the provider's first prompt, so the reply usually carries it, and the sign-in
  goes on either way.
- `login_proxy_url`, on `POST /accounts` and `POST /accounts/{id}/login`, is a proxy for this sign-in
  only: an `http`, `https`, `socks5` or `socks5h` URL, `scheme://[user:password@]host[:port]`, or
  `direct` or `none` for no proxy even when core has a global `proxy_url`. Given, the sign-in goes through
  it instead of the account's `proxy_url` or the global one; left out, it goes through those as
  [protocol.md](protocol.md#proxy) says. It is not stored: to have the new account's requests keep using
  it, send it as `proxy_url` too (on `POST /accounts`). Another value is 400 `invalid_request` naming
  `login_proxy_url`. Its user name and password are secret as a `proxy_url`'s are.
- A sign-in's result may carry non-secret account settings (an object of at most 8192 bytes). They are
  defaults for the account that is added: a property of `settings` in the `POST /accounts` body wins
  over the same property there, a `null` too, and a nested object is replaced as a whole. A sign-in to
  an existing account keeps the account's own settings, a `null` too, and adds only the result's
  settings the account does not have.
- If the config comes to give the account's ID or public ID to an account of its own while the sign-in
  runs, the sign-in ends `failed` with the error code `invalid_request` and a message that says it
  conflicts.
- A sign-in to an existing account (`POST /accounts/{id}/login`) must sign in to the same upstream
  account. Every field of the identity stored with the account must match the new one, letter case
  aside. An account stored without an identity is checked by the last label the provider gave it (never
  a label a person gave), when both have one. Otherwise the sign-in ends `failed` with the code
  `different_account`, the account keeps its credential, and the message says to add the other account as
  a new one. A label a person gave stays; the provider's follows the new sign-in.
- A sign-in that adds an account (`POST /accounts`) and turns out to be for an account core already
  stores for the same extension (when both have an identity, every field of the stored one matches,
  letter case aside; when either has none, the key or token is the same and so are `base_url` and
  `proxy_url`) adds nothing: it ends `failed` with the code `same_account`, and
  `same_as` names the stored account. Core keeps the new sign-in while it keeps the sign-in, so
  `POST /logins/{id}/update-account` can put it on that account instead. On a device the same holds
  for an account its home lends and that works there: the sign-in ends `same_account` with no
  `same_as`, since only the home changes that account.
- A `login` is `{"id", "account", "name", "extension", "method", "state", "prompt", "error", "same_as", "move_cancelled", "to_home", "from_this_computer"}`; `name` is the account's name once `state` is `done`. `move_cancelled` is `true` when the new sign-in went to an account with a move to the home pending, which it cancelled: the account is this pluxy's own again and refreshes here ([link.md](link.md#moving-a-sign-in-to-the-home)); absent otherwise. `to_home` is `true` when the account was added on a device and goes to its home by itself; absent otherwise. `state` is
  `pending`, `done`, `failed` or `cancelled`. `prompt` is what the sign-in needs now: an address to
  open, a code to type, or fields to fill in.
- `from_this_computer` is `true` when the call that reads the sign-in came from the computer core
  runs on, by the same rule as in [Settings](#settings) (see
  [Where a call comes from](#where-a-call-comes-from)). It is about the call, so two readers of one
  sign-in can get different answers. Every reply that carries a `login` has it. A client whose reader
  is on another computer should say that a browser sent back to an address on core's computer will
  not get there, and ask for that address to be pasted.
- No sign-in method is kept to calls from core's computer: a browser sign-in started from another
  computer ends with the pasted address, and device-code and key sign-ins need nothing on core's
  computer.

| Call | What it does |
| --- | --- |
| `GET /logins/{id}` | 200 with `{"login": {...}}`; 404 for an unknown login. Read it again until `state` is not `pending` |
| `POST /logins/{id}/input` | `{"input": {"name": "value"}}`: sends the values a prompt asks for. 204 |
| `DELETE /logins/{id}` | Cancels the sign-in. 204 |
| `POST /logins/{id}/update-account` | Puts a sign-in that ended `same_account` on the account its `same_as` names, as a new sign-in to that account would (the account's names and settings stay). 200 with `{"login": {...}}`, now `done` with that account as `account`; 404 for an unknown sign-in (core forgets a sign-in 10 minutes after it ends) or a removed account; 409 `conflict` for a sign-in that holds nothing to put (it ended another way, or was put already) |

## Models

| Call | What it does |
| --- | --- |
| `GET /models` | `{"models": [...]}`: the models `GET /v1/models` lists, in the same order. Each has `id` (the name clients use), what the account, the catalogue and the extension say about it (`owned_by`, `display_name`, `context_length`, `max_output_tokens`, `capabilities`, `from`), `chat` (false for a model that does not answer chat: an embedding, image or audio model, or one whose reply is not text), `upstream` (its name upstream), `extension` and `accounts` (the IDs of the accounts a request for the name uses, in the order routing takes them: with a fallback chain, each step's in step order). A name whose accounts all wait for a sign-in or are turned off is left out. Under the `weighted` strategy an account of `weight` 0 is in no entry. An account that serves any model because its list is not known adds no name of its own, but is among the `accounts` of the names its provider serves. A fallback chain that only such accounts serve is listed as described by the first of them, with its step's model as `upstream`. A [virtual model](protocol.md#routing-strategies-and-virtual-models) a package adds is listed with `virtual: true`, the package as `extension` and `owned_by`, its title and summary as `display_name` and `description`, `from` `virtual`, and no `upstream` or `accounts`; one whose name a chain or an account's model has is left out |
| `POST /models/refresh` | Asks the providers for their model lists again now. An optional body `{"account": "<id>"}` refreshes one account (404 for an unknown one). Replies `{"models": [...], "accounts": [{"account", "models", "kept", "error"}]}`. A read that fails, times out or comes back empty keeps the last good list, and one that falls back to the extension's built-in list keeps a list read from the provider |

Core also refreshes every known list by itself: about every 30 minutes, plus up to 3 minutes of
random delay, and each read has 15 seconds. In safe mode `POST /models/refresh` reads nothing and
`accounts` is empty.

## Routing

| Call | What it does |
| --- | --- |
| `GET /chains` | `{"chains": [{"name", "steps"}]}`, sorted by name: the fallback chains. On a device whose home manages them, they are the home's, and `home` names the home ([link.md](link.md#settings-a-home-manages)) |
| `PUT /chains/{name}` | `{"steps": [{"model": "...", "provider": "pluxy/claude", "kind": "api_key", "accounts": ["..."]}]}`: sets the chain of a model name; `provider`, `kind` and `accounts` are optional, and when more than one is given all must match. `kind` is the kind of access of an account, the `kind` `GET /accounts` shows: `oauth` for a subscription sign-in, `api_key`, or one an extension defines, such as Gemini's `service_account`; it is lowercase letters, digits and underscores. A step with `kind` and no `provider` still takes the accounts of one provider, the one its model goes to. Replies with the chain, `{"name", "steps"}`. 422 `unserved` for a step no account (or no account of that `kind`) can serve, or a step naming an account core does not know, one that only shows its quota, or one that does not serve it; 422 `refused` for a `kind` that is not lowercase letters, digits and underscores, a `provider` that is not an extension's ID (`publisher/name`), more than 8 steps, a step naming another chain, or a step that repeats another. 409 `conflict` for a `config.yaml`, which cannot hold chains, and on a device whose home manages its chains, with a message that names the home |
| `DELETE /chains/{name}` | Removes the chain; the name goes back to the accounts of one provider, the same model. 204. 404 `not_found` when there is no such chain. 409 `conflict` on a device whose home manages its chains, with a message that names the home |
| `GET /route?model=<name>[&account=<id>][&session=<id>]` | Says what a request for the model would do now, and sends nothing (a [thinking suffix](config.md#thinking-suffixes) on the name counts as it does on a request): `{"model", "order", "left_out"}`. `order` lists each account in the order it would be tried (`id`, `name`, `account`, `provider`, `model`); `left_out` lists each account left out, with its `name`, `state` and `until`; an account that serves the model but only shows its quota is there with `state` `quota_only`. `id` is the account's ID, which only this API shows, and `account` its public ID, which client replies use. For a model with a chain, `chain` holds its steps, each account has its `step` (from 1), and `left_out` entries name their `provider` and `model`. Under the `soonest-reset` strategy each `order` entry has `rank`: `reset` (the reset of its longest usage window that applies to the model, rounded to the hour), `window_seconds` and `full_until` when a reading gives them, `{}` when no reading is known. For a virtual model, `virtual` names its router (`<package>/<id>`), and core asks the router for a [preview](protocol.md#route-calls): what it would answer now, which changes nothing the router or core keeps. Its answer is planned as a chain: `chain` holds the real models it gave, in order, and each account has its `step`. With `session`, the router gets what it kept for that session under the same client key, as the session's next request would; a router that reads the prompt gets none. When the router fails, gives no model an account serves, or core does not ask it because its breaker is open, the plan is its fallback model as a one-step `chain`, with `fallback` `true`; without a fallback model, or when its program is older than protocol 0.55 and answers no previews, `order` and `left_out` are empty: the router chooses when a request arrives. `account` (optional) is an account's ID or public ID, the values of the `X-Pluxy-Account` header: the reply is for a request that names it, `account` in the reply repeats it, its entry is the only one in `order` with `pick` `pinned`, and every other account is left out with `reason` `not_pinned`. Each `order` entry also has `priority`; `pick`, why it sits there: `pinned`, `only` (the only account for the model or chain step), `first` (alone in the highest priority group), `only-free` (the last free account of its group), `backup` (a lower priority group, used when every account above is out or fails), `session` (the account `session` is bound to), the name of the built-in strategy that placed it among its group (`round-robin`, `fill-first`, `weighted`, `least-active`, `soonest-reset`), or the package strategy (`<package>/<id>`) that ordered the first group; `via`, how the asked name reaches `model`, when it is not the same name on a listed model (`alias`, `prefix`, `unlisted`); `check` when the account was taken out but its check is due, so the next request tries it once; `quota`, the tightest window of the last quota reading for this model (`label`, `left_percent`, `resets_at`, `read_at`); and `extension` (`state`, `until`, `why`) when its provider program cannot take requests now: a request tries it, fails fast and moves on. The reply also has `strategy`, the built-in strategy in use; `decided_by`, the package (`<package>/<id>`) whose strategy picks among the first group when the request arrives: core asks it for a preview of that group's order (or uses the order it still keeps from a request), and the entries it placed have its name as `pick`; when its program is older than protocol 0.55, fails or is held back by its breaker, `order` is what pluxy uses without it, and a request asks it again when it arrives; `affinity` when session affinity is on, so a conversation already under way stays on its account whatever the order says; `session` (optional), the session key as a client sends it in a session header or body field (normalised as for a request: trimmed, and one over 256 bytes as `sha256:<hex>`): the reply repeats it and, when session affinity holds a binding for it and the model asked (for the client key that used the session last, since the caller has none), has `bound` (`id`, `name`, `account`, `model` (the name upstream) and `expires`), and puts that account first with `pick` `session` when it is free now, as the session's next request would; only the session's own binding counts, not its parent's, its opening's or a conversation's it continues; `session_pin` (`id`, `name`, `account`, `expires`, `applies`) when the session is [pinned](#session-pins): when its account serves the model (`applies` `true`), the reply is as for `account` naming it, except that `account` stays empty, and when it does not (`applies` `false`), the reply is the session's usual one; only the session's own pin shows: a sub-session, which sends its own ID and names a pinned session as its parent, follows the parent's pin, but a reply for the sub-session's ID has no `session_pin`; and `tries_at_most` when `routing.max_attempts` stops a request after that many tries (`max_accounts` counts accounts per pass, and a request may pass again after a wait, so it is not a stop). Each `left_out` entry also has `reason`, `why` (the reason in plain words) and `rule` (the pattern, alias, prefix, pool, chain step or pin behind it): `cooling` (until `until`), `exhausted` (its usage window is used up until `until`), `paid_usage` (its plan limits for the model are used up while the provider offers paid extra usage, and its `spend_paid_usage` is off: held until `until`), `paused` (its provider failed several times in a row and pluxy holds back all its accounts until `until`), `busy` (at its `max_concurrency`), `banned`, `needs_login`, `disabled`, `waiting_for_home`, `quota_only`, `not_offered` (does not offer this model: most accounts of other providers), `excluded` (an `excluded_models` pattern), `alias` (`model_alias` or a `models` entry renames the model), `prefix` (the account serves its models only as `<prefix>/<model>`), `other_pool` (another provider or kind of access serves it: pluxy never mixes them by default), `not_in_step` (a chain step names other accounts, another provider, or another kind of access), `weight_zero` and `not_pinned`. `providers_off` lists accounts of a provider that is `turned_off`, `not_installed` or `not_running`, which the router never sees: `[{"provider", "state", "accounts"}]`, the accounts as IDs. 404 `not_found` when `account` names no account; an account whose provider is off is known, and its reply has an empty `order` and the provider in `providers_off`. 400 `invalid_request` without `model`, or with a `session` that holds control characters |
| `GET /session-pins` | `{"pins": [{"session", "id", "name", "account", "expires"}]}`, sorted by session: each [pinned](#session-pins) session, its account's ID, name and public ID (`account`), and when the pin ends if the session sends no request |
| `PUT /session-pins/{session}` | `{"account": "<ID or public ID>"}`: pins the session (a session key as a client sends it, escaped in the path, normalised as for a request) to the account, replacing its pin; the reply is the pin. 400 `invalid_request` without `account`, or for a session that is empty or holds control characters; 404 `not_found` for an unknown account; 409 `conflict` for an account that only shows its quota |
| `DELETE /session-pins/{session}` | Unpins the session. 204. 404 `not_found` when it is not pinned |

Chains are kept in the JSON config.

### Session pins

A pin sends every request of a session (the key [session affinity](config.md#routing) reads from
its headers or body) for a model the pinned account serves to that account alone, as `X-Pluxy-Account`
would. A request whose own session is not pinned takes its parent session's pin: the parent named in
`X-Parent-Session-Id`, or Claude Code's `parent_session_id`. The account serves a model when the model
is among its `models`, or among the models its provider listed last when it has none; a request for
any other model, or one the account's provider cannot take, routes as usual, and so does a request
of a virtual model whose router chose models the account does not serve. While the account serves
the model but cannot take the request (out of quota, cooling down, needs a sign-in, turned off, only
shows its quota, its provider program crashed), the request fails with the error a header pin gets,
and the message ends with `; session "<session>" is pinned to account "<public ID>": unpin it with
the agent tool unpin_session or with pluxy session unpin "<session>"`. While its provider is turned
off, not installed or not running (`providers_off` in `GET /route`), routing does not see the
account at all, so the session's requests route as usual until the provider is back. A Responses
WebSocket conversation already running on another account, whose next turn cannot be sent anywhere
else, stays on that account until it starts afresh.

Pins are keyed by the session value alone, across client keys and models, so clients that send one
fixed value for every conversation (a fixed `prompt_cache_key` or `X-Session-Affinity`) share a pin.
Each request of the session moves the pin's end to `routing.session_affinity.ttl_ms` after it. A pin
ends when it is removed, when its account is no longer in the config or signed in, when core
restarts (pins are kept in memory), and once the session has been quiet for that long; at most
10 000 are kept, and pinning one more drops one of the soonest to end. Pins work whether session
affinity is on or off, and a pinned session's requests bind affinity to the pinned account as any
served request does.

## Usage

The read calls take these filters as query parameters: `since` (an RFC 3339 time, or a duration back from
now such as `24h` or `7d`), `until` (an RFC 3339 time), `model`, `provider`, `account`, `key` (or
`key_id`: a client key's `id`), `failed` (`true` or `false`) and `device` (below). A bad value is 400 `invalid_request`.
`device` keeps the requests a linked device served ([link.md](link.md#usage-a-device-sends-its-home)):
a device's core id or name (a device no longer linked by the name its records carry), or this
pluxy's own core id or name (`GET /link`) for the requests it served itself. A name that two devices share is 400 `invalid_request`, whose message lists their core ids: pass one of those.

"The last 7 days" is `since=7d` everywhere: the 168 hours before now, in the panel's Home, Usage and
account pages and `pluxy usage --since 7d` alike, never a count of local days. A share that
succeeded is shown as a percentage with one decimal, rounded down.

| Call | What it does |
| --- | --- |
| `GET /usage` | `{"enabled", ...}`: totals (`total_requests`, `success_count`, `failure_count`, `success_rate`, `average_latency_ms`, `average_ttft_ms`, `ttft_requests`, `tokens`, `cost_usd`, `subscription_cost_usd`, `unpriced_requests`, `unpriced_subscription_requests`; `average_latency_ms` is the mean of the requests that reached an account, so a request refused before any account was tried, such as one for a model no account serves, does not count, and it is 0 when none did; `average_ttft_ms` is the mean `ttft_ms` of the `ttft_requests` requests that have one; `cost_usd` sums the cost of requests on API keys and other accounts that are not sign-ins, `subscription_cost_usd` the cost of requests on sign-in (subscription) accounts at the provider's API prices, which the subscription did not charge; `unpriced_requests` counts requests with tokens but no known price, whose cost neither sum holds, and `unpriced_subscription_requests` how many of them were on sign-in accounts), breakdowns (`models`, `providers`, `accounts`, `keys`, `devices`; each `name` is the model, provider, account ID, key ID or device core id, an `accounts` entry also has `label`, the account's `name` now, a `keys` entry has `label`, the key's label when it has one, and a `devices` entry has `label`, the device's name; a request that came with no client key, such as one a package made through core, is in the totals and in no `keys` entry, and a request this pluxy served itself is in no `devices` entry) and a time series (`series`, with `bucket_seconds`; each bucket has `start`, `requests`, `failure_count`, `total_tokens`, `cost_usd` and `subscription_cost_usd`), and `oldest`, `evicted`, `dropped` and `write_errors`, which describe the usage record itself. `by=model\|account\|key\|provider\|device` also copies one breakdown into `breakdown` and names it in `by`. `bucket` (a duration from `1s` to `24h`) and `buckets` (1 to 1440) set the series' size. Without them the buckets are 1 hour for a range up to 2 days and 24 hours beyond; with no range at all, 60 steps of 1 minute. Does not take `error_code` (400 `invalid_request` when given) |
| `GET /usage/events` | `{"enabled", "events", "next", "more", "lost"}`: the recorded requests. Also takes `error_code` (one error code or several separated by commas, matched exactly; empty pieces are ignored). `after=<seq>` reads oldest first from after that event, `before=<seq>` newest first from before it (not both), and `limit` is 1 to 1000 (default 100). `lost` is true when events newer than `after` were pushed out before the read (always false with `before`) |
| `GET /usage/export` | Every record kept in the usage files (`usage.keep_days`), oldest UTC day first and in time order within a day, as JSON lines (`application/x-ndjson`, `format=jsonl` or no `format`): one object per line, an event as `GET /usage/events` gives it. With `format=json`, replies `application/json` with `{"events": [...]}` holding the same records in the same order; any other `format` is 400 `invalid_request`. The filters and `error_code` apply; `after`, `before` and `limit` do not. With usage kept in memory only, the records in memory |
| `POST /usage/import` | `{"events": [...]}`, at most 1000 records as `GET /usage/export` writes them, in a body of at most 16 MiB (413 when larger). Adds each to the usage file of its UTC day and keeps its cost, `price` and `ttft_ms` as they are: they are not worked out again. A record the file already has (the same in every field but `seq` and `account_name`) is skipped, as is one dated before the oldest day `usage.keep_days` keeps. Replies `{"imported", "duplicates", "too_old"}`. 400 `invalid_request`, with nothing imported, when a record has no timestamp, is dated more than 5 minutes ahead of core's clock, has neither `model` nor `endpoint`, or has a negative time, token count or cost; 409 `unsupported` when usage is kept in memory only; 503 `unavailable` while core is stopping. Imports run one at a time. Imported records count in `GET /usage` at once and are in `GET /usage/export`; they keep `seq` 0, and `GET /usage/events`, which lists the requests this core and its devices served, does not list them |

Usage reaches back across all usage files kept on disk (`usage.keep_days`, default 90). Closed UTC
days are read from hourly `usage/summary/YYYY-MM-DD.json` files, which stay when the `.jsonl` files
are pruned, and the current UTC day from memory and `usage/YYYY-MM-DD.jsonl`. A closed day is counted
in whole UTC hours, so a `since` or `until` inside an hour on a closed day counts that whole hour.

An event holds `seq`, the trace `id` (also for a request that ended before any account was tried), `timestamp`, `endpoint`, `stream`, the requested `model` (with its
[thinking suffix](config.md#thinking-suffixes) when the client sent one: `gpt-5(high)`), the
account's `upstream_model` when it differs, the `served_model` the upstream reply names, `provider`,
`account` and `account_name` (the account's `name` when the request ran; an older record without it gets the account's `name` now, when the account still exists), `account_kind` (the account's credential `kind`: `oauth` for a sign-in, `api_key`, ...), `key_id` and `label`, `client_ip`, `failed`, `status`, `error_code`, `latency_ms`, `ttft_ms` and
`tokens`. On a home, a request a linked device served has `device` (the device's core id) and
`device_name` (its name when the record arrived), and holds only the fields a device sends
([link.md](link.md#usage-a-device-sends-its-home)); its `account` is the home's account ID when the
account is the home's, else the account's public ID on the device. `error_code` is the failure's error code (`rate_limit`, `unavailable`, ...), or
`provider_paused` when the request failed because pluxy had paused its provider (see
[`routing.pause_provider_after`](config.md#routing)); such a request that no account took has that
`provider` and no `account`.

A failed event also has `error`, the message the client was sent: one line of at most 300 characters,
with secrets, control characters and invisible formatting characters removed, and left out when there
is none. `retry_at` (RFC 3339, UTC, whole seconds) is when the reply told the client to try again, and
is left out when it told none: the usage-limit reply's reset time, or the time `Retry-After` named
(counted from when the reply was sent, rounded up, at most a year) on a 429, 503 or 529, which with
`routing.quota_response_mode` `retryable` is when the soonest account's quota comes back. A Responses
WebSocket turn has it only when its `error` message carries the reset or `Retry-After`. A reply other
than the usage-limit reply that stops the client (`X-Should-Retry: false`) has no `retry_at`. Both
fields are kept in the usage files, in `GET /usage/export` and in `request.finished` (a package gets
`retry_at` but not `error`, [protocol.md](protocol.md)), and `POST /usage/import` cleans an imported
`error` the same way (secrets and control characters removed, one line, at most 300 characters). The `id` of a request that failed before any account was
picked (a model no account serves, for instance) is the trace ID its reply carried, so
`GET /request-log-by-id/{id}` finds its request log.

`ttft_ms`, the time to first token, runs from when core received the request to when the first part
of the model's output (text, reasoning, tool call input or generated media) reached core, retries
included. A request the client did not stream has one too: core still reads the reply as it arrives,
and an upstream that answers all at once makes it close to `latency_ms`. It is absent when no output
came (a failure before the reply, a reply with no output), and for provider endpoints beyond
generation (embeddings, images, audio, compaction).

`cost_usd` is what the request cost in US dollars at the provider's list price, worked out when the
request is recorded and kept with it: a later change of price leaves it as it is. `price` holds the
price used: `model` and `source` (`models.dev`, or `config` for a price a person entered under `models.prices`), the rates per million tokens `input`, `output` and,
when the source lists them, `cache_read`, `cache_write`, `cache_write_1h` and `reasoning`, and `above_tokens` when a
long-context price applied (the request had more input tokens than that). Input tokens read from a
cache are priced at `cache_read`, written to one at `cache_write` (a write to a one-hour cache, which `tokens.cache_creation_1h_tokens` counts, at `cache_write_1h`; Anthropic's is twice its input price, which models.dev does not list, so core adds it), the rest at `input`; reasoning
tokens at `reasoning` when there is one, else with the rest of the output at `output`. For a sign-in
account (`account_kind` `oauth`) the cost is what the same request would have cost at the provider's
API prices; the subscription did not charge it. When the upstream itself reports what a request cost
in US dollars (OpenRouter's `usage.cost`), that is the `cost_usd`, `cost_source` is `upstream` and
there is no `price`; it comes before every price, a person's included. `cost_source` is absent when
core worked the cost out from a price. Prices come from core's models.dev catalogue
(`models.catalogue_refresh` in [config.md](config.md#models)): the copy built into core, and the
refreshed copy while that setting is on. Core looks a model up by the name its account was asked
for, then the name the reply gave, also without a date suffix (`-20251001`), Claude's `[1m]`, or a trailing effort or `-thinking`
(`gemini-3.8-flash-high`, `claude-opus-4-6-thinking`, as Antigravity names them); it
never guesses a price from a similar name. A price a person entered under `models.prices` comes first and prices a request to any account; without one, a request to an OpenAI-compatible account has no price
unless its upstream reports the cost (see above), since its upstream's own prices are not known. With no cost, `cost_missing` says why: `no_price`
(core has no price for the model) or `no_tokens` (the upstream reported no token counts). A request
that never reached an account has neither. A request a package sent with the `generate` host call ([protocol.md](protocol.md#host-calls))
has `endpoint` `package` and names the package in `package`. It may also hold `chain_step`, `attempts` (how many accounts the request went to), `tried`
and `left_out`. `tried` lists each attempt in order (`account` public ID, `provider`, `model`,
`result`), the one that ended the request last; `result` is `ok` when it answered, else the error's
code when it is one of core's own, and `error` otherwise. At most 16 entries are kept, the first 15
and the last, so `attempts` can exceed the length of `tried`. It is absent for a request with one
successful attempt. A failed request also has `left_out` (the first 8 accounts routing left out, as
the client error's `pluxy.left_out` names them). `other_pool` entries come after the others, so the
cap may cut them; the client error has no cap. They are recorded whatever `routing.explain` says.

## Logs

`GET /logs` and `DELETE /logs` answer 409 `logging_off` while logging to file is off
(`logs.to_file`); its `message` names the setting and the command that turns it on. Turn it on with `PATCH /settings`. The error and request log calls read the logs folder
either way.

| Call | What it does |
| --- | --- |
| `GET /logs` | `{"lines", "line-count", "latest-timestamp"}`: core's log lines. `after` is a time in Unix seconds (pass back `latest-timestamp` to read only newer lines); `limit` is 1 to 10000 (default 1000); a value that is not valid is 400 `invalid_request`. Without `after` the reply is the newest `limit` lines; with it, the oldest `limit` lines written after that time. Lines written together share one time, so a page that ends inside them holds the rest of them and can have a few more than `limit`; a line with no time of its own counts as written with the line before it. `latest-timestamp` is the time of the newest line returned, in seconds with milliseconds, or `after` itself when no line is returned. Reading on from it misses no line |
| `DELETE /logs` | Empties `main.log` and deletes its rotated files; request and error logs stay. Replies `{"removed": n}`, the rotated files deleted. When a file cannot be deleted or emptied it still tries the rest, then answers 500 `internal` with how many it deleted |
| `GET /request-error-logs` | `{"files": [{"name", "size", "modified"}]}`: the error logs, newest first; `size` in bytes, `modified` in Unix seconds. This route and the two below first wait until core has written the request logs it is writing: 503 `unavailable` when that takes more than 5 seconds |
| `GET /request-error-logs/{name}` | One error log (`error-<...>.log`) as a plain-text download. With `format=json` the reply is `{"name", "size", "content"}`, and a file larger than 2 MiB is 413 `log_too_large`. 400 `invalid_request` for a name that is not an error log's (`error-<...>.log`); 404 `not_found` when there is no such file or the name is a link, not a regular file |
| `GET /request-log-by-id/{id}` | The request log of the request with that trace ID, in the same two forms. When several logs have it (the turns of one Responses WebSocket share the socket's trace ID), the newest. 404 `not_found` when no request log has it, and for an ID that is not a trace ID's shape |

## Requests

| Call | What it does |
| --- | --- |
| `GET /requests` | `{"requests": [...]}`: the client requests core is serving now, oldest first. Each has `id` (the trace ID, the `X-CPA-TRACE-ID` reply header), `started_at`, `endpoint`, `format`, `stream`, `model`, `key_id`, `client_ip` and, once routing has chosen, `account`, `account_name`, `provider`, `upstream_model` and `attempts` for the newest attempt. A Responses WebSocket is listed while one of its turns runs, under the socket's trace ID |
| `POST /requests/{trace}/cancel` | Ends a request as its client going away does: the call to the extension is closed, the client gets the `cancelled` error (a WebSocket is closed), the usage record has the request as `cancelled`, and core's log says an operator cancelled it. Replies `{"request": {...}}`, the request as it was. Best effort: it answers 200 whenever the request is listed, and a reply core had already gathered may still reach the client whole. 404 `not_found` when no request with that trace ID is being served, also one that has just ended |

## Devices and home link

How a home and its devices link is in [link.md](link.md). On the home:

| Call | What it does |
| --- | --- |
| `GET /devices` | `{"linking", "devices", "requests", "codes", "accounts", "addresses", "reachable"}` (and `why`). `codes` are the [join codes](link.md#join-codes) that still link computers, each `{"id", "created_at", "expires_at", "computers", "joined"}`, never the code itself. `addresses` are the addresses a device can run `pluxy link` with, best first (tailnet, then home network, then other), from the [network methods](#network): a share through a method first, while the method works, then the method's own addresses before the local network's of the same kind, each `{"url", "kind"}` with `kind` `tailnet`, `home` or `other`; `reachable` is true when there is at least one, and otherwise `why` says why: `loopback` (core listens only on this computer), `needs_https` (every address of this computer is outside a home network, and no network method here encrypts it, so a device links to it only over `https`) or `no_address` (this computer has no network address, or the listen port is not known yet). With `needs_https`, `note` (`{"code", "message", "fix"}`, left out otherwise) is Tailscale's `userspace_networking` note ([`GET /network`](#network)) while Tailscale runs here in userspace networking, which says why no tailnet address of this computer is given. [link.md](link.md#addresses-the-home-gives) says how they are worked out. `linking` is `{"open", "until"}` (`until` only while open). Each device has `id` (its core id), `name`, `os`, `version`, `match` (the phrase it linked with, empty for one that joined with a join code), `code` (that code's ID, left out otherwise), `linked_at`, `online`, `since` (while online: since when), `last_seen`, `address` (where it last connected from: the client address [Where a call comes from](#where-a-call-comes-from) gives, so a device that comes through Tailscale's `tailscale serve` or another proxy on the home is at `127.0.0.1`, unless the proxy is in `trusted_proxies`) and `missing_providers` (the extensions of lent accounts that the device did not run when it last reported, kept while it is offline, left out when none) and `missing_reported_at` (when it reported them; [link.md](link.md#accounts-a-home-lends)), `status` (the device's own report of its accounts and packages: `{"reported_at", "accounts", "more_accounts", "packages", "more_packages"}`, each account `{"id", "name", "label", "extension", "source", "state", "reason", "disabled"}` and each package `{"id", "version", "state", "error"}`, as [link.md](link.md#the-connection) says; kept in memory, so left out for a device that has not reported since this pluxy started), and `requests`: `{"last_hour", "today"}`, how many requests the device served in the last hour and since midnight on this pluxy's clock, from the usage records it sent ([link.md](link.md#usage-a-device-sends-its-home)). Each request waiting for an answer has `id`, `core_id`, `name`, `os`, `version`, `match`, `address` (as a device's), `replaces` (when its core id is a linked device's: that device's name, which approving it unlinks), `asked_at` and `expires_at`, oldest first. While a device is linked, `accounts` lists this pluxy's sign-ins that are turned on (not the config file's accounts), each `{"id", "lent"}`, with `why` when `lent` is false: why its devices do not get it now, such as a provider that cannot lend accounts, a sign-in that names no project or needs signing in again, or a lease the home could not make yet ([link.md](link.md#accounts-a-home-lends)); empty otherwise. 503 `unavailable` when `state/devices.json` cannot be read; so are the other calls below that change it ([link.md](link.md#the-connection)) |
| `POST /devices/linking` | `{"seconds": n}` (optional; default 600, at most 3600): take link requests until then. Replies `linking` with the same `addresses`, `reachable` and `why`. 409 `conflict` while this pluxy is linked to a home or waiting for one; 400 `invalid_request` over an hour |
| `DELETE /devices/linking` | Stop taking link requests now; the requests still waiting are declined, and every join code is revoked. Replies `linking`, with `codes_revoked`, how many (left out for none) |
| `POST /devices/codes` | `{"computers": n, "seconds": n, "address": "..."}` (all optional): makes a [join code](link.md#join-codes) that links `computers` (default 1, at most 1000) in the next `seconds` (default 600, or 3600 for several computers; at most 2592000, 30 days). `address` is one more address of this home to put in it, before those of `GET /devices`. Replies `{"code": {...}, "join": "pxj_..."}`: the code as `GET /devices` lists it, and the join code itself, which no other call shows. 409 `not_reachable` when no other computer can reach this pluxy and no `address` is given, 409 `conflict` while this pluxy is linked to a home or waiting for one, or has 100 codes already; 400 `invalid_request` past a limit, or for an address no other computer could use |
| `DELETE /devices/codes/{id}` | Revokes a join code: it links no more computers, and those it linked stay linked. 204. 404 `not_found` for no such code, or one that ended |
| `POST /devices/requests/{id}/approve` | Links the device that asked: it gets its link token with its next look at the answer. `{"device": {...}}`. 404 `not_found` for no such request (or one expired), 409 `conflict` when it was already answered, or when this pluxy is linked to a home or waiting for one |
| `POST /devices/requests/{id}/decline` | Turns the request down. 204; 404 and 409 as for approve |
| `DELETE /devices/{id}` | Unlinks the device: its record and token are deleted, and a device online is told at once. `{"device": {...}, "keys": [...]}`: the device as it was, and the accounts this pluxy lent it whose credential still works once it is gone (an `api_key` kind, such as an API key or a Claude setup-token, a credential with no expiry, or a token that is valid for more than a day after it was lent), each `{"id", "extension", "name", "why"}`; the home records them per device as it sends them, so they are listed for a device removed while offline too, and `keys` is empty when there are none. 404 `not_found` for no such device |

On a device:

| Call | What it does |
| --- | --- |
| `GET /link/homes` | The pluxy homes on the other machines the [network methods](#network) see, for linking to one: `{"homes", "online", "checked", "unanswered", "complete"}` and `note`. It takes up to about 25 seconds: up to 10 for the methods to answer, then up to 15 for the machines ([link.md](link.md#finding-your-home) says what it looks at). Each home is `{"core_id", "name", "machine", "os", "address", "link", "method", "method_label", "duplicate_id"}`, one per core id and machine: its core id and name as its `GET /.well-known/pluxy` gives them (the machine's name when it gives none), the machine it runs on and its `os` (left out when not known) as the method names them, the `address` to give `POST /link`, `link` `open` while it takes link requests, else `closed`, and the method that found it, by ID and label; `duplicate_id` is true when another machine found answers with the same core id, as one copies the other (both are listed: check which is the home). Homes taking link requests come first, then by name, then by machine. `online` counts the machines online the methods see, `checked` those looked at in full, `unanswered` those of the checked that answered none of its requests in time (a machine that refuses the connection or answers anything at all has answered), so whether a home runs there is not known, and `complete` is false when time ran out first or a machine did not answer. `note`, when set, is `{"code", "message", "fix"}`. When there was nothing to look at it is `no_network` (no method that sees other machines works here; `fix` is that method's, such as installing Tailscale) or `no_machines` (no other machine is online). When no home was found and plain `http` was left out at some machine because no method encrypts it there, it is `https_only`: the machines were looked at over `https` only, so a home that serves plain `http` may be among them, and the message says why (Tailscale here runs in userspace networking, or does not encrypt yet) and the fix. 409 `conflict` on a pluxy that is a home (it has devices, takes link requests or has requests waiting: a home cannot link to another home), or that is linked to a home or waiting for one; 503 `unavailable` when it cannot read its own `state/devices.json` |
| `GET /link` | This pluxy's link: `state` (`none`, `waiting` or `linked`), `core_id` and `name` (this pluxy's), and `home` (`core_id`, `name`, `address`, and `version` once connected). While `waiting`: `match` and `expires_at`. While `linked`: `match`, `linked_at`, `connection` (`online`, `connecting` or `offline`), `since`, `last_error` and `addresses`: the home's addresses this pluxy knows, in the order it prefers them ([link.md](link.md#the-addresses-a-device-knows)), each `{"url", "kind", "given", "in_use", "error"}`, with `kind` as in `GET /devices` (left out until known), `given` true for one a person gave, `in_use` true for the one connected through now, and `error`, why it did not work when this pluxy last looked for its home. `home.address` is the one last connected through. `accounts_here` lists the accounts this pluxy holds itself, each `{"id", "name", "sign_in", "only_here", "going", "not_moved"}`, with `sign_in`, `only_here` and `not_moved` as `GET /accounts` has them (`only_here` is `false` for a moving one) and `going` `true` while the account is on its way to the home, so how that ends is not known yet. `accounts_moved` lists the accounts the home confirmed it took from this pluxy since this core started, by the ID each had here, left out for none: the home may lend one back under another ID or have removed it since, and another account can have the ID since. `move_receipts` lists the same moves as `{"id", "sign_in", "home"}`, with `sign_in` as `GET /accounts` had it here and `home` the core ID of the home that took it: only a receipt with the account's own `sign_in` shows that the home has that account. An account in neither list is not known to be at the home. `ended` describes the last link or request that ended; it survives a restart and stays until a home accepts a new link request: `why` (`unlinked_by_home`, `unlinked`, `declined`, `expired` or `failed`), `at`, `home` and `message` |
| `POST /link` | `{"address", "name"}` (`name` optional, default: the host name). With a [join code](link.md#join-codes) as `address`, it links at once and replies 200 with the status, `linked`; 409 `code_ended` for a code used up, run out or revoked, 400 `invalid_request` for one that is not whole or that the home does not know, 502 `home_unreachable` when the home answers at none of its addresses. With the address of a home, it asks the pluxy at `address` to link, and replies 202 with the status, `waiting` with its `match`; core then waits for the answer by itself. On a pluxy linked already, `address` is its home's new address ([link.md](link.md#the-addresses-a-device-knows)): when the pluxy there is its home, it keeps the link, tries the address at once when it is offline, and replies 200 with the status, `linked`; 409 `conflict` when another pluxy answers there, and then, as with any refusal, nothing changes. 400 `invalid_request` for an address that is not one ([link.md](link.md#linking-a-device)), or plain `http` to an address off this computer and any home network that no network method encrypts ([link.md](link.md#addresses-and-transport)); 409 `conflict` when this pluxy is waiting already, has devices, takes link requests or has requests waiting, or the address is this pluxy; 503 `unavailable` when it cannot read its own `state/devices.json`; 409 `link_closed` when the home takes no requests; 502 `home_unreachable` when nothing answers there, 502 `home_refused` for any other refusal, with the home's message |
| `POST /home/take-over` | `{"accounts": [...]}`: each one a record of the old home's credentials folder, as its `.json` file holds it ([link.md](link.md#when-the-home-is-gone-for-good)). Checks every record first; only when all pass does it unlink from the old home if linked, then make this pluxy a home with those sign-ins as its own. A record that shows the home took an account this pluxy is still moving to it (it names that move, as its last or in `earlier_moves`, or holds the same refresh token) replaces the paused copy, unless it needs a new sign-in or is on hold while the paused copy has another refresh token, and every other pending move is cancelled; a record this pluxy already holds as its own with the same extension and the same credential, or the same upstream account (the provider's identity) while this pluxy's copy is usable, is skipped as already taken. `{"accounts": ["<id>", ...], "moves_cancelled": ["<id>", ...], "unlinked", "home_told"}`: `accounts` lists every record's account, those skipped included; `moves_cancelled`, absent when empty, the accounts whose pending move was cancelled, now this pluxy's own again. 409 `conflict` when this pluxy is a home already (devices linked, requests waiting or linking open), an account ID is used here by another account (the accounts the old home lends do not count), or this pluxy's own copy of a record's upstream account is turned off, waiting for a new sign-in or on hold (skipping the record would drop the backup's sign-in); 400 `invalid_request` for a record that is not one of a home's own sign-ins or is not valid (its ID, extension, labels, identity, routing fields, or a credential with no secret), an ID that appears twice, or an empty list. A refused take-over changes nothing, the link included. When adding the sign-ins fails after the unlink, those added are removed again and the error says this pluxy has already unlinked |
| `DELETE /link/requests/{match}` | Withdraws this pluxy's own link request still waiting whose match phrase is `match`, and replies as `DELETE /link` does. 404 `not_found`, with nothing changed, when no request waits, a later one does, or the home has approved it |
| `DELETE /link` | Unlinks: tells the home to forget this device, and deletes `state/home-link.json`; or withdraws a request still waiting. 409 `conflict` while a `POST /link` is under way (`attempt` in `GET /link`), which cannot be cancelled here; the caller of that `POST` closing its connection ends it. Replies the status with `home_told`, false when the home could not be reached (it then lists the device until it is removed there) |

While `state` is `none`, `GET /link` also has `attempt`, the last `POST /link` that has not linked or got a
`match`: `started_at`, `join_code` (true when a join code was given, which is never shown), `address` (the
address given, only when its host is an IP address) and, once it failed, `ended_at`, `error` and `code`: the
code that `POST /link` answered with, or `asker_left` when its caller closed the connection before the home
answered. With neither `join_code` nor `address`, a host name was given: neither `attempt` nor an error of
`POST /link` repeats it, as [a part of a join code can look like one](link.md#a-part-of-a-join-code). Without
`ended_at` it is under way: this pluxy is asking the home now, and another
`POST /link`, taking link requests and making a join code are 409 `conflict`. It is gone after a restart. A
core older than this field leaves it out and says only `none`.

## Network

How other computers reach core. Each network method is one way: `local`, the network this
computer is on, and `tailscale`, a tailnet through the Tailscale installed on this computer. Core
reads Tailscale through Tailscale's own `tailscale` program ([config.md](config.md#environment-variables)
says which), with `tailscale status --json` and `tailscale serve status --json` only, never Funnel.
It reads Tailscale once at a time: a call that comes while a read runs gets that read's answer. It
waits at most 10 seconds for a read, both commands together, and then reports `no_answer`. Sharing
also runs `tailscale serve --bg` and `tailscale serve ... off`, and waits at most 20 seconds for each
change. A home shared this way gives the share's address to its devices first
([link.md](link.md#addresses-the-home-gives)).

| Call | What it does |
| --- | --- |
| `GET /network` | Always 200: `{"methods"}`, one entry per method, `local` first, then `tailscale`. Each is `{"id", "label", "state", "problem", "notes", "addresses", "peers", "detail"}`. `problem`, left out when there is none, is what must change before other computers reach core that way, `{"code", "message", "fix"}`, with `fix` the command or setting that fixes it; `notes` are problems of the same shape that do not stop it. `message` never holds Tailscale's own output beyond one cleaned line. `addresses` are core's addresses through the method, best first, each `{"url", "kind"}` with `kind` `tailnet`, `home` or `other` as in [`GET /devices`](#devices-and-home-link). `peers` are the other machines the method sees, each `{"name", "addresses", "online", "os"}` (`os` left out when not known), with IP addresses in `addresses`, after the machine's name while the method says names resolve (for `tailscale`, while MagicDNS is on). `share`, only on a method that can share core (`tailscale`), is core's own share through it: `state` `off`, `on` or `trouble` (core shares, but the share does not work now and core could not put it back, or an unshare waits until it can reach the method to finish); `checked_at`, when core last checked the share, in every state (left out until its first check after core starts); while not `off`, `url`, `target` (core's address the method forwards to) and `since`; and with `trouble` the `problem`, whose `code` is one the method gives for `problem` or for `POST` below, or `https_off` (the tailnet's HTTPS certificates were turned off, so an `https` share cannot be put back). While `on` and the method works (for `tailscale`, while it runs), `url` is also the first of `addresses`. `detail` is what only that method has, below |
| `POST /network/{method}/share` | Shares core through the method and replies that method as `GET /network` gives it. The body, optional, is a JSON object of the method's share options; `tailscale` takes none. Sharing again while shared changes nothing. 404 `not_found` for a method `GET /network` does not list, 422 `unsupported` for one that does not share, 400 `invalid_request` for a body that is not a JSON object (`null` included) or holds an option the method does not take. When the method cannot share, the error carries `fix` beside `code` and `message`. A 400 or 409 changes nothing. A 504, or a 502 after the method took the change (for `tailscale`: it could not list what it serves afterwards, or listed it without core), may leave core shared: core keeps that as its share, `GET /network` shows it `trouble` until it works, core finishes it once the method answers, and `DELETE` removes it. For `tailscale` ([cli.md](cli.md#pluxy-network-share-method) says on which port and scheme), recorded in `state/tailscale-share.json`: 409 with a `problem` code of the method (`not_installed`, `not_running`, `no_access`, `logged_out`, `needs_approval`, `stopped`, `starting`, `other_user`, `magic_dns_off`), `needs_operator` (core's user may not change what Tailscale serves), `port_taken` (both ports serve something that is not pluxy's), `funnel_on` (Funnel is on for the port) or `unshareable` (core's address has no port, or is one Tailscale cannot forward to: it forwards only to `127.0.0.1` or `localhost`); 504 `no_answer`; 502 `tailscale_failed`. The share lasts until `DELETE`, also while core is stopped and after this computer restarts |
| `DELETE /network/{method}/share` | Stops sharing and replies like `POST`; 200 when core was not shared too. `tailscale` removes core's own route (path `/` of its port, only while it still forwards to core, and only when pluxy set it up: a route that served core exactly so before the share stays, until core forwards it to a new address of core, which makes it core's own) and the record; when no `tailscale` program is found at all, it removes only the record, while a `PLUXY_TAILSCALE` that names a program that is not there is 409 `not_installed` and keeps it. When Tailscale cannot be reached, the same errors as `POST`, and core removes the route once it can; a 502 `tailscale_failed` also comes when the route was removed but core could not delete the record, which core deletes later. Once core's route is removed, core ends the link connection of every device that reached core from this computer with forwarding headers, as `tailscale serve`'s do, so [`GET /devices`](#devices-and-home-link) lists those devices offline at once |

`local`: `state` is `reachable`, or why no other computer reaches core: `loopback` (core listens
only on this computer), `needs_https` (every address of this computer is outside a home network,
and no network method here encrypts it, so a device reaches it only over `https`) or `no_address` (this computer has no
network address, or the listen port is not known yet); `problem` then has that code, and for
`loopback` the fix opens core to other computers (Settings, Network, or `pluxy settings set
listen=0.0.0.0:<port>`). `addresses` are those [link.md](link.md#addresses-the-home-gives)
describes. `peers` is empty. `detail` is `{"listen", "scheme"}`: the address core listens on, as it was
asked for (`0.0.0.0:7589` for every IPv4 address, with the port core picked when it was asked for
port 0), and `http` or `https`.

`tailscale`: `state` is `running`, `not_installed`, `not_running` (Tailscale's service is not
running; with Tailscale's app on a Mac, its network extension is turned off or failed to start), `no_access` (core's user may not read Tailscale: its socket is closed to that user, or
Tailscale denied the read), `logged_out`, `needs_approval` (the tailnet's admin has not approved
this computer yet), `stopped`, `starting`, `other_user` (on Windows, Tailscale is in use by another
user of this computer) or `unknown`. `problem`'s `code` is the state's name (each but `running`
and `unknown`), `magic_dns_off` while Tailscale runs with MagicDNS off, `no_answer` when Tailscale
did not answer in time (on a Mac whose Tailscale network extension is turned off, the app's own prompt to add a VPN configuration holds the answer back, and the problem says so), or `tailscale_failed`, with `fix` such as `sudo systemctl enable --now
tailscaled` or Tailscale's sign-in page. `notes` hold `https_off` while the tailnet gives no HTTPS
certificates, the `code` of a failed `tailscale serve status`, `userspace_networking` while Tailscale runs in userspace networking (no network interface of its own: this computer's own connections to tailnet addresses do not go through it, so they never reach the tailnet from here and pluxy sends no plain `http` to them; the note also says whether other machines on the tailnet reach core, which they do while core listens on `127.0.0.1` or every address, as tailscaled passes their connections on to core at `127.0.0.1`), and `devices_at_loopback` while core
is shared on Windows while the `Tailscale` service does not run as LocalSystem, or on macOS unless
core can tell that Tailscale runs as root, since otherwise
core cannot tell the devices that come through the share apart. Its message says their wrong keys
share one count, and that the home lists each such device at `127.0.0.1` in
[`GET /devices`](#devices-and-home-link), as it does wherever Tailscale runs, as root or not ([Where a call comes from](#where-a-call-comes-from)). On macOS core tells it from the `tailscale` program it
runs: Tailscale's Standalone app (bundle id `io.tailscale.ipn.macsys`, read from the app's
`Info.plist`, also through a link to the app) runs as root, and the Mac App Store app
(`io.tailscale.ipn.macos`) or an app whose bundle id cannot be read does not. A separate `tailscale`
program goes by the app in `/Applications/Tailscale.app` when its bundle id can be read, else counts
as root's only while `/var/run/tailscaled.socket` is a socket that root owns, as the open-source `tailscaled`
makes. While Tailscale
runs, `addresses` are the share's address first while core is shared, then, when core listens on
an address the tailnet reaches (every address, or this computer's tailnet address), this
computer's MagicDNS name (while MagicDNS is on) and its tailnet addresses, with core's port and
scheme. `peers` are the other machines on the tailnet, online first, without
Mullvad exit nodes, each with its MagicDNS name (while MagicDNS is on) and tailnet addresses. `detail` is `{"program",
"version", "tailnet", "magic_dns", "https", "login_url", "self", "serve"}`: the `tailscale` program
core ran, Tailscale's version, the tailnet's name, whether MagicDNS and HTTPS certificates are on,
the sign-in page while `logged_out` when Tailscale has one, this computer (`name`, `dns_name`,
`ips`, `os`, `online`), and what Tailscale serves on this computer, one entry per port and path:
`port`, `scheme` (`http`, `https`, `tcp` or `tls-terminated-tcp`), `host` (for `http` and
`https`, the name it answers to: Tailscale keeps a route under the name this computer had when it
was set up), `path`, `target` (the address
it forwards to, the file or folder it serves, or `text` when it answers with a fixed text),
`funnel` (Funnel is on for the port; a port with Funnel on and nothing served on it is listed with
`scheme` `https` and no `path` or `target`) and `foreground` (it lasts only while the `tailscale
serve` command that set it up runs).

## Events

`GET /events` follows what core does as it happens, so a client need not poll. The reply is a
stream of [server-sent events](https://html.spec.whatwg.org/multipage/server-sent-events.html) that
stays open: status 200, `Content-Type: text/event-stream`, and no JSON body. The call takes the key
and the other-machine rule like every management call. Its query parameter `types` is a comma
separated list of event types: only those are sent. With `types` absent or empty every type is sent,
and a type this core does not know is accepted and simply never arrives. `package`, a package ID,
sends only events about that package (`package.changed` and `package.log` of that ID); an ID that is
not of the form `publisher/name` is 400 `invalid_request`.

Each event is one frame:

```
id: 7
event: package.changed
data: {"id":7,"type":"package.changed","at":"2026-12-01T10:00:02.5Z","data":{"id":"acme/sunset","version":"1.0.0","old_state":"not_installed","state":"active"}}

```

`data` is always one line holding the whole event as a JSON object: `id` (a number that counts up
from 1 while core runs, shared by all streams), `type`, `at` (UTC), `lost` (left out when 0) and
`data`, the event's own members. The `id:` and `event:` lines repeat `id` and `type`.

- **`ready`.** The first frame is always `ready`, with `id` 0 and no `data`, and `types` never hides
  it. It means core has set the stream up: every event published after it reaches this stream.
- **Keep-alive.** After 30 seconds with nothing sent, core sends the comment `: keep-alive` and a blank
  line, then again every 30 seconds of quiet.
- **`lost`.** A stream that is not read fast enough drops events rather than slow core down: at most
  1024 wait for each reader. The next event it does get has `lost` set to how many were dropped before
  it. A client that sees `lost`, or that reconnects, reads the state again with a normal call.
- **The end.** The stream ends when the client goes away or core shuts down; the body just stops. A
  client that wants to keep following connects again, after a pause that grows.

| `type` | `data` |
| --- | --- |
| `package.changed` | A package's `state`, `version` or `error`, as `GET /packages` shows them, changed: `id`, `version` (left out when not known), `old_state`, `state`, and `error` when `state` is `failed`. The states are the ones `GET /packages` has (`active`, `idle`, `starting`, `crashed`, `quarantined`, `draining`, `stopped`, `disabled`, `failed`) and `not_installed`: the `old_state` of an install and the `state` of a removal. It is sent for an install, enable, disable, a new version, a removal, and a package's program starting, going idle, crashing or being quarantined. A package change that leaves everything `GET /packages` shows as it was sends nothing |
| `request.started` | Core accepted a client request: its client key was checked, its body parsed and the packages' request rules let it through, and routing has not yet chosen an account. `id` (the trace ID, as `GET /requests` and the `request.finished` that follows name it), `started_at` (the `timestamp` of that `request.finished`), `endpoint`, `stream`, `model` (the model the client asked for), and `key_id` and `label` of the client key (left out when it has none). It never holds the key itself, the prompt or an account. It is sent for each generate and endpoint request and each Responses WebSocket turn, except a warmup turn, and each is followed by at most one `request.finished` with the same `id`: a request whose handler panics sends none, and a client that reads `GET /requests` again drops it. A `request.finished` may come without a `request.started` before it: for a `generate` host call of a package, a request a person cancelled while its body was still arriving, a Responses WebSocket warmup turn that runs over an upstream session or fails (a warmup that core answers itself sends neither event), or a request that started before the stream opened |
| `request.finished` | A client request ended, whatever the result: `data` is the request's usage record, the same JSON object as one entry of `GET /usage/events` ([Usage](#usage)), with `seq` 0 when the record is not stored because usage statistics are off. It is sent once per generate and endpoint request, per Responses WebSocket turn, and for each `generate` host call a package makes (`endpoint` `package`, with `package` naming it). A request that ends before any account is tried is sent too |
| `account.changed` | An account's health, as `GET /accounts` shows it in `health`, or its label or turned-off state changed: `id`, `public_id`, `name`, `label` and `provider` (the account's extension; each left out when empty), `old_state`, `state`, `until` (when the state ends, left out when it has no end) and `reason` (the health's `why`). The states are the ones `health.state` has (`ok`, `cooling`, `exhausted`, `needs_login`, `banned`, `disabled`, `broken`, `waiting_for_home`, `no_provider`) and `none`: the `old_state` of an account added and the `state` of one removed. A cooldown that ends by itself sends its return to `ok` within a second of `until` |
| `quota.updated` | A quota reading of an account succeeded, whichever call asked for it, or a reply showed a change in the account's quota: `account`, `public_id`, `name`, `label` and `provider` (left out when empty), `fetched_at`, `source` (`check` or `reply`) and `quota`, as `GET /accounts/{id}/quota` replies with them (a reply's reading has no `raw`) |
| `config.changed` | A new config revision replaced an older one and a top-level section of the config differs: `revision`, `sections` (the JSON names of the sections that differ, such as `routing` or `client_keys`, sorted) and `reason` (what asked for the reload, such as `management API`, `SIGHUP`, or `settings from the home` on a device). It never holds a value. A reload that changes no section sends nothing |
| `notification` | A package raised a [notification](#notifications): the notification as `GET /notifications` lists it |
| `ext.<package>.<event>` | A package published one of its own events with the `events.emit` host call ([protocol.md](protocol.md#host-calls)), such as `ext.acme/quota-alerts.running_low`: `data` is the data it sent, with the package's secrets removed |
| `core.started` | Core started or a person asked it to reload: `version`, `revision` (the active config revision) and `reason`, `start` once when core has finished starting or `reload` after `POST /reload` or SIGHUP has applied a revision. A stream is opened after core started, so it sees `reload` only |
| `pieces.changed` | What some slots show changed: `slots`, the [slots](#pieces) to read again with `GET /pieces`. It is sent when a package with pieces is installed, removed, turned on or off or changes version, when a package that a registry suggests for a slot is installed or removed, at most every 2 seconds while a package's daily counters behind its pieces change, and at most every 2 seconds while quota readings arrive and some `quota.account` or `quota.pool` piece shows them. A `quota.history` piece sends none: the panel and the app read it again every `refresh_seconds` |
| `client.changed` | A coding tool was connected or disconnected, or its [agent tools](#agent-tools) turned on or off, through any client: `id`, `name`, `state`, `connected_by_pluxy` and `agent_tools`, as `GET /setup` lists the tool after the change. A disconnect that finds the add-on kept no copy of the files sends it too, since core then stops counting the tool as connected |
| `device.asked` | A device asked to link to this pluxy, its home: the request as `GET /devices` lists it in `requests` (`id`, `core_id`, `name`, `os`, `version`, `match`, `address`, `asked_at`, `expires_at`, and `replaces`), without its secret. A client shows it to a person, who checks the `match` phrase before approving. It is sent once for each request; `devices.changed` says when one is answered or expires |
| `devices.changed` | On a home, what `GET /devices` shows changed: linking opened, was closed or ran out; a device asked to link, or its request was approved, declined, withdrawn or expired; a device connected, disconnected or was removed; a device reported a different list of missing providers; which accounts it lends changed; or a device sent usage records (at most every 2 seconds while they arrive). `data` is `{}`: read `GET /devices` again |
| `link.changed` | On a device, what `GET /link` shows changed: it began to ask a home to link, that failed or the home has the request, the request was approved, declined or expired, it was unlinked here or by its home, or its connection to the home went online, connecting or offline, or got a new last error; or the addresses, keys or settings it got from its home changed (read `GET /client-keys`, `GET /quota-keys`, `GET /settings/schema` and `GET /chains` again). `data` is `{}`: read `GET /link` again |
| `package.log` | One line a package on trial wrote to its stderr, or that core logged about its program (such as how it exited): `id`, `version`, `line`. Only packages on [trial](#trials) send it, and only while a stream is open |

A client should read again what it shows when it gets `package.changed`, `account.changed`,
`config.changed`, `pieces.changed`, `devices.changed`, `link.changed` or `client.changed`, rather than patch it from the event. More types will be added; a client ignores the ones it does not know.

## Notifications

A package whose manifest lists the `notify` permission raises a notification with the `notify` host
call ([protocol.md](protocol.md#host-calls)). Core keeps the last 100 in memory, so they are gone
after a restart, and publishes each as a `notification` [event](#events).

| Call | What it does |
| --- | --- |
| `GET /notifications` | `{"notifications": [...]}`: the kept notifications, newest first. Each has `id` (`n-` and a number that counts up from 1 while core runs), `package` (the ID of the package that raised it), `package_title` (its title, left out when it has none), `title` (one line, up to 120 characters), `body` (up to 1000 characters, left out when empty), `tone` (`info`, `good`, `warn` or `bad`), `account` (the account it is about, left out when none) and `at` (when it was raised, UTC). The package's secrets are removed from `title` and `body` before core keeps them |

## Pieces

A package can declare UI pieces in its manifest (`contributes.pieces`): small cards, meters, lists,
charts or annotations that the panel and the app draw in named slots of their pages. A piece's data
comes from the package's program (`source` `program`, the default), or core computes it with no
program: `counter` (one of the package's daily counters), `quota.account` (the account's last quota
reading), `quota.pool` (each provider's quota pooled across its accounts) or `quota.history` (the
account's quota readings of the last 30 days). The slots are
`home.card`, `account.detail`, `usage.chart`, `request.detail`, `extension.detail`,
`tools.connection` and `tray` (a line in the desktop app's tray menu: `<title>: <value> <unit>`;
`stat` only); `routing.strategy` takes no pieces yet, and shows only
suggestions. Only enabled packages that started show their pieces.

| Call | What it does |
| --- | --- |
| `GET /pieces?slot=<slot>` | The slot's pieces and what to install to fill it: `{"slot", "pieces": [...], "suggestions": [...], "more", "suggestions_error"}`. `account` (the account's `id`) is required with `account.detail` and `request` (the request's trace ID, as core gives it: 14 digits, `-` and 16 lower-case hex digits, such as `20261202093000-0123456789abcdef`) with `request.detail`; no other slot takes either. `package`, a package ID, keeps to that package's pieces and suggestions, on any slot. Any other query parameter, a parameter given twice, a missing or unknown `slot`, or a parameter the slot does not take, or a `request` that is not a trace ID, is 400 `invalid_request`; an `account` core does not know is 404 `not_found` |
| `GET /extensions/{publisher}/{name}/pieces/{piece}` | One piece of an enabled package, as one entry of `pieces` (below), for the page channel's `data.get`. It takes `account` and `request` as `GET /pieces` does for the piece's slot. 404 `not_found` when no enabled package with pieces has this ID, or the package declares no such piece |

Each entry of `pieces` has `package`, `package_title`, `id`, `title`, `summary` (left out when
empty), `shape` (`stat`, `meters`, `list`, `chart` or `annotations`), `source`,
`refresh_seconds` and `fetched_at` (UTC), and exactly one of:

- `data`: the piece's data, an object of its `shape` that passed core's check of that shape;
- `bad`: one line of at most 300 characters saying why the data the program sent is not a piece of
  the declared shape. Core logs it once per package version and piece, not on every read;
- `error`: `{"code", "message"}` when the program could not answer (it is not running, timed out
  after 10 seconds, or answered with an error); `message` is at most 300 characters. The last good `data` may come with it, with
  `"stale": true`.

Pieces come by package ID, then in the order the manifest lists them. Core asks a program for a
piece at most once per `refresh_seconds` for the same account or request, and reads at the same
time wait for one answer; an error is kept for 5 seconds. A package's kept answers go when it is
turned off, removed, or its files change. Core's own sources are computed at each read:

- `counter`: a `stat` with today's count (`value`, and `label` from the declaration, `today`
  when it has none), or a `bar` `chart` with one point per day for the last 7 days, each at the
  local midnight that starts it. Days are core's local days. The counters are `rule_matches` and
  `rule_refusals` of the package's rules, and `hook_refusals`, `hook_timeouts` and
  `hook_overloads` of its hooks; core keeps 8 days of them in `state/counters.json`, deletes a
  package's counts when it is removed, and keeps them while it is turned off. They are not the
  counters `GET /status` shows, which count from core's start.
- `quota.account`: `meters`, one item per limit of the account's last quota reading (`label`,
  `used_percent` or `used` with `limit` and `unit`, `resets_at`); `"items": []` before the first
  reading.
- `quota.pool`: `meters`, one item per provider and limit across the accounts that have a reading and
  are not turned off,
  labelled `<provider title> · <limit label>`: the share left is the mean of the accounts' shares
  left, and `resets_at` the soonest reset among the accounts that will get quota back.
- `quota.history`: a `line` `chart` with unit `%`, in `account.detail` only: one series (at most 4)
  per limit of the account's newest reading in the last 30 days that has a percent (or a `used`
  and `limit` that give one), in that reading's order, labelled as `quota.account` labels its
  items and matched across readings by the limit's `id`; each point is `[t, used percent]` with
  the value held between 0 and 100. Core thins the readings so a series never has more than 500
  points: by a reading's age, those of the last 24 hours in 12-minute slots, of the last 7 days in
  2-hour slots and older ones in 12-hour slots, keeping the lowest and the highest reading of each
  slot, then adds the newest reading as the last point. Readings dated after now are left out. With
  nothing to draw (no reading in the last 30 days, or the newest has no limit with a percent) it is one series
  labelled `Used` with no points, and an error reading the readings comes as the piece's `error`.

`suggestions` lists packages that a registry core reads (each configured registry, then the one
that comes with pluxy) suggests for the slot (its index lists the slot in the package's `slots`;
[protocol.md](protocol.md#registry-index)) and that are not installed, in any state: `id`,
`title`, `summary`, `registry`, `version` (the release an install would take; a package with no
release that runs here, or only revoked ones, is not suggested), `sha256` (that release's archive
for this core's platform), `tier`, `signer`, `kinds`, `permissions`, and for an unverified package
the `notice` the install gate shows. To install one with a person's consent, send its `version` and
`sha256` back as `version` and `expect_sha256` with `allow_unverified` to `POST /packages`. A package
listed by two registries is suggested from the first. Verified packages and those that come with
pluxy come first, then the others, each by title; `suggestions` holds the first 3 and `more` counts
the rest. `extension.detail` never has suggestions. Core keeps what it read from the registries for
10 minutes (1 minute when one failed), reads each for at most 5 seconds, and reads again after a
package is installed or removed or the registries or trusted keys change. A registry that cannot be
read puts its error in `suggestions_error`, and the others still count; `registries_read` says how
many were read, so 0 means no suggestion could be looked up at all, and the panel then shows none.

## Commands

A package that declares [commands](protocol.md#commands) adds commands that run on core's machine,
for people and for agents. A command has no input: it never waits for an answer, so what it needs
comes in its arguments.

| Call | What it does |
| --- | --- |
| `GET /extensions/commands` | `{"commands": [...]}`: every command of every package that is turned on, sorted by `name` and then `package`. Each has `name`, `summary`, `usage` (the arguments after the name, left out when the package gives none), `package`, `package_title` and `timeout_seconds` (the time a run may take; 600 when the manifest does not say). A package whose program did not start is listed too: a run of it is refused with 503 |
| `POST /extensions/commands/run` | Runs a command and returns its output. The body is `{"package", "command", "args", "tty", "stream"}`. `command` is required; `package` may be left out when exactly one package that is turned on declares the command; `args` are the words after the command's name, passed on unchanged (at most 256, 16 KiB each and 64 KiB together, valid UTF-8); `tty` says the output reaches a person's terminal, which lets the command show colour and progress. Refusals before the run starts are JSON errors: 400 `invalid_request` (the body, a body that is not valid UTF-8, or arguments over those limits), 404 `not_found` (no package that is turned on declares the command; the message names it), 409 `conflict` (several packages declare it: the message lists them, and `package` names one), 429 `rate_limit` (the package already runs 8 commands) and 503 `unavailable` (the package's program cannot start, with the reason and `Retry-After` when core will try again, or core is in safe mode). With `stream` true the reply is 200 `application/x-ndjson`; otherwise it is one JSON object once the run ends. Closing the request cancels the run: the program's connection closes and its command stops |

A streamed reply is one JSON object a line, each flushed as it comes. The first line is
`{"type":"start","package","command"}`. After it come `{"type":"out","text"}` and
`{"type":"err","text"}` for what the command writes to its standard output and standard error, in
the order it wrote them, and the last line is either `{"type":"exit","code"}` (`code` is 0 to 255 and
left out when 0) or `{"type":"error","error":{"code","message"}}` when the run ended without an exit:
`extension_timeout` when it passed its `timeout_seconds` (the message names the limit),
`extension_crashed` when the program ended without finishing the run, `extension_protocol` when it
broke the protocol, `cancelled`, or the error the program itself gave, such as `unsupported`. A line
is at most 1 MiB. A reply that ends without an `exit` or `error` line was cut off.

A reply that is not streamed has `package`, `command`, `out` and `err` (the text of each stream, each
kept up to 1 MiB, with `truncated` true when more was left out), and `exit_code`; or, when the run
ended without an exit, `failed` with the `code` and `message` an `error` line has.

Core removes the secrets it gave the package's program (its accounts' credentials and the
package's write-only settings) from the output, also when one is cut between two lines. Core's log
has one line for each run with the package, the command, the number of arguments (never their values),
the exit code or failure and the time it took.

## Themes

A theme is a JSON object. Core stores user-added themes and the selected theme's ID, and lists the
five built-in themes (`pluxy/default`, `pluxy/atelier`, `pluxy/midnight`, `pluxy/paper`, `pluxy/terminal`), whose files the UI holds.
An enabled package can also bring themes ([`docs/extensions.md`](extensions.md)). A package theme's
ID is the package's ID and the theme's name, `<publisher>/<name>/<theme>`, such as
`acme/themes/dusk`; it is read only, and it is gone once the package is disabled or removed, or
fails to load at a start or reload. Whenever core switches to a new config revision, a selected
package theme that is no longer listed is cleared, so the default theme is used.

| Call | What it does |
| --- | --- |
| `GET /themes` | `{"current": "<id>", "themes": [{"id", "name", "bytes", "source", "package"}]}`: the selected theme, the built-in themes (`source` `built-in`, `bytes` 0), the stored themes (`source` `stored`) and the themes of enabled packages (`source` `package`, with the package's ID in `package`), sorted by ID |
| `GET /themes/{publisher}/{name}` | One stored theme's JSON, unchanged. 404 `not_found` when none is stored |
| `PUT /themes/{publisher}/{name}` | Stores the theme: the body is one JSON object, up to 256 KiB, and at most 64 themes are stored. Replies `{"id", "name", "bytes", "source"}`. 422 `refused` for a built-in theme's ID, or past 64 themes |
| `DELETE /themes/{publisher}/{name}` | Removes a stored theme and clears `current` if it was selected: 204. 404 `not_found` when none is stored |
| `GET /themes/{publisher}/{name}/{theme}` | One package theme's JSON, as the package holds it. 404 `not_found` when no enabled package has it |
| `PUT /themes/{publisher}/{name}/{theme}` | 422 `refused`: package themes are read only. The message says how to take them away or keep a copy |
| `DELETE /themes/{publisher}/{name}/{theme}` | 422 `refused` for a theme of an enabled package, which is read only; 404 `not_found` when no enabled package has it |
| `PUT /theme` | `{"id": "<id>"}` selects a theme; an empty `id` clears the selection. Core takes a stored theme, a theme of an enabled package or a built-in theme. Any other ID, `pluxy/nonexistent` too, is 404 `not_found` and the selection stays. Replies `{"id": "<id>"}` |
| `GET /appearance` | The look every panel and app window of this core follows: `{"theme", "mode", "plans", "density", "layout", "saved"}`. `mode` is `system`, `light` or `dark` (empty until one is chosen, which windows read as `system`); `plans` is the plan badges' look, `accent`, `metal` or `ink` (empty: the theme draws them); `density` is a number from 0.5 to 2 (empty: the theme's own); `layout` holds the options the person set, among `frame` (`inset`, `flat`), `nav` (`sidebar`, `rail`, `top`), `list` (`table`, `cards`), `detail` (`side`, `below`), `width` (`wide`, `full`, `narrow`) and `tabs` (`top`, `side`); `saved` is false until something was set. A window's own CSS and safe mode are not kept here |
| `PATCH /appearance` | Changes what the body names (`theme`, `mode`, `plans`, `density`, `layout` with any of its options) and replies as `GET` does. An empty string or `null` puts a value back to the theme's own. 400 `invalid_request` for a value or name it does not take, and 404 `not_found` for an unknown `theme`; a refused change changes nothing. It is kept in `state/appearance.json`. Windows read it again when they come to the front |

## What client replies carry

These are not management calls, but `GET /route` and `GET /usage/events` use the same names, except that `GET /route` gives an account of a paused provider the `state` `cooling` and the `reason` `paused`.

- Every reply to a client request that passed the client key check has the trace ID
  (`X-CPA-TRACE-ID`): the time in UTC (`YYYYMMDDhhmmss`), a hyphen and 16 random hexadecimal digits,
  such as `20261109061500-3f9a0c2e5b7d4e18`. It is there also when no account was tried (a body that
  does not parse, no account for the model, every account blocked). A reply refused for its client key
  (401 or 403) has none. The handshake of a Responses WebSocket has a trace ID, which each of its turns'
  usage event, request log and `GET /requests` entry carry; the handshake has none of the
  `X-Pluxy-*` headers.
- A client request body may be at most 24 MiB (413). On a Responses WebSocket a larger message
  closes the socket (close code 1009), and a turn whose conversation, merged with the socket's earlier
  turns, is larger gets an `error` message with status 413, and the socket stays open.
- A Responses WebSocket turn that fails after the socket was accepted and gets no `error` message
  (an upstream or extension failure, a timeout, a rate limit that waiting can fix) sends a
  `response.failed` event for the turn, with the response `id` of its `response.created` (a new one
  when the turn failed before any event), `status` `failed` and an `error` of `code`, `message` and,
  with `routing.explain`, `pluxy`, and then closes the socket with code 1011. The `code` is
  `rate_limit_exceeded` for a rate limit and `server_error` for every other failure, codes
  Codex retries; the message ends with pluxy's own code and the trace ID.
- Once a request has gone to an account, its reply has `X-Pluxy-Account` (its public ID),
  `X-Pluxy-Provider`, `X-Pluxy-Model` (the name sent upstream, left out for an endpoint that takes no
  model) and `X-Pluxy-Attempts`. An error from an account's refusal carries them too, for the last
  account tried.
- A request that ends in an error before a reply starts gets its usual error, with one more member,
  `pluxy`, in the error object of each client format:

```json
{"error": {"code": "model_cooldown", "message": "...", "type": "rate_limit_error",
  "pluxy": {"trace": "20261119120000-9f2c0a5b7d4e1830",
    "tried": [{"account": "acc_4e26e0c2", "provider": "pluxy/codex", "model": "gpt-6.1-sol", "result": "quota"}],
    "left_out": [{"account": "acc_306dcbdb", "state": "exhausted", "until": "2026-11-19T17:00:00Z"},
                 {"account": "acc_0702c008", "state": "needs_login"}]}}}
```

`result` is the code of the error the attempt ended with, one of core's own codes (anything else
reads `error`). `state` is the account's `health` state, `paused` for an account whose provider
failed several times in a row so that pluxy holds back all its accounts until `until`, `busy` for an
account at its `max_concurrency`, `skipped` for one the request's limits (`max_attempts`, `max_accounts`) ended
it before reaching, `quota_only` for one a chain step names that only shows its quota, `paid_usage` for one held back until its plan limits reset because `spend_paid_usage` is off, or
`other_pool` for an account of the same provider and another kind of access (a subscription beside
API keys, or the reverse): pluxy serves a model from one kind of access, so a request does not move
to it unless a chain step names it ([config.md](config.md#routing)). An account
that only shows its quota is otherwise never named: a model only such accounts serve fails as one
no account serves, and a request that pins one (`X-Pluxy-Account`) fails with 404 and the code
`account_quota_only`. A request that pins an account that does not exist fails with 404 and the code
`account_not_found`. The member holds codes and times, never an upstream's words. An account that is
turned off or waits for a sign-in is named in `left_out` only when it serves the model (its own
`models` name it, or the model list it had read before it went out of service) and belongs to the
provider the model's name goes to. The public IDs come from the key in `state/account-key`: when that
file is deleted, core makes a new key and every account gets a new public ID, except an account whose
ID is already `acc_` and 8 lower-case hexadecimal digits, which is its own public ID. Core writes the
same lists in its own log line for the error.

- When no account that serves the model can take the request for more than 5 minutes, or none can until
  a person acts, the error says `X-Should-Retry: false` and has no `Retry-After`, so a client stops
  instead of retrying; a shorter wait keeps `Retry-After`. With `routing.quota_response_mode` set to
  `retryable`, a quota that is out until a known reset, however far away, keeps `Retry-After` (whole
  seconds, rounded up, at most 366 days) and says `X-Should-Retry: true`; any other failure replies as in
  `usage-limit` mode, and the wait for a person to act says `X-Should-Retry: false`.
- When the accounts that could serve the request wait only because pluxy paused their provider's
  failing upstream ([`routing.pause_provider_after`](config.md#routing)), the error is a 503 with
  code `provider_paused` and `Retry-After` at the time pluxy tries the upstream again.
- When every account for the request is out of quota until a reset the upstream named, the error says
  when quota returns, unless `routing.quota_response_mode` is `retryable`: `resets_at` (Unix seconds)
  and `reset_seconds` in the error object, in every client format. An account the provider closed
  does not count. The time told is when an account can take the model again: a quota reset is not
  told while a rate limit or cooldown on the account, the model or its endpoint ends at the same time
  or later (one that a usage check has let through does not count), and the reply stays the plain
  429. A later quota with a reset the upstream named is told instead. With the reset more than 5
  minutes away the error is the usage-limit reply: a 429 with `X-Should-Retry: false`, code `model_cooldown`,
  type `usage_limit_reached` and `reset_time` (`2h0m0s`); an Anthropic client gets type
  `rate_limit_error` with a message that ends `(reset after 2h0m0s)`. When the upstream named the
  usage window, Codex's `X-Codex-Primary-*` (a window under a day) or `X-Codex-Secondary-*` headers
  come with it. Codex shows the reset from this reply, and a tool such as T3 Code can resume the work
  then. An Anthropic client (Messages and `count_tokens`) also gets Anthropic's
  `anthropic-ratelimit-unified-*` headers: `status` and `overage-status` `rejected`, `reset` (Unix
  seconds) and, when the upstream named the window, `representative-claim` (`five_hour` for a window
  under a day, else `seven_day`) with that window's `5h-` or `7d-` `status` and `reset`. They describe
  every account for the request together. A success carries the serving account's own
  `anthropic-ratelimit-unified-*` headers (protocol 0.60), as Anthropic's gateway guide asks, and so
  does a refusal when one account was the only one that could take the request; a refusal after
  several accounts were in play carries none, because one account's refusal does not describe the
  others. Claude Code reads them when it
  takes pluxy for a Claude gateway (its `ANTHROPIC_AUTH_TOKEN` is a JWT whose `aud` is
  `claude-gateway`), and then says the limit was hit and when it resets; with an ordinary client key
  it shows the error's message instead. A reset 5 minutes away or closer keeps the plain 429 with
  `Retry-After`. On a Responses WebSocket the same error comes as an `error` message, with
  `Retry-After` or `X-Should-Retry` in its `headers`, before the socket closes, and so does a plain 429
  that stops the client, as over HTTP; with `retryable`, every account out of quota until a known reset also
  comes as an `error` message, with `Retry-After` and `X-Should-Retry` `true` in its `headers` and the reset not told; every
  other failure of a turn is the `response.failed` event described above, including a rate limit or cooldown more than 5 minutes away, which `usage-limit` sends as an `error` message with `X-Should-Retry` `false`. While any account can still serve the
  request, nothing here applies.
- `routing.explain: false` leaves out the `X-Pluxy-*` headers and `pluxy` (the trace ID header
  stays).
