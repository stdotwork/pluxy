# pluxy desktop app

The desktop app is the UI kit's second build ([`../ui`](../ui/README.md)) in a Tauri 2 window, with a
tray icon. It shows core's pages as the web panel does and adds its own: the first launch, the
connection page and the coding-tool pages. It either runs a core of its own or connects to one on
this computer or another. The user guide is [desktop-app.md](../docs/user/desktop-app.md).

| Folder or file | What it holds |
| --- | --- |
| `src/` | The window: the app's host (`host.ts`), first launch and connection pages, and the coding-tool pages |
| `src-tauri/` | The native side: commands, the connection to core, the app's own core, extension page webviews, the add-ons, the updater and the tray |
| `page/` | The document an extension page's webview loads |
| `app-host/` | Where the app's package contract is defined ([README](app-host/README.md)) |
| `native/` | The native test (`run.ts`), its sessions and fixtures |
| `tests/` | The window's unit tests |
| `package.ts` | The package commands |
| `core-release.json` | The core version a packaged app comes with |

A new Tauri command goes in `src-tauri/src/command_names.rs`, `generate_handler!` in
`src-tauri/src/lib.rs` and `src-tauri/capabilities/main.json`; unit tests check the three agree.

## Build and test

Use Bun `1.4.3`, Go, and Rust 1.90 or newer (1.92 for the Rust tests on Linux). Linux builds also
need the WebKitGTK 4.1 and libayatana-appindicator development packages. The app builds the kit from
`../ui`, so install that first. Run these from this folder, with a temporary HOME for the tests:

```bash
(cd ../ui && bun install --frozen-lockfile)
bun install --frozen-lockfile
bun run check          # tsc --noEmit
bun run lint           # Biome
bun run test           # unit tests
bun run build          # the window, into dist/, which the native build embeds
cd src-tauri
cargo fmt --check
cargo test --locked    # unit tests, and each connection mode against a real core (needs Go)
cargo run              # the app; run bun run build again after a window change
```

`bun run test:native` runs the real app on Xvfb, once per connection mode and session, each with its
own HOME, XDG folders, X server (`xvfb-run`) and session bus (`dbus-run-session`). `native/run.ts`
lists the sessions and `native/shards.ts` how CI splits them. `bun run test:native:platform` runs the
Windows and macOS sessions. The `native-test` feature exists for these tests; release builds never
have it.

## Packages

After `bun run build`, from this folder:

```bash
bun run package:test <out-dir>          # the test package, for the native test
bun run package:local [out-dir]         # the local build, below
bun run package:release [artifact...]   # the release gate: builds and checks; uploads nothing
bun run package:linux <out-dir>         # the release AppImage, .deb and .rpm for this computer's architecture
```

`package:linux` runs on x86_64 or arm64 Linux. It builds offline except for the AppImage bundler's
tools, which it takes only at the SHA-256 it pins (in `package.ts` and `native/appimage.ts`). It
checks that the `.deb` holds the build the release gate checked and runs the gate on the AppImage.
The packages carry a core, the provider extensions and the coding-tool add-ons, so building them
needs Go too. The app copies that core into its own data folder and runs it from there.

Before packaging a release, run `cargo run --locked --example validate-release-config` from
`src-tauri/`. Keep `tauri.linux.conf.json`, `tauri.macos.conf.json` and `tauri.windows.conf.json` in
`src-tauri`, even when empty: `build.rs` reruns only when a file it read changes.

## The local build

The local build is the app built to open and use on this computer (Linux x86_64 or arm64, Windows x64, or
macOS on Apple silicon or Intel), with a core, the provider extensions and the coding-tool add-ons
inside. It builds only into a new or empty folder or an earlier local build, `local-build` by
default. It stamps the SHA-256 of its add-on list into the app, so the add-ons it carries show as
"Comes with pluxy" and turn on without a confirmation. It never updates itself, and the release
validator refuses it.

