# Home and devices

Link the pluxy on each of your computers to one pluxy that holds your accounts, usually on a machine
that runs all day. That pluxy is the **home**; the others are its **devices**.

A linked device:

- uses the home's sign-ins and API keys, and sends its requests straight to the providers, not
  through the home;
- accepts the home's client keys, so a coding tool set up with one key works on every computer;
- routes the way the home does: the home's routing settings, fallback chains, model names and
  extensions apply on every device;
- sends the home a usage record of each request, so the home's usage covers every computer.

Each device keeps the rest of its own settings, such as its address, logs and updates.

## Roles

Every pluxy starts **standalone**. It becomes a home when the first device links to it, and a device
when it links to a home. A pluxy is never both: a device cannot take link requests, and a home with
devices, join codes or waiting requests cannot link to another home.

| | Becomes one with | Keeps |
| --- | --- | --- |
| Home | `pluxy device add`, once a device joins or is approved | `state/devices.json`: each device and the SHA-256 of its link token |
| Device | `pluxy link`, once the home lets it in | `state/home-link.json`: the home's address and the device's link token, readable by your user only |

## Before you start

The home must be [reachable from the device](remote-access.md). A new pluxy listens only on its own
computer, so `pluxy device add` makes no join code until you do one of these on the home:

```bash
pluxy settings set listen=0.0.0.0:7589   # listen on your network
pluxy network share tailscale            # or share it on your tailnet
```

A device sends its link token over `https` to any address. It uses plain `http` only to this
computer, to a home network address (`10.x`, `172.16.x` to `172.31.x`, `192.168.x`, IPv6 ULA and
link-local), or to a tailnet address while Tailscale runs on the device with its own network
interface (not in userspace networking). Any other plain `http` address is refused. Use plain `http`
only on a network you trust: anyone who can read the traffic can read the token.

## Link with a join code

A join code links a computer with nothing to approve. On the home:

```bash
pluxy device add
```

It prints `pluxy link pxj_...`. Run that line on the device within 10 minutes and the device is
linked.

For several computers, make one code for all of them:

```bash
pluxy device add --computers 30 --for 12h    # on the home
pluxy link - < join-code.txt                 # on each computer, reading the code from a file
```

A code links one computer in 10 minutes by default. `--computers` takes up to 1000 (the code then
lasts an hour) and `--for` up to 30 days. `pluxy link -` reads the code from standard input, which
keeps it out of your shell history.

Whoever has a join code can link a computer that then uses your accounts, so treat it like a
password. The home shows it once and keeps only its hash. `pluxy device list` shows the codes still
valid and which devices joined with each. `pluxy device code revoke <id>` ends a code early;
computers it already linked stay linked. A code survives a restart of the home.

## Link by approving a request

Without a code, the device asks and you approve on the home. Open the home for requests:

```bash
pluxy device add
```

This also takes link requests for 10 minutes (`--for` up to 1 hour; `pluxy device close` stops it
early) and prints the home's addresses, best first. On the device, give one of them:

```bash
pluxy link http://192.168.1.20:7589
```

An address is `http://host:port`, `https://host[:port]`, or a bare `host[:port]`, which means `http`
on port 7589. Both computers then show the same **match phrase**, such as `amber-otter-maple`. Check
that the phrases match, then approve on the home:

```bash
pluxy device list                        # waiting requests and their match phrases
pluxy device approve amber-otter-maple
```

`pluxy link` waits for the answer and prints `linked to your home, <name>`. Ctrl-C withdraws the
request. `pluxy device decline <match>` turns one down. A request not answered within 10 minutes, or
before the home restarts, expires. With `--no-wait`, `pluxy link` prints the phrase and returns;
`pluxy link status` shows the result later.

Anyone who can reach the home while it takes requests can ask, which is why the phrase matters. The
home keeps at most 16 waiting requests, 4 from one address. Requests that come through a proxy on the
home, such as its Tailscale share, all show `127.0.0.1` as their address unless the proxy is in
`trusted_proxies`.

A request from a computer with the same core id as a linked device says so (`replaces` in
`pluxy device list`). Approving it moves the link to the new computer and unlinks the old one.

## Find your home without an address

`pluxy link` with no address looks for homes on the machines of your tailnet. It lists each home with its name, machine, address and whether it takes
link requests, and asks which one to link to. It can take up to about 25 seconds.

