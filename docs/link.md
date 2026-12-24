# Home and devices

One pluxy, usually on a server that runs all day, can be your **home**; the pluxy on each of your
other computers can be linked to it as a **device**. This page describes the link between them: how
a device asks to link, how the home approves it, what each keeps, and the connection that stays
open between them. The link carries the home's accounts to its devices ([Accounts a home lends](#accounts-a-home-lends)),
so a device sends its requests straight to the providers with the home's sign-ins, and the home's
client keys and quota keys ([Keys a home shares](#keys-a-home-shares)), so a tool set up with one of
them works on every device, and the settings the home owns: routing, fallback chains, model names
and the extensions it has installed ([Settings a home manages](#settings-a-home-manages)). The
device sends its home a usage record of each request it serves, so the home's usage shows what
every device used ([Usage a device sends its home](#usage-a-device-sends-its-home)). The device
keeps the rest of its own settings, such as its address, logs and updates.

## Standalone, home and device

| | Standalone | Home | Device |
| --- | --- | --- | --- |
| Becomes one by | nothing: every pluxy starts this way | `pluxy device add` (it makes a join code and takes link requests for a while), once a device joins or a request is approved | `pluxy link <join code>`; or `pluxy link <home>` (or `pluxy link` to pick a home it finds), once the home approves it |
| Files it adds | none, or `state/link-ended.json` once a link or link request has ended | `state/devices.json`, and `.moves-taken` in its credentials folder once it has removed an account a device moved to it ([below](#moving-a-sign-in-to-the-home)) | `state/home-link.json`, `state/home-usage.json`, `.kept-ids` in its credentials folder when a moved account kept another ID than the home's ([below](#moving-a-sign-in-to-the-home)), and `state/home-keys.json` and `state/home-settings.json` once the home has sent its keys and settings, and `state/home-usage.jsonl` while usage records wait for the home |
| Runs | nothing for linking | one WebSocket per device online | one WebSocket to its home |

A standalone pluxy runs no link code, writes no link file (beyond `state/link-ended.json`, which says why its last link or link request ended) and answers 404 to everything under
`/v0/link/`. A pluxy is at most one of home or device: a device cannot take link requests
(`pluxy device add` and `pluxy device approve` are refused with 409 `conflict` until
`pluxy unlink`), and a home with devices, with a join code, with link requests open or with requests still waiting
cannot link to a home (`pluxy link` is refused until `pluxy device remove` has taken its devices
off and `pluxy device close` has closed linking).

Each pluxy has a **core id**, 32 hex digits, made from the key in `state/account-key` beside its
config, so it stays the same across restarts and changes only when that key is replaced. `GET
/status` shows it as `core_id`, and the home knows each device by its core id.

## Linking a device

On the home:

```bash
pluxy device add
```

It prints `pluxy link pxj_...`, with a [join code](#join-codes) for one computer. Run that on the
device within 10 minutes (`--for 30m` for longer) and it is linked, with nothing to approve.

Without the code, a device asks and a person approves. The same command takes link requests for that
time too (at most 1 hour; `pluxy devices
close` stops it early), also when pluxy restarts in that time, and prints the home's best address
first and its other addresses after it ([below](#addresses-the-home-gives)). On the device, give
the home's address:

```bash
pluxy link http://192.168.1.20:7589
```

The address is `http://host:port`, `https://host[:port]`, or a bare `host[:port]`, which means
`http` on port 7589. The device asks the home, and both show the same **match phrase**, three words
such as `amber-otter-maple`, which the home picks for each request. On the home, check that the
phrase is the one the device shows, then approve it:

```bash
pluxy device list         # the waiting requests, with their match phrases
pluxy device approve amber-otter-maple
```

`pluxy link` waits until the request is answered, then prints `linked to your home, <name>`; with
`--no-wait` it prints the phrase and exits 7, and `pluxy link status` shows the result later. A
request not answered in 10 minutes, or before the home restarts, ends. `pluxy device decline <match>` turns one down, and
`pluxy link` then exits 6. Ctrl-C while `pluxy link` waits withdraws the request.

Before that, and for all of a join with a code, this pluxy looks for the home and waits for its first
answer, which can take a minute or more when the home is slow. The home may have taken the request or used the code
already, so nothing here can take it back: `pluxy unlink` and a second `pluxy link` are refused (exit 6) and
say so, and so is `pluxy device add`. `pluxy link status`, and Settings, Devices opened again, show that it is linking and since when, never
the join code, and then the result: linked, waiting for approval, or why it failed. When the command or the page
that started it closes first (Ctrl-C, a reload), core stops and they say that; link again, with the same join
code if you used one. Closing only Settings stops nothing.

A new pluxy listens only on this computer, so no other computer can reach it: `pluxy device add`
then prints a warning (still exit 0) and the fix, `pluxy settings set listen=0.0.0.0:7589`, or
`pluxy network share tailscale`, which shares it on your tailnet and leaves it listening only on
this computer ([cli.md](cli.md#pluxy-network-share-method)), and makes no join code.

The panel and the app do the same in Settings, Devices: on the home, Add a computer makes a join code
and shows, once, the command to run on the device, with the way without a code folded under it, and
where no other computer can reach this pluxy a warning with a way to Settings, Network, and to sharing it on your tailnet instead (Settings, Remote access; `pluxy network share tailscale`). It lists the join codes still good, to revoke, and each waiting request with its match phrase, to approve or decline;
on the device, Link to a home takes a join code or an address first. Under it are the homes core finds
([below](#finding-your-home)), each with the machine it runs on, the method that found it and whether
it takes link requests; picking one fills in its address. When core cannot look for homes, the page
says so in one line with the reason under Details, and a join code or an address works all the same,
also while core still looks. Look again looks once more. The page shows the phrase until the home
answers. A linked device's page says how many of the home's accounts
it uses and links to the home's own panel. While a device cannot reach its home, the same page says why
and takes the home's new address. The app's first launch offers the same: On this computer, as a device of my
home starts pluxy on this computer and opens Settings, Devices with Link to a home open.
The home shows its devices as a map, a timeline, cards or a list, and remembers the
choice in that browser or app: each device online, offline (with when it was last seen) or not
connected yet, the waiting requests, the providers a device lacks and the accounts the home lends.
Choosing a device opens the same details the list shows: Remove, and for a provider it lacks the
command to run on that device. Each device
also shows what it last reported of itself, folded under one line ("Reported 2m ago: 3 accounts and
2 packages"): its accounts, with the ones the home lends marked as such, their state, and its
packages. It is read-only, and a home shows it only for a device that reports it.

The list and each device's details show how many requests the home has recorded for that device
in the last hour and today. Today starts at midnight on the home computer. For past UTC days,
pluxy counts whole hours. If midnight falls at 13:30 UTC, for example, the count for today can
include requests from 13:00 UTC once that UTC day ends. Choose View usage to open Usage filtered
to that device. Usage has its own time range.

### Join codes

A join code links a computer without a second trip to the home, for one laptop or for 30 machines
from a script:

```bash
pluxy device add --computers 30 --for 12h     # on the home: one code for 30 computers
pluxy link pxj_...                            # on each computer
pluxy link - < join-code.txt                  # the same, from a file
```

A code links one computer in 10 minutes, unless `--computers` (at most 1000, then for an hour) and
`--for` (at most 30 days) say otherwise. Whoever has it can link a computer that
then uses the home's accounts, so treat it like a password. It is 128 random bits, with the home's
core id and up to 8 of its addresses. The home keeps only its SHA-256, in `state/devices.json`, shows
the code once, and never writes it to a log.

The device looks for the home at the code's addresses, those with `https` first, and sends the code only to a pluxy
that answers with the core id in it, over the same transport as a link
([below](#addresses-and-transport)). It then has its link token, and the addresses of the code as those it
[knows](#the-addresses-a-device-knows). When the reply is lost, the same computer joins again with the
same code, and is counted once. On a device of that home already, the code is not used; it only gives the
device the home's addresses, as `pluxy link <address>` does.

A code with a malformed address in it, as a damaged paste often has, is refused whole before any of its
addresses is looked up. When the home answers at none of them, the error says why and what to do, but
never shows an address from the code.

Joining makes no link request, so the limits on requests below do not hold a rollout back. A wrong code counts
toward the lockout of [a wrong link token](#link-routes); one that ended (used up, run out, or
revoked) is refused with the reason and does not count, so machines that come late do not lock out
others behind the same address. Two computers with one core id, such as clones of one disk with a
pluxy folder on it, cannot both join: the second is refused while the first is online. Leave
`state/account-key` out of an image. A container that will not come back runs `pluxy unlink` when it stops;
otherwise the home lists it offline until `pluxy device remove`.

`pluxy device list` shows the codes still good, by ID, with how many computers joined, and for each device
the code it joined with; the home's log has the same. `pluxy device code revoke <id>` ends a code
and leaves the computers it linked, which `pluxy device remove` takes off one by one. `pluxy device
close` ends every code. A code lasts through a restart of the home. A pluxy older than join codes takes the
code for an address and says it is not one it can reach; link it with the home's address instead.

#### A part of a join code

A join code copied without its start or end can look like a host name. Where an address is typed
(`pluxy link`, `pluxy device add --address`, and the same fields in Settings, Devices), pluxy refuses
text built like a join code, before it looks up any name and without repeating it:

- text with `pxj_` in it, in capitals or small letters, wherever it is in a URL;
- the first 23 characters or more after a damaged `pxj_`, such as `xj_` or `pxj-`;
- the first 46 characters or more, which have the start of the home's first address, whatever that address is, with
  or without a scheme, port or domain;
- the end of a code that has one of the home's IP addresses, an `https` address or the filling of a short code in it;
- 23 to 45 characters that start as every join code does after `pxj_` (a capital `A`, then a letter from `Q` to
  `Z` or `a` to `f`), typed with no scheme, port or dot.

A long computer name can be built the same way, such as `Adams-MacBook-Pro-14-inch` or
`Abigails-MacBook-Pro-16-inch-2024-Media-Server`. Type it in small letters: name servers and certificates do not
tell capitals from small letters, and every sign of a code above but `pxj_` itself has a capital in it, so pluxy takes a
name in small letters for a name, with or without `http://`. Do not do that with text from a join code.

Any other piece cannot be told from a name: one from the middle of a code, an end of a code whose addresses are all names
without `https`, or 23 to 45 characters from its start with a scheme, port or dot. pluxy looks it up
like a name, so your name server sees it, and any computer it leads to. Until a home there takes the link request, though, pluxy
shows no host name it was given in `pluxy link status`, in Settings, Devices or in an error: only that
linking is under way or why it failed. It shows an IP address as given. Once a home takes the request, its address is
kept and shown as typed. Revoke a join code that went somewhere it should not have:
`pluxy device code revoke <id>`.

### Finding your home

A device can find its home without being given an address. `pluxy link` with no address, `pluxy
setup`'s third answer (On this computer, as a device of my home) and
[`GET /link/homes`](management-api.md#devices-and-home-link) look at the other machines online
that the [network methods](management-api.md#network) see (Tailscale's peers today; the local
network method sees none), at most 100, and read each one's `GET /.well-known/pluxy`. Each pluxy
that answers as a home (a core id of 32 hex digits and `link` `open` or `closed`) is listed once
per core id and machine, with its name, the machine it runs on, the method that found it and
whether it takes link requests now; a pluxy that is not a home, and anything else that answers, is
left out, as is this pluxy itself. When two machines answer with the same core id, both are listed
and marked: one of them copies the other, so check which is your home before linking.

At each machine it tries, at the machine's name while the method says names resolve (on a tailnet,
its MagicDNS name, while MagicDNS is on): `https` on ports 443 and 8443 and plain `http` on ports 80
and 8080 (where `pluxy network share tailscale` shares a home); then plain `http` on port 7589 at its
first address (IPv4 first). It sends each one straight
to the address the method gave for that machine, never through a proxy, follows no redirect, reads
at most 4 KiB, waits at most 2 seconds for each answer, asks at most 16 at a time, and stops after
15 seconds in all, answers still on their way included (it then says how many machines it looked
at). A machine that answers none of its requests in time, as for a few seconds after Tailscale
comes up here or there, is not taken for one without a home: it says how many machines did not
answer, to look again in a moment. Plain `http` goes only to an address a link may use over plain `http`
([below](#addresses-and-transport)), so each address it finds is one the link takes: while
Tailscale here runs in userspace networking, or does not encrypt yet, it tries only `https` at tailnet machines,
and when it then finds no home it says so (`https_only` in `note`, with the reason and the fix: Tailscale with its own
network interface, or an address of the home this computer reaches without Tailscale, such as an `https://` one). In
userspace networking this computer's own connections to tailnet addresses never reach the tailnet, `https` ones included,
so a home on the tailnet is found only from a computer whose Tailscale has its own network interface. Of a home's addresses it keeps the `https` name first, then
the address on port 7589, then the `http` name. A home on another port, or one only reachable
some other way, is not found: give its address. When there was nothing to look at, it says why:
no method that sees other machines works here (such as Tailscale not installed or not running,
with that method's fix), or no other machine is online.

The match phrase is how you tell your device's request from anyone else's: anyone who can reach
the home while it takes requests can ask, and the home links nothing without a person's approval or a join code.
The home keeps at most 16 requests waiting, at most 4 from one address. Requests that come through a
proxy on the home, such as its Tailscale share, all come from `127.0.0.1` (unless the proxy is listed in
`trusted_proxies`, which then names the client), so at most 4 of them wait at once: one device that
reaches the share can hold all 4 while linking is open, and the home cannot show which device it is.
Decline its requests, or close linking ([`pluxy device close`](cli.md#pluxy-device-close)) and open
it again when your device is ready. A request that carries the
core id of a device already linked says so (`replaces` in `GET /devices`, and `pluxy device list`):
approving it gives that core id's link to the new request and unlinks the old device.

A pluxy linked to a home cannot approve requests, and one with requests still waiting cannot link
to a home.

## What each side keeps

When the home approves a request it makes a **link token** for the device: `pxd_` and 256 random
bits. The home keeps only the token's SHA-256 in `state/devices.json`, with the device's core id,
name, operating system, version, match phrase (or the ID of the join code it joined with), when it linked, when it was last seen and the
address it last connected from. The device keeps the token in `state/home-link.json`, with the
home's core id, name and [addresses](#the-addresses-a-device-knows). Both files are readable by their owner only (mode 0600).

A link token opens the link routes below and nothing else: it is not a management key, and the
management API refuses it.

## Sign-ins kept fresh

A pluxy renews a sign-in when something uses it (a request, an account check, a quota reading), not
by the clock, unless it is a home with a device. While at least one device is linked (or its devices
file cannot be read, so its devices may still be linked), the home renews in the background every
sign-in it can lend a device (one whose extension has the `lease` operation,
[protocol.md](protocol.md#lease)): at the credential's `refresh_at`, and at the latest 15 minutes
before it expires (half way through a shorter-lived token, counted from when the home got it), with
no request needed. The log says `renewing the sign-in it shares with devices in the background`.
Removing the last device stops it.

## The connection

A linked device keeps one WebSocket open to its home, `GET /v0/link/connect` with its token. Before
it sends the token, here and with a move or `pluxy unlink`, it reads the address's
`/.well-known/pluxy`, without the token, and goes on only when the core id is its home's, on a
connection to the same machine. So a device whose home's address now belongs to another computer
never gives that computer its token; `last_error` says what answered. Each side sends JSON messages:

| Message | From | What it says |
| --- | --- | --- |
| `{"type": "hello", "core_id", "name", "version", "os"}` | device first, then home | who is at each end. The home keeps the name the device linked with |
| `{"type": "ping"}`, `{"type": "pong"}` | device, home | a ping every 30 seconds; either side counts the connection as down after 90 seconds with no message |
| `{"type": "unlinked", "reason"}` | home | the device was removed, or its core id is not the one it linked with: it deletes `state/home-link.json` and is standalone again |
| `{"type": "leases", "accounts", "keep"}` | home | every account the home lends the device, whole: sent once the home knows them after the device connects, and again each time one changes. The device keeps exactly these, and those `keep` names, as below |
| `{"type": "keys", "client", "quota"}` | home | the home's client keys and quota keys, whole: sent when the device connects and again each time one is added, removed or renamed. Each is `{"id", "sha256", "masked", "label"}`: its ID and label as `pluxy key list` shows them on the home, its masked form, and the SHA-256 of the key in hex, never the key itself. The device keeps exactly these, as below |
| `{"type": "settings", "format", "config", "packages"}` | home | the settings the home owns, whole: sent when the device connects and again each time one changes. `format` is `1`; a device ignores a `format` it does not know and keeps what it had. `config` is a JSON object, at most 1 MiB, in the config file's own keys: the home's `routing` section and, for each extension with model names, its `model_alias` and `excluded_models` under `extensions`. `packages` lists the packages installed on the home (at most 256), each `{"id", "enabled", "version"}`: `version` is the version the home runs, left out for a package the home runs as a trial. The device keeps exactly these, as below, and leaves out a `version` that is not a valid version; a home that sends no `version` (an older one) is followed as before, without versions |
| `{"type": "addresses", "addresses"}` | home | the home's addresses, whole, each `{"url", "kind"}`: sent once the home knows them after the device connects, and again each time one changes ([below](#the-addresses-a-device-knows)). An older device ignores the message |
| `{"type": "providers.missing", "extensions"}` | device | the extensions (package IDs, `publisher/name`) of the accounts the home lends that the device does not run, whole: sent when the device connects with any missing, and again each time the list changes (an empty list once none is). The device sends at most 64, the first 64 in sorted order, and sends the latest list only, in order. The home drops any entry that is not a package ID, keeps at most 64, keeps the last list in `state/devices.json` with when it came (`missing_reported_at`), shows it as `missing_providers` of the device, offline too, and clears it when the device reports none or connects again (the device then reports what it lacks) |
| `{"type": "status", "accounts", "more_accounts", "packages", "more_packages"}` | device | the device's accounts and packages and their state, whole: sent when the device connects and again when one changes, at most every 5 seconds. Each account is `{"id", "name", "label", "extension", "source", "state", "reason", "disabled"}`, as `GET /accounts` on the device gives them (`source` is `home` for an account the home lends, `login` or `config` for its own; `state` is its health), each package `{"id", "version", "state", "error"}`. The device sends at most 200 accounts and 100 packages, in ID order, fewer when the message would pass 60 KiB, and counts the rest in `more_accounts` and `more_packages`; it cuts each text to 128 characters (300 for `reason` and `error`). The home checks the same limits, keeps the last report in memory until it stops or the device is removed, and shows it read-only ([`GET /devices`](management-api.md#devices-and-home-link) `status`, `pluxy device show`). An older home ignores the message |
| `{"type": "lease.ask", "id"}` | device | the provider refused the lease of account `id`, its ID on the home: the home renews that sign-in if it can (at most once every 30 seconds for an account) and sends its accounts again |
| `{"type": "usage", "seq", "records"}` | device | usage records the home has not acknowledged, oldest first: at most 200, in at most 48 KiB. They are numbered `seq`, `seq`+1, and so on, in the order the device made them ([below](#usage-a-device-sends-its-home)) |
| `{"type": "leases.again"}` | device | the device has handed an account over to the home: the home sends its accounts again, whole, as it does when the device connects |
| `{"type": "usage.ack", "seq"}` | home | the home has stored every record of this device up to number `seq`. Sent after each `usage` message, and always right after `hello`: the device sends no `usage` until that first one comes ([below](#usage-a-device-sends-its-home)) |

The device reconnects after a connection ends, waiting 1 second, then twice as long each time up
to 60 seconds, less a random part of up to half, so devices that lost their home together do not
all come back at the same moment. Each try looks at every address it knows. A request that meets a lent account whose token ran out makes the device check its
link at once, at most once every 5 seconds however many requests come. While it waits to reconnect,
it tries now, and later waits grow as before. While it is online it sends a ping, and closes the
connection and reconnects when no message comes within 3 seconds; a connection made in the last 10
seconds is left alone, as its first messages may still be on their way. The request itself never
waits for this ([below](#accounts-a-home-lends)). When the home answers 401 or 404 to its token, the device reads the address's
`/.well-known/pluxy` again: when it is still the same home, the home has forgotten the device, which
then unlinks as if it had been told; when it is not, the device keeps its link and keeps trying. Any other answer, a closed connection or none, only makes it try again.

A home that cannot read `state/devices.json` at start (a damaged file, a disk error) says so in its
log, answers 503 `unavailable` to every link call and refuses `pluxy device list`, `device add`,
`approve` and `remove` with the same error, so it never writes over the file; it cannot link to a
home either. Its devices keep their links and keep trying until the file is fixed and the home
restarted. Removing the file instead unlinks every device: the restarted home no longer knows them,
so each one, at its next connection, finds the same home answering 404 (401 while it has other
devices or takes link requests) and unlinks.

`pluxy link status` (or `GET /v0/management/link`) shows the link: `online`, `connecting` or
`offline`, since when, and the last error. `pluxy device list` on the home shows each device online or
offline, with its version and when it was last seen.

## Unlinking

- On the home, `pluxy device remove <name or ID>` deletes the device's record and token. A device
  online is sent `unlinked` at once and is standalone within a second; one offline finds out when it
  next connects. The home remembers, per device, the accounts it sent whose credential outlives the
  link (an API key or Claude setup-token, a credential with no expiry, or a token valid for more than
  a day after it was sent), in `state/devices.json`, and `pluxy device remove` lists those still good
  so you can replace them at their provider and in pluxy: a device that was offline keeps them on its
  disk, and short-lived tokens stop working by themselves. It lists what the device received and
  that may still work: an account once, as the credential the device got last, with only a
  fingerprint of it kept to tell credentials apart, never the key. A key or setup-token you replaced
  in pluxy while the device was offline, so the device never got the new one, is not listed, since
  replacing it at the provider ended the old one. An account removed from the home (or turned off
  there) stays listed, saying so: its key may still work at the provider until you revoke it there.
- On the device, `pluxy unlink` tells the home to forget it and deletes `state/home-link.json`,
  `state/home-keys.json`, `state/home-settings.json`, `state/home-usage.json` and
  `state/home-usage.jsonl`, so usage records it had not sent yet stay only in its own usage. When
  the home cannot be reached, the device unlinks anyway and says so; the home lists it until it is
  removed there. `pluxy unlink` also withdraws a request still waiting.

## Accounts a home lends

While a device is linked, the home lends it every sign-in it holds that is turned on and whose
extension can lend it (the `lease` operation, [protocol.md](protocol.md#lease)): the account's ID,
labels, its settings and routing fields as the home has them (`settings`, `proxy_url`, `headers`,
`priority`, `models` and the rest), and a credential that makes calls and nothing else (an API key,
or an access token without its refresh token). The device uses them as they are, so an address or
proxy that only the home can reach does not work there. Accounts written in the home's config file
are not lent. The home asks the extension for that credential, sends the whole set in
a `leases` message when a device connects, and sends it again whenever an account is added,
changed, renewed, turned off or removed. It asks for a new credential 15 minutes before the last
one expires, so a token the extension makes just for devices (a Google service account's) is
replaced before a device stops using it. An account the home cannot lend stays on the home, and
`pluxy device list` lists it with the reason, such as an Antigravity sign-in that names no Google Cloud
project, or a sign-in that needs signing in again on the home. When the home cannot make a lease for
a while (its extension could not start, the provider cannot be reached), it tells its devices to
keep what they have of that account; an account whose provider is turned off or removed on the home
is taken off its devices.

The device checks each account it is sent (its ID, extension, labels, identity and that its
credential holds no refresh token) and keeps those that pass with its own accounts, marked with the
home's core id and listed with `source` `home` ("from home" in `pluxy account list`). It keeps the
public ID the home gives the account (`acc_` and 8 hex digits, `public_id` in `GET /accounts`), so
one account has one public ID on the home and every device, in `pluxy account list`, routing's
replies and usage records; an account the device signed in to itself keeps its own. An account
the home stops sending is removed. The device never renews one, never sends its token in the last 2
minutes before it expires, and refuses to sign in to, edit or remove it (409 `conflict`); it may turn
one off and on. A new sign-in on the device for an account the home lends it, and that works there, adds
nothing and says so (`same_account`). A lent account whose ID is already one of the device's own is not used, unless the device moved that
account to the home itself, which then keeps its ID here ([below](#moving-a-sign-in-to-the-home)). It serves a
lent account only with the same extension installed. A device gets the providers it is lent: when a
lent account's extension is not installed, the device installs that package, as `pluxy ext install`
would, at the version its home runs when the home has it ([Settings a home manages](#settings-a-home-manages)). The home's lease decides which provider IDs a device installs: the extension named by each
lent account, and nothing else. Only packages that come with pluxy, or that come from a verified
registry the device trusts, are installed. An unverified package is never installed by the device,
so pluxy never installs one without a person's consent (`pluxy ext install <id>` asks for it). A
provider the person turned off on the device stays off, and an extension that fails to start is not
reinstalled. The device tries one install at a time and reads its leases again before each one. When
the home stops lending every account of an extension the device is installing, and does not have that
extension turned on itself, the device stops the install and logs `link: the home no longer lends
accounts of the <id> extension nor has it turned on, so this device stops installing it`; a stopped
install leaves nothing behind and is not a failure, so the device installs the extension as soon as
it is lent one again. It logs `link: the home lends accounts of the
<id> extension, which this device does not have; installing it from the packages pluxy vouches for`
when it starts, and `link: installed the <id> extension for the accounts the home lends` when it
succeeds. After a failure (no registry has it, the registry cannot be reached, the install failed)
it tries again 10 minutes later. While the extension does not run, the account is `no_provider`
(`pluxy account list`, the health [management-api.md](management-api.md#accounts) shows). Its
reason says whether an install is running now, when the next try is, or which of these fixes
applies: `pluxy ext install <id>` (which asks for consent to an unverified package), `pluxy ext
enable <id>` or `pluxy ext list`. A request for a model that only such an account would serve gets
a 404 `model_not_found` that names the account, its reason and that fix. The device tells its home
which extensions it lacks (`providers.missing`), and `pluxy device list` shows them for each
device: an offline one's are what it last reported. When the link ends the device removes every
lent account, and at start it removes those of any home it is no longer linked to.

A lent account the device cannot use waits for its home instead of counting as failing. When the
provider refuses its token, the device asks the home for a new one (`lease.ask`) and waits up to 5
seconds; when one comes, the request goes on with it. Otherwise, and when a token runs out while the
home is away, the account is `waiting_for_home` (`pluxy account list`, the health
[management-api.md](management-api.md#accounts) shows): requests go to other accounts, it never
counts toward being taken out, and it is served again as soon as the home sends a new token (after a
refusal, also 5 minutes later). A request that no other account can take gets a 503 with a
`Retry-After` of 10 seconds, in the error shape of the API it came in on, with the code
`waiting_for_home` and a message that says the account waits for its home; never a 404
`model_not_found` ("this model does not exist") or the provider's 401 ("sign in again"), which
tools take to mean a problem with the model or the person's sign-in. When the accounts that serve
the model are held for other reasons as well, one account waiting for its home is enough for the 503,
since a new token from the home can bring it back; if none waits for the home, the reply for the
other state stays. What routing knows of it (a session kept on it, a used-up limit) stays
while it waits. When the connection to the home comes back, the device asks again about each account
still refused. A request already running on a lent account when the link ends goes
on to its end.

## Moving a sign-in to the home

A sign-in or an API key added on a device (`pluxy account add`, `pluxy account import`, `pluxy setup
use-sign-in`, the panel) goes to the home by itself, so the person signs in once, on whichever
computer is at hand. The account works on the device from the start. With the home away it stays the
device's own, renewed there, and moves when the device next connects, also after restarts. Only one
pluxy holds it at a time: it moves as below.

`--only-here` (`only_here` in the API) keeps a new account, or one signed in or imported again before
it went, on the device: it is never sent to the
home, so no other computer can use it. `pluxy account set <account> only_here=false` sends it to the
home later, and `only_here=true` keeps an account that has not gone yet; one the home has is the
home's (409 `conflict`). An account that has not gone yet says why (`not_moved`, shown by `pluxy
account list` and `pluxy account show`), such as an address no move may go to, a home that does not
run the extension, or an extension that cannot lend the account back; it stays usable and renewed on
the device. The device tries again when it connects, when the account or the home's settings change,
when someone sends `only_here=false` again,
and every 10 minutes (every minute when the home was not reached). A turned-off account waits until
it is turned on.

These stay the device's own until someone sends them: an account that was there before the device was
linked (`pluxy link` asks which to give to the home, or takes `--move-accounts`, and says which the home then has and why another stays; an account signed in again, or replaced by another of the same ID, after it was chosen is not sent, and none is on a device whose core is too old to check that: update it first), one brought by the CLIProxyAPI setup import, and, once the link ends, one that had not gone
yet. Send one with `only_here=false`, or with `pluxy account move-to-home <account>` (or Move to home
on the account's page in the panel), which moves it now and says how that went. `pluxy link status`
lists them. When the home lends the same account too, `not_moved` says so: sending the device's leaves
one of the two. The move:

1. checks that the home is online and that its address is one a move may go to (below), then marks
   the account as moving: a moving sign-in is not refreshed by the device, so only one copy of its
   refresh token is ever used;
2. sends the account to the home, a sign-in with its refresh token and an API key with its key: `POST /v0/link/moves` with the device's
   link token and `{"move", "account"}`, where `move` is a random ID made for this move and `account`
   is the account as the home lends one, plus its credential with the refresh token, `issued_ago`,
   the seconds since the provider issued that credential, and `from_file: true` when the sign-in was
   copied from another program's file and not renewed since, so nobody knows when it was issued;
3. the home keeps it as its own account, with the same ID, and answers `{"account"}`, the ID it
   has there. When it already has that account (the same upstream account, or the same key for the
   same `base_url` and `proxy_url`), it adds none: it answers the ID it has it under and keeps one
   sign-in of the two. It keeps its own while that one works, unless the device's is newer: issued
   later, or known to come from the provider while the home's was copied from a file (of two copies,
   the one that lasts longer), or able to renew when the home's is not. A newer one takes the place
   of the home's only after the home renewed it once with the provider, so a device cannot replace a
   sign-in that works with one that does not. When the provider refuses it, the home keeps its own;
   when the provider gives no clear answer, the home answers 503 `unavailable` and the move stays
   pending. When the home's own needs a new sign-in or is on hold, it takes the device's. The other
   sign-in is thrown away, so still only one is renewed. Two accounts count as the same one only when
   the provider named the same details for both: with a personal and a team account of one email
   address, the home keeps both. The account's record on the home says which device moved it under which `move` ID,
   written with the account itself, which also names the earlier moves it took (`earlier_moves`, the
   newest 256), and when the account is removed there the home first adds that
   to `.moves-taken` in its credentials folder (readable by its owner only, mode 0600, the newest
   1024 kept). A move the home already took from this device under the same `move` ID gets the same
   answer and no second account, also after the home restarts and also when the account has been
   removed on the home since: the home then adds nothing, so an account removed there does not come
   back, and the device finishes the move as below. While `.moves-taken` cannot be read, the home
   takes no move (it answers 500, so the device's move stays pending) and refuses to remove an
   account a device moved to it; fix the file or remove it. Only removing the account on the home records
   a move: undoing a failed take-over, and a device giving up its own copy once its home took it, neither
   write the file nor need it;
4. the device then turns its own copy into a lent one: it asks its own copy of the extension for a
   lease of the sign-in and keeps that in place of the refresh token, so the account goes on working
   here, also when the home goes away at once. It tells the home (`leases.again`) to send its
   accounts again, and the home's lease, under the ID the home answered, replaces that first one. From then on only the home
   refreshes it. When the home already lent the account here under that ID, that lent account stays and
   the device's copy ends; it is on when either of the two was, so turning one off as the duplicate
   before the move does not turn off both. The move does this once, so a choice made here later holds.
   When the home answered an ID that is another account's on this device (its own, or one
   in its config), neither account is touched: the moved one keeps the ID it had here and gets the
   home's leases under it (`home_id` in its record), also after a restart, and it takes the home's ID
   once that is free here and the home sends its accounts again. While the home does not lend it, as
   when it needs a new sign-in there, the device remembers that ID in `.kept-ids` in its credentials
   folder (mode 0600) until the link ends, so it comes back under the same one. When the extension cannot make a lease,
   the device deletes its copy instead and the account comes back with the home's; under another ID on
   the home, the account waits for the home's lease here (`waiting_for_home`), without its sign-in. A
   copy the home has not lent 30 seconds after the move is dropped the next time the home sends its accounts.

A move the home's pluxy answers without keeping the account leaves the device's copy as it was,
refreshing again, and `move-to-home` says the home did not take it: 409 `conflict` when the home
has another account under that ID, has the account itself turned off, or does not run the account's
extension (install or turn it on there, then move again), or when it already has the account and the
device's pluxy is too old to use it under another ID (it sends no `issued_ago`: update pluxy on the
device); 400 `invalid_request` for a record it
cannot read; 502 `home_refused` for any other refusal: the home no longer knows this device (401),
refuses the call (403), has no such route, as a home whose pluxy is older than moving sign-ins
answers (404: update pluxy on the home), finds the request too large (413), or answers another 4xx
with pluxy's error shape. The same holds when nothing was sent (the link ended just before). With the
home offline the move is not started: `move-to-home` fails with 502 `home_unreachable` and nothing
changes. The same holds when the home goes out of reach after the move started but before anything
was sent: the home's name stops resolving, or no connection to it can be made. The move ends, the
account is this pluxy's own again and refreshes, and `move-to-home` fails with 502
`home_unreachable`, saying nothing was sent. Any other failure after the move was sent (no answer, the connection drops, a 5xx, an answer
that cannot be read, or a reply that names no account) means the home may have taken
the account, a sign-in's refresh token included, so the move is pending: `move-to-home` fails with 502
`move_pending`, the account stays moving (a sign-in is not refreshed, as two holders refreshing one single-use token
would break it) and the device finishes the move the next time it connects to that home, within 5
minutes while it stays connected, or at once when someone sends `only_here=false` for it (or runs `pluxy link` with `--move-accounts` again), with the same `move` ID, so the home takes nothing twice. A move sent again ends only when the home's pluxy
itself refuses it, with 409 `conflict` or 400 `invalid_request`, which it answers only after looking
for that `move` among those it took; on any other answer (401, 403, 404, 413 included), when the link
has ended, when the home's name no longer resolves or no connection to it can be made, or when the
home's address is no longer one a move may go to (below), the move stays pending, as the first send may have been kept though its reply was lost. When the home took the account but the device could
not save that on its own copy, the copy stays moving the same way and goes on that next connect too. The
account list shows a pending move as `moving` (`pluxy account list` and the panel mark it, until the home confirms).

`pluxy unlink` does not cancel a pending move: the account stays moving, unrefreshed, and the move
finishes on the first connect if this pluxy links to that home again. These end it instead, and the
account is this pluxy's own again, refreshed here:

- linking to another home: a move pending to the old one is cancelled when the new home approves the
  link;
- making this pluxy the home from a backup ([below](#when-the-home-is-gone-for-good)): a move that
  the backup shows the home took ends with the backup's copy, and every other pending move is
  cancelled;
- a new sign-in to the account (`pluxy account login`, or putting a sign-in on it when a new one turns
  out to be for it): the move is cancelled, and the sign-in's reply says so (`move_cancelled`). An
  account that goes to the home by itself then goes again, with the new sign-in. `pluxy setup use-sign-in`
  never cancels a move someone asked for: it refuses and says how to finish or cancel it.

While a move is pending, the account's API key cannot be replaced (`pluxy account set <id> api_key=-`, or
`api_key` in a `PATCH`): the home may hold the current key already, and finishing the move would drop
the new key or send it. The call answers 409 `conflict` and changes nothing, not even the other members
sent with the key. Wait until the home confirms the move, then replace the key on the home. A new sign-in
to the account cancels the move, but is no way to keep a new key off the home: it does not take back
a key the home already has, and any later move of the account sends the new key there too; an account
that goes to the home by itself is sent again at once.
After `pluxy unlink` that home cannot confirm the move: sign in to the account again here to use the new
key, or link to another home, which ends the move so the key can be replaced here.

Edits that leave the key as it is still go through, but those made while the move is pending can be lost.
When the home took the account and its reply was lost, the home holds the account as it was first sent:
finishing the move does not send the edits, and the home's copy, with the old address (`base_url`,
`proxy_url`), headers, name and other settings, replaces the one here. Only whether the account is
turned off here stays as set. When the home never got the account, the move sent again carries the
edits. After the move finishes, check these settings on the home and make the change there if it is missing.

The device sends a move only while the account is still in it, so a move cancelled before it is
sent sends nothing. One cancelled while it is on its way does not count as done: when the home took
it, `move-to-home` fails with 409 `conflict` and says so, this pluxy keeps its own copy (the new
sign-in) and refreshes it, and the home keeps the copy it was sent.

Cancelling a move does not tell the home it was sent to (the old home, or for a new sign-in the
current one): if that home took the account before its reply was lost, it keeps its copy too; remove
the account there, or remove this pluxy's copy and use the home's.

The device checks the account's settings before a move to a home on another computer: a `proxy_url`,
or any setting holding an address (such as `base_url`, with a scheme or without one, as in
`localhost:11434`), that names this computer is refused with 409 `conflict` naming the setting. A
loopback address, `localhost`, `0.0.0.0` or `[::]` means their own computer to the home and its other
devices; one of this computer's own IP addresses, its host name or `<host name>.local` reaches this
computer, so they could use the account only while it is on. Change the setting to an address of a
computer that stays reachable, or clear it, then move again. Every other setting moves as it is, headers,
timeouts and model lists included: they mean the same on any computer. An address of another computer
on the home network moves too; the home must be able to reach it.

A move sends the account's secret, its refresh token or API key, which keeps working for as long as
the provider allows, so it goes only where it cannot be read on the way: over `https` to any address,
and over plain `http` only to this computer (loopback) or to an address a network method encrypts.
For Tailscale that is a machine on the tailnet, this one included, while Tailscale runs here
with its own network interface (WireGuard encrypts it; in userspace networking this computer's
connections to tailnet addresses do not go through Tailscale, so none counts), as Tailscale said at
most a second earlier; an address in 100.64.0.0/10 or fd7a:115c:a1e0::/48 that is not on the
tailnet counts as any other network's. The device checks each address it dials, after resolving a
name such as the MagicDNS name of the home's Tailscale share, so a device linked through the share on
a tailnet without HTTPS certificates moves its sign-ins, and a name that resolves elsewhere by the
time the move is sent gets nothing. Any other plain `http` address is refused before the move starts, with 400
`invalid_request`, and nothing changes: on a tailnet without HTTPS certificates, link to the home at
its Tailscale share or tailnet address, with Tailscale running on the device on its own network
interface, not in userspace networking; elsewhere, link to the home's `https://` address. The home gives its
own public ID to the moved account, so usage shown from before the move keeps the device's public ID.

## When the home is gone for good

No device refreshes a lent account by itself, not even when its home is gone: a provider that
rotates refresh tokens on each use would be broken by a second refresh. When a home is gone for good,
a person makes one device the new home from a backup, with one explicit action:

1. Keep a copy of the home's credentials folder (`credentials_dir`, `credentials` beside its config by
   default). A copy holds each sign-in's refresh token as it was when copied: a sign-in the old home
   refreshed after the copy cannot be used from that copy, and that account asks for a new sign-in
   when the new home refreshes it.
2. On the device that will be the home, run `pluxy home take-over <backup folder>`. It first checks
   every record in the folder: each must be one of the home's own sign-ins, with a valid ID,
   extension, labels and sign-in, no ID may appear twice, and no ID may be one this pluxy uses for
   another account (its own, or one set in its config; the accounts the old home lends it do not
   count, since they go with the link). A refused take-over changes nothing, the link included. Once
   every record passes, it unlinks from the old home if linked (the old home cannot be told; the
   command says so), then takes each record as its own sign-in, under the same ID. A record of an
   account this pluxy is still moving to that home takes that paused account's place, since the home
   may have refreshed it since, when the backup shows the home took it: the record names that move
   as its last or an earlier one, or it holds the same refresh token. This holds also when the home
   kept the account under another ID, which it then has here too. A record that took the move
   but now needs a new sign-in or is on hold, with another refresh token, does not end it: this
   pluxy's own sign-in may still work, so it stays, beside that record or in its place as below. Two
   accounts with the same refresh token never both stay. If the backup records the move and the
   sign-in is active, the home's on or off setting wins. If only the refresh token matches, an
   account the home had turned off stays on when the paused copy was on.
   Every other pending move is cancelled, as the backup has no working copy from
   it, and the command lists them. A record that is only the same upstream
   account shows nothing, as a backup older than the move holds a sign-in the home may have used up
   since: this pluxy then keeps its own copy, beside the backup's when that one has another ID, and in
   its place when it has the same one. A record this pluxy already holds as
   its own, with the same extension and the same credential, or the same upstream account (the
   identity the provider gave) while this pluxy's copy is usable, counts as taken, so running the
   same take-over again after it stopped partway goes on where it stopped, even when it refreshed
   those accounts since. When this pluxy's copy of that upstream account is turned off, waiting for a
   new sign-in or on hold, the take-over is refused (409 `conflict`), as skipping the record would
   drop the backup's sign-in: remove that copy or sign it in again, then take over again. If taking the records fails after the
   unlink, those added are removed again and the error says the link has already ended. Settings,
   client keys and usage are not in the copy: the new home keeps its own.
3. On each other device, run `pluxy unlink`, then `pluxy link <new home>`, and approve it on the new
   home (`pluxy device approve`). Its lent accounts then come from the new home.

The panel's Devices page does the same as step 2 with a confirmation that says what happens; it refuses a
folder whose account records total more than 1 MiB before reading them, and one whose request
would be larger than that once read.

## Keys a home shares

A device takes the home's client keys and quota keys besides its own: a tool set up with a key of
the home works with every device too. The device's own keys keep working, so tools already set up
on it go on as before. Core checks a client key by its SHA-256, so the home sends only that hash
with each key's ID, label and masked form; the key itself never leaves the home, and a device cannot
show it. The home leaves out the example config's public keys.

The device keeps what it gets in `state/home-keys.json`, readable by its owner only (mode 0600),
with the home's core id, so a device that restarts while its home is away still takes them. It
uses them until the link ends: when it is unlinked, here or by the home, it deletes the file and
the home's keys stop working at once (401); at start it deletes one that names a home it is no
longer linked to.

On the device, `pluxy key list` and `pluxy key quota list` (`GET /client-keys` and `GET
/quota-keys`) list the home's keys after its own, each with `source` `home` ("from home"); a key
the device has as its own as well is listed once, as its own. The device refuses to rename, show or
remove a key of the home (409 `conflict`, with a message that names the home): change it on the
home, and the device follows. The device also refuses to remove its own copy of a key the home has
(409 `conflict`, naming the home): the home's copy keeps the key working while linked, so removing
this one changes nothing until the device is unlinked. A config write (`PUT /config`, or a restore
of a config history revision) that would remove such a copy, or change the label of a key only the
home has, is refused the same way. The panel and the app list them as From your home, with no controls,
in Settings, Keys & access and in Tools. A request made with a key of the home is recorded under
that key's ID and label, as on the home.

## Settings a home manages

A linked device routes the way its home does: the home owns its routing, its fallback chains, its
model names and the set of extensions it has installed, and sends them to each device (the
`settings` message). The device applies them on top of its own config file, as if they were written
there, and keeps everything else its own. Anything not in this table that holds for one machine
only stays with the device as well.

| Config key | Who owns it on a device | |
| --- | --- | --- |
| `client_keys`, `client_key_labels`, `quota_keys` | both | the home's keys work beside the device's own ([Keys a home shares](#keys-a-home-shares)) |
| `agent_keys` | device | the keys agents reach this pluxy's own tools with; a home does not share them |
| `routing`, with `routing.chains` | home | strategy, session affinity, tries, waits, cooldowns, time limits, quota replies and fallback chains: the home's whole section replaces the device's |
| `extensions.<id>.model_alias`, `extensions.<id>.excluded_models` | home | the home's model names, for every extension: the device's own are set aside while it is linked |
| installed extensions, their versions, and whether each is turned on | home | the device installs and follows the home's, as below; the ones only the device has stay its own |
| an account's `spend_paid_usage` and the rest of its routing fields | the account's owner | the accounts the home lends carry the home's ([Accounts a home lends](#accounts-a-home-lends)); the device's own accounts keep theirs |
| `extensions.<id>.accounts`, `idle_stop_ms`, `drain_timeout_ms`, `restart`, `extension` | device | how this machine runs its extensions, and its own accounts |
| `listen`, `tls`, `cors`, `trusted_proxies`, `management_key`, `management_allow_remote`, `proxy_url` | device | its network |
| `tools` | device | the coding tools on this machine |
| `logs`, `usage`, `pprof` | device | its logs and records |
| `update`, `packages` | device | its updates |
| `models` (`catalogue_refresh`, `prices`), `payload`, `drop_policy`, `token_count_estimate` | device | kept by the device for now |
| `credentials_dir`, `extension_pages` | device | its folders and pages |
| appearance (`state/appearance.json`) | device | how its panel and app look |

The device keeps what it gets in `state/home-settings.json`, readable by its owner only (mode 0600),
with the home's core id, so a device that restarts while its home is away starts with them. Its own
config file is never written: its own values stay there. Each time the settings change, the device
reloads its config with the home's on top (`config.changed` with the reason `settings from the
home`). While the home is away it keeps routing with the last settings it got. When the link ends,
here or by the home, it deletes the file and reloads, and its own values are back; at start it
deletes one that names a home it is no longer linked to. A message that does not check (no config, a
config that is not a JSON object or is larger than 1 MiB, more than 256 extensions, a strategy it
does not know, an alias with no name) is kept neither in memory nor on the disk: the device says so
in its log, keeps what it had, and after a restart starts with the last settings that checked. An
extension ID that is not `publisher/name` is left out of the list, as before.

While it is linked, the device refuses to change what the home owns, with 409 `conflict` and a
message that names the home: `pluxy settings set` of a `routing.` or `extensions.<id>.` setting
(`PATCH /settings`), `pluxy chain set` and `pluxy chain remove` (`PUT` and `DELETE
/chains/{name}`), a write of the config file that changes one of those settings (`PUT /config`,
which the panel's config editor uses), and a restore of a config history revision that does the same
(`POST /config/history/{id}/restore`). The same holds for the extensions the home has: `pluxy ext
enable`, `disable`, `remove`, `install`, `update`, `try`, `keep` and `rollback` refuse one (`pin` and
`unpin` stay the device's own, but `pin <id>@<version>` of another version than the device runs is
refused, as it installs one), and nothing else on the device installs, turns on, updates or removes
one: `pluxy setup apply` and the first-run setup give such a pick an error that names the home,
unless the device already has it turned on; connecting a coding tool whose add-on the home has, while
the device lacks it or has it turned off, fails with 409 `conflict` naming the home, and
disconnecting one, or taking its agent tools out, runs the add-on even while it is turned off and
leaves it installed (a device that lacks the add-on gets a 409 `conflict` naming the home, which says
to turn it on there or to undo the change in the tool's files by hand); a revoked copy the device has is replaced by the version the home runs once the home runs one that a registry this device uses offers, so `pluxy ext update <id>` on the home is the fix, and until then the 409 `conflict` of connecting, disconnecting or taking the agent tools out says so (and, for a copy pinned on the device, to unpin it; for a home that does not send its version, to remove the add-on on the home, after which the device keeps its copy as its own and can update it); the switch from CLIProxyAPI skips installing it and
says the device installs what the home has turned on; an old config setting that moved into such a
package, such as `routing.ignition`, stays in the config until the home has the package turned on
(core logs why once); and `packages.auto_update` leaves it as it is. The device still gives an
extension that comes with pluxy the files its own pluxy comes with after pluxy is updated, and rolls
one back that crashes right after an update; it then follows the home's version again as below.
Change them on the home, and the device follows.
`pluxy settings list` and the settings schema mark them as managed on the home (`home` in
`GET /settings/schema`), `pluxy chain list` says so (`home` in `GET /chains`), and the panel and
the app show those rows turned off, saying "Managed on your home" with its name. Editing the config
file by hand is still allowed: it is the device's own, and the home's values stay on top of it until
the link ends.

While linked, the device owns the home's extension set. For each extension the home has, the device
installs it if it is turned on at the home and the device lacks it (only a package pluxy vouches for:
one that comes with pluxy, or one from a verified registry the device trusts, never an unverified one
without a person's consent, logged as `link: installed the <id> extension the home has installed`,
and tried again 10 minutes after a failure). It then turns the extension on or off to match the
home, also when the device already runs it, each time the home's list changes.

The device runs the version of each extension that its home runs. It installs that version when it
installs one of the home's extensions, and when the version it runs differs from the home's, it
installs the home's, newer or older, logged as `link: this device now runs the <id> extension
<version>, as the home does`. It takes that version from the source it installed the extension
from, or else from the first of its registries that offers it, by the same rules: only a package
pluxy vouches for, one install at a time. When none of them offers that version (for example a
package that comes with pluxy, while the home runs another pluxy version and no registry the device
uses has the home's), or the install fails, the device keeps the version it runs, logs why once, and
tries again every 10 minutes, and at once when the home's version changes. For a package that comes
with pluxy the log line says what to do: update pluxy on the device or on the home until both run the
same version (`pluxy link status` shows the home's version, `pluxy status` this pluxy's), and the
device then moves to the home's version by itself. A device that lacks the
extension then installs the version its registries offer and moves to the home's once one offers
it. A pin stays the device's own: a pinned extension keeps its version, logged once, and follows
the home again once it is unpinned (`pluxy ext unpin <id>`). A version the device rolled back
because it crashed right after it was installed is not installed again until the home runs another
version. A home that sends no versions (an older one) leaves each device on the versions it runs. An extension the home
has turned off is not installed on a device that lacks it, and the accounts the home lends of it are
taken off the device as well. When the home removes an extension, the device turns it off and keeps
it installed as its own: a removed extension stops running on the device, and the device can then
enable, disable or remove it. An extension the device has that the home never had stays the
device's own, on or off as it was. The device never removes an extension because of the home. When
the link ends, each extension keeps the on or off state it has then.

On the device, the panel and the app list an extension the home has as From your home, and its page
says it is managed on the home: they offer no turn on or off, update, remove, keep or rollback for it,
and only pin and unpin, which stay the device's own. `GET /packages` gives such a package `home`, the
home's name.

## Usage a device sends its home

A device sends its home a record of each request it serves, so the home's usage (`pluxy usage`,
`pluxy usage events`, the panel's Usage page) counts what every device used. A record holds what
the usage numbers need and nothing of the request itself: never a prompt, a reply, a header, a key
or the client's address. The detailed request logs stay on the device. Each record has these
fields, as [management-api.md](management-api.md#usage) describes them:

| Field | What it is |
| --- | --- |
| `id` | the request's trace ID, to find its request log on the device |
| `timestamp`, `latency_ms`, `ttft_ms` | when the request came in, how long it took, and the time to its first token |
| `endpoint`, `stream`, `package` | the client API path, whether the reply streamed, and the package that made the request through core |
| `model`, `upstream_model`, `served_model` | the model asked for, the one sent to the account, and the one the reply named |
| `provider`, `account`, `account_name`, `account_kind` | the account's extension, public ID (never its account ID), name and kind of credential |
| `chain_step`, `why`, `attempts` | how routing chose the account, and how many accounts the request went to |
| `key_id`, `label` | the client key's ID and label as `pluxy key list` shows them, never the key or its hash |
| `failed`, `status`, `error_code` | how the request ended |
| `error`, `retry_at` | a failed request's message and when its reply told the client to try again, as the device recorded them; the home cleans `error` again before it stores it |
| `tokens`, `cost_usd`, `cost_missing`, `cost_source` | the token counts and the cost as the device worked it out |

The home stores each record in its own usage, tagged with the device: `device` (its core id) and
`device_name` (the name it linked with). An account the home lends its devices is recorded under its
account ID, as the home's own requests on it are, when the record carries the public ID the home gave
it; every other account is recorded under the public ID the record carries, as the device sent it, so
a device cannot write under an account of the home's that it was never lent, nor under one of the
home's own sign-ins. An account the home keeps on its devices while it cannot make a lease of it
(`pluxy device list` shows it as not lent, with the reason) counts as lent. After the home starts, it
stores no record until its first pass over its accounts is done, which takes seconds; records that
come sooner are not stored or acknowledged, and the device sends them again, within a minute. The home's own requests are this pluxy's: they have no `device`. `pluxy usage --by device`, `pluxy usage events --device <name>` and the
management API's `device` filter ([management-api.md](management-api.md#usage)) read them, and
`pluxy device list` and `GET /devices` count each device's requests in the last hour and since
midnight. The home stores no record while its own usage statistics are off (`usage.enabled`), and
none dated before the oldest day it keeps (`usage.keep_days`). A device whose usage statistics are
off records nothing, so it sends nothing.

The device numbers its records, appends each to `state/home-usage.jsonl`, and sends them in
`usage` messages, one at a time: the next goes once the home acknowledges the last (`usage.ack`),
or after a minute without an answer. It sends none on a connection until the home's first
acknowledgement, which comes right after `hello`. The device saves the highest number it has sent
in `state/home-usage.json` before each batch goes out, with the number the home acknowledged
(readable by its owner only, mode 0600, with the home's core id), and drops the records up to the
acknowledged number.

The home stores the records, then notes the device's highest number in `state/devices.json`, then
acknowledges it. A record numbered at or below that number is skipped, so a batch sent again is not
stored twice. A crash between the home's storing a batch and its noting the number, or between the
device's acknowledgement and its saving the number, can store the batch at most once more after the
crash. When the home's write queue is full, it stores the records up to the first it cannot keep and
acknowledges only those; the device sends the rest again.

While the home is away, and across restarts of either, the records wait in the file and are sent
when the device connects again. A device restored from an older copy of its files may find the
home's number above the highest number the restored file says it sent: the home has records of the
device the restored file does not know. Then the records the restored file says were sent are taken
as stored, and the records not yet sent are numbered after the home's number and sent again, so no
record made after the restore is taken as stored.

A home restored from an older copy of `state/devices.json` can acknowledge a number below the one the
device already saw acknowledged. The device ignores that number, keeps what it has not yet had
acknowledged and sends it as numbered, and the home stores it and notes the higher number. The
records between the home's restored number and the device's acknowledged number are gone from the
device, so the home's usage lacks them unless it already holds them.

At most 20,000 records wait for the home. Past that, the oldest are dropped from what the device
sends, and the device logs it once; they stay in the device's own usage, and the home logs how many
it did not get. The file holds no more than about twice that many records (it is rewritten when it
grows past that, and when a device starts), so it stays bounded. A record the home cannot read (not
JSON, no time, a time more than 5 minutes ahead of its clock, neither a model nor an endpoint, a
negative number, or a number past these bounds: latency or time to first token over 24 hours, a cost
over $10,000 for one request, or a token count over 1,000,000,000) is not stored and is logged.

When a device is unlinked, here or by the home, the records already on the home stay there: they
are history, under the device's core id and the name it had. The device deletes its usage files,
and records it had not sent stay only in its own usage.

## Addresses and transport

A device sends its token over `https` with the usual certificate checks, or over plain `http` only
to an address on this computer (loopback), on a home network (`10.0.0.0/8`, `172.16.0.0/12`,
`192.168.0.0/16`, `fc00::/7` except Tailscale's `fd7a:115c:a1e0::/48`, link-local addresses), or
one a network method encrypts, as a move does ([above](#moving-a-sign-in-to-the-home)): for
Tailscale, a machine on the tailnet while Tailscale runs on the device with its own network
interface. An address in `100.64.0.0/10` or `fd7a:115c:a1e0::/48` counts only that way: the first
range is also the one some internet providers use for their own address translation, and with
Tailscale stopped or in userspace networking, traffic to a tailnet address of either range leaves
the device unencrypted. The device checks each address it dials, after resolving a name, on
every call and every reconnect. A plain `http` address anywhere
else is refused before connecting, with a message to link to the home's tailnet address, with
Tailscale running on the device on its own network interface, not in userspace networking, or else
to give the home's `https://` address: `pluxy link` and
[`POST /link`](management-api.md#devices-and-home-link) fail with it at once. A link request
already waiting for the home's approval keeps asking, with the same back-off, until it is approved,
declined or expires, since Tailscale may be back by then. A linked device checks the address of
its open plain `http` connection again every 30 seconds, when it pings the home, with a reading of
Tailscale at most a second old. Once that address is no longer allowed (Tailscale stopped or went
to userspace networking), it closes the connection at once and goes `offline` with the message as
`last_error` (`pluxy link status`). So after Tailscale stops, the device keeps using that
connection, no longer encrypted, for up to 30 seconds and the time Tailscale takes to answer, though
it never sends its token again on it. It opens no new connection until Tailscale encrypts the
address again, then connects again. A core id is no secret, so over plain `http` a computer that pretends to be the
home, or that carries the traffic, can still read the device's token: use plain `http` only on a
network you trust. Link calls go to the home directly,
never through `HTTP_PROXY` or `HTTPS_PROXY`, and never follow a redirect.

### The addresses a device knows

A home can move: a router gives it another address, its port changes, Tailscale is installed later
or stops. So a device keeps more than the address it linked at, in `state/home-link.json`:

- the address a person gave `pluxy link`, for as long as the link lasts or until they give another;
- the addresses its home gives ([below](#addresses-the-home-gives)), at most 12. The home sends them
  over the connection: once the device connects, when the config or a share changes, and when it
  finds others, which it looks for every 5 minutes. When the listen address or TLS changes in the config
  but waits for a restart, it sends the addresses it will have then too;
- the address it uses, and the last 4 others that worked, for a home that no longer lists them.

To connect, the device asks every address it knows at once for its `/.well-known/pluxy`, for at
most 15 seconds. Of those that answer with its home's core id it takes the most direct one: the
home network before a tailnet, a tailnet before the rest, and of two alike the one that worked last.
It waits at most 0.3 seconds for a better one once an address has answered. When the connection
with the token then fails, it goes on to the next. It stays on a connection that works, also when a
more direct address appears. `pluxy unlink` finds the home the same way; so does a move, among the
addresses that are safe for one.

An address is only a hint, and never lowers the protection the person chose. The checks above
hold for each. An `http` address that the home gave, and no person, is used only while a network
method encrypts it, with one exception: when the address a person gave is itself plain `http` on
the home network, and the device has connected there, the home's other addresses on the home
network are used too. So a device that linked over `https` or a tailnet never goes to the home over
plain `http` on a local network by itself; `pluxy link status` says so at that address.

When the home moved while the device was away, no address the device knows may work. Then
`pluxy link <address>` on the device gives it the new one and keeps the link: the device checks that
its home answers there, takes the address as the one a person gave, and connects. An online device
keeps its connection and uses the address for its next one. When another pluxy answers there, or
none, nothing changes.

`pluxy link status` lists the addresses when there are several, with the one in use and why the
others did not work. A device of an older pluxy keeps using the one address it linked at, and one
linked to an older home knows only that address.

### Addresses the home gives

The home works out the addresses a device can use from the address it listens on and the scheme it
serves (`https` when TLS is on, else `http`), and the port. A specific address that is not
loopback is the one address. `0.0.0.0`, `::` or no host means every non-loopback address of this
computer's network interfaces (IPv6 link-local addresses are left out). A loopback address means
none. Each is labelled by kind: `tailnet` (`100.64.0.0/10`, `fd7a:115c:a1e0::/48`), `home` (the
home network ranges above, and link-local), or `other`. With plain `http`, an address a device
would refuse is left out, not listed: only home network addresses and those a network method here
encrypts are given (an address in `100.64.0.0/10` or `fd7a:115c:a1e0::/48` only while Tailscale
runs here with its own network interface and the address is this computer's on the tailnet), and
when that leaves none, `why` is `needs_https`.

These are the `local` network method's addresses ([`GET /network`](management-api.md#network)).
The home gives its devices every method's addresses, best first: a share through a method, then
by kind, a method's own addresses before the local network's of the same kind, each once. So while
core is shared on the tailnet with `pluxy network share tailscale` and Tailscale runs, the share's
address comes first, with kind `tailnet`: `https://<computer>.<tailnet>.ts.net` when the tailnet has
HTTPS certificates (with `:8443` when the share is on that port), else `http://`, the computer's
MagicDNS name and the port, `:80` or `:8080`; the port is written out because `pluxy link` takes an
`http://` address without one as port 7589. Then `reachable` is true even when core listens only on
this computer. A tailnet IP address is not given for the share: Tailscale serves it only under the
MagicDNS name. While Tailscale runs and core listens on an address the tailnet reaches, the
computer's MagicDNS name with core's port comes next, before its tailnet IP addresses.
While Tailscale runs in userspace networking, tailscaled passes the tailnet's connections to this
computer on to `127.0.0.1` at the same port, so core listening on `127.0.0.1` is reached at those addresses too;
core listening on any other single address is not, and when that leaves a home with no address
but ones that need `https`, `GET /devices` carries Tailscale's `userspace_networking` note with `why`. The home
waits at most 2 seconds for Tailscale's answer; past that it gives the other addresses. It reuses
an answer from Tailscale for 5 seconds.

A device that comes through the share reaches core from `tailscale serve` on the home, and the home
lists it, and its link request, at `127.0.0.1`. Serve names the device in `X-Forwarded-For`, but a
device that reaches core through a raw forward (`tailscale serve --tcp`, or Tailscale in userspace
networking) sends that header itself, and core cannot tell those connections from Serve's, so the
home does not show the address it names. Where Tailscale runs as root (on Windows: as its
`Tailscale` service, as LocalSystem), the home still counts each device's wrong keys by that address
([management-api.md](management-api.md#where-a-call-comes-from)). The Mac App Store app of
Tailscale runs as the signed-in user, not root; the Standalone app and the open-source `tailscaled`
run as root. Where the home cannot count them apart (behind the Mac App Store app, on macOS when it
cannot tell which Tailscale it is, or on Windows when the `Tailscale` service is not running as
LocalSystem), the Tailscale method's status carries the `devices_at_loopback` note
([management-api.md](management-api.md#network)). The share stays while
core is stopped and after the home restarts, until `pluxy network unshare tailscale` or `pluxy
uninstall` ([cli.md](cli.md#pluxy-network-share-method)). Unsharing ends the link connections of
the devices that came through the share at once, so the home lists them offline then
([cli.md](cli.md#pluxy-network-unshare-method)).

In the panel, Settings, Remote access shows how other computers reach this pluxy: the local
network's listen address, its problems and addresses, and on Tailscale the tailnet, the machines it
sees and a switch that shares or unshares core, which says first that devices linked through the
share go offline.

## Link routes

The home serves these on its main listener, beside the client and management APIs. They answer
callers on any machine, whatever `management_allow_remote` says, and a pluxy that is not a home
answers 404 to all of them. Errors are `{"error": {"code", "message"}}`, as in the
[management API](management-api.md#rules-every-call-follows), and so are the answers for a path
under `/v0/link/` that is no call (404 `not_found`) and for a call made with another method (405
`method_not_allowed`, with `Allow`); while the home cannot read its devices file, every path answers 503
`unavailable`.

| Call | Who calls | What it does |
| --- | --- | --- |
| `GET /.well-known/pluxy` | anyone | `{"core_id", "version"}`; a home adds `name` and `link`: `open` while it takes link requests, else `closed`. Served by every pluxy |
| `POST /v0/link/requests` | a device | `{"core_id", "name", "os", "version"}` (at most 4 KiB; `name` at most 64 characters): asks to link. 202 `{"id", "secret", "match", "expires_at"}`. 403 `link_closed` while the home takes no requests, 429 `too_many_requests` over the limits above, 409 `conflict` when the core id is the home's own |
| `GET /v0/link/requests/{id}` | the device that asked, with `Authorization: Bearer <secret>` | The answer so far: `{"state": "pending"}`, `{"state": "declined"}`, or `{"state": "approved", "token", "core_id", "name"}` with the home's core id and name. With `?wait=1` it waits up to 25 seconds for an answer. 404 once the request expired or was withdrawn |
| `DELETE /v0/link/requests/{id}` | the device that asked, with its secret | Withdraws the request. After an approval, before the device first connects, it also removes the device that approval linked. 204; 500 `internal` when the home cannot save its devices file |
| `POST /v0/link/join` | a device, with `Authorization: Bearer <the join code's secret>` | The body of `POST /v0/link/requests`: links the device at once ([Join codes](#join-codes)). 200 `{"state": "approved", "token", "core_id", "name"}`. 403 `code_ended` for a code used up, run out or revoked, 409 `conflict` when the core id is the home's own or that of a device online now |
| `GET /v0/link/connect` | a device, with `Authorization: Bearer <link token>` | The WebSocket above |
| `DELETE /v0/link/device` | a device, with its link token | The home forgets the device. 204 |
| `POST /v0/link/moves` | a device, with its link token | `{"move", "account"}`: takes a sign-in or an API key the device moves to its home ([Moving a sign-in](#moving-a-sign-in-to-the-home)). 200 `{"account"}`, the ID the home keeps it under; 409 `conflict` when the home has another account under that ID, has the account turned off or does not run the account's extension, 400 `invalid_request` for a record it cannot read |

A wrong secret, join code or link token is 401 `unauthorized` and counts toward the same per-address lockout
as a wrong management key from another machine ([management-api.md](management-api.md#where-a-call-comes-from)):
five in a row block the address for 30 minutes, for link calls and for management calls from
other machines alike, and a call Tailscale passes on to `127.0.0.1` whose tailnet device core learns
counts at that device's address ([management-api.md](management-api.md#where-a-call-comes-from)).
Other calls that Tailscale passes on to `127.0.0.1` are the exception: their link
tokens go on that count at `127.0.0.1`, while their management keys go on a count of 50 that all such
calls share ([management-api.md](management-api.md#where-a-call-comes-from)), so neither blocks the other. Unlike a management call, a link call from this machine is counted too, on
that same per-address count, and a right secret or link token does not clear it (anyone can get a
request secret, so it must not undo wrong management keys). This machine's own management calls
have a separate, 10-second count that link calls do not touch. A call with no token is 401 and
does not count. An unknown request ID is 404 and does not count.

The management API's [Devices and home link](management-api.md#devices-and-home-link) calls are how
`pluxy`, the panel and the app drive all of this.
