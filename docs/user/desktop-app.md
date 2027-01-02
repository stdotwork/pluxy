# The desktop app

The app shows the same pages as the web panel, plus a page for each coding tool, and keeps pluxy a
click away in the system tray. It is optional: core, the `pluxy` program, does the work.

[Install the app](install.md#install-the-desktop-app) from a release, or
[build it yourself](../../desktop/README.md#the-local-build). It comes with a core inside, so there is
nothing else to install.

## Where pluxy runs

On first launch, the app asks where pluxy should run:

- **Set up pluxy on this computer.** The app starts and stops a core of its own. Add an AI account
  and connect your coding tools. **Check connection** can send one test per connected tool.
  For a Claude subscription, setup waits for your first message from the tool or for you to press
  **Send a test for me**. Tests can use quota or cost money. To finish without testing, select
  **Done**, then **Go to Overview**.
- **I already use pluxy.** Choose how you want to use it.
  - **Use accounts from another computer** links this computer to [that home](devices.md), so your tools
    here use its accounts.
  - **Connect by address** lets you manage pluxy on this computer or another one. Enter its address,
    such as `localhost:7589`, or look on your Tailscale network. The app asks for a management key
    if it needs one. A different computer must allow [remote management](remote-access.md). If you
    made the certificate yourself, you can choose the certificate authority file here.

Change it later in Settings. Over plain `http` that Tailscale does not carry, the app warns that
others on the network could read the key, and asks whether you trust the network.

When you connect by address, check the computer and port at the top of **History & logs**
before changing what it records. The same address appears in other settings for that copy
of pluxy. **Hide names** masks the computer name. It leaves the port visible and **Copy**
still copies the full address.

**Switch to this computer** makes the app manage its own copy. A separately started pluxy
keeps running, even if it’s on this computer too. Tools pointed directly at that address
keep using it. To move a tool to the app’s copy, reconnect it in **Tools**.

### Look at your home from a device

When the pluxy in the app is a [device](devices.md) of your home, the switcher at the top of the sidebar
offers **This device** and **Your home, \<name>**. That shows your home's pages in the app, while this
computer's pluxy keeps running. The app asks for your home's management key the first time. It always
opens on This device.

## Keep it running

Settings has these switches:

- **Keep pluxy running when the app is closed** runs the app's core as a
  [background service](background-service.md), so your coding tools keep working. A computer runs only
  one background pluxy.
- **Start pluxy with the app** starts the core when the app opens.
- **Open at sign-in** opens the app when you sign in, and **Start in the tray** keeps its window
  closed then, even when you connect to a separate pluxy. If the computer has no tray, the window
  opens so you can still reach the app. Opening the app yourself always shows the window.

The tray menu shows what needs you on the computer you're viewing. For each provider, it shows
the limit with the least quota left across its accounts.
Choose **Refresh now** for the latest figures. Select the account count to see just the accounts
that need you.

On Linux, **Quick view** shows the computer, its running requests and the tightest limit on each
account. You can turn an account off or back on here. Press Escape to close Quick view.

Closing the window normally leaves the app in the tray. Choose **Quit** to exit the app.
**Quit (stops pluxy)** also stops the copy it runs. A separate pluxy or a background service
keeps running.

## Notifications

On Linux and Windows, the app can notify you of these changes while you work in another window.

- A limit has 10% or less left, or it is used up.
- An account is signed out.
- A computer asks to [link](devices.md) to this pluxy.
- A provider stops answering.

Things with the same cause are one message, and what was already so when the app started is not
repeated. Each message names the computer it came from. Select the message to open its page.
If you've switched computers, pluxy asks you to switch back. Turn off messages in Settings
with **Notifications**.

## Where the config is

The app's core has its own config, `dev.pluxy.desktop/core/config.json` in your user data folder. When
there is no other pluxy, `pluxy` commands use it.

## When pluxy does not start

If the app's pluxy cannot read its settings or another program took its port, the app says which, with
one button that [repairs it](background-service.md#when-pluxy-does-not-start).

If you connect to a separate pluxy and it stops answering, check the address and start pluxy
where it runs. Select **Try again** to reconnect. Choose **Change where pluxy runs** if it moved.

## Your management key

The app needs no key for the core it runs itself, nor for one on this computer whose config it finds in
pluxy's home or through pluxy's background service. For another core, or your home, the key goes to the
system keyring (Secret Service, Keychain or Credential Manager) if you ask the app to keep it. Where
there is no keyring, the app keeps it in its own `connection.json`, readable only by you, and says so.

## Update

Open **Settings**, then **Updates** and **Versions**, to check which versions you have.
For a release build, install the new app package by hand.

If the app runs pluxy, **Versions of pluxy on this computer** lists installed versions and any
versions offered by your signed release list. Switching versions restarts pluxy. If an update fails,
check the version marked **Running** before deciding whether to go back. Choose the previous version
and confirm the change in the window that opens.

Update a separately installed core with [`pluxy update`](install.md#update-pluxy).

## Remove

**Settings, General, Remove pluxy from this computer** disconnects your coding tools, stops the app's
core and its background service, and deletes the app's data and the keys it kept. **Keep my sign-ins
and settings** leaves those for a later install. A core the app only connects to is left alone.
