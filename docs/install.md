# Install pluxy from a release

How to put pluxy on a Linux computer or a Mac from a release, with nothing to build and no administrator
rights, and how to update and remove it; and how to run core on Windows from a release. To build pluxy from source, use the quick start in the
[README](../README.md#quick-start).

Each GitHub release has a tag like `next-vX.Y.Z` or `next-vX.Y.Z-suffix`. It holds these downloads
for x86_64 (`amd64`) and aarch64 (`arm64`).

| File | What it is |
| --- | --- |
| `pluxy-<version>-linux-<amd64 or arm64>.tar.gz` | core: the `pluxy` program, its bundled packages (every provider and coding-tool add-on) and the notices. What `install.sh` installs |
| `pluxy-<version>-darwin-<amd64 or arm64>.tar.gz` | core for macOS, the same parts. What `install.sh` installs on a Mac. Only in releases built while macOS CI is on ([`docs/ci.md`](ci.md#macos-ci)) |
| `pluxy-<version>-windows-amd64.tar.gz` | core for Windows on x86_64, the same parts with `pluxy.exe`: see [Core on Windows](#core-on-windows) |
| `pluxy-app-<version>-linux-<amd64 or arm64>.AppImage`, `.deb`, `.rpm` | the desktop app, with its desktop entry and icons |
| `SHA256SUMS` and `SHA256SUMS.sig` | the SHA-256 of each download above, and its signature |
| `install.sh` | the installer |

## Install core for your user

You need `curl`, `tar`, `sha256sum` (or `shasum`), and `minisign` or OpenSSL 3 or newer to check the signature.
macOS comes with `curl`, `tar` and `shasum`, but its `openssl` cannot check this signature: install
`minisign` first (`brew install minisign`).

Use these commands for the stable release GitHub marks as **Latest**.

```bash
curl -fsSL https://github.com/stdotwork/pluxy/releases/latest/download/install.sh -o install.sh &&
  sh install.sh
```

For a prerelease or a stable release that isn't Latest, choose its tag on the
[Releases page](https://github.com/stdotwork/pluxy/releases). This also works when no release
is marked Latest. Set `version` to everything after `next-v`, including any suffix. The example
installs `next-v1.2.3-beta.1`. For `next-v1.2.3`, set `version=1.2.3` instead.

```bash
version=1.2.3-beta.1
curl -fsSL "https://github.com/stdotwork/pluxy/releases/download/next-v${version}/install.sh" -o install.sh &&
  sh install.sh --version "$version"
```

This downloads the installer from the same tag as the archive. Without `--version`, even a
tagged installer asks GitHub for Latest.

`install.sh` finds your architecture, downloads the archive and `SHA256SUMS` with its signature, and
refuses to go on unless the signature is by the release key built into the script and the archive
matches the signed SHA-256. It unpacks the archive, checks that the program runs on this computer
and reports the version it was asked for, and only then puts files in place:

| Where | What |
| --- | --- |
| `~/.local/share/pluxy-core/` (`$XDG_DATA_HOME/pluxy-core`) | the `pluxy` program, `bundled/`, the notices and `install.json`, which lists what the script placed |
| `~/.local/bin/pluxy` (`$XDG_BIN_HOME/pluxy`) | a link to that program |

It writes no other file and changes no shell startup file: when `~/.local/bin` is not on your
`PATH` it prints the line to add. It never asks for `sudo`, and refuses to run as root unless you
name both folders. It will not replace a `pluxy` it did not place. Then run `pluxy setup`, which
walks through installing providers, signing in and connecting your coding tools
([cli.md](cli.md#pluxy-setup)).

| Option | What it does |
| --- | --- |
| `--version <version>` | install `X.Y.Z` or `X.Y.Z-suffix` without the `next-v` prefix. Defaults to the release GitHub marks as Latest |
| `--bin-dir <folder>`, `--data-dir <folder>` | put the link and the program elsewhere |
| `--service`, `--no-service` | run [`pluxy service install`](cli.md#pluxy-service-install) at the end, or never; with neither, a terminal is asked, unless the service is installed already, and anything else says no |
| `--yes` | ask nothing |
| `--base-url <url>` | download `<url>/<file>` instead of the release's files, for a mirror |
| `--public-key <key>` | check against this release key (a `.pub` file, or its second line) instead of the script's |

## Update and uninstall

`pluxy update` updates pluxy to the release GitHub marks latest ([cli.md](cli.md#pluxy-update)). It
checks the release the same way `install.sh` does, against the same key, replaces the program, its
bundled packages and the notices in `~/.local/share/pluxy-core/`, and keeps the files it replaced in
`previous/` there, so `pluxy update --rollback` puts them back. A running core restarts into the new
version by itself once the requests it serves have finished; the config, sign-ins, usage and
installed extensions stay as they are. `pluxy update --check` only says whether a newer pluxy is out,
and core checks that once a day while `update.check` is on ([config.md](config.md#update)).

Running `install.sh` again works too: it downloads and checks the new release, then swaps the
program folder in one step, so a failed download or check changes nothing, and keeps no earlier
version. If pluxy runs as a service, restart it with `pluxy service restart`.

`pluxy uninstall` takes pluxy off the computer ([cli.md](cli.md#pluxy-uninstall)): after the
coding tools, extensions, service and data, it removes the link and the program folder that
`install.sh` placed, as `install.json` lists them, and nothing it did not place.

## Core on Windows

`install.sh` is for Linux. On Windows, check the archive and its signature as [Check a download by hand](#check-a-download-by-hand) shows (in PowerShell, `Get-FileHash -Algorithm SHA256 <file>` prints the SHA-256 to compare with the archive's line in `SHA256SUMS`), then unpack it
where you want pluxy to live, for example with `tar -xf pluxy-<version>-windows-amd64.tar.gz` in a
terminal. That gives the folder `pluxy-<version>-windows-amd64`, holding `pluxy.exe`, `bundled\` and
the notices. Run `pluxy.exe setup` from it. `pluxy update` updates this folder in place and keeps
the version it replaced in `previous\` there ([cli.md](cli.md#pluxy-update)); `pluxy uninstall`
removes `previous\` and leaves the folder for you to delete. The desktop app's setup program installs
into `%LOCALAPPDATA%\Programs\pluxy` and carries its own core, so it needs none of this.

## The desktop app

Download the file for your system from the release and check it against `SHA256SUMS`:

```bash
sha256sum --check --ignore-missing SHA256SUMS
```

- Debian and Ubuntu: `sudo apt install ./pluxy-app-<version>-linux-amd64.deb`
- Fedora and openSUSE: `sudo dnf install ./pluxy-app-<version>-linux-amd64.rpm`
- Any other system: make the AppImage executable (`chmod +x`) and run it.

The packages install the desktop entry `pluxy` and its icons, and need WebKitGTK 4.1, GTK 3 and the
Ayatana AppIndicator library, which the package managers fetch. The app does not carry a core: it
connects to one on this computer (the one `install.sh` put there) or on another.

## Check a download by hand

```bash
sha256sum --check --ignore-missing SHA256SUMS
minisign -V -p pluxy-release.pub -m SHA256SUMS
```

`pluxy-release.pub` holds two lines: a comment line that starts `untrusted comment:` and the key in
`install.sh` (`release_public_key`). The signature is minisign's, by the key `pluxy-pack -keygen`
makes ([protocol.md](protocol.md#signed-indexes)).

## For maintainers: the release key

A tag `next-vX.Y.Z` or `next-vX.Y.Z-suffix` runs `next-release.yml`, which builds the downloads above
and uploads them to that tag's release. The workflow creates releases without marking them Latest
and marks tags with a suffix as prereleases. It signs `SHA256SUMS` with the key in the repository secret
`PLUXY_RELEASE_SIGNING_KEY` and stops, uploading nothing, when the secret is not set or is not the key
whose public half `install.sh` holds. To make the key, run `go run ./cmd/pluxy-pack -keygen
<path>` in `next/`: keep `<path>.key` (its two lines) in that secret, and put the second line of
`<path>.pub` between the quotes of `release_public_key` in `install.sh`.
