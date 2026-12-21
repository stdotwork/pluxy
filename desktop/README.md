# pluxy desktop app

The desktop app is the UI kit's second build ([`../ui`](../ui/README.md)) in a Tauri 2 window, with
a tray icon. It shows core's pages as the web panel does and adds its own.

| Folder or file | What it holds |
| --- | --- |
| `src/` | The window: the kit's shell and pages, the app's host (`host.ts`), the first launch screen and connection page (`firstLaunch.tsx`, `connection.tsx`), the coding-tool pages (`clientPage.tsx` and one file per tool), extension page drawing (`nativePage.tsx`) |
| `page/` | The document an extension page's webview loads, and the release notes' style sheet |
| `src-tauri/` | The native side: commands, the connection to core, the app's own core, extension page webviews, native tools, the updater, the tray |
| `app-host/` | Where the app package contract is defined ([README](app-host/README.md)) |
| `native/` | The native test (`run.ts`), its sessions and fixtures |
| `tests/` | The window's unit tests |
| `package.ts` | The package commands |
| `core-release.json` | The core version a packaged app comes with |
| `local-start.sh` | The local build's `start` |

## Where the app keeps a management key

For a core the app runs itself, it keeps no management key: it uses the local key core writes for
this computer. It does the same, as the `pluxy` command does, for a core on this computer that it
connects to in local mode, when it finds that core's config: the one in pluxy's home (the folder
`PLUXY_HOME` names, else `pluxy` in `%LOCALAPPDATA%` on Windows, in `~/Library/Application Support`
on macOS, and in `$XDG_DATA_HOME` or `~/.local/share` on Linux), or, when that config is not for
the address, the one pluxy's background service runs (`pluxy service install`), which the app reads
with `pluxy service status` from a version of pluxy it has installed (with none installed, it does
not look there). It reads only a JSON config: a core run on a `config.yaml` leaves the app asking for
a key. It sends the key beside a config only to the address that config's `listen` and `tls` name,
and uses it only once the core there accepts it, so a key left by a core that stopped, or another
pluxy on that port, leaves the app asking for a key. When core starts again and writes a new local key, the app reads the new one.
A config that keeps its management key in clear gives that key instead. Such a key is never kept in
`connection.json` or the keyring, a kept key the person typed for that address comes first, and
after Sign out the app finds it again at the next sign-in or start.

