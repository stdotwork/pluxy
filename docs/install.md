# Install pluxy from a release

To try pluxy before the first release, [build from source](../README.md#quick-start).
When a release is available, choose the download that matches your computer. Core includes
the web panel. The Linux desktop app connects to a core you run locally or on another computer.

Each GitHub release has a tag like `vX.Y.Z` or `vX.Y.Z-suffix`. It holds these downloads
for x86_64 (`amd64`) and aarch64 (`arm64`).

| File | What it is |
| --- | --- |
| `pluxy-<version>-linux-<amd64 or arm64>.tar.gz` | core: the `pluxy` program, its bundled packages (every provider and coding-tool add-on) and the notices. What `install.sh` installs |
| `pluxy-<version>-darwin-<amd64 or arm64>.tar.gz` | core for macOS, the same parts. What `install.sh` installs on a Mac. Only in releases built while macOS CI is on ([`docs/ci.md`](ci.md#macos-ci)) |
| `pluxy-<version>-windows-amd64.tar.gz` | core for Windows on x86_64, the same parts with `pluxy.exe`: see [Core on Windows](#core-on-windows) |
| `pluxy-app-<version>-linux-<amd64 or arm64>.AppImage`, `.deb`, `.rpm` | the desktop app, with its desktop entry and icons |
| `SHA256SUMS` and `SHA256SUMS.sig` | the SHA-256 of each core archive and desktop package, and the signature on that list |
| `install.sh` | the installer |

## Install core for your user

On Linux and macOS, the installer runs without administrator rights. On Windows,
[unpack the archive](#core-on-windows) instead.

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
is marked Latest. Set `version` to everything after the leading `v`, including any suffix. The example
installs `v1.2.3-beta.1`. For `v1.2.3`, set `version=1.2.3` instead.

```bash
version=1.2.3-beta.1
curl -fsSL "https://github.com/stdotwork/pluxy/releases/download/v${version}/install.sh" -o install.sh &&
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
walks through installing providers, signing in and connecting your coding tools.
See [guided setup](cli.md#pluxy-setup) or [send a first request with curl](first-request.md).

| Option | What it does |
| --- | --- |
| `--version <version>` | install `X.Y.Z` or `X.Y.Z-suffix` without the `v` prefix. Defaults to the release GitHub marks as Latest |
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

Running `install.sh` again works too. It downloads and checks the new release before replacing
the program folder. A failed download or check changes nothing. A successful reinstall removes
the copy it just replaced. If pluxy runs as a service, restart it with `pluxy service restart`.

If Ctrl+C, TERM or HUP interrupts a reinstall between the two folder moves, the installer
puts the old folder and its receipt back. Once the new folder is in place,
the existing command link points to the new program. Run the installer again with the same
folders to finish an interrupted install or create a missing link.

If the installer cannot restore the old folder, it prints its location. A forced kill can
also leave the old install in `.pluxy-core.XXXXXX/previous` in the data directory (the six
characters after the dot vary). To restore it by hand, first make sure no installer is running,
its `install.json` names your installation and there is no file, folder or link at `pluxy-core`.
Move that `previous` folder back to `pluxy-core`. Leave other attempts alone.

Run one installer at a time. Two installers started together for the same folders can both report
success while only one of the two installs ends up in place.

`pluxy uninstall` takes pluxy off the computer ([cli.md](cli.md#pluxy-uninstall)): after the
coding tools, extensions, service and data, it removes the link and the program folder that
`install.sh` placed, as `install.json` lists them, and nothing it did not place.

## Core on Windows

Download the Windows archive and [verify it](#check-a-download-by-hand). In PowerShell,
replace `<version>` with the version in the file name.

```powershell
tar -xf "pluxy-<version>-windows-amd64.tar.gz"
cd "pluxy-<version>-windows-amd64"
.\pluxy.exe setup
```

Keep `pluxy.exe`, `bundled` and the notices together. [Update](cli.md#pluxy-update) replaces
the files in this folder and keeps the old version in `previous`. [Uninstall](cli.md#pluxy-uninstall)
removes `previous` and leaves the unpacked folder for you to delete.

## The desktop app

Choose a Linux package for your architecture and [verify it](#check-a-download-by-hand).
Install the file you downloaded, using its full name in place of the example.

| System | Command |
| --- | --- |
| Debian or Ubuntu | `sudo apt install ./pluxy-app-<version>-linux-amd64.deb` |
| Fedora | `sudo dnf install ./pluxy-app-<version>-linux-amd64.rpm` |
| openSUSE | `sudo zypper install ./pluxy-app-<version>-linux-amd64.rpm` |
| Other Linux distributions | Make the AppImage executable with `chmod +x`, then run it. |

The app needs WebKitGTK 4.1, GTK 3 and the Ayatana AppIndicator library. The package
manager installs these dependencies for the `.deb` and `.rpm` packages. Open pluxy and
connect to your running core. To update the app, verify and install the new package.

## Check a download by hand

Download `SHA256SUMS` and `SHA256SUMS.sig` from the same release as the archive or desktop
package. Put all three files in one folder. You also need minisign and the release public key.
Save these two lines as `pluxy-release.pub`. Replace the second line with the value of
`release_public_key` from a trusted copy of `install.sh`, without the quotes.

```text
untrusted comment: pluxy release key
<release public key>
```

In that folder, verify the signature on the checksum list first.

```bash
minisign -V -p pluxy-release.pub -m SHA256SUMS -x SHA256SUMS.sig
```

Stop if verification fails. Otherwise, check the file itself.

- **Linux.** Run `sha256sum --check --ignore-missing SHA256SUMS`. Check that the exact file
  you plan to install appears with `OK`.
- **macOS.** Run `shasum -a 256 <file>` and compare the result with that file's line in `SHA256SUMS`.
- **Windows.** Run `Get-FileHash -Algorithm SHA256 <file>` in PowerShell and compare the result
  with that file's line in `SHA256SUMS`.

Only install a file whose checksum matches.

## For maintainers: the release key

A tag `vX.Y.Z` or `vX.Y.Z-suffix` runs `release.yml`, which builds the downloads above
and uploads them to that tag's release. The workflow creates releases without marking them Latest
and marks tags with a suffix as prereleases. It signs `SHA256SUMS` with the key in the repository secret
`PLUXY_RELEASE_SIGNING_KEY` and stops, uploading nothing, when the secret is not set or is not the key
whose public half `install.sh` holds.

To make a signing key, run `go run ./cmd/pluxy-pack -keygen <path>` from the repository root with a path
outside the checkout. Keep both lines of `<path>.key` in the repository secret. Copy **only
the second line of `<path>.pub`** into both places that check a release.

- Set `release_public_key` in [install.sh](../install.sh) for new installs.
- Set `ReleaseKey` in [the updater](../internal/selfupdate/release.go) for `pluxy update`.

From the repository root, run `go test -count=1 -run '^TestReleaseKeyIsTheInstallers$' ./internal/selfupdate`
to check that the two values match. This check also passes when both are empty.
[Rehearsing the install](ci.md#test-the-installer-locally) uses a temporary key.
