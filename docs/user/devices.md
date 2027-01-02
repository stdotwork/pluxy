# Your home and its devices

Link the pluxy on each of your computers to one pluxy that holds your accounts, usually on a machine
that runs all day. That pluxy is **your home**; the others are its **devices**.

A linked device:

- uses your home's sign-ins and API keys, and sends its requests straight to the providers, not
  through your home;
- accepts your home's client keys by default, so a coding tool can use one key across computers;
- routes the way your home does: your home's routing settings, fallback chains, model names and
  extensions apply on every device;
- sends your home a usage record of each request, so your home's usage covers every computer.

Each device keeps the rest of its own settings, such as its address, logs and updates.

Open **Devices** in [your home’s panel](remote-access.md) to see which computers are online and
where their requests go. You don’t need to link a phone or laptop just to check activity.

In this example, Desk and StudioBook belong to the **Design** group. Lab also uses the same
ChatGPT account. Each of the three linked computers has one request in progress.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/screens/devices-dark.webp">
  <img alt="The Devices map shows Studio linked to Desk, Lab and StudioBook. The four computers sent 45 requests to ChatGPT in the last 24 hours." src="../assets/screens/devices-light.webp" width="100%">
</picture>

## Connect a second computer

1. On your home, open **Devices** and choose **Add a computer**. If asked, choose how the second
   computer will reach your home. By default, the join code shares every account your home can
   lend, including ones you add later. To limit access, choose **Only some accounts**. The boxes
   start unchecked. Tick the accounts to share and select **Make the command**. To link before
   adding any accounts, leave the boxes unchecked and look for **It gives no accounts**.
   You can [share accounts later](#choose-accounts-for-one-computer).
   Copy the `pluxy link` command and keep it private.
2. On the second computer, open **Setup** and choose **Use accounts from another computer**.
   Paste the command or just the code in **Join code or address** and choose **Link**.
   If you enter your home’s address instead, choose **Ask to link**. On your home, check which
   accounts to share and choose **Approve** only if both computers show the same match phrase.
3. Stay in **Setup** on the second computer. If it says **No accounts from home**, open
   **Devices** on your home and select the second computer. If it belongs to a group, open the
   [group](#choose-accounts-for-a-group), choose accounts for all members and select **Save group**.
   To change just this computer, tick an account under **Accounts from home** and select **Save access**.
   This takes it out of its group. If **Setup** still shows none, select **Check again**.
4. Once an account is ready, select **Choose tools**, then **Connect** beside your coding tool.
   Select **Check connection** to test it. A test can use quota or cost money.

Outside **Setup**, you can also link from the empty **Overview** or open **Devices** and choose
**Link to your home**.

If you paste a panel link such as `https://home.example/panel/#/devices`, check the suggested
home address, choose **Use this address**, then **Ask to link**. Links containing `?` won’t offer
this shortcut. Use a join code if the address includes `localhost` or `127.0.0.1`. Those addresses
point back to the computer you’re linking.

## Give a guest temporary access

Open **Devices** in the panel for the computer with the accounts and choose **Guest access**.
Enter a name, choose **1 hour**, **12 hours**, **1 day** or **1 week** and tick the accounts to share.
Choose **Create guest key**. Give the guest the key privately and the address of your pluxy
over [HTTPS or Tailscale](remote-access.md). They use both in their coding tool. Their requests
go through your pluxy. There is no need to link their computer or give them a provider sign-in.

Anyone holding the key can use the selected accounts until it expires. Usage counts against your
plan and may cost money. There is no spending cap. For a shorter visit, choose **End access** beside
the key, then **Yes, end access**. That stops new requests here. Running requests can finish,
and an offline linked computer may still accept the key until it reconnects or the key expires.

Choose **See usage** beside a guest to see the last 30 days of requests made with that key.
This includes the first evening of a week-long visit. If two visits have the same name,
match the short ID in **Guest access** with the one in **Usage**.
After access ends, expand **Ended visits** to check the end time and open the same history.

The list includes temporary keys with selected accounts created in **Tools** too. Use the name
and masked key to tell them apart. See [A key for someone else](accounts.md#a-key-for-someone-else)
for command-line controls and how to extend access.

## Update linked computers

On each computer you want to update from home, open **Devices** and choose **Allow updates from home**
or run `pluxy link updates allow`. This applies to the current link only. Choose **Stop updates from
home** or run `pluxy link updates deny` to refuse future requests. Computers that use the desktop app,
a package manager or a container still update the way you installed them.

On your home, open **Devices** and choose **List**. Choose **Older pluxy** when it appears,
or search for a computer, group or installed version. Expand the count of computers behind to
see what each one needs. List updates apply only to the computers shown. On **Map** and
**Sharing**, the review includes all eligible computers, even those outside the current view.

To update one computer, open its details and choose **Update pluxy**. If only one is ready,
you can also choose the **Update** button that names it.
For several, choose **Review updates** or **Review retries**. Check the names, groups and versions,
then confirm or choose **Cancel**. Each computer restarts pluxy after its requests finish.
An offline computer gets no queued update.

From the command line, use `pluxy device update laptop` and check progress with
`pluxy device show laptop`.

**Requested** means the update request was accepted. Check the version after the computer restarts
to confirm the install. If the reply was lost, choose **Check status** beside **Not confirmed**
before retrying. This checks whether the computer is still eligible without sending another request
to install the update.

Each computer checks the latest release itself, verifies the signature and download, then restarts
after requests finish. If the new version exits during its first minute, pluxy restores the previous
version on the next start. A service starts it again automatically. If you run pluxy by hand, start
it again yourself. Check **Updates** there before retrying a version that went back.

## Check a computer

In a terminal, run `pluxy` and press `d` for **Devices**. On your home, you can see which
computers are online and how many requests each made in the last hour and today. On a linked
computer, you can check its connection to your home and see which accounts it gets from home.

On your home, use the arrow keys to choose a computer. Its full name appears above the list.
Press Enter to see its group, the accounts and tool keys you chose to share, and the computer’s
last report. The report can predate a change you just made. Use the arrow keys to scroll and
Esc to return to the same computer in the list.

The view updates every two seconds. Press `r` to check again now. From the list, press Esc to
return to your accounts. There, `r` asks providers for fresh limits.

On your home, run `pluxy device list`. **Home access** shows which accounts you chose to share.
**Last report** counts all accounts the computer reported, including its own, or shows a count
of account, extension and tool problems. **Routing** shows the result of the last routing change.
If it says **pending**, the home is waiting for a report. **Applied** confirms the latest change.
Run `pluxy device show <name>` to see the details. For a routing warning, run
`pluxy link status` on that computer.
If the report says **before disconnect** or **before reconnect**, wait for a fresh report.

In the panel, open **Devices** and choose **List**. **Needs attention** shows current problems
and computers behind on updates. **Computers with failures** shows computers with recent failures,
even after they recover.

Select a computer and check **Last report** for account, extension and routing problems. If it
says **Before reconnect** or **Before disconnect**, wait for a fresh report before acting on it.

After changing routing on your home, open **Devices** and choose **List**. **Routing pending**
shows online computers that are applying the change or have yet to report back. Reports can
take a few seconds. Offline computers get the change when they reconnect.

Select a computer and check **Last report**. **Home routing applied** means the computer
confirmed the latest settings. Older versions can report an earlier success without confirming
the latest change. If a change fails, look under **Needs attention** and follow the advice
for that computer.

A tool pointing to pluxy reports its name, identifier and connection state. Tool settings, paths
and key values stay on that computer.
A connected tool may still fail to send a request. **Recent requests** shows failures by client key
label. **See failed requests** opens just that computer’s failures in Requests.

If a request failed, expand the account count under **Last report**. Open a linked account by
name to manage it on the home. When a sign-in has expired there, follow the sign-in link. Choose
**Test from home** to check whether the home can use the account. A check can use quota or
cost money. If it works here, look at **See failed requests** for the model or tool that failed
on the other computer. Accounts managed on that computer need attention there.

If a provider is missing, use **Try again now** when offered. An unverified extension needs someone
at the computer to review it. A tool pointing to an old address needs reconnecting in Tools there.

## Check one account across computers

On your home, open **Devices**, choose **Sharing** and pick an account. You can also select a
provider on the map and choose **View sharing** beside an account. **Requests by computer**
shows recent activity. Sharing includes computers that haven’t sent a request.

To check several accounts at once, choose **Compare accounts**. Search for a computer or
group to narrow the comparison. Each row shows which computers reported the account ready,
which need checking and how many weren’t selected. Choose a row to see its full list.

**Selection** shows which computers should receive the account. **From home** shows whether
your home shares it with each one. **Last report** shows what that computer reported, even if
the selection has changed since then.

In this example, the home shares Design plan with all three computers. Desk reported it
ready. Someone turned it off on StudioBook. Lab went offline, so its last report describes
the account before it disconnected.

<picture>
  <source media="(prefers-color-scheme: dark)" srcset="../assets/screens/sharing-dark.webp">
  <img alt="Sharing shows one computer reporting ready and two to check. Select StudioBook or Lab to open its details." src="../assets/screens/sharing-light.webp" width="100%">
</picture>

**Quota only** means the computer can show limits but won’t send requests to that account.
**Health OK** means an older computer reported no problem but didn’t say whether it can
send requests. Check **Accounts** on that computer.

Choose **To check** to find selected computers without a confirmed ready report. For example,
a computer may be offline, missing a provider or running an older pluxy. A partial report can
leave out accounts. Select a computer to check its details or change its access. Under the
computer’s name, choose the usage link for the selected account to see what this computer
reported for it. **See its usage** under **Recent requests** includes all accounts on that
computer. Choose **Open account** in Sharing to manage the account on your home.

## Choose accounts for one computer

On your home, open **Devices**, select the computer and look under **Accounts from home**.

- **All accounts** shares every account your home can lend, including new accounts and API keys.
- **Only chosen** shares just the accounts you tick. Even if you tick every account, new ones
  stay off until you select them. Clear every box to share none.
- If you leave an **Inactive** account ticked, sharing resumes when it becomes available.
  Untick it to prevent that. This also applies to groups.

Check the **Add** and **Remove** labels. Choose **Save access** to apply your edits or **Cancel**
to discard them. If you see **Account access changed**, choose **Cancel**, review the latest
selection and make your edits again.

**Saved at home** means your home recorded the change. An offline computer receives it when it
reconnects. Until then, existing sign-ins may still work unless they expire.

Saving a computer’s own selection takes it out of its group. It keeps its current tool key choices.
To change access for everyone in the group, [edit the group](#choose-accounts-for-a-group) instead.

If the computer was outside a group, **Review previous selection** lets you check the old choices
after saving. Choose **Save access** again to restore them, or **Cancel** to keep the latest save.

## Choose accounts for a group

Once you have linked a computer, open **Devices** on your home and choose **New group**.
Name the group, select one or more linked computers and tick the accounts they can use.
A new group starts with none. If you have API keys, **Select subscriptions only** picks
the current subscriptions. **All accounts** includes API keys and future additions.
Saving replaces the choices on every selected computer.

Open a group set to **All accounts**. Under **Available now**, check which accounts your home
lends. Expand the count for a long list. Choose **Cancel** to leave membership and access unchanged.

Under **Tool keys from home**, **All keys** includes new and guest keys. Pick **Choose keys** and
tick only the ones you want accepted on these computers. Leave them all off to accept no client
keys from home. Give each tool its own key in **Tools** if you want to choose them separately.
Anyone with a key can use it from another app. Local keys and quota keys are unaffected.

Before you choose **Save group**, check **Changes on save**. It shows which computers gain or
lose accounts and tool keys, including computers hidden by your search. Check **Future accounts**
and **Future tool keys** if you changed whether new ones are included automatically.

- If the preview fails to load, choose **Retry preview**. Your edits stay in place.
- If a computer you selected joined another group or was unlinked, choose **Remove from draft**
  to leave it out and keep your other edits. Review **Changes on save** before saving.
- If a selected computer’s access changed, **Review changes** compares your edits with its latest
  choices. Older homes may let a group save overwrite newer choices for that computer.
- If the group itself changed, **Reload group** discards your edits and opens the latest choices.

Retrying or reviewing does not save your edits. Check the preview, then choose **Save group**,
even if you tried to save before.

For a group called Touring, **Saved Touring at home** confirms your home recorded the change.
An **Offline** computer may keep its previous access until it reconnects.

When another computer asks to link, you can add it to an existing group before it connects.
On **Overview** or **Devices**, check the match phrase and choose a **Computer group**.
Review which accounts and tool keys it will get, including what happens to new ones.
Choose **Approve** to apply both choices from the first connection. The computer follows later
changes to the group. To choose accounts separately, leave **No group** selected.

For a large group, search by computer name and select all shown. Clearing the search keeps your
choices. Choose **List** and search for the group name to see its members.

Open the group to change its members or accounts. A computer belongs to at most one group. Uncheck
it to take it out, or uncheck everyone to dissolve the group. Computers you remove here keep
their last account and tool key choices.

On the home, give the complete member list and account list each time. For example,
`pluxy device group work laptop,office work-claude,work-codex` puts two computers in **work**.
Use `none` or `all` instead of account IDs to lend none or all. Use `pluxy device group work - none`
to dissolve the group. Check each member with `pluxy device show laptop`.

Add `--tool-keys none`, `--tool-keys all` or `--tool-keys id,id` with IDs from `pluxy key list`.
Omit it to keep the group's current key choices. When adding a computer that already accepts
only selected keys, make the choice explicit. A group can have just one computer.

These rules control lending. They cannot revoke a key already copied or limit direct access to
the home through a separate client key.

## Roles

Every pluxy starts **standalone**. It becomes a home when the first device links to it, and a device
when it links to a home. A pluxy is never both: a device cannot take link requests, and a home with
devices, join codes or waiting requests cannot link to another home.

| | Becomes one with | Keeps |
| --- | --- | --- |
| Your home | `pluxy device add`, once a device joins or is approved | `state/devices.json`: each device and the SHA-256 of its link token |
| Device | `pluxy link`, once your home lets it in | `state/home-link.json`: your home's address and the device's link token, readable by your user only |

## Before you start

Your home must be [reachable from the device](remote-access.md). A new pluxy listens only on its own
computer, so `pluxy device add` makes no join code until you do one of these on your home:

```bash
pluxy settings set listen=0.0.0.0:7589   # listen on your network
pluxy network share tailscale            # or share it on your tailnet
```

A device sends its link token over `https` to any address. It uses plain `http` only to this
computer, to a local network address (`10.x`, `172.16.x` to `172.31.x`, `192.168.x`, IPv6 ULA and
link-local), or to a tailnet address while Tailscale runs on the device with its own network
interface (not in userspace networking). Any other plain `http` address is refused. Use plain `http`
only on a network you trust: anyone who can read the traffic can read the token.

## Link with a join code

A join code links a computer with nothing to approve. On your home:

```bash
pluxy device add
```

It prints `pluxy link pxj_...`. Run that line on the device within 10 minutes and the device is
linked.

For several computers, make one code for all of them:

```bash
pluxy device add --computers 30 --for 12h    # on your home
pluxy link - < join-code.txt                 # on each computer, reading the code from a file
```

A code links one computer in 10 minutes by default. `--computers` takes up to 1000 (the code then
lasts an hour) and `--for` up to 30 days. `pluxy link -` reads the code from standard input, which
keeps it out of your shell history.

Whoever has a join code can link a computer that then uses your accounts, so treat it like a
password. Your home shows it once and keeps only its hash. `pluxy device list` shows the codes still
valid and which devices joined with each. `pluxy device code revoke <id>` ends a code early;
computers it already linked stay linked. A code survives a restart of your home.

## Link by approving a request

Without a code, the device asks and you approve on your home. Open your home for requests:

```bash
pluxy device add
```

This also takes link requests for 10 minutes (`--for` up to 1 hour; `pluxy device close` stops it
early) and prints your home's addresses, best first. On the device, give one of them:

```bash
pluxy link http://192.168.1.20:7589
```

An address is `http://host:port`, `https://host[:port]`, or a bare `host[:port]`, which means `http`
on port 7589. Both computers then show a **match phrase**, such as `amber-otter-maple`.
Check that the phrases match before approving.

On your home, open **Overview** or **Devices**. To share specific accounts, select **Only chosen**.
For a new computer, the boxes start unchecked. Tick the accounts to share and check the summary
before choosing **Approve**. In this example, the computer gets Spare. Studio and any accounts
you add later stay off.

<img alt="Only chosen is selected. Spare is checked and Studio is unchecked." src="../assets/screens/approve-computer.webp" width="538">

To link without sharing any accounts, leave all boxes unchecked and look for **Gets no accounts**.
You can [change access later](#choose-accounts-for-one-computer).

To approve from the command line with the default access, run the following on your home.

```bash
pluxy device list                        # waiting requests and their match phrases
pluxy device approve amber-otter-maple
```

To join an existing group, run `pluxy device approve amber-otter-maple --group work` instead.
The home shows the group's accounts and tool keys and asks you to confirm. If the group changes
or disappears, the request stays open. Review the choices again. In a script, add `--yes` to
accept the group's current choices without a prompt. Use either `--group` or `--accounts`.

`pluxy link` waits for the answer and prints `linked to your home, <name>`. Ctrl-C withdraws the
request. `pluxy device decline <match>` turns one down. A request not answered within 10 minutes, or
before your home restarts, expires. With `--no-wait`, `pluxy link` prints the phrase and returns;
`pluxy link status` shows the result later.

Anyone who can reach your home while it takes requests can ask, which is why the phrase matters. The
home keeps at most 16 waiting requests, 4 from one address. Requests that come through a proxy on the
home, such as its Tailscale share, all show `127.0.0.1` as their address unless the proxy is in
`trusted_proxies`.

A request from a computer with the same core id as a linked device says so (`replaces` in
`pluxy device list`). Approving it moves the link to the new computer and unlinks the old one.

### Accounts already on the device

Accounts the device had before it linked stay its own. On a terminal, `pluxy link` lists them and asks
which to give to your home. Elsewhere, say it with a flag:

```bash
pluxy link pxj_... --move-accounts all            # or none, or account IDs: work,personal
```

The command waits up to 30 seconds and says what became of each account. It exits 6 when one stays on
the device, with the reason, and 7 when your home has not confirmed one yet. The link stays either way.
To give accounts later, run it again with your home's address, or see
[Accounts you add on a device](#accounts-you-add-on-a-device).

### When linking fails

`pluxy link` and **Devices** say what keeps the computers apart, as far as the device can tell:

| It says | Do this |
| --- | --- |
| Your home's computer answers, but pluxy does not | Start pluxy on your home, and check the port |
| A firewall most likely blocks pluxy | Wake your home if it sleeps. Then let pluxy's port through: `sudo ufw allow 7589/tcp`, or allow pluxy in the firewall of macOS or Windows |
| Your home's computer is not on this network now | Turn it on. If it is on, the network keeps its computers apart: use Tailscale |
| The computers are on different networks | Join the same network, not a guest Wi-Fi, or share your home [through Tailscale](remote-access.md#through-tailscale) |
| The join code ran out or is used up | Make another with `pluxy device add` |

## Find your home without an address

`pluxy link` with no address looks for homes on the machines of your tailnet. It lists each home with its name, machine, address and whether it takes
link requests, and asks which one to link to. It can take up to about 25 seconds.

It finds a home that serves on port 7589, or through `pluxy network share tailscale` (ports 80, 443,
8080 or 8443). A home on another port is not found: give its address. If two machines answer as the
same home, both are listed and marked; one is a copy of the other, so check which is yours.

Tailscale in userspace networking cannot reach the tailnet from this computer, so the search finds
nothing there. Run Tailscale with its own network interface, or give your home's address.

## In the panel and the desktop app

Open **Devices** to see which computers are online, what they ran and which need attention. On a
small screen your home comes first. The pictures of laptops, desktops and servers are based on
each computer’s name and operating system. Hover over a computer or provider to highlight its
connections. With the keyboard, use the arrow keys to move around the map and Enter to open details.

- A **Home link** connects a computer to the home that manages its sign-ins. A dotted link means
  pluxy can’t confirm the connection is online.
- A dashed line to a provider shows **Account access** with no requests in the last 24 hours.
- A solid line to a provider shows requests in the last 24 hours, even if access has since changed.
  Thicker lines mean more requests. A moving dot or tool icon marks a new or running request.
  The total includes requests with no provider shown, such as a request for an unknown model.

Your home counts the requests it handled and those its devices reported. On a device, the
total combines that computer’s own history with the other computers’ counts from home.
It can include requests from before the device linked, so two screens can show different totals.

### Manage computers

- On your home, **Add a computer** goes from start to finish. If no other computer can reach this pluxy
  yet, it offers your local network or Tailscale and sets up the one you pick. It then shows the command
  to run on the device, and says when that computer has joined, which accounts your home shares
  and what is left to do. Until then, **It does not work** covers a firewall, two different networks
  and a code that ran out.
- A computer that asks to link shows on **Overview** and **Devices** with its match phrase, to approve or
  decline there, and marks **Devices** in the sidebar. The page also lists the join codes still valid.
- Select a computer to rename it, choose the accounts it may use, see its requests by tool, see what is
  wrong and how to fix it, or unlink it. Select an AI service to see which computers use it, and which of
  its accounts cannot be lent.
- Choose **List** to find a computer or group by name, filter by status and see which computers
  have limits on the accounts they can use. The address keeps your search and filters. Switch to
  **Map** to see the selected computer's connections. With more than eight computers, the map
  groups quieter ones together. Select that group to open the full list.
- On a device, **Link to your home** takes a join code or an address, and lists the homes pluxy finds. Once
  linked, the map shows the same computers as on your home, to look at but not change, without their
  accounts, keys or models. A home that gives a computer only chosen accounts does not show it the
  others, and an older pluxy at your home cannot. While your home cannot be reached, the page says
  what still works here and takes a new address.

On first launch in the [desktop app](desktop-app.md#where-pluxy-runs), choose **I already use pluxy**.
Choose **Use accounts from another computer** to start pluxy here and enter a join code or address.
To manage an existing pluxy without linking, choose **Connect by address**.

## Name a device

A device takes the name of its computer, or the one given with `pluxy link --name`. No two computers
of a home share a name: the second `macbook-air` becomes `macbook-air-2`. To give one another name,
rename it in Devices, or on your home:

```bash
pluxy device rename macbook-air-2 studio
```

## What a device gets from its home

### Accounts

Your home lends each device every sign-in and API key it holds that is turned on and whose provider can
lend it, unless you [choose which](#choose-what-a-device-gets). Accounts written in your home's config
file are not lent. The device gets a credential that can make calls but cannot renew itself; only the
home renews sign-ins, so a refresh token is never used in two places.

Lent accounts show as `from home` in `pluxy account list`, with the same public ID as on your home.
Turn one off on a device to pause it there. Your home and other devices can keep using it.
If your home stops sharing the account and later shares it again, the device remembers the
pause, even after a restart. The pause ends when you turn the account on, the timer runs out
or you unlink the device.

If you replace a sign-in under the same account ID, check its status on each device. Some
providers don’t identify the sign-in, so a replacement can inherit a local pause.
If your provider changes the details it uses to identify the account while sharing is off,
check the pause when sharing resumes. The device may treat it as a new account.

Sign in again, edit or remove a shared account on your home. Account settings travel as your
home has them, so a `base_url` or proxy only your home can reach does not work on the device.

### Providers

When a lent account's provider is not installed on the device, the device installs it by itself, at
your home's version, when the package comes with pluxy or the device sees it as
[verified](extensions.md#trust). That is so when it links, and when you later add an account of a new
provider to your home. A failed install is tried again after 15 seconds, then less and less often, up to every
10 minutes, and when the device reconnects.

A provider nobody has verified, such as one your home installed from a URL, waits for you at the device,
because it would run there as you. In **Devices** on the device, select **Look at them and install** to
see what each may do first, or run `pluxy link providers` there.

**Devices** on both computers shows how each missing provider gets on, and why one cannot be
installed. On your home, **Try again now** or `pluxy device providers <device>` asks the device to try at
once. Until its provider runs, the account shows `no_provider` on the device, and
the panel says it once for all the accounts it concerns.

Some accounts cannot be lent, such as an Antigravity sign-in with no Google Cloud project, or a
sign-in that needs signing in again. `pluxy device list` on your home lists them with the reason.

### Choose what a device gets

For a computer you trust less, or to keep work and personal accounts apart, choose its accounts on the
home before it links, so it never holds the others. On the Devices page, pick **Only some accounts**
as you add a computer, or **Only chosen** before you approve one. You can also
[change a linked computer’s access](#choose-accounts-for-one-computer) or use the command line.

```bash
pluxy device add --accounts work-claude                         # for each computer that joins with the code
pluxy device approve amber-otter-maple --accounts work-claude   # for a computer that asks
pluxy device accounts laptop work-claude,work-codex             # later: only these
pluxy device accounts laptop none
pluxy device accounts laptop all                                # every account the home can lend, now and later
```

Run `pluxy device show laptop` to check its group, accounts and tool keys first.
Saving with `pluxy device accounts` takes the computer out of its group and keeps its tool key
choices. When asked to confirm, press Enter to cancel or type `y` to leave the group and save.
With `--yes`, `--json` or input from a file or pipe, the command saves without asking.
To keep the computer in its group, [edit the group](#choose-accounts-for-a-group).

An account the device loses is removed there at once, or when it next connects. The command lists the
keys it had that keep working until you replace them at the provider. If you chose accounts by ID,
new accounts stay off until you add their IDs to the list.

Before approving, check **Devices** or run
`pluxy device list` to see which accounts the computer will get. If it replaces a linked computer,
approval keeps its account and tool key choices but leaves it outside the group. Choose a group
to use that group's choices instead. Use `--accounts all` to give it every
account your home lends or `--accounts none` to give it none. Removing the computer forgets its choice.
A new join code can also give it a different list.

Such a device also gets no trace of the other accounts: only the fallback chain steps, model names and
provider extensions that go with its accounts, and your home's keys without their labels. Your home takes
no accounts from it.

The choice covers what your home sends. A key of your home still works on your home itself, subject to
its own limits, for anyone who can reach your home. Give the tools on that computer a key made there (`pluxy key add`).

### Keys

The device accepts your home's allowed client keys and quota keys as well as its own. Your home sends only a
hash of each key, so the device cannot show the key itself. `pluxy key list` on the device lists the
home's keys as `from home`. Rename or remove them on your home; the device refuses to.

Agent keys are not shared.

### Accounts and keys with a limit

[Who may use an account](accounts.md#who-may-use-an-account) is set on your home and followed on every
device. A tool's name means that tool on any computer, so an account kept for Codex serves Codex on each
of them. A key's end and accounts count on the devices too, for the accounts your home lends: the key opens
none of the device's own accounts when it has a list.

A device whose pluxy is too old to follow a limit does not get what has one: your home does not send it
accounts with a rule or keys with an end or a list, and `pluxy devices` and Computers say how many it is
missing. Update pluxy there to get them. An account with a rule moves to a home only when your home can
follow it.

Do not go back to an older pluxy on a computer that holds such accounts or keys: it does not know the
limits and ignores them.

### Settings your home manages

| Setting | Owner on a device |
| --- | --- |
| `routing` (strategy, session affinity, retries, waits, cooldowns, timeouts, fallback chains) | Your home |
| Model names and exclusions (`model_alias` and `excluded_models` in `extensions.<id>` or a direct `extension` manifest) | Your home |
| Installed extensions, their versions, and which are turned on | Your home (extensions only the device has stay its own) |
| `client_keys`, `quota_keys` | Both: your home's work beside the device's |
| Everything else: `listen`, `tls`, `management_key`, `proxy_url`, `logs`, `usage`, `update`, `packages`, `tools`, `agent_keys`, `agent_pause`, prices, appearance | Device |

The device applies your home's settings on top of its own config file and never writes them into
it. Changing a managed setting on the device (`pluxy settings set routing.strategy=fill-first`,
`pluxy chain set`, `pluxy ext enable`, and the same in the panel, where such rows say "Managed on your home") is refused
with a message that names your home. Change it on your home and the device follows. The one exception:
you can install an extension your home runs and the device lacks. While your home is
offline, the device keeps routing with the last settings it applied.

The device runs the version of each extension your home runs. If it cannot get that version (for
example, a bundled extension while the two run different pluxy versions), it keeps its own and retries
every 10 minutes; update pluxy on one side so both match. `pluxy ext pin` stays the device's own
choice. When your home removes an extension, the device turns it off but keeps it installed. It stays on
while an account of the device's own uses it, and so does the add-on of a coding tool: disconnecting
Claude Code on your home leaves it connected on the device.

### Usage

The device sends your home one record per request with the model, account, tool key ID and label,
tokens, cost, timing and outcome. The device marks estimated costs and keeps the rates on the device.
The record leaves out prompts, replies, headers, key values
and client addresses. While your home is offline, the device keeps
up to 20,000 records to send when it reconnects. On your home, `pluxy usage --by device` and
`pluxy usage events --device <name>` read them. Request logs stay on the device.

If your home shares a client key that the device also has locally, each computer counts
the request under its own copy of that key. You can name the key differently on each computer.
If the home does not share that key with the device, both reports use the device’s key ID.
Check **Usage** on your home to see the combined activity and [spend limits](usage.md#what-stop-reserves).
Older devices can report their own key ID instead. Updating the device corrects future
requests. Existing history and records already waiting to be sent keep their original IDs.

To find the same request on the device, open it in **Requests** on your home. Copy the trace ID
below the computer’s name. On that computer, open **Requests** → **All requests** and paste the ID
into **Search requests**. Choose **Find in all requests** to search the history the device keeps.
If the device has an older version without that button, clear other filters and choose **Show older**
to search more rows.

In a terminal on your home, run `pluxy why <number>` with the request number shown there.
For a failed request from a linked computer, check what you share with it on your home.
Run `pluxy link status` and `pluxy models` on the linked computer to see what it can use now.
Use `pluxy history --trace <id>` there to find the same request. Request numbers can differ.

In the panel, the newest matching request opens. **Check for a log** looks for a separate file.
By default, pluxy keeps [request logs](usage.md#find-a-request) for recent failures at an account.

## While your home is offline

Your computer keeps trying to reconnect automatically. When the network is back, open **Devices**
on the linked computer and choose **Reconnect now** under **Cannot reach** to try your saved home
sooner. You don’t need a join code or another approval. The warning clears when your home is online.

A device keeps serving with the credentials it already has. When a lent token expires, or the
provider refuses it, the device asks your home for a new one. If none comes, the account shows
`waiting_for_home` and requests go to other accounts. A request that only such an account could
serve waits up to 9 seconds while your home may still answer, then gets a 503 with `Retry-After: 10` and
the code `waiting_for_home`.

After either computer slept, the device finds its home again within seconds of waking. A device whose
clock is wrong still uses the accounts it is lent; its log says by how much the two clocks differ.

On the device, run `pluxy link status` to check the connection (`online`, `connecting` or `offline`),
how long it has been that way, the last error and which accounts are still here. Even when the
connection is `online`, usage records may be waiting and routing changes can fail.

- **Usage here** counts records this device still holds while it waits for your home to confirm
  them, including records already sent. Zero means none are waiting here. Your home's history
  may still be incomplete. The count is unknown if the device can't read it or runs an older core.
- **Home routing** tells you whether this device applied your home's routing settings.
  **Last applied here** shows the last success on this link since pluxy started. You can see
  that time even if a newer change failed or your home is now offline. After a restart,
  **confirmed here** means your saved routing matched what your home sent when you reconnected.
  The device shows no new application time because it was already using those settings.

## When your home's address changes

A device remembers the address you gave, the addresses your home reports, and the last few that
worked, and tries all of them when it reconnects. If your home moved and none of them work, give the
new one:

```bash
pluxy link https://new-address:7589
```

On a linked device this keeps the link and only updates the address. If a different pluxy answers
there, nothing changes.

## Accounts you add on a device

By default, a linked device tries to send a new sign-in or API key to your home. Your home then
holds the account and lends it back to the device. Its sharing settings decide which other devices
receive it. While your home is offline or a move is blocked, the account works on the device alone.
Run `pluxy account list` to see why. The device tries again by itself.

To keep an account on the device, turn on **Keep on this computer** in **Add an account** before
starting sign-in or submitting an API key. Check the home name and connection below the switch.
For **Import from CLIProxyAPI**, the switch applies to every file you select together.

<img alt="Keep on this computer is on. Studio is online, but this account will stay on the device." src="../assets/screens/keep-here.webp" width="390">

On the command line, add the account with `--only-here`. You can change your mind later with
these commands.

```bash
pluxy account set <account> only_here=false   # send it to your home by itself
pluxy account set <account> only_here=true    # keep it here, if it has not gone yet
pluxy account move-to-home <account>          # move it now and say how that went
```

You can also choose **Move to your home** on the account's page. Accounts you had before
linking, accounts from a [whole CLIProxyAPI setup](switching-from-cliproxyapi.md) and accounts
that hadn’t moved when an earlier link ended stay on the device until you send them.

A move needs:

- your home online, letting this device have [every account](#choose-what-a-device-gets);
- the account turned on, with a sign-in that works;
- an `https` address, or plain `http` to this computer or an encrypted tailnet address, not to a home
  network;
- no setting that points at the device itself, such as a `base_url` of `localhost:11434`. Change it
  to an address your home can reach, or clear it.

If your home already has the same account, it keeps whichever sign-in is newer, so only one is ever
renewed.

If the move was sent but your home's answer was lost, the move is **pending**: the account shows
`moving`, is not renewed on the device, and the device sends the move again every 5 minutes and when it
next connects to that home. While a move is pending you cannot replace the account's API key; edits to
other settings can be lost when the move finishes, so check them on your home afterwards. A new sign-in
to the account, linking to another home, or taking over as home cancels a pending move. An account that
goes to your home by itself is then sent again with the new sign-in.

## Unlink

On your home, remove a device:

```bash
pluxy device remove <name or ID>
```

Your home revokes the link and tells an online device at once. An offline device may keep using
shared accounts until it contacts your home again. If you have the device, run `pluxy unlink`
there to stop using those accounts immediately.

If the join code the device used still works, pluxy revokes it too. The command lists the
lent accounts whose credentials still work after the device is gone (API keys, setup-tokens, and
long-lived tokens). Replace those at the provider, then in pluxy with
`pluxy account set <id> api_key=-`. Short-lived tokens expire by themselves.

On the device:

```bash
pluxy unlink
```

The device tells your home to forget it and goes back to standalone. It drops your home's accounts,
keys and settings at once, and its own settings apply again. If your home does not answer within 5
seconds, the device unlinks anyway, and your home lists it until you remove it there. `pluxy unlink`
also withdraws a request still waiting.

Unlinking leaves the device's own usage history in place. If you link directly back to the same home,
the device tries to send records it had never sent. If you link to another home first, the device
sets those records aside locally. It sends none of them to your new home and does not automatically
send them if you switch back.

## Move your home to another computer

Both computers must be on, and reach each other over `https` or an encrypted tailnet address: pluxy
does not send sign-ins over plain `http` on a local network. In **Devices**:

1. On the **new home**, select your old home on the map, then **Make this pluxy your home**
   and **It still works**. It unlinks and shows a join code. If it was already standalone,
   choose **Add a computer** instead.
2. Count the **old home** as one use of the code. The default code from **Add a computer**
   covers that move alone. To share all accounts with the old home and two other computers,
   for example, choose **Several computers**, enter **3** and choose **Make the command**.
3. On the **old home**, open **Move, back up or restore**, choose **Move your home** and
   paste the code. Review which computers will lose their links before you confirm.
4. On the **new home**, check that the sign-ins arrived in **Accounts**. For each computer
   that needs a fresh code, choose **Devices**, then **Add a computer**. Choose **Only some
   accounts** to limit access before the computer joins. The old access rules stay on the old home.
5. On each **other computer**, paste its code in **Devices**. You can use a shared code
   if it still has uses left. Keys made on this computer still work here. In **Tools**,
   replace any key from the old home that your tool uses with this computer’s pluxy.

In a terminal, run `pluxy device add --computers 3` on the new home for the example above.
Run `pluxy home move <code>` on the old home and `pluxy link <code>` on each other computer.
For a fresh code, run `pluxy device add` on the new home. Use `--accounts` to
[limit access](#choose-what-a-device-gets).

Without an encrypted way between the two, you can still move your home, and sign in again on the new one.

## Replace a home that is gone

Devices never renew lent sign-ins by themselves, even when your home is gone: providers that rotate
refresh tokens would sign the account out. So another computer has to become your home. In **Devices**
on that computer, choose **Make this pluxy your home**, then:

- **It is gone, and I have a copy of its sign-ins:** pick the copied folder. pluxy checks every record
  first and changes nothing if one is refused. It then unlinks from your old home and takes each sign-in
  as its own, under the same ID. If it stops partway, run it again. A sign-in your old home renewed
  after the copy was made asks for a new sign-in. The command is
  `pluxy home take-over <backup folder>`.
- **It is gone, and I have no copy:** pluxy unlinks, and **Devices** lists the accounts to sign in to
  again.

Restore the backup on just one computer. If the old home cannot answer, the new one waits for
you to choose **Keep this home** (`pluxy home keep`) before renewing the restored sign-ins.
Keep the old one off until you have updated pluxy there. Once you have chosen a home, use its
join code on the other computers.

To have a copy ready, open **Move, back up or restore** in **Devices** on your home: **Keep a copy of the sign-ins** shows the folder to
copy (`credentials` beside its config, unless `credentials_dir` says otherwise). Whoever has the copy
can use your accounts.

## What the other computers show meanwhile

| What happened | A linked computer shows | Do this on it |
| --- | --- | --- |
| Your home is away | **Cannot reach** your home. Its tools keep working until a sign-in runs out | Wait for it to reconnect or choose **Reconnect now** in **Devices** |
| Your home moved | **Your home moved**, with the name of the new one. Its tools have no lent accounts until it links | Paste your new home's join code |
| It was off while your home moved | Once it reconnects, it knows only that the old home unlinked it | Use local accounts or choose **Link to your home** in **Devices** and paste a fresh code from the home you want. In **Tools**, replace any keys from the old home |
| Your home is gone and another took its place | **Cannot reach** your old home | Paste your new home's join code there, then **Switch to your new home** |

### Switch a computer to the replacement home

If your home is temporarily offline, let it reconnect. Switch only when another computer has
taken its place. If the same computer has a new address, enter that address in **Devices**.

1. On the replacement home, check **Accounts**. In **Devices**, choose **Add a computer**.
   Choose **Only some accounts** to limit what this computer can use. Make a fresh join code
   for each computer.
2. On the computer that still shows **Cannot reach**, paste the new code in **Devices** and
   choose **Connect**. Check the old home’s name and the number of usage records waiting for
   it. Choose **Switch to your new home** to confirm, or **Cancel** to keep the existing link.
3. Check **Accounts** and **Tools**. The computer stops using accounts and tool keys from the
   old home. Replace any of those keys in your tools. Local accounts, local keys and request
   history stay on the computer. It won’t send the old home’s pending records to the new home.

Let active requests finish before switching if you want the old home to count them. A reply
already streaming can finish on this computer. The new home only counts requests started
after the switch. If your tool can no longer continue a conversation, start a new one.
An upload that would need to reserve spending on the new home can be refused. Check
[spend limits](usage.md#what-stop-reserves) before retrying it.

In a terminal, run `pluxy device add --accounts <ids>` on the replacement home. On a computer
still linked to the old home, run `pluxy link switch -`. Paste the code or the printed
`pluxy link` command and confirm. Use `--yes` to confirm in a script. If the computer is
already unlinked, run `pluxy link -` and paste just the code.

If the new home is unreachable or refuses the code, the old link stays in place. If the switch
was interrupted, check **Devices** or run `pluxy link status` before trying again. The new
home may already list this computer as offline. If it never connected, try the same code
again before it expires. If the code has ended, make a fresh one. If pluxy asks for an update,
update it on the computer you’re switching and keep the existing link until then.

## When the old home comes back

A linked computer that takes over tells the old home to stop renewing sign-ins. If the old home is
off, the new one keeps trying after you confirm the choice. You can still use an access token that
works while renewals are paused.

After a restart, the old home waits for the computers that had access to all its accounts to check
in. It also asks if one has been out of touch for 15 minutes or its clock looks wrong. A computer
with a restored backup and no such devices asks again after a restart. Check **Devices** or
`pluxy status` on the computer that paused.

- **Use the new home** if another computer took over. Paste its join code here
  (`pluxy home move <code>`). The new home keeps the more recent sign-in and lends it back.
- **Keep this home** (`pluxy home keep`) only if this is the one computer that should renew these
  sign-ins. Make sure any other copy stays stopped. Two disconnected copies cannot check each
  other's choice, and renewing on both can sign you out.

Update both computers before restoring. An older version may be unable to pause, or leave the home
without saying whether it took over. In that case pluxy may ask you to confirm the home even after
an ordinary unlink.

Settings, client keys, usage and [which accounts each device gets](#choose-what-a-device-gets) do not
move with your home. Your new home keeps its own, and lends every device every account until you choose
again. A tool that used a key made on your old home needs one from your new home, unless it runs on the
old home itself.

## Troubleshooting

- **Two computers with one core id.** Each pluxy's core id comes from `state/account-key`. Clones of
  one disk image share it, and the second cannot join while the first is online. Leave
  `state/account-key` out of images. A container that will not come back should run `pluxy unlink`
  when it stops.
- **A join code is refused as an address.** pluxy refuses text that looks like part of a join code
  where an address is expected, so a broken paste never leaks the code to a name server. Paste the
  whole code. A host name with capitals that looks like a code (such as `Adams-MacBook-Pro-14-inch`)
  works when typed in lower case.
- **A link file was damaged, for example by a full disk or a power cut.** Your home keeps a copy of its
  list of devices (`state/devices-copy.json`), and a device keeps a copy of its link
  (`state/home-link-copy.json`). Each puts a damaged file back from its copy when it starts, so every
  device stays linked with the accounts it may use. `pluxy status` and `pluxy glance` on your home say
  that it happened. If your home's list and its copy are both damaged, your home keeps the damaged file as
  `state/devices-damaged.json` and starts a new list. For two weeks it tells each device linked before
  that it lost its list, so the device keeps its link and says so in `pluxy link status`. Run
  `pluxy unlink` on that device, then link it again. Deleting `state/devices.json` unlinks every
  device.
- **Your home may not read `state/devices.json`,** for example because another user owns it. Your home
  answers every link call with 503 and refuses device commands, its devices keep trying, and
  `pluxy status` names the file to fix.
- **You went back to an older pluxy on your home.** A version that cannot limit a device to chosen
  accounts lends it every account for as long as it runs. The limits, names and join codes return
  when you update again.
- **Devices through the Tailscale share show `127.0.0.1`.** The share is a proxy on your home, and
  your home cannot tell the devices behind it apart. Their wrong keys also share one count, except
  where Tailscale runs as root.

How linking works on the wire, and every file each side keeps, is in
[internals/home-link.md](../internals/home-link.md). The management API calls behind these commands
are in [management-api.md](../reference/management-api.md#devices-and-network).