For any other core, on this computer or another, the app asks for the management key in a window
of its own. With "Keep the key on this device" ticked, the key goes to the computer's keyring: the
Secret Service on Linux (such as GNOME Keyring or KWallet), the Keychain on
macOS, the Credential Manager on Windows, as an item named after the core's mode and address, of a
service named after the app's identifier (`dev.pluxy.desktop`, or `dev.pluxy.desktop.local` for
the local build), so the two never share a key. `connection.json` then says only that the key is in
the keyring. It sits in a folder named after that identifier: `$XDG_CONFIG_HOME/dev.pluxy.desktop/`
on Linux (`~/.config/dev.pluxy.desktop/` when `XDG_CONFIG_HOME` is not set),
`~/Library/Application Support/dev.pluxy.desktop/` on macOS and `%LOCALAPPDATA%\dev.pluxy.desktop\`
on Windows.

Where there is no keyring the app can use (on Linux: no session bus, no Secret Service on it, or a
Secret Service with no keyring to keep keys in), the key goes into `connection.json` itself, a file
only your user can read, and the connection page and the new-key window name that file; after a
sign-in, a notice says so once. If the keyring is there but refuses the key, for example because it
is locked, its unlock prompt was closed or it denied access, the app keeps nothing and says so.

A key an earlier version kept in `connection.json` moves into the keyring the next time the app
starts where there is one; if the keyring already holds a key for that core, that key is newer and
the app drops the file's, unless it is the very key the app listed for removal (below). If the
keyring refuses it, or the app cannot save `connection.json` without it, the key stays in the file
and the connection page says why. Signing out, or switching to another core, removes the kept key;
replacing the key replaces it. If the keyring will not remove a key then, the change still happens:
the app says so once, lists the entry in `connection.json` (its name and a SHA-256 digest of the key
it held, never the key) and removes it the next time it can use the keyring. The native test's build
(the `native-test` feature) always keeps the key in the file.

At start the app opens its window and tray first and reads a kept key from the keyring afterwards,
so a keyring that waits for its unlock prompt never holds the window back: until the keyring
answers, the window and the tray say the app is waiting for this computer's keyring.

For the core it runs itself, Settings › Where pluxy runs has Open in browser: it opens the web
panel in the default browser, already signed in, without putting a key in the address
([Opening the panel signed in](../docs/management-api.md#opening-the-panel-signed-in)). A core the
app only connects to keeps the panel's own sign-in page, and so does a core that keeps a plain
management key in its config file (a key over 72 bytes, or a config file core cannot write), because
the app then has no local key to ask for a code with.

## Removing pluxy

Settings > General has "Remove pluxy from this computer". It first checks and stops what reaches
outside the app's own folders, and goes on to the data only when that worked (or when you say to go
on anyway):

1. It runs `pluxy uninstall --yes --keep-data` on the pluxy the app runs itself (the core's own
   command; the app deletes the core's folder in step 3 unless you keep it). That puts back the
   settings of every coding tool pluxy connected, removes the extensions, and stops and removes the
   background service ("Keep pluxy running when the app is closed") when it runs the app's own
   pluxy. If a tool's settings cannot be put back, it stops there and removes nothing more. A
   pluxy the app only connects to (on this computer or another) is left alone, and so are the
   tools it connected. A pluxy older than this command cannot do it: the page says so.
2. It removes the keys the app kept in the system's store (the Credential Manager, the Secret
   Service or the Keychain) and its open-at-sign-in entry.
3. It stops what the app itself started, then deletes the app's config, data and
   cache folders and the folder of the instance socket (`$XDG_RUNTIME_DIR/pluxy-app` on Linux). On
   macOS it also deletes the window's web data, which the system keeps outside those folders, in
   `~/Library/WebKit/dev.pluxy.desktop`. A
   file that is still in use, such as the window's browser profile, is deleted when the app has
   closed.

"Keep my sign-ins and settings" leaves `core/` (pluxy's config, accounts and usage, without its
extensions, which step 1 removed), `connection.json` and the kept key, and removes the rest. The app closes when it is done. On Windows, an app installed
by its setup program then runs its uninstaller (which removes the program and the install
folder); otherwise, and on Linux, the program file stays and the page says so.

The setup program's uninstaller does the same without the app open: it asks a running app to
quit, runs the app's own removal (`pluxy-app.exe --remove-pluxy`) and then removes the install
folder, the login item and the setup's record under `HKCU\Software\pluxy`. Ticking "Delete the
application data" on its confirm page removes the sign-ins and settings too; unticked, they stay.
A silent (`/S`) or passive (`/P`) uninstall deletes them unless it is given `/KEEPDATA`.

| Program | Argument | What it does |
| --- | --- | --- |
| `pluxy-app` | `--add-to-path` | Windows: adds the app's install folder to the user's `Path` environment variable |
| `pluxy-app` | `--remove-from-path` | Windows: removes the app's install folder from the user's `Path` environment variable |
| `pluxy-app` | `--quit-running` | Asks the running app to quit, waits until it has, and exits 0 (1 when it did not within a minute) |
| `pluxy-app` | `--remove-pluxy` | Steps 1 to 3 with no window, after asking a running app to quit; exits 1 when a step failed, and lists what it left in `<identifier>-removal.txt` in the temporary folder |
| `pluxy-app` | `--keep-sign-ins` | With `--remove-pluxy`: keeps what "Keep my sign-ins and settings" keeps |
| `pluxy-app` | `--data-only` | With `--remove-pluxy`: skips steps 1 and 2 (the app did them already) |
| setup | `/NS`, `/DESKTOP`, `/SIGNIN`, `/BACKGROUND`, `/ADDPATH`, `/NORESTART` | Silent or passive setup: no shortcut at all, a Desktop shortcut too (the Start menu one is made without it), open at sign-in, keep pluxy running in the background, add the install folder to the user's `Path`, do not start pluxy again after closing a running copy |
| uninstaller | `/KEEPDATA`, `/APPREMOVED` | Silent or passive uninstall: keep the sign-ins and settings; the app has done steps 1 and 2 |

Setup installs into `%LOCALAPPDATA%\Programs\pluxy` for the user. It refuses
`%LOCALAPPDATA%\pluxy` (and the folder `PLUXY_HOME` names), which is pluxy's home, where the
`pluxy` command keeps its config and sign-ins. An install that an earlier version put there moves
to `%LOCALAPPDATA%\Programs\pluxy`: setup takes its program files out of the old folder, points the
Start menu and Desktop shortcuts, open at sign-in and `PATH` at the new one, removes the old folder
only when nothing else is left in it, and never touches the home's `config.json`, `credentials`,
`state`, `logs` or other files.

The setup program asks what to set up after choosing the install folder: the Start menu shortcut
(ticked), open at sign-in, keep pluxy running in the background, and add pluxy to `PATH` (all three
unticked on a first install); the finish page's Desktop shortcut starts unticked as well. Over an
earlier install the page ticks what that install has on, and unticking one turns it off: it
removes the shortcut, the sign-in entry, the app's background service or the `PATH` entry. The
background choice is a file, `install-choices.json`, which the app reads once it runs its own pluxy.
When another pluxy's background service already holds the place, the app keeps the file, says so
once, and shows the request with that pluxy's config and a Remove it button under Settings > Where
pluxy runs; once that service is removed, the app turns its own background service on. Removing
pluxy also removes the install folder from `PATH`. Setup reads a version with the same number and
another build suffix (`+local.<hash>`) as a reinstall of the installed one. When setup closes a
running pluxy before installing, a
silent or passive run starts it again afterwards unless `/NORESTART` or `/R` is given (interactive
setup offers to run it on the finish page). Before it writes files, setup removes the `.pluxy-*`
entries, `bundled\` and `app-tools\` an earlier install or an update left in the install folder.

## Updating the app

The [production trust settings](src-tauri/trust/production.json) have no updater key yet.
Until one is configured, install a new [Linux release package](../docs/install.md#the-desktop-app)
by hand. The local build never updates itself.

With an updater key configured, the app downloads a new release, checks its signature and
digest, replaces itself and restarts. It keeps the previous build in `updates/kept/` in the
app's data folder for rollback and deletes any older builds there at startup. An update
replaces what a fresh install puts down. A Linux release app connects to a separately
installed core.

| Install | What an update replaces |
| --- | --- |
| Linux AppImage | the AppImage file |
| macOS app | the `.app` folder |
| Windows | the program set in the install folder: the app's program, `pluxy.exe`, `bundled\`, `app-tools\` and, for an install made by the setup program, `uninstall.exe` |

The Windows update archive holds those parts at its top and nothing else, and the app refuses one
that lacks a part its install has. An install folder with no `uninstall.exe` (a copy that was
unpacked, not installed) updates without it. A rollback puts back the same parts. The
setup build copies the uninstaller it makes to the path in the NSIS define
`PLUXY_UNINSTALLER_COPY`, which is how the archive gets the new version's `uninstall.exe`.

## Build and test

Use Bun `1.4.3`, Go and Rust 1.90 or newer. The Rust tests on Linux need Rust 1.92 or newer.
Linux builds also need the WebKitGTK 4.1 and libayatana-appindicator development packages.
The app builds the kit from `../ui`, so install that first. Run these commands from this
folder with a temporary HOME for the tests.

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
cargo run              # the app, as target/debug/pluxy-app; there is no dev server, run bun run build again after a window change
```