### Linux x86_64 and arm64

Needs Go, Bun `1.4.3`, Rust, and the WebKitGTK 4.1 and libayatana-appindicator development packages.
From the repository root:

```bash
make app-local                        # builds into desktop/local-build
make app-local LOCAL=/some/folder     # builds into another folder
```

Run `<folder>/start` to use the build's own home folder, `<folder>/home`; it ignores coding-tool
folder and profile overrides from the shell. Run `<folder>/start --real-home` to use your own home
folder and tool settings. `local-start.sh` is the source of `start`. The build's identifier is
`dev.pluxy.desktop.local`, so it never shares settings or kept keys with an installed app.

### Windows x64

Needs Go, Bun `1.4.3` and Rust; the build fetches the pinned NSIS tools itself. From the repository
root in PowerShell:

```powershell
go generate ./internal/panel
cd desktop
bun install --frozen-lockfile
bun run build
bun run package:local                 # builds into desktop/local-build
```

Pass a folder (`bun run package:local C:\some\folder`) to build elsewhere, or run `make app-local`
where `make` is available. The build makes an unsigned per-user installer
(`pluxy_<version>_x64-setup.exe`) and a runnable folder, `app\`, with `pluxy-app.exe`. It uses the
normal identifier, `dev.pluxy.desktop`.

### macOS

Needs Go, Bun `1.4.3`, Rust and the Xcode Command Line Tools (`xcode-select --install`). From the
repository root:

```bash
make app-local                        # builds into desktop/local-build
make app-local LOCAL=/some/folder     # builds into another folder
```

It builds `pluxy.app` and a disk image for the Mac it runs on, under the normal identifier
`dev.pluxy.desktop`, so it shares settings, data and Keychain entries with any other pluxy app on
that Mac.

The bundle is signed ad hoc, not with a Developer ID, and not notarised. The core is signed as soon as
it is built, before the app records its size and SHA-256; the build then seals the bundle with
`codesign --force --sign -` without `--deep`, so the core stays byte for byte the one recorded. The
build stops if the core in the bundle or on the disk image differs from that record, since the app
would refuse it as damaged. It also checks with `lipo`, in the bundle and on the disk image, that the app
and the core are for this Mac's processor. A build that fails keeps the previous one.

A copy built on the same Mac opens as it is. A copy downloaded from elsewhere, such as the disk image
a macOS CI run keeps, is stopped the first time it opens: choose Open Anyway in System Settings >
Privacy & Security, or remove the download mark after copying it to Applications:

```bash
xattr -dr com.apple.quarantine /Applications/pluxy.app
```

Each build has a new ad-hoc signature, so macOS may ask once whether the new build may read the keys
an earlier one kept in the Keychain.

## Where the app keeps a management key

For a core it runs itself, the app keeps no management key: it uses the local key core writes for this
computer. The same goes for a core it connects to on this computer when it finds that core's config
(`src-tauri/src/local_core.rs`). For another core it connects to, a key the person asks it to keep goes
to the system keyring (Secret Service, Keychain or Credential Manager) under a service named after the
app's identifier, so the local build and an installed app never share a key. `connection.json`, in the
app's config folder, then records only that the key is in the keyring. The key of a linked device's
home is kept the same way, under `home:<address>`.

Where there is no keyring the app can use, the key goes into `connection.json` itself, readable by the
user only, and the app says so. A keyring that refuses the key (locked, prompt closed, access denied)
keeps nothing, and the app says that too. A key the keyring would not remove is listed in
`connection.json` by name and digest, never the key, and removed the next time the keyring answers.
The `native-test` build always keeps the key in the file.

The app opens its window and tray before it reads a kept key, so a keyring waiting on its unlock
prompt never holds the window back.

## Removing pluxy

Settings > General has "Remove pluxy from this computer" (`src-tauri/src/removal.rs`). It undoes what
reaches outside the app's folders first, and goes on to the data only when that worked:

1. It runs `pluxy uninstall --yes --keep-data` on the core the app runs itself, which puts back the
   coding tools pluxy connected, removes the extensions, and removes the background service. A core
   the app only connects to is left alone.
2. It removes the keys the app kept in the keyring and its open-at-sign-in entry.
3. It stops what the app started and deletes the app's config, data and cache folders. On macOS this
   includes the window's web data in `~/Library/WebKit/dev.pluxy.desktop`.

"Keep my sign-ins and settings" keeps core's config, accounts and usage, `connection.json` and the
kept key.

The Windows uninstaller runs the same removal without the window (`pluxy-app.exe --remove-pluxy`),
then removes the install folder, the login item and the setup's record under `HKCU\Software\pluxy`.

| Program | Argument | What it does |
| --- | --- | --- |
| `pluxy-app` | `--remove-pluxy` | Steps 1 to 3 with no window, after asking a running app to quit; exits 1 when a step failed and lists what it left in `<identifier>-removal.txt` in the temporary folder |
| `pluxy-app` | `--keep-sign-ins` | With `--remove-pluxy`: keep what "Keep my sign-ins and settings" keeps |
| `pluxy-app` | `--data-only` | With `--remove-pluxy`: skip steps 1 and 2 |
| `pluxy-app` | `--quit-running` | Ask the running app to quit and wait; exits 1 if it did not within a minute |
| `pluxy-app` | `--add-to-path`, `--remove-from-path` | Windows: add or remove the install folder in the user's `Path` |
| setup | `/NS`, `/DESKTOP`, `/SIGNIN`, `/BACKGROUND`, `/ADDPATH`, `/NORESTART` | Silent or passive setup: no shortcut, a Desktop shortcut, open at sign-in, keep pluxy running in the background, add to `Path`, do not restart a copy setup closed |
| uninstaller | `/KEEPDATA`, `/APPREMOVED` | Silent or passive uninstall: keep sign-ins and settings; the app already did steps 1 and 2 |

## Windows setup

Setup installs per user into `%LOCALAPPDATA%\Programs\pluxy`. It refuses `%LOCALAPPDATA%\pluxy`, and
the folder `PLUXY_HOME` names, because that is pluxy's home, where the `pluxy` command keeps its
config and sign-ins. An install an earlier version put there is moved out without touching the
home's files.

Every choice that runs on its own or changes the environment (open at sign-in, the background
service, `PATH`, a Desktop shortcut) starts unticked; only the Start menu shortcut is ticked. Over an
earlier install, setup ticks what that install has on, and unticking a choice turns it off. The
background choice is written to `install-choices.json`, which the app reads once it runs its own
core. Before writing files, setup removes the `.pluxy-*` entries, `bundled\` and `app-tools\` an
earlier install or update left in the install folder.

## Updating the app

The [production trust settings](src-tauri/trust/production.json) have no updater key yet, so release
apps do not update themselves: install a new
[Linux release package](../docs/user/install.md) by hand.

With an updater key configured, the app downloads a release, checks its signature and digest,
replaces itself and restarts, keeping the previous build in `updates/kept/` in its data folder for
rollback. On Windows the update replaces the app's program, `pluxy.exe`, `bundled\`, `app-tools\` and,
for an install made by setup, `uninstall.exe`; the update archive holds those parts at its top, and
the app refuses one that lacks a part its install has. The setup build copies its uninstaller to the
path in the NSIS define `PLUXY_UNINSTALLER_COPY`, which is how the archive gets the new
`uninstall.exe`.

An update or rollback on Windows moves each earlier part aside, in the install folder, as
`.pluxy-old-<id>-<part>`. When one stops part way and the app cannot undo it by itself, quit the app,
delete the newer `<part>` where there is one, and rename each `.pluxy-old-<id>-<part>` back to
`<part>`.
