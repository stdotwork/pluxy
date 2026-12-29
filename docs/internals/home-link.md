# Home link

How a home and its devices link, connect and keep in step. The user guide is
[user/devices.md](../user/devices.md); the management API calls that drive linking are in
[reference/management-api.md](../reference/management-api.md#devices-and-network). The code is in
`internal/link/` and `internal/core/link*.go`.

## Identities and secrets

| Thing | Form | Kept by |
| --- | --- | --- |
| Core id | 32 hex digits, derived from the key in `state/account-key`; stable until that key is replaced | Both; `core_id` in `GET /status` |
| Match phrase | Three words, such as `amber-otter-maple`, picked by the home per request | Both, while the request waits |
| Request secret | Random; returned by `POST /v0/link/requests` | The asking device, until the request ends |
| Join code | `pxj_`, then 128 random bits, the home's core id and up to 8 of its addresses | Home keeps only its SHA-256, in `state/devices.json` |
| Link token | `pxd_` and 256 random bits | Device in `state/home-link.json`; home keeps only its SHA-256 |

A link token opens the link routes and nothing else. The management API answers it as a wrong key.

## Files

| File | Side | Holds |
| --- | --- | --- |
| `state/devices.json` | Home | Each device (core id, name, OS, version, match phrase or join code ID, linked and last-seen times, last address, missing providers, long-lived credentials it was lent, highest usage record stored, the accounts it is limited to), link token hashes, join code hashes, until when linking is open |
| `state/devices-copy.json` | Home | The same list without last-seen details, written before each change. The home starts from it when `devices.json` is damaged, and takes from it what an older pluxy drops (see Chosen accounts) |
| `credentials/.moves-taken` | Home | Moves taken for accounts later removed on the home, newest 1024 |
| `state/home-link.json` | Device | Home's core id, name and known addresses; the link token. `state/home-link-copy.json` is its copy, for when it is damaged |
| `state/home-keys.json` | Device | Hashes, IDs, labels and masked forms of the home's client and quota keys |
| `state/home-settings.json` | Device | The last settings message that passed its checks |
| `state/home-usage.jsonl`, `state/home-usage.json` | Device | Usage records with their home ID and the highest numbers sent and acknowledged |
| `state/home-usage-saved-*` | Device | Queues set aside on a change of home or during recovery |
| `credentials/.kept-ids` | Device | IDs of moved accounts that kept another ID than the home's |
| `credentials/.lease-pauses-<home hash>` | Device | Local pauses on accounts the home has stopped lending |
| `state/link-ended.json` | Device or former device | Why the last link or request ended |

Every file is mode 0600. A device deletes the `home-*` files when it unlinks, except usage it had
not sent yet, and deletes any that name another home when it links to one. A standalone pluxy runs no link code and answers 404
under `/v0/link/`.

## Link routes

The home serves these on its main listener, to callers on any machine, whatever
`management_allow_remote` says. Errors use the management API's shape. An unknown path under
`/v0/link/` is 404 `not_found`; a wrong method is 405 with `Allow`. While the home cannot
open `state/devices.json`, every link route answers 503 `unavailable`. When the file and its copy are
both damaged, the home copies the file to `state/devices-damaged.json` and starts a new list with `lost_at`:
for two weeks a link token it does not know gets 503 instead of 401, so devices keep their link, and
new requests and join codes work.

| Call | Caller and auth | What it does |
| --- | --- | --- |
| `GET /.well-known/pluxy` | Anyone | `{"core_id", "version"}`; a home adds `name` and `link` (`open` while it takes requests, else `closed`). Every pluxy serves it |
| `POST /v0/link/requests` | Device | `{"core_id", "name", "os", "version"}`, at most 4 KiB, `name` at most 64 characters. 202 `{"id", "secret", "match", "expires_at"}`. 403 `link_closed`; 429 `too_many_requests` past 16 waiting or 4 from one address; 409 `conflict` for the home's own core id |
| `GET /v0/link/requests/{id}` | Request secret | `{"state": "pending"}`, `{"state": "declined"}` or `{"state": "approved", "token", "core_id", "name"}`. `?wait=1` waits up to 25 seconds. 404 once expired or withdrawn |
| `DELETE /v0/link/requests/{id}` | Request secret | Withdraws the request; after an approval and before the first connect, also removes the device it linked. 204 |
| `POST /v0/link/join` | Join code secret | Body as `POST /v0/link/requests`. 200 `{"state": "approved", "token", "core_id", "name"}`. 403 `code_ended`; 409 `conflict` for the home's core id or that of a device online now |
| `GET /v0/link/connect` | Link token | The WebSocket below |
| `DELETE /v0/link/device` | Link token | The home forgets the device. 204 |
| `POST /v0/link/moves` | Link token | `{"move", "account"}`: takes an account the device moves. 200 `{"account"}`; 409 `conflict`; 400 `invalid_request` ([Moves](#moves)) |

### Wrong secrets

A wrong request secret, join code or link token is 401 and counts toward the per-address lockout that
wrong management keys from other machines use: five different ones in a row block the address for 30
minutes, for link and management calls alike. Link calls from this machine are counted too, and a right
secret or token does not clear the count, since anyone can get a request secret. They do not touch the
10-second count of this machine's management calls. A call with no token, or with an unknown request
ID, does not count. A join code that ended is refused with `code_ended` and does not count, so late
machines behind one address do not lock out others.

Calls Tailscale passes on to `127.0.0.1` count at the tailnet device's address when `tailscaled`
names it, and otherwise on the shared `127.0.0.1` count
([security.md](security.md#connections-tailscaled-passes-on)).

## Linking

**By request.** The device posts a request, shows the match phrase, and polls
`GET /v0/link/requests/{id}?wait=1` with the same back-off as a reconnect. A request expires after
10 minutes, or when the home restarts. While linking is open (at most an hour), it survives a home
restart.

**By join code.** The device tries the code's addresses, `https` first, reads each one's
`/.well-known/pluxy`, and sends the code only to a pluxy that answers with the code's core id. It
then has its token and takes the code's addresses as ones it knows. A lost reply is safe: the same
computer joins again with the same code and is counted once. On a device already linked to that home,
the code only adds addresses. A code with a malformed address is refused whole before any lookup,
and errors never repeat an address from the code. Two computers with one core id cannot both join:
the second is refused while the first is online.

`DELETE /link/requests/{match}` withdraws the request with that match phrase and no other, so a command
that stops waiting never withdraws a later request or a link already made.

Until the home has answered, nothing can be withdrawn: the home may already have taken the request
or the code. `pluxy unlink`, another `pluxy link` and `pluxy device add` are refused meanwhile, and
`GET /link` shows the try as `attempt`. Closing the command or page that started it stops the try.

### Switching from a disconnected home

When `GET /link` returns `switch_with_code: true` and a `switch_revision`, a client can ask the
user to confirm the switch and send the new home's join code in `POST /link/switch/{revision}`.
Older clients can still use the DELETE route. A client that deletes first loses the old link if
another computer uses the last place on the code before this one joins.

The device keeps trying to reach its old home while waiting for the new one. It checks the
revision before sending the code and again under the lock to save the new link. A reconnect changes
the revision even if the old home goes offline again. Only after the new link replaces the old one
on disk does the device clear the old home's settings, keys and leases, set aside its unsent usage
and try to tell the old home it left.

The two homes cannot commit a switch together. If the new home accepts but its reply is lost, the
old home reconnects or the device cannot save the link, the new home can list this computer as
offline. The device keeps its old link. It can retry the same code before it expires because the
new home has never seen it connect with that code. Removing the entry on the new home would lose
that chance to retry.

Saving the link can fail while syncing the folder, after the file has already been replaced.
The device reads back the file in that case. If the new home ID and token are there, it uses
that link and logs the sync failure. Otherwise it keeps the old link in memory and reports the
save error.

### A part of a join code

Where an address is typed (`pluxy link`, `pluxy device add --address`, Devices in the panel), pluxy
refuses text built like a join code before any name lookup, without repeating it:

- text containing `pxj_` in any case, anywhere in a URL;
- 23 characters or more after a damaged `pxj_` (such as `xj_` or `pxj-`);
- the first 46 characters or more, which carry the start of the home's first address;
- the end of a code that holds one of the home's IP addresses, an `https` address or a short code's
  padding;
- 23 to 45 characters starting as every code does after `pxj_` (`A`, then `Q`-`Z` or `a`-`f`),
  with no scheme, port or dot.

Every sign but `pxj_` includes a capital, so a host name in lower case is always taken as a name.
Other fragments cannot be told from a name and are looked up like one. Until a home takes the
request, pluxy never shows a host name it was given, in `pluxy link status`, Settings or an error;
IP addresses are shown as given.

### Finding homes

`GET /link/homes` asks the
[network methods](../reference/management-api.md#devices-and-network) for online
peers (at most 100), then at each one tries, at its name while the method says names resolve:
`https` on 443 and 8443, plain `http` on 80 and 8080, then plain `http` on 7589 at its first address
(IPv4 first). Each try dials the address the method gave, never through a proxy, follows no
redirect, reads at most 4 KiB, waits at most 2 seconds, with 16 at a time and 15 seconds in all.
Plain `http` goes only to addresses a link may use (below), so while Tailscale here is in userspace
networking or does not encrypt yet, only `https` is tried and an empty result carries the
`https_only` note. A machine that answers nothing in time is counted in `unanswered`, not treated as
having no home.

## The connection

A linked device keeps one WebSocket open to `GET /v0/link/connect`. Before it sends its token (here,
for a move, or for `pluxy unlink`), it reads the address's `/.well-known/pluxy` without the token, on
a connection to the same machine, and goes on only when the core id is its home's. A device whose
home's address now belongs to another computer never sends that computer its token.

| Message | From | Meaning |
| --- | --- | --- |
| `{"type": "hello", "core_id", "name", "version", "os", "tells"}` | Device first, then home | Who is at each end. `limits` in `tells` says that this side follows [limits on accounts and keys](#limits-on-accounts-and-keys). The home keeps the name the device linked with |
| `{"type": "ping"}`, `{"type": "pong"}` | Either | Every 30 seconds. The device ends a connection whose ping has no answer within 15 seconds; the home ends one after 90 seconds of silence |
| `{"type": "unlinked", "reason", "moved_to"}` | Home | The device was removed, the home moved (`moved_to` names the new one), or its core id is not the one it linked with. It deletes its link files |
| `{"type": "name", "name"}` | Home | The name this device has on its home, sent when it is not the one the device said in `hello` |
| `{"type": "leases", "accounts", "keep", "now"}` | Home | Every account lent to the device, whole. The device keeps exactly these and the ones `keep` names |
| `{"type": "keys", "client", "quota"}` | Home | The home's client and quota keys, whole, each `{"id", "sha256", "masked", "label", "tools", "limit"}`. `tools` are the home's tools that send the key, and `limit` is `{"ends_at", "accounts"}`. The example config's public keys are left out |
| `{"type": "settings", "format", "config", "packages", "routing_receipt"}` | Home | The managed settings, whole. The device accepts format `1` and reports any other nonzero format as incompatible. `config` (at most 1 MiB) holds `routing` and each extension's `model_alias` and `excluded_models`. `packages` (at most 256) lists `{"id", "enabled", "version", "source"}`; `version` is left out for a trial, and `source` for a package from a folder or file of the home or an address with a sign-in in it |
| `{"type": "addresses", "addresses"}` | Home | The home's addresses, whole, each `{"url", "kind"}` |
| `{"type": "usage.ack", "seq"}` | Home | The home stored every record up to `seq`. Sent after each `usage` message and right after `hello` |
| `{"type": "providers.missing", "extensions", "providers"}` | Device | Extensions of lent accounts the device does not run, whole, at most 64. `providers` says how it gets on with each: `{"id", "title", "state", "why", "retry_at"}`, `state` one of `queued`, `installing`, `failed`, `needs_ok`, `needs_update`, `unavailable`, `off` and `not_running`. The home keeps `extensions` on disk and `providers` in memory |
| `{"type": "providers.install"}` | Home | Try the missing providers again now. Sent only to a device whose last `providers.missing` had `providers`. It never makes a device install a package it does not trust |
| `{"type": "core.update.status", "allowed", "state", "latest"}` | Device | The current link's opt-in, update state and most recent release seen. Only the active connection can report permission |
| `{"type": "core.update"}` | Home | Ask the device to check for and install a newer signed release. The device chooses the release and checks permission locally |
| `{"type": "status", "accounts", "more_accounts", "packages", "more_packages", "tools", "routing_state", "routing_receipt"}` | Device | At most once every 5 seconds, up to 200 accounts, 100 packages and 24 tool connection states in 60 KiB. Texts are cut to 128 characters (300 for `reason` and `error`). The optional `routing_state` is the device's last state for applying home routing. The home keeps the last report in memory and shows the routing state only on the connection that sent it |
| `{"type": "computers.ask"}` | Device | Asks for the home's other computers, at most once a second. Only to a home whose `hello` has `computers` in `tells` |
| `{"type": "computers", "since", "hours", "computers", "why"}` | Home | The home reuses a snapshot for up to one second, leaving out the asking computer. It shows the home and its other devices, whether each is online, and its requests by tool and provider. No account, key or model. A device with chosen accounts gets an empty list and `why`: `limited` |
| `{"type": "running", "requests"}` | Device | The requests running on it now, whole, at most 50 and at most once a second: when each started, its model, provider, account, client key ID and tool name. The home keeps them in memory while the device is connected |
| `{"type": "lease.ask", "id"}` | Device | The provider refused the lease of account `id`; the home renews it if it can (at most every 30 seconds per account) and sends its accounts again |
| `{"type": "usage", "seq", "records"}` | Device | Unacknowledged usage records, oldest first, at most 200 in 48 KiB, numbered from `seq` |
| `{"type": "leases.again"}` | Device | Send every lease again, as on connect (after a move) |

Each side sends every message whole, so a lost message is fixed by the next one.

**Reconnecting.** After a connection ends, the device waits 1 second, doubling up to 30 seconds, less a
random part of up to half. Each try looks at every address it knows. The `since` it shows while not
online is when it lost the home, however often it has tried since. A request that meets an expired lent
token makes the device check its link at once, at most every 5 seconds: it reconnects now if it was
waiting, or pings and reconnects if no message comes within 3 seconds (a connection younger than 10
seconds is left alone).

**Waking up.** Every 5 seconds core compares the wall clock with the time that passed. A jump of more
than 5 seconds means the computer slept, core stood still or the clock was set. A device then checks
its link at once, starts the waits between tries from 1 second, and asks for its leases again. A home
renews what ran out, which it also does whenever a device connects (`internal/core/clock.go`).

When the home answers 401 or 404 to the token, the device reads `/.well-known/pluxy` again: the
same home means the home forgot the device, which then unlinks; another pluxy means the address
moved, and the device keeps trying. A home whose devices file is gone answers its devices 404 (401
while it has other devices or takes requests), so each unlinks at its next connection.

## Leases

While a device is linked, the home lends every sign-in it holds that is turned on and whose extension
has the [`lease` operation](../reference/protocol.md#lease). A lease carries the account's ID, public ID,
labels, settings and routing fields, and a credential that makes calls only: an API key, or an
access token without its refresh token. The home sends the whole set on connect and again whenever
an account is added, changed, renewed, turned off or removed. It asks for a new lease 15 minutes
before the last one expires.

When the home cannot make a lease for a while (the extension cannot start, the provider cannot be
reached), it tells devices to keep what they have through `keep`. An account whose provider is
turned off or removed on the home is taken off its devices.

The device checks each lease (ID, extension, labels, identity, no refresh token). It never renews
a lent account and never sends its token in the last 2 minutes before expiry. A lent account whose
ID is one of the device's own is ignored, unless the device moved that account to the home.

Each new link gets a local `lease_link` ID in `state/home-link.json`. The device saves it with
the home's core ID on each borrowed account. Both IDs must match at startup. Older links and
their accounts have no `lease_link` and still match each other. Reconnecting keeps the ID.
Linking again creates a new one, even if the device returns to the same home.

When a link ends, the device stops offering its borrowed accounts. Requests already running
can finish. If the device cannot remove an account file, it retries cleanup on lease updates
and at shutdown. Before retrying it checks that the file still belongs to the same registration
and link. This keeps a later sign-in under the same account ID intact.

If a device has turned off an account that the home stops lending, it drops the account and keeps
the pause until its deadline or the end of the link. The device matches the returning account by
a hash of the home, account ID at home, extension and provider identity. Without a provider identity,
a replacement under the same ID and extension also inherits the pause. A local account moved to the
home keeps its own choice. If writing the pause fails, the device still drops the withdrawn account,
reports the error and retries the write on the next lease update and at shutdown.

If the device cannot read the pause file for this home, it keeps accounts it already has but waits
to take new ones until it can read the file. Restore the file named in the log, or remove it to
forget the saved pauses, then reconnect. Ending the link clears its file. Versions that predate
this file ignore those pauses.

**Background renewal.** A standalone pluxy renews a sign-in only when something uses it. A home with
at least one device (or whose devices file cannot be read) renews every lendable sign-in in the
background: at the credential's `refresh_at`, and at the latest 15 minutes before expiry (half way
through a shorter-lived token). It logs `renewing the sign-in it shares with devices in the
background`. Removing the last device stops it.

**Chosen accounts.** `limited_to` in `state/devices.json` holds the only accounts a device may have
(`PATCH /devices/{id}`); a device without it gets all. The home applies it to everything it sends,
since the settings could name what was held back: a chain keeps only the steps that name an account the
device gets, or the provider of one; model rules and provider extensions of other providers go; keys
lose their labels (`internal/core/devicelimit.go`). It refuses the device's moves and ignores its
`lease.ask` for other accounts, since an account from a less trusted computer could pose as one it was
not given, or send other devices' requests to an address of its choosing. Removing an account from the
home removes it from every list, so a later account with that ID is not lent by accident. An older
pluxy ignores the list, so a home that is downgraded lends everything while it runs that version, and
drops from `state/devices.json` what it does not know: these lists, given names and join codes, and the
`whole` mark. A home that finds the mark missing takes them back from `state/devices-copy.json`, and
answers 503 `unavailable` when it cannot read that copy.

A join code can hold a `limited_to` too (`POST /devices/codes`), stored with the code's hash. A computer
that joins gets that list, also in place of an earlier one. Joining again with the same code gives only
the accounts in both that list and the one the device has now: the owner may have shortened it, and
whoever else holds the code must not get what the owner added for this device. An older home makes such a code
without the list and says so by leaving `limited_to` out of its reply; the CLI and the panel then revoke
the code without showing it.

**Waiting for the home.** When a provider refuses a lent token, the device sends `lease.ask` and
waits up to 5 seconds. Without a new token the account is `waiting_for_home`: requests go to other
accounts, it never counts toward being taken out, and it is tried again when a token arrives (after
a refusal, also after 5 minutes). A request no other account can take waits up to 9 seconds for the
lease and then runs on it, while the link is online or went down less than a minute ago. Otherwise,
or when no lease comes, it is 503 `waiting_for_home` with `Retry-After: 10`, whenever at least one held
account is waiting for the home.

**Clocks.** A `leases` message carries the home's clock as `now` (Unix seconds). A device whose clock is
ahead by a minute or more moves each `expires_at` by the difference, or it would take every lease for
one that ran out. A device whose clock is behind changes nothing: a token it uses too long is refused,
and it asks for a new one.

**Installing providers.** For each lent account whose extension the device lacks, the device
installs it at the home's version, one install at a time, and only when its [trust
tier](../reference/packages.md#trust-tiers) on the device is `bundled` or `verified`. It reads its
leases again before each install and stops an install whose extension the home no longer lends or
has turned on. One that failed on the way is tried again after 15 seconds, then four times as long
each time, up to 10 minutes; one the device cannot or may not install, every 10 minutes. A provider the
person turned off on the device stays off.

A package of a lower tier is `needs_ok`: `POST /link/providers` on the device reads it, from the
`source` the home gave when the device's own registries do not have it, and answers with its gate. It
is installed only when a second call repeats the gate's checksum. The home cannot do this for the
device, since the package would run there as the person who uses it.

**Credentials that outlive the link.** The home records, per device, each lent credential that keeps
working without the home: an `api_key` kind (an API key or a Claude setup-token), a credential with
no expiry, or a token valid for more than a day after it was lent. Only a fingerprint is kept.
`DELETE /devices/{id}` also revokes the join code the device linked with if it still works (`code_ended`).
It returns the credentials as `keys`, including for a device removed while offline. A key
replaced in pluxy while the device was offline is not listed, since replacing it at the provider
ended the old one.

## Limits on accounts and keys

`only_for` and `not_for` travel in a lease like `priority`, and a client key's end and accounts in
`limit` of the `keys` message. Both sides name `limits` in the `tells` of their `hello`. To a device that
does not, the home sends neither an account with a rule nor a key with a limit, and names neither in
`keep`, so a device that had one drops it (`internal/link/keptback.go`). `held_back` on the device in
`GET /devices` counts them. A device moves an account with a rule only to a home that tells `limits`,
and only when the home has each client key the rule names.

The home's list for a key names accounts by their ID on the home. On a device it opens only lent
accounts, matched by that ID, since one of the device's own can have the same name. A device with chosen
accounts gets the list without the others.

A core that goes back to a version without `limits` ignores both.

## Keys and settings

A device checks a client key by its SHA-256, so the home's keys work there without the key leaving
the home. The device lists the home's keys after its own (a key it has as its own too is listed
once), and refuses to rename, show or remove them, or to remove its own copy of a key the home also
has. A config write or history restore that would do either is refused the same way.

If a settings message fails its checks (no config, not an object, over 1 MiB, more than 256
extensions, an unknown strategy, an alias without a name), the device logs the problem, reports
`rejected` and keeps what it had. A change to home routing reloads the device's config with the
home's settings on top. Extension IDs that do not follow `publisher/name` are left out.

**Routing reports.** When a device lists `routing_receipt` in its `hello.tells`, the home sends
a fresh random receipt with each settings message, including on reconnect. The device echoes it
in `status` with the result for that message, even if the result is unchanged. A package or spending
change alone gets a new receipt and keeps the existing routing result. Neither side saves the
receipt. It carries no settings and stays out of the management API.

As soon as the home publishes changed settings or changes the device's account selection, the
previous routing result stops counting. For a current report, `GET /devices` shows
`status.routing_current: false` and leaves out `routing_state` until the receipt for the latest
delivery comes back on this connection. Then `routing_current` is true and `routing_state` says
what happened, which may still be `applying` or `unknown`. Only `applied` confirms the routing
is active. It says nothing about installing an extension or signing in. With an older home or
device, `routing_current` is absent and a reported success can predate the latest change.

**Extension set.** For each extension the home has turned on and the device lacks, the device
installs it under the same rules as for leases, and turns each extension on or off to match the
home. It installs the home's version (newer or older) from the source it installed from, else the
first registry that offers it. When none does, it keeps its version, logs why once, and retries
every 10 minutes and when the home's version changes. A pin on the device holds its version. A
version rolled back after crashing is not installed again until the home runs another one. When the
home removes an extension, the device turns it off and keeps it as its own; a coding-tool add-on
stays on, since the home removes its own when it disconnects that tool. The device never removes
an extension because of the home.

## Moves

An account added on a linked device goes to the home by itself (`internal/core/homebound.go`). Its
record names the home it is bound for, and `only_here` clears that. The device tries when it connects,
when the account or the home's settings change, and then every 10 minutes, or every minute while the
home cannot be reached. It first asks its own extension for a lease, so an account the home could not
lend back stays. `not_moved` on the account says why it is still here.

An account ID can be reused, so a move that a person asked for names the sign-in too: `sign_in` on an
account changes with each new sign-in, import or key, and not with a renewal. `only_if` in
`PATCH /accounts/{id}` refuses the change when the sign-in or the home is another one, and
`move_receipts` in `GET /link` says which sign-ins the home confirmed.

`POST /v0/management/accounts/{id}/move-to-home` on the device moves an account now, by the same steps:

1. The device checks the home is online and the address is safe for a secret (below), then marks
   the account `moving`. A moving sign-in is not renewed.
2. It sends `POST /v0/link/moves` with `{"move", "account"}`: a random move ID and the account as a
   lease plus its full credential, `issued_ago` (seconds since the provider issued it) and
   `from_file: true` for a sign-in copied from another program's file and not renewed since.
3. The home stores it under the same ID and answers `{"account"}`. If it already has the account (the
   same upstream identity, or the same key, `base_url` and `proxy_url`), it adds none and keeps one
   sign-in: its own while it works, unless the device's is newer (issued later, from the provider
   rather than a file, or able to renew when the home's is not). A newer one replaces the home's only
   after the home renewed it once. When the provider gives no clear answer, the home answers 503 and
   the move stays pending. Two accounts are the same only when the provider named the same identity
   details for both.
4. The device asks its own extension for a lease of the sign-in, keeps that in place of the refresh
   token, and sends `leases.again`. The home's lease then replaces it. If the extension cannot make a
   lease, the device deletes its copy and waits for the home's.

The home records which device moved an account under which move ID with the account itself
(`earlier_moves`, newest 256), and appends that to `.moves-taken` when the account is removed. A
move sent again under the same ID gets the same answer and adds nothing, even after a restart or a
removal. While `.moves-taken` cannot be read, the home takes no move (500) and refuses to remove an
account a device moved to it.

When the home answers an ID that is another account's on the device, the moved account keeps its
own ID there and receives the home's lease under it (`home_id` in its record, and `.kept-ids` while
the home does not lend it). It takes the home's ID once that is free.

**Pending moves.** Any failure after the account was sent (no answer, a dropped connection, a 5xx, an
unreadable answer, no account in the reply) may mean the home took it, so the move stays pending and is
sent again with the same move ID on the next connect, and every 5 minutes while connected. It ends only
when the home's pluxy refuses it with 409 or 400, which it answers only after looking for that move ID
among those it took. A move that never left the device (the home's name stops resolving, no connection
can be made) ends, and the account refreshes again.

Edits made while a move is pending reach the home only if the home never got the first send.
Replacing the API key is refused (409), since the home may already hold the current key.

A pending move ends without the home when the device links to another home, takes over as home, or
gets a new sign-in for the account (`move_cancelled` in the sign-in). Cancelling does not tell the
home it was sent to.

**Settings that name the device.** Before a move to a home on another computer, a `proxy_url` or any
setting holding an address that names this computer is refused: loopback, `localhost`, `0.0.0.0`,
`[::]`, one of its own IP addresses, its host name or `<host name>.local`.

## Replacing a lost home

A linked device taking over a backup sends `POST /v0/link/replacement` with a fresh claim ID. The
bearer is a digest derived from the link token's digest, valid only for this notice. The home
checks that the device still has access to all accounts, waits for renewals in flight, and saves
`state/home-replaced.json` before acknowledging. A retry with the same claim succeeds. Another
claim, even from a copy of the same linked disk, gets 409.

When the old home is away, the device keeps the notice in `state/tell-old-home.json` and drops the
link. After the owner chooses this computer, delivery retries across restarts. An unconfirmed
restore cannot renew the backup. A rejected claim pauses the sender. A device leaving voluntarily
uses `DELETE /v0/link/device?reason=unlink`. An older device sends the same request for both an
unlink and a takeover, so a home losing an unrestricted device that way asks for confirmation.

The credential manager checks ownership before claiming a renewal, including one requested by a
device, triggered by a provider refusal or due in the background. A returning home needs a fresh
connection from each unrestricted device or an explicit choice. A choice for an absent device
lasts until it returns or the home restarts. A recorded replacement survives both. Moving scopes
the pause to the sign-ins being handed over and clears it as each leaves.

A backup and a move carry the sign-in's original ID and a count of refresh token rotations. When
the IDs match, the count takes precedence over issue times. Changing a computer's clock cannot
make a spent token win a move against its successor. Independent sign-ins still use the usual
move rules.

## Usage records

A device reports a running request and its final usage only to the home it was linked to when
the request started. Each WebSocket turn counts separately. Reconnecting to the same home
keeps the link. If the device switches homes or first links while a request is running, that
request finishes and stays in local history. The new home sees only requests started on its link.

The device numbers each record, appends it to `state/home-usage.jsonl`, and sends them in `usage`
messages, one batch at a time: the next goes after a `usage.ack`, or after a minute without one. It
sends nothing on a connection until the first `usage.ack`. Before each batch it saves the highest
number sent, with the number acknowledged, in `state/home-usage.json`, and drops acknowledged
records.

The home stores the records on disk (fsync), notes the device's highest number in `state/devices.json`, then
acknowledges. A record numbered at or below that is skipped. A crash between those steps can store a
batch at most once more. When its write queue is full, the home acknowledges only what it stored.
After a start, the home stores nothing until its first pass over its accounts is done; earlier
records are sent again within a minute.

A record holds the usage fields the numbers need, never a prompt, header or key. The home tags each
with the device, and records an account it lends, or has lent since it started, under its own account
ID; any other account stays under the public ID the device sent, so a device cannot write under an
account it was never lent. The home cleans `error` again, and rejects a record whose time or numbers
cannot be right.

At most 20,000 records wait for the home; older ones are dropped from what is sent (they stay in the
device's own usage), and both sides log it. The file is rewritten when it passes about twice that,
and at start.

**Restores.** A device restored from an older copy, whose saved number is below what the home
acknowledges, takes the records it had sent as stored and renumbers the unsent ones after the home's
number. A home restored from an older `devices.json` may acknowledge a lower number than the device
saw; the device ignores it, and the records in between are missing on the home unless it held them.

**Unlinking.** Records already on the home stay there under the device's core id and name. The
device keeps unsent records for a direct relink to that home. It normally drops records it already
sent, even without confirmation, because the home may have them.

**Changing homes.** Each local queue entry names its home. Older entries without that ID need an
intact position file from the older format to identify their home. If any entries belong elsewhere
or cannot be identified, the device saves the original queue as `state/home-usage-saved-*` before
keeping only entries for the current home. These files can include confirmed records. The device
never sends from them automatically, even if it later returns to a previous home.

**Recovery.** While the device cannot read the position file, it saves new entries with their home
ID and defers numbering them. Once it can read the file, it uses the saved position and the home's
confirmation to resume delivery. Older versions can discard entries that still lack numbers.
A lost or damaged position can lead to repeats. If the queue itself cannot be saved, a restart
can lose new records.

## Addresses and transport

A device sends its token over `https` with the usual certificate checks. Plain `http` goes only to:

- loopback;
- a home network: `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `fc00::/7` (except
  `fd7a:115c:a1e0::/48`), link-local;
- an address a network method encrypts: for Tailscale, a tailnet machine while Tailscale runs on the
  device with its own network interface, as Tailscale said at most a second earlier.

`100.64.0.0/10` and `fd7a:115c:a1e0::/48` count only through Tailscale: the first is also used for
carrier-grade NAT, and with Tailscale stopped or in userspace networking, traffic to either leaves
unencrypted. The device checks each address it dials after resolving the name, on every call and
reconnect. A request already waiting keeps asking until it ends, since Tailscale may come back.

On an open plain `http` connection, the device rechecks the address every 30 seconds with its ping.
Once the address is no longer allowed, it closes the connection and goes offline, never sending the
token on it again. So after Tailscale stops, an open connection is used unencrypted for up to 30
seconds plus Tailscale's answer time.

Moves follow the same rules, except a home network address does not count: a move's secret goes over
plain `http` only to loopback or an encrypted tailnet address.

Link calls go to the home directly, never through `HTTP_PROXY` or `HTTPS_PROXY`, and never follow a
redirect. A core id is not secret, so over plain `http` anyone who can impersonate the home or read
the traffic can read the token.

### The addresses a device knows

A device keeps, in `state/home-link.json`:

- the address a person gave, until the link ends or they give another;
- up to 12 addresses the home sends: on connect, when the config or a share changes, and when the
  home finds new ones (it looks every 5 minutes); with a pending listen or TLS change, also the
  addresses it will have after a restart;
- the address in use and the last 4 others that worked.

To connect, it asks every known address for `/.well-known/pluxy` at once, for at most 15 seconds,
and takes the most direct one that answers with its home's core id: home network, then tailnet, then
the rest, and of two alike the one that worked last. It waits at most 0.3 seconds for a better one
after the first answer, and stays on a working connection when a more direct address appears.
`pluxy unlink` and moves find the home the same way.

An `http` address the home gave, and no person, is used only while a network method encrypts it,
except home network addresses when the address the person gave is itself plain `http` on the home
network and has worked. So a device linked over `https` or a tailnet never falls back to plain
`http` on a local network by itself.

`POST /link` with a new address on a linked device checks that the home answers there, takes it as
the person's address and connects. Another pluxy, or nothing, at the address changes nothing.

### Addresses the home gives

The `local` method's addresses come from `listen` and the scheme (`https` with TLS, else `http`):
a specific non-loopback address is the one address; `0.0.0.0`, `::` or no host means every
non-loopback address of this computer (IPv6 link-local left out); loopback means none. Each is
labelled `tailnet`, `home` or `other`. With plain `http`, an address a device would refuse is left
out, and when that leaves none, `why` is `needs_https`.

The home gives its devices every method's addresses, best first: a share through a method, then by
kind, a method's own addresses before the local network's of the same kind. While core is shared with
`pluxy network share tailscale`, the share's address comes first: `https://<computer>.<tailnet>.ts.net`
(with `:8443` on that port) when the tailnet has HTTPS certificates, else `http://` with the MagicDNS
name and `:80` or `:8080` written out. A share makes the home reachable even while core listens only
on `127.0.0.1`. When core listens where the tailnet reaches it, the MagicDNS name with core's port
comes next, then the tailnet IP addresses. In userspace networking, `tailscaled` passes tailnet
connections to `127.0.0.1` at the same port, so a core on `127.0.0.1` is reached there too; when
that leaves only addresses that need `https`, `GET /devices` carries the `userspace_networking` note.
The home waits at most 2 seconds for Tailscale and reuses its answer for 5 seconds.

A device that comes through the share reaches core from `tailscale serve` on the home, so the home
lists it, and its link request, at `127.0.0.1`. Where Tailscale runs as root (on Windows, the
`Tailscale` service as LocalSystem), wrong keys are still counted per device by `X-Forwarded-For`.
Where the home cannot tell (the Mac App Store app, an unidentified Tailscale on macOS, a Windows
service not running as LocalSystem), the Tailscale method carries the `devices_at_loopback` note.
Unsharing ends the link connections of devices that came through the share at once.