`bun run test:native` runs the real app on Xvfb, once per mode and session, with its own HOME, XDG
folders, X server (`xvfb-run`) and session bus (`dbus-run-session`). `native/run.ts` lists the
sessions and `native/shards.ts` how CI splits them; it fails naming the package when a desktop
service it needs is missing. `bun run test:native:platform` is the Windows and macOS sessions.
The `native-test` feature is for these tests alone; release builds never have it.

## Packages

After `bun run build`, from this folder:

```bash
bun run package:test <out-dir>          # the test package, for the native test
bun run package:local [out-dir]
bun run package:release [artifact...]   # the release gate: builds and checks; uploads nothing
bun run package:linux <out-dir>         # the release AppImage, .deb and .rpm of this computer's architecture
```

`package:linux` runs on x86_64 or arm64 Linux. It builds the app with `tauri build --bundles
appimage,deb,rpm`, offline except for the AppImage bundler's tools, which it takes only at the
SHA-256 it pins (`BUNDLER_TOOLS` and `BUNDLER_TOOLS_AARCH64` in `package.ts`, `RUNTIME` and
`RUNTIME_AARCH64` in `native/appimage.ts`). It writes `pluxy-app-<version>-linux-<amd64 or arm64>`
with the three extensions to `<out-dir>`, after checking that the `.deb` holds the build the release
gate checked and running the gate on the AppImage. The bundles carry the desktop entry and icons
from `src-tauri/tauri.linux.conf.json` and `src-tauri/icons`, and no core: a release app connects to
one. [`docs/install.md`](../docs/install.md) says how to install them.

Before packaging or publishing a release, run `cargo run --locked --example validate-release-config`
from `src-tauri/` (`src-tauri/examples/validate-release-config.rs` lists its arguments). Keep `tauri.linux.conf.json`,
`tauri.macos.conf.json` and `tauri.windows.conf.json` in `src-tauri`, even empty: `build.rs` reruns
only when a file it read changes.

