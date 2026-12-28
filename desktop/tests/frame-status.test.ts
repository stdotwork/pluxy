import { expect, test } from "bun:test";
import { privacyMasks } from "../../ui/kit/privacy";
import { paneOf } from "../src/connectionCopy";
import { connectionMenu, connectionStatus, coreName, coreTitle } from "../src/frameStatus";
import type { Connection } from "../src/host";

const base: Connection = { signed_in: false, remembered: false };

test("the app's own pluxy, signed in: Running, its address on hover, and the switcher offers Restart and Where pluxy runs", () => {
  const c: Connection = { ...base, mode: "managed", target: "http://127.0.0.1:35247", signed_in: true };
  const s = connectionStatus(c);
  expect([s.state, s.word, s.where, s.address, s.href]).toEqual([
    "running",
    "Running",
    "this computer :35247",
    "http://127.0.0.1:35247",
    "#/settings/connection",
  ]);
  const menu = connectionMenu(c);
  expect(menu.map((i) => [i.kind, i.kind === "address" ? i.value : i.label])).toEqual([
    ["address", "http://127.0.0.1:35247"],
    ["action", "Restart pluxy"],
    ["link", "Where pluxy runs"],
  ]);
  const link = menu[2];
  expect(link?.kind === "link" && link.href).toBe("#/settings/connection");
  expect(coreName(c)).toBe("This computer");
});

test("while the app waits for this computer's keyring, the status says so", () => {
  const s = connectionStatus({
    ...base,
    mode: "remote",
    url: "https://pluxy.example",
    keyring_pending: true,
  });
  expect([s.state, s.word]).toEqual(["unknown", "Waiting for the keyring"]);
});

test("while the app starts pluxy, the status says so and no old error is shown", () => {
  const c: Connection = { ...base, mode: "managed", starting: true };
  expect([connectionStatus(c).state, connectionStatus(c).word]).toEqual(["unknown", "Starting"]);
  expect(paneOf(c)).toEqual({
    key: "starting",
    tone: "neutral",
    heading: "Starting pluxy…",
    lines: [],
    working: true,
  });
});

test("Restart in the switcher restarts the app's own pluxy and hands the new connection over", async () => {
  const c: Connection = { ...base, mode: "managed", target: "http://127.0.0.1:35247", signed_in: true };
  const calls: string[] = [];
  const next: Connection = { ...c, error: "exited" };
  (globalThis as unknown as { window: unknown }).window = {
    __TAURI_INTERNALS__: {
      invoke: (cmd: string) => {
        calls.push(cmd);
        return Promise.resolve(next);
      },
      transformCallback: () => 1,
    },
  };
  const got: Connection[] = [];
  const action = connectionMenu(c, (n) => got.push(n)).find((i) => i.kind === "action");
  await (action?.kind === "action" ? action.run() : Promise.reject("no restart in the switcher"));
  expect(calls).toEqual(["core_restart"]);
  expect(got).toEqual([next]);
  Reflect.deleteProperty(globalThis, "window");
});

test("the sidebar distinguishes a sign-in from an unavailable pluxy", () => {
  const remote: Connection = { ...base, mode: "remote", target: "https://box.example:8317", signed_in: true };
  const r = connectionStatus(remote);
  expect([r.state, r.word, r.where]).toEqual(["unknown", "Signed in", "box.example:8317"]);
  expect(connectionStatus({ ...remote, unreachable: true })).toMatchObject({
    state: "down",
    word: "Not answering",
    where: "box.example:8317",
    href: "#/settings/connection",
  });
  expect(connectionMenu(remote).map((i) => i.kind)).toEqual(["address", "link"]);
  expect(coreName(remote)).toBe("box.example:8317");
  const local: Connection = { ...base, mode: "local", target: "http://127.0.0.1:8317", signed_in: true };
  const l = connectionStatus(local);
  expect([l.word, l.where]).toEqual(["Signed in", "this computer :8317"]);
  expect(connectionMenu(local).map((i) => i.kind)).toEqual(["address", "link"]);
});

test("while names are hidden the status masks your home's name in its address", () => {
  const at = "http://server.tail.lab:7589";
  const c: Connection = { ...base, mode: "remote", target: at, signed_in: true, home: "server" };
  const s = connectionStatus(c, privacyMasks(true));
  expect([s.where, s.address]).toEqual(["s***r.tail.lab:7589", "http://s***r.tail.lab:7589"]);
  expect(connectionStatus(c).where).toBe("server.tail.lab:7589");
});

test("the switcher's menu names which pluxy is in use: the app's own, another one on this computer by its port, or the other computer; its button keeps the short name", () => {
  const own: Connection = { ...base, mode: "managed", target: "http://127.0.0.1:35247", signed_in: true };
  const here: Connection = { ...base, mode: "local", target: "http://127.0.0.1:8317", signed_in: true };
  const notSignedIn: Connection = { ...base, mode: "local", url: "http://localhost:8400" };
  const away: Connection = { ...base, mode: "remote", url: "https://box.example" };
  const broken: Connection = { ...base, mode: "remote", target: "not a url" };
  expect([
    coreTitle(own),
    coreTitle(here),
    coreTitle(notSignedIn),
    coreTitle(away),
    coreTitle(broken),
  ]).toEqual([
    "This computer",
    "This computer :8317",
    "This computer :8400",
    "box.example",
    "Another computer",
  ]);
  expect([coreName(own), coreName(here), coreName(away)]).toEqual([
    "This computer",
    "This computer",
    "box.example",
  ]);
});

test("not running: each reason has its own word, and a click opens Where pluxy runs", () => {
  const says = (c: Connection) => {
    const s = connectionStatus(c);
    return [s.state, s.word, s.where, s.href];
  };
  const open = "#/settings/connection";
  expect(says(base)).toEqual(["unknown", "Not connected", "not set up", undefined]);
  expect(says({ ...base, mode: "managed", core: { state: "stopped" } })).toEqual([
    "stopped",
    "Stopped",
    "this computer",
    open,
  ]);
  expect(says({ ...base, mode: "managed", core: { state: "paused" } })[1]).toBe("Stopped");
  expect(says({ ...base, mode: "managed", core: { state: "missing" } })[1]).toBe("Not installed");
  expect(says({ ...base, mode: "managed", core: { state: "recovering" } })).toEqual([
    "down",
    "Restarting",
    "this computer",
    open,
  ]);
  expect(says({ ...base, mode: "local", url: "http://127.0.0.1:8317" })).toEqual([
    "down",
    "Not connected",
    "this computer :8317",
    open,
  ]);
  expect(says({ ...base, mode: "remote", url: "https://box.example:8317" })).toEqual([
    "down",
    "Not connected",
    "box.example:8317",
    open,
  ]);
  const target = "https://box.example:8317";
  expect(says({ ...base, mode: "remote", target })).toEqual([
    "unknown",
    "Not signed in",
    "box.example:8317",
    open,
  ]);
  expect(says({ ...base, mode: "remote", target, error: "This management key was not accepted." })[1]).toBe(
    "Not signed in",
  );
  expect(says({ ...base, mode: "remote", target, error: "The connection to pluxy timed out." })).toEqual([
    "down",
    "Not answering",
    "box.example:8317",
    open,
  ]);
});

test("a different pluxy at the address is said in the status, not Connected", () => {
  const s = connectionStatus({
    ...base,
    mode: "remote",
    target: "https://box.example:8317",
    signed_in: true,
    other_core: true,
  });
  expect([s.state, s.word]).toEqual(["down", "Different pluxy"]);
});