It finds a home that serves on port 7589, or through `pluxy network share tailscale` (ports 80, 443,
8080 or 8443). A home on another port is not found: give its address. If two machines answer as the
same home, both are listed and marked; one is a copy of the other, so check which is yours.

Tailscale in userspace networking cannot reach the tailnet from this computer, so the search finds
nothing there. Run Tailscale with its own network interface, or give the home's address.

## In the panel and the desktop app

**Devices** shows your home and its computers as one live map: which are online, which providers each
one uses, and the requests running now. The thicker a line, the more requests in the last 24 hours.


- On the home, **Add a computer** makes a join code and shows the command to run on the device. The
  page lists valid join codes and waiting requests with their match phrases, to approve or decline.
- Select a computer to rename it, choose the accounts it may use, see its requests by tool, see what is
  wrong and how to fix it, or unlink it. Select a provider to see which computers use it, and which of
  its accounts cannot be lent.
- With more than eight computers, the map keeps the busiest and those with a problem, and a list below
  it holds them all, to filter by state or name.
- On a device, **Link to a home** takes a join code or an address, and lists the homes pluxy finds. Once
  linked, the map shows the home and this computer. While the home cannot be reached, the page says
  what still works here and takes a new address.

On first launch, the desktop app offers **On this computer, as a device of my home**, which starts
pluxy and opens Link to a home.

## What a device gets from its home

### Accounts

The home lends each device every sign-in and API key it holds that is turned on and whose provider
can lend it. Accounts written in the home's config file are not lent. The device gets a credential
that can make calls but cannot renew itself; only the home renews sign-ins, so a refresh token is
never used in two places.

Lent accounts show as `from home` in `pluxy account list`, with the same public ID as on the home.
A device can turn a lent account off and on, but cannot sign in to, edit or remove it: do that on the
home. Account settings travel as the home has them, so a `base_url` or proxy only the home can reach
does not work on the device.

