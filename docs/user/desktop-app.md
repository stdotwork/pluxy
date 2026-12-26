# The desktop app

The app shows the same pages as the web panel, plus a page for each coding tool, and keeps pluxy a
click away in the system tray. It is optional: core, the `pluxy` program, does the work.

[Install the app](install.md#install-the-desktop-app) from a release, or
[build it yourself](../../desktop/README.md#the-local-build). It comes with a core inside, so there is
nothing else to install.

## Where pluxy runs

On first launch, the app asks where pluxy should run:

- **Set up pluxy on this computer.** The app starts and stops a core of its own, then asks for an AI
  account, connects your coding tools and sends a test message through each. It does not send test
  messages on a Claude subscription by itself: for those, setup waits for your first message from the
  tool, or for you to press **Send a test for me**.
- **I already have pluxy on another computer.** Then choose one:
  - **Use its accounts on this computer** links this computer to [that home](devices.md), so your tools
    here use its accounts.
  - **Only manage it from here** connects with that core's address and its management key. That core must
    allow [management from other computers](remote-access.md). The app can look for one on your Tailscale
    network, and takes the certificate authority file of a certificate you made yourself.

Change it later in Settings. Over plain `http` that Tailscale does not carry, the app warns that
others on the network could read the key, and asks whether you trust the network.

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
  closed then.

The tray icon's menu says whether pluxy runs, what needs you and how much is left of your limits.

## Notifications

On Linux, while the app runs, also from the tray, it tells you when:

- a limit has 10% or less left, and when it is used up;
- an account is signed out;
- a computer asks to [link](devices.md) to this pluxy;
- a provider stops answering.

Things with the same cause are one message, and what was already so when the app started is not
repeated. Selecting a message opens the page it is about. Turn them off in Settings with
**Notifications**.

## Where the config is

The app's core has its own config, `dev.pluxy.desktop/core/config.json` in your user data folder. When
there is no other pluxy, `pluxy` commands use it.

## When pluxy does not start

If the app's pluxy cannot read its settings or another program took its port, the app says which, with
one button that [repairs it](background-service.md#when-pluxy-does-not-start).

## Your management key

The app needs no key for the core it runs itself, nor for one on this computer whose config it finds in
pluxy's home or through pluxy's background service. For another core, or your home, the key goes to the
system keyring (Secret Service, Keychain or Credential Manager) if you ask the app to keep it. Where
there is no keyring, the app keeps it in its own `connection.json`, readable only by you, and says so.

## Update

Release apps do not update themselves yet: install the new package by hand. The core you installed
separately updates with [`pluxy update`](install.md#update-pluxy).

## Remove

**Settings, General, Remove pluxy from this computer** disconnects your coding tools, stops the app's
core and its background service, and deletes the app's data and the keys it kept. **Keep my sign-ins
and settings** leaves those for a later install. A core the app only connects to is left alone.
