# The desktop app

The app shows the same pages as the web panel, plus a page for each coding tool, and keeps pluxy a
click away in the system tray. It is optional: core, the `pluxy` program, does the work.

[Install the app](install.md#install-the-desktop-app) from a release, or
[build it with a core inside](../../desktop/README.md#the-local-build). The release packages carry no
core, so [install core](install.md) too.

## Where pluxy runs

On first launch, the app asks where pluxy should run:

- **On this computer.** The app starts and stops a core of its own.
- **On another computer.** Connect with that core's address and its management key. That core must
  allow [management from other computers](remote-access.md). The app can look for one on your Tailscale
  network, and takes the certificate authority file of a certificate you made yourself.
- **On this computer, as a device of my home.** This computer uses the accounts of
  [your home](devices.md).

Change it later in Settings. Over plain `http` that Tailscale does not carry, the app warns that
others on the network could read the key, and asks whether you trust the network.

### Look at your home from a device

When the pluxy in the app is a [device](devices.md) of your home, the switcher at the top of the sidebar
offers **This device** and **Home · \<name>**. Home shows the home's pages in the app, while this
computer's pluxy keeps running. The app asks for the home's management key the first time. It always
opens on This device.

## Keep it running

Settings has these switches:

- **Keep pluxy running when the app is closed** runs the app's core as a
  [background service](background-service.md), so your coding tools keep working. A computer runs only
  one background pluxy.
- **Start pluxy with the app** starts the core when the app opens.
- **Open at sign-in** opens the app when you sign in, and **Start in the tray** keeps its window
  closed then.

The app's core has its own config, `dev.pluxy.desktop/core/config.json` in your user data folder. When
there is no other pluxy, `pluxy` commands use it.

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