When a lent account's provider is not installed on the device, the device installs it by itself, at
the home's version, but only a package that comes with pluxy or that the device sees as
[verified](extensions.md#trust). Until the provider runs, the account shows `no_provider`, and its
reason names the fix (`pluxy ext install <id>`, `pluxy ext enable <id>` or `pluxy ext list`).
`pluxy device list` on the home shows which providers each device lacks.

Some accounts cannot be lent, such as an Antigravity sign-in with no Google Cloud project, or a
sign-in that needs signing in again. `pluxy device list` on the home lists them with the reason.

### Keys

The device accepts the home's client keys and quota keys as well as its own. The home sends only a
hash of each key, so the device cannot show the key itself. `pluxy key list` on the device lists the
home's keys as `from home`. Rename or remove them on the home; the device refuses to.

Agent keys are not shared.

### Settings the home manages

| Setting | Owner on a device |
| --- | --- |
| `routing` (strategy, session affinity, retries, waits, cooldowns, timeouts, fallback chains) | Home |
| Model names: `extensions.<id>.model_alias` and `extensions.<id>.excluded_models` | Home |
| Installed extensions, their versions, and which are turned on | Home (extensions only the device has stay its own) |
| `client_keys`, `quota_keys` | Both: the home's work beside the device's |
| Everything else: `listen`, `tls`, `management_key`, `proxy_url`, `logs`, `usage`, `update`, `packages`, `tools`, `agent_keys`, prices, appearance | Device |

The device applies the home's settings on top of its own config file and never writes them into
it. Changing a managed setting on the device (`pluxy settings set routing.strategy=fill-first`,
`pluxy chain set`, `pluxy ext enable`, and the same in the panel, where such rows say "Managed on your home") is refused
with a message that names the home. Change it on the home and the device follows. While the home is
offline, the device keeps routing with the last settings it got.

The device runs the version of each extension the home runs. If it cannot get that version (for
example, a bundled extension while the two run different pluxy versions), it keeps its own and
retries every 10 minutes; update pluxy on one side so both match. `pluxy ext pin` stays the device's
own choice. When the home removes an extension, the device turns it off but keeps it installed.

### Usage

The device sends the home one record per request: model, account, tokens, cost, timing and outcome,
never a prompt, reply, header, key or client address. Records wait on the device while the home is
offline and are sent when it reconnects. On the home, `pluxy usage --by device` and
`pluxy usage events --device <name>` read them. Request logs stay on the device.

## While the home is offline

A device keeps serving with the credentials it already has. When a lent token expires, or the
provider refuses it, the device asks the home for a new one. If none comes, the account shows
`waiting_for_home` and requests go to other accounts. A request that only such an account could
serve gets a 503 with `Retry-After: 10` and the code `waiting_for_home`.

`pluxy link status` shows the connection (`online`, `connecting` or `offline`), since when, and the
last error.

## When the home's address changes

A device remembers the address you gave, the addresses the home reports, and the last few that
worked, and tries all of them when it reconnects. If the home moved and none of them work, give the
new one:

```bash
pluxy link https://new-address:7589
```

On a linked device this keeps the link and only updates the address. If a different pluxy answers
there, nothing changes.

## Move a sign-in to the home

A sign-in or API key you add on a device stays on that device. To hand it to the home:

```bash
pluxy account move-to-home <account>
```

Or use **Move to home** on the account's page in the panel. The home then holds the account and
lends it back, so it keeps working on the device and on every other device.

A move needs:

- the home online;
- an `https` address, or plain `http` to a home network or an encrypted tailnet address (as in
  [Before you start](#before-you-start));
- no setting that points at the device itself, such as a `base_url` of `localhost:11434`. Change it
  to an address the home can reach, or clear it.

If the home already has the same account, it keeps whichever sign-in is newer, so only one is ever
renewed.

If the move was sent but the home's answer was lost, the move is **pending**: the account shows
`moving`, is not renewed on the device, and the move finishes the next time the device connects to
that home. While a move is pending you cannot replace the account's API key; edits to other
settings can be lost when the move finishes, so check them on the home afterwards. A new sign-in to
the account, linking to another home, or taking over as home cancels a pending move.

## Unlink

On the home, remove a device:

```bash
pluxy device remove <name or ID>
```

Its link token stops working, and a device that is online is told at once. The command lists the
lent accounts whose credentials still work after the device is gone (API keys, setup-tokens, and
long-lived tokens). Replace those at the provider, then in pluxy with
`pluxy account set <id> api_key=-`. Short-lived tokens expire by themselves.

On the device:

```bash
pluxy unlink
```

The device tells the home to forget it and goes back to standalone. It drops the home's accounts,
keys and settings at once, and its own settings apply again. Usage records not yet sent stay in the
device's own usage. If the home cannot be reached, the device unlinks anyway, and the home lists it
until you remove it there. `pluxy unlink` also withdraws a request still waiting.

## Replace a home that is gone

Devices never renew lent sign-ins by themselves, even when the home is gone: providers that rotate
refresh tokens would sign the account out. To make another computer the home:

1. Keep a backup of the home's credentials folder (`credentials` beside its config, unless
   `credentials_dir` says otherwise). A sign-in the old home renewed after the backup asks for a new
   sign-in on the new home.
2. On the computer that becomes the home, run `pluxy home take-over <backup folder>`, or use the
   same action in Devices in the panel. It checks every record first and changes nothing if one is
   refused. It then unlinks from the old home and takes each sign-in as its own, under the same ID.
   Running it again after a partial run continues where it stopped.
3. On every other device, run `pluxy unlink`, then link to the new home.

Settings, client keys and usage are not in the backup; the new home keeps its own.

## Troubleshooting

- **Two computers with one core id.** Each pluxy's core id comes from `state/account-key`. Clones of
  one disk image share it, and the second cannot join while the first is online. Leave
  `state/account-key` out of images. A container that will not come back should run `pluxy unlink`
  when it stops.
- **A join code is refused as an address.** pluxy refuses text that looks like part of a join code
  where an address is expected, so a broken paste never leaks the code to a name server. Paste the
  whole code. A host name with capitals that looks like a code (such as `Adams-MacBook-Pro-14-inch`)
  works when typed in lower case.
- **The home cannot read `state/devices.json`.** The home answers every link call with 503 and
  refuses device commands, so it never overwrites the file. Its devices keep trying. Fix the file and
  restart the home. Deleting the file instead unlinks every device.
- **Devices through the Tailscale share show `127.0.0.1`.** The share is a proxy on the home, and
  the home cannot tell the devices behind it apart. Their wrong keys also share one count, except
  where Tailscale runs as root.

How linking works on the wire, and every file each side keeps, is in
[internals/home-link.md](../internals/home-link.md). The management API calls behind these commands
are in [management-api.md](../reference/management-api.md#devices-and-network).