## The local build

The local build is the desktop app built to open and use on this computer (Linux x86_64, Windows
x64, or macOS on Apple silicon or Intel), with a core, the provider extensions and the coding-tool
add-ons inside. The default output folder is `local-build`.
It builds only into a new or empty folder or an earlier local build, stamps the SHA-256 of its
add-on list into the app (so the add-ons it carries show as "Comes with pluxy" and turn on without
a confirmation), and prints what it built in its last lines.

### Linux x86_64

Needs Go, Bun `1.4.3`, Rust, and the WebKitGTK 4.1 and libayatana-appindicator development
packages. From the repository root:

```bash
make app-local                        # builds into desktop/local-build
make app-local LOCAL=/some/folder     # builds into another folder
```

Start it with `<folder>/start`: that runs the app in a home folder of its own (`<folder>/home`).
`start --real-home` runs it on your own home folder instead. `local-start.sh` is the source of
`start`; the build's identity is `dev.pluxy.desktop.local`, it never updates itself, and the
release validator refuses it.

The folder holds `start`, `bin/pluxy-app-local` (the app), `bin/pluxy` (the core),
`lib/pluxy Local/core/bundled` (the bundled registry of every provider extension),
`lib/pluxy Local/app-tools` (the add-ons and their list), `home/` and `local-build.json`.

### Windows x64

Needs Go, Bun `1.4.3` and Rust (the build fetches the pinned NSIS tools itself; no system-wide
NSIS install is needed). From the repository root in PowerShell:

```powershell
go generate ./internal/panel
cd desktop
bun install --frozen-lockfile
bun run build
bun run package:local                 # builds into desktop/local-build
```

Pass a folder (`bun run package:local C:\some\folder`) to build elsewhere, or run `make app-local`
from the repository root where `make` is available.

The build produces an unsigned per-user NSIS installer (`pluxy_<version>_x64-setup.exe`) and a
runnable folder (`app\`) under the normal product name `pluxy` (`dev.pluxy.desktop`), holding
`app\pluxy-app.exe` (the app), `app\pluxy.exe` (the core), `app\bundled\` (the provider extensions
and client add-ons), `app\app-tools\` (the coding-tool add-ons and their list), and
`local-build.json`. Code signing is left for release time, so the installer and executables are
unsigned.

### macOS

Needs Go, Bun `1.4.3`, Rust and the Xcode Command Line Tools (`xcode-select --install`). From
the repository root:

```bash
make app-local                        # builds into desktop/local-build
make app-local LOCAL=/some/folder     # builds into another folder
```

It builds for the Mac it runs on (Apple silicon or Intel) an app bundle and disk image laid out as
the macOS test package's (`package:test`), under the normal product name `pluxy`
(`dev.pluxy.desktop`), so it shares its settings, data and Keychain entries with any other `pluxy`
app on that Mac. The folder holds `pluxy.app`, `pluxy_<version>_<aarch64|x64>.dmg` (the same bundle
on a disk image, to drag to Applications) and `local-build.json`. Inside the bundle,
`Contents/MacOS/pluxy-app` is the app, `Contents/MacOS/pluxy` the core,
`Contents/Resources/core/bundled` the provider extensions and client add-ons, and
`Contents/Resources/app-tools` the coding-tool add-ons and their list.

The bundle is signed ad hoc, not with a Developer ID, and not notarised. The core is signed ad hoc
as soon as it is built, before the app records its size and SHA-256. Tauri then builds the bundle
unsigned, and the build seals it with `codesign --force --sign -` without `--deep`, which signs the
app and seals its files but leaves the core byte for byte the one recorded. The disk image is made
from the sealed bundle, and the build stops if the core in `pluxy.app` or on the disk image differs
from that record (the app would refuse such a core as damaged).

A copy built on the same Mac has no download mark (quarantine), so it opens as it is. A copy
downloaded from elsewhere (such as the disk image a macOS CI run keeps) is stopped the first time it
opens, because Apple could not verify it: choose Open Anyway in System Settings > Privacy & Security
(macOS 26.7 then asks to open "pluxy", and for an administrator's name and password, before the app
opens), or remove the download mark after copying it to Applications:

```bash
xattr -dr com.apple.quarantine /Applications/pluxy.app
```

Each build has a new ad-hoc signature, so macOS may ask once whether the new build may read the keys
an earlier one kept in the Keychain.
