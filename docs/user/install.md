# Install pluxy

pluxy has two parts: core, the `pluxy` program that runs the proxy and serves the web panel, and an
optional Linux [desktop app](desktop-app.md), which brings a core of its own and can also manage one
elsewhere. Install one or the other on a computer. To run pluxy before the first release, [build it from source](../../README.md#quick-start).

## Downloads

Each [GitHub release](https://github.com/stdotwork/pluxy/releases) has a tag like `vX.Y.Z` or
`vX.Y.Z-suffix` and holds these files, for x86_64 (`amd64`) and aarch64 (`arm64`):

| File | What it is |
| --- | --- |
| `pluxy-<version>-linux-<arch>.tar.gz` | Core for Linux: the `pluxy` program, its bundled packages (every provider and coding-tool add-on) and the licence notices. |
| `pluxy-<version>-darwin-<arch>.tar.gz` | Core for macOS. Some releases have no macOS build. |
| `pluxy-<version>-windows-amd64.tar.gz` | Core for Windows on x86_64, with `pluxy.exe`. |
| `pluxy-app-<version>-linux-<arch>.AppImage`, `.deb`, `.rpm` | The desktop app. |
| `SHA256SUMS`, `SHA256SUMS.sig` | The SHA-256 of each archive and package, and the signature on that list. |
| `install.sh` | The installer for Linux and macOS. |

## Install core on Linux or macOS

You need `curl`, `tar`, `sha256sum` or `shasum`, and either `minisign` or OpenSSL 3 to check the
signature. macOS's own `openssl` cannot check it, so install minisign first
(`brew install minisign`).

Install the release GitHub marks as **Latest**:

```bash
curl -fsSL https://github.com/stdotwork/pluxy/releases/latest/download/install.sh -o install.sh && sh install.sh
```

To install a prerelease or another version, set `version` to its tag without the leading `v`
(`v1.2.3` is `version=1.2.3`):

```bash
version=1.2.3-beta.1
curl -fsSL "https://github.com/stdotwork/pluxy/releases/download/v${version}/install.sh" -o install.sh &&
  sh install.sh --version "$version"
```

The installer needs no administrator rights and refuses to run as root unless you name both
folders. It downloads the archive and `SHA256SUMS`, and stops unless the list is signed by the
release key built into the script and the archive matches it. It checks that the program runs and
reports the version asked for, then places:

| Where | What |
| --- | --- |
| `~/.local/share/pluxy-core/` (`$XDG_DATA_HOME/pluxy-core`) | The program, `bundled/`, the notices and `install.json`, the list of what it placed. |
| `~/.local/bin/pluxy` (`$XDG_BIN_HOME/pluxy`) | A link to the program. |

It changes no shell startup file. When `~/.local/bin` is not on your `PATH`, it prints the line to
add. It never replaces a `pluxy` it did not place. At the end it offers to run pluxy as a
[background service](background-service.md).

| Option | What it does |
| --- | --- |
| `--version <version>` | Install this version (`X.Y.Z` or `X.Y.Z-suffix`). Default: the release marked Latest. |
| `--bin-dir <folder>`, `--data-dir <folder>` | Put the link and the program elsewhere. |
| `--service`, `--no-service` | Install the background service at the end, or don't. With neither, it asks on a terminal unless the service is installed already. |
| `--yes` | Ask nothing. |
| `--base-url <url>` | Download `<url>/<file>` instead of from the release, for a mirror. |
| `--public-key <key>` | Check against this release key (a `.pub` file, or its second line). |

## Install core on Windows

Download the Windows archive and [verify it](#verify-a-download-by-hand). In PowerShell, with the
version from the file name:

```powershell
tar -xf "pluxy-<version>-windows-amd64.tar.gz"
cd "pluxy-<version>-windows-amd64"
.\pluxy.exe setup
```

Keep `pluxy.exe`, `bundled` and the notices together in that folder.

## Set up pluxy

Run guided setup:

```bash
pluxy setup
```

On a new computer, choose how to get your accounts. Setup starts pluxy here if needed, as a
[background service](background-service.md) where the system has a service manager.

- **Sign in on this computer** takes you through the steps below.
- **Use accounts from another computer** links this computer to your [home](devices.md). Make
  sure your home is [reachable](devices.md#before-you-start), then run `pluxy device add` there.
  Paste the private join code or the whole `pluxy link` command into setup here. You can also enter
  your home's address or press Enter to search. In that case, [check the match phrase and approve
  the request](devices.md#link-by-approving-a-request) on your home. Type `back` at the prompt to
  change your choice. Once linked, setup goes straight to **Tools** and **Done**. If an account is
  ready, you can send a test message. It uses that account’s quota.
- **Manage another computer without linking** shows how to run commands against that computer.
  This option appears when pluxy is stopped and leaves it stopped.

When you sign in here, setup asks about each step.

1. **Found**: what it found on this computer: coding tools, their sign-ins, a CLIProxyAPI setup.
2. **Switch**: only when it found CLIProxyAPI. See
   [Switching from CLIProxyAPI](switching-from-cliproxyapi.md).
3. **Install**: the providers to install, with the suggested ones ticked.
4. **Accounts**: a sign-in for each installed provider. See [Accounts](accounts.md).
5. **Tools**: connecting each coding tool it found. See [Coding tools](coding-tools.md).
6. **Done**: a summary, a first message through pluxy to see that it works, and what to do next.

Answer `s` to skip a step for good. Running `pluxy setup` again continues where it stopped.

### Open the web panel

```bash
pluxy panel
```

This opens the panel in your browser, already signed in. Without a
desktop, or with `--print`, it prints the sign-in link instead. The link works once, for a minute, in a
browser on the same computer. On a server you reach over SSH, it first shows
[the command that brings the panel to your own browser](remote-access.md#over-ssh).

In **Setup**, choose **Add** beside your service to sign in here. If your accounts are already
in pluxy on another computer, choose **Use accounts from another computer** instead. Enter the
[join code or address](devices.md#connect-a-second-computer) in **Setup**. If no accounts appear
after you link, [share an account from home](devices.md#choose-accounts-for-one-computer).

Once an account is ready, select **Choose tools**, then **Connect** beside your coding tool.
Select **Check connection** to test the settings. pluxy can send a short message for each
connected tool or ask you to send one yourself. Your service may charge for a test.
To finish without testing, select **Done**, then **Go to Overview**.

If the scan fails, choose **Look again**. If your tool isn’t listed, choose **Set up another tool by
hand** and [copy the settings into your tool](coding-tools.md#if-your-tool-is-missing-from-tools).
Choose **Back to setup** to continue. If you closed the panel during setup, reopen it to pick up at
the first step you haven’t completed or skipped.

To [open the panel from another computer](remote-access.md), you need the management key. pluxy prints
it once, the first time core starts on a terminal. `pluxy key rotate-management --show-key` makes a new
one.

For scripts and coding agents, `pluxy setup --yes` takes every step that needs no person and lists
the commands for the rest, such as the `pluxy account add` command for each sign-in. Run them, then
`pluxy setup --yes` again. It exits 7 while a step waits for a person. `--pick`, `--tool` and `--cpa`
choose the providers, the tools and what to do with a CLIProxyAPI setup, and `--json` prints a report
of each step and the commands to run next.

To try one request without setting up a coding tool, see
[Send a first request](first-request.md).

## Install the desktop app

Download the Linux package for your architecture, [verify it](#verify-a-download-by-hand), and
install it:

| System | Command |
| --- | --- |
| Debian, Ubuntu | `sudo apt install ./pluxy-app-<version>-linux-amd64.deb` |
| Fedora | `sudo dnf install ./pluxy-app-<version>-linux-amd64.rpm` |
| openSUSE | `sudo zypper install ./pluxy-app-<version>-linux-amd64.rpm` |
| Other | `chmod +x` the AppImage, then run it. |

The app needs WebKitGTK 4.1, GTK 3 and the Ayatana AppIndicator library; the `.deb` and `.rpm`
packages pull them in. Open the app: it has a core inside and sets it up, or connects to one you have. To update it, install the new
package the same way.

## Verify a download by hand

You need minisign and the release public key. Save this as `pluxy-release.pub`, replacing the second
line with the value of `release_public_key` from a trusted copy of `install.sh`, without quotes:

```text
untrusted comment: pluxy release key
<release public key>
```

Put `SHA256SUMS` and `SHA256SUMS.sig` from the same release in the folder with the file, and check
the signature on the list:

```bash
minisign -V -p pluxy-release.pub -m SHA256SUMS -x SHA256SUMS.sig
```

Stop if it fails. Otherwise, check the file:

- **Linux**: `sha256sum --check --ignore-missing SHA256SUMS`, and look for `OK` beside your file.
- **macOS**: `shasum -a 256 <file>`, and compare with the file's line in `SHA256SUMS`.
- **Windows**: `Get-FileHash -Algorithm SHA256 <file>` in PowerShell, and compare.

## Update pluxy

```bash
pluxy update --check
pluxy update
```

`pluxy update` downloads the latest release, checks it against the release key as `install.sh`
does, replaces the program and its bundled packages, and restarts core into the new version once
the requests it is serving have finished (it waits up to 2 minutes). Your config, sign-ins, usage
and installed extensions stay. The files it replaced are kept in `previous/`, and
`pluxy update --rollback` puts them back.

If the new version stops within its first minute, the next start goes back to the earlier version by
itself, and `pluxy status` says why.

pluxy updates itself only when it was installed by `install.sh` or unpacked from a release archive.
A source build, a package manager's install, the desktop app's core and a container are updated the
way they were installed. For a source build, put the new `pluxy` and `bundled` where the old ones were,
then run `pluxy restart`: core restarts into the new program once running requests have finished.

On Windows, a core run by the background service restarts into the new version. A core started any
other way keeps running the old version until you stop it and start it again.

Core checks once a day whether a new release is out and logs it. It installs nothing by itself. Turn
the check off with `pluxy settings set update.check=false`.

Running `install.sh` again replaces the program folder and keeps no earlier version. If the installer
finds an extra file beside the program, it stops and names the file. Move it outside `pluxy-core`
and run the installer again. If pluxy runs as a service, restart it afterwards with
`pluxy service restart`. Run one installer at a time.

An installer stopped during the swap puts the earlier version back, or prints where it is. After a
forced kill, the earlier version may be in `.pluxy-core.XXXXXX/previous` beside `pluxy-core`, with
other characters for the `X`s. When `pluxy-core` is gone, move that `previous` folder to its place.

## Uninstall pluxy

```bash
pluxy uninstall
```

It lists what it will do and asks first. In order, it stops sharing core on your tailnet, puts each
coding tool's settings back as they were, removes the extensions, stops pluxy and removes its
background service, deletes the config, sign-ins, usage and logs, and removes the program and link
`install.sh` placed. Before deleting your data it asks again; `--keep-data` keeps it for a later
install. If a step fails, it stops there and says what to do; run it again afterwards. Agent tools it
cannot take out of a coding tool's file do not stop it: it lists the file and how to take them out by
hand.

On Windows it removes `previous` and leaves the unpacked folder for you to delete. It never removes
the desktop app or the core the app runs.
