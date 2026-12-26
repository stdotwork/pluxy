# Desktop app

The Tauri app shows the panel's pages in a window and can run its own core. Guide:
[desktop app](../../../../docs/user/desktop-app.md).

## Drive the local build

`app-desktop` runs a local build on a private X server and session bus, and drives it with screenshots,
the mouse and the keyboard. It needs Linux with Xvfb, `dbus-daemon`, ImageMagick, and either `xdotool`
or `uv`.

```bash
make app-local LOCAL="$PV_RUN/app"      # Go, Bun, Rust and the WebKitGTK packages; see desktop/README.md
export APP_RUN="$(mktemp -d)"
app-desktop up "$PV_RUN/app"
app-desktop shot first-launch           # prints the path of the screenshot: look at it
app-desktop x mousemove 550 235 click 1
app-desktop down
```

The screen is 1280x800 and the window opens at its top left, so screenshot pixels are click
coordinates. Take a fresh screenshot before every click. The app keeps its state in `<build>/home`;
start a first launch from a new build folder, or delete that folder while the app is stopped.

- Keep the pointer over the window while typing: without a window manager, keys go to the window under
  it.
- `x mousemove 660 400 click --repeat 6 --delay 80 5` scrolls down.
- `x key ctrl+a` before `x type` replaces what a field holds.
- `actions.log` in the evidence keeps everything typed, keys included.

`app-desktop up` writes the core's first config itself, so that core gets a free port instead of
pluxy's usual one. `app.log` names the port.

## A full pass

Run A, `pv up`, is the upstream.

1. **First launch.** "Where should pluxy run?" "On this computer" starts a core and opens Setup at
   Accounts.
2. **Leave setup.** Done in the step list, then "Go to Overview", opens Home. The sidebar's foot says
   `Running` and the port.
3. **Add an account.** Accounts, Add an account, Other service, Install and continue. Enter
   `<run A's base>/v1` and its `client_key`. The app says it checked the account and it works.
4. **Send a request** with `curl` to the app's core. Its client key is `client_keys[0]` in
   `<build>/home/.local/share/dev.pluxy.desktop.local/core/config.json`. The answer has
   `X-Pluxy-Provider: pluxy/openai-compatible`, and Requests lists it.
5. **Another core.** Open the switcher at the top of the sidebar, then "Where pluxy runs". Connect
   to a second run's core by its address. The app asks for the management key in a window of its own.
6. **Add-ons.** Connect a coding tool on Tools. The add-ons in the build read "Comes with pluxy".

To test what Setup finds, put stand-in tools in a folder at the front of `PATH` before
`app-desktop up`, and write sign-in files or a CLIProxyAPI setup (`fake-cpa`) into `<build>/home`.

## The native test

```bash
cd desktop && PLUXY_APP_NATIVE_SHARD=<shard> PLUXY_APP_TEST_SHOTS=<folder> bun run test:native
```

It scripts the real app, with a separate X server, session bus and home for each session.
`desktop/native/shards.ts` lists the shards. It needs `xvfb-run`, `dbus-run-session` and access to
`/dev/fuse`. Where those are missing, run it in CI with the `full-ci` label
([CI](../../../../docs/operations/ci.md)).

## Notes

- The local build has no developer tools or debug port, so screenshots and input are the only way to
  drive it.
- To see the title bar, close button and tray behaviour, start a window manager on the display that
  `$APP_RUN/session.env` names. The window then moves down by the height of the title bar.
