import { expect, test } from "bun:test";
import { createEventHub, PAGE_EVENTS } from "../../ui/kit/events";
import { withSharedReads } from "../../ui/kit/sharedReads";
import {
  appHost,
  type Connection,
  connectionSet,
  coreAction,
  coreRestart,
  coreStart,
  keyEntry,
  refreshKind,
  sameCore,
} from "../src/host";

const connection = (over: Partial<Connection> = {}): Connection => ({
  signed_in: true,
  remembered: false,
  ...over,
});

test("its address is the core the app talks to, without a trailing slash", () => {
  const host = appHost(connection({ mode: "local", target: "http://127.0.0.1:8400/" }), () => {});
  expect(host.address).toBe("http://127.0.0.1:8400");
});

test("with no target, it has no address", () => {
  const host = appHost(connection({ mode: "managed" }), () => {});
  expect(host.address).toBeUndefined();
});

test("the core button restarts only a running core, and otherwise starts one without replacing it", () => {
  const managed = (state: NonNullable<Connection["core"]>["state"]) =>
    connection({ mode: "managed", core: { state } });
  expect(coreAction(managed("running"))).toBe(coreRestart);
  for (const state of ["stopped", "recovering", "paused"] as const)
    expect(coreAction(managed(state))).toBe(coreStart);
});

function nativeAnswers(answer: (cmd: string) => Promise<unknown>) {
  (globalThis as unknown as { window: unknown }).window = {
    __TAURI_INTERNALS__: { invoke: (cmd: string) => answer(cmd), transformCallback: () => 1 },
  };
}

test("key entry and a connection change wait for the window's sign-out to be answered, so the app gets them in order", async () => {
  const sent: string[] = [];
  let answerSignOut = () => {};
  nativeAnswers((cmd) => {
    sent.push(cmd);
    if (cmd === "sign_out")
      return new Promise((resolve) => {
        answerSignOut = () => resolve(connection({ mode: "local", signed_in: false }));
      });
    return Promise.resolve({ status: "signed_in", connection: connection({ mode: "local" }) });
  });
  const host = appHost(connection({ mode: "local", target: "http://127.0.0.1:8400" }), () => {});
  host.signOut();
  const entered = keyEntry();
  const switched = connectionSet({ mode: "managed" });
  await new Promise((resolve) => setTimeout(resolve, 20));
  expect(sent).toEqual(["sign_out"]);
  answerSignOut();
  await Promise.all([entered, switched]);
  expect(sent).toEqual(["sign_out", "key_entry", "connection_set"]);
});

test("a sign-out names the core its host was made for, so a late one from a page of the core shown before signs nothing out", async () => {
  const asked: unknown[] = [];
  (globalThis as unknown as { window: unknown }).window = {
    __TAURI_INTERNALS__: {
      invoke: (cmd: string, args: unknown) => {
        if (cmd === "sign_out") asked.push(args);
        return Promise.resolve(connection({ mode: "local", signed_in: false }));
      },
      transformCallback: () => 1,
    },
  };
  appHost(
    connection({ mode: "remote", target: "http://100.64.0.2:7589", connection: "3 remote" }),
    () => {},
  ).signOut();
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(asked).toEqual([{ core: "3 remote" }]);
});

test("a host made for the connection shown before signs nothing out and shows nothing", async () => {
  const asked: string[] = [];
  (globalThis as unknown as { window: unknown }).window = {
    __TAURI_INTERNALS__: {
      invoke: (cmd: string) => {
        asked.push(cmd);
        return Promise.resolve(connection({ mode: "local", signed_in: false }));
      },
      transformCallback: () => 1,
    },
  };
  const shown: Connection[] = [];
  const stale = appHost(
    connection({ mode: "remote", target: "http://100.64.0.2:7589", signed_in: true }),
    (c) => shown.push(c),
    () => {},
    () => false,
  );
  stale.signOut();
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(asked).toEqual([]);
  expect(shown).toEqual([]);
  expect(stale.signedIn()).toBe(true);
});

test("the app asks before replacing the management key itself, so the page does not ask too", () => {
  const host = appHost(connection({ mode: "local", target: "http://127.0.0.1:8400" }), () => {});
  expect(host.features.has("rotateManagementKey")).toBe(true);
  expect(host.features.has("confirmsKeyReplacement")).toBe(true);
});

test("a rotation the native side refused before starting comes back with its own reason, not as a lost reply", async () => {
  const host = appHost(connection({ mode: "local", target: "http://127.0.0.1:8400" }), () => {});
  for (const refusal of ["finish native key entry first", "a rotation is already in progress"]) {
    nativeAnswers((cmd) =>
      cmd === "management_key_rotate" ? Promise.reject(refusal) : Promise.resolve(null),
    );
    const reply = await host.call("POST", "/management-key/rotate");
    expect(reply.status).toBe(409);
    expect(reply.error?.message).toBe(refusal);
  }
  nativeAnswers((cmd) =>
    cmd === "management_key_rotate" ? Promise.reject("native rotation failed") : Promise.resolve(null),
  );
  expect((await host.call("POST", "/management-key/rotate")).status).toBe(0);
  Reflect.deleteProperty(globalThis, "window");
});

test("a refusal keeps the running sign-in's ID that core sent beside its code", async () => {
  const host = appHost(connection({ mode: "local", target: "http://127.0.0.1:8400" }), () => {});
  const error = { code: "login_running", message: 'a login for account "a" is already running (login-3)' };
  nativeAnswers(async () => ({ status: 409, error, details: { error: { ...error, login: "login-3" } } }));
  const reply = await host.call("POST", "/accounts/a/login", { method: "browser" });
  expect(reply.error).toEqual({ ...error, login: "login-3" });
  nativeAnswers(async () => ({
    status: 409,
    error: { code: "conflict", message: "x" },
    details: { error: { code: "conflict", message: "x" } },
  }));
  expect((await host.call("POST", "/accounts", {})).error).toEqual({ code: "conflict", message: "x" });
  Reflect.deleteProperty(globalThis, "window");
});

function streamWorld(open: () => Promise<unknown> = async () => 7, read?: () => unknown) {
  const callbacks = new Map<number, (m: unknown) => void>();
  const calls: { cmd: string; args?: Record<string, unknown> }[] = [];
  let next = 1;
  (globalThis as unknown as { window: unknown }).window = {
    __TAURI_INTERNALS__: {
      invoke: async (cmd: string, args?: Record<string, unknown>) => {
        calls.push({ cmd, args });
        return cmd === "core_events_open" ? open() : cmd === "core_call" ? read?.() : undefined;
      },
      transformCallback: (callback: (m: unknown) => void) => {
        callbacks.set(next, callback);
        return next++;
      },
      unregisterCallback: (id: number) => callbacks.delete(id),
    },
  };
  let index = 0;
  const send = (message: unknown) => {
    const channel = calls.find((c) => c.cmd === "core_events_open")?.args?.on as { id: number };
    callbacks.get(channel.id)?.({ index: index++, message });
  };
  const settle = () => new Promise((resolve) => setTimeout(resolve, 0));
  return { calls, send, settle };
}

const wire = (type: string, id: number) => ({ id, type, at: "2026-12-01T10:00:00Z" });

test("the app host streams core's events through a channel, and says why it ended", async () => {
  const w = streamWorld();
  const host = appHost(connection({ mode: "managed" }), () => {});
  const got: string[] = [];
  const ends: (string | undefined)[] = [];
  host.events?.(
    ["package.changed"],
    (e) => got.push(e.type),
    (why) => ends.push(why),
  );
  await w.settle();
  expect(w.calls[0]?.cmd).toBe("core_events_open");
  expect(w.calls[0]?.args?.types).toEqual(["package.changed"]);
  w.send({ kind: "event", event: wire("ready", 0) });
  w.send({ kind: "event", event: { nonsense: true } });
  w.send({ kind: "event", event: wire("package.changed", 7) });
  w.send({ kind: "ended", why: "unauthorized" });
  w.send({ kind: "event", event: wire("package.changed", 8) });
  expect(got).toEqual(["ready", "package.changed"]);
  expect(ends).toEqual(["unauthorized"]);
  Reflect.deleteProperty(globalThis, "window");
});

test("the app follows every page's events over one native stream", async () => {
  const w = streamWorld();
  const hub = createEventHub(
    appHost(connection({ mode: "managed" }), () => {}),
    PAGE_EVENTS,
  );
  const heard: string[] = [];
  hub.subscribe(["link.changed"], () => heard.push("shell"));
  await w.settle();
  w.send({ kind: "event", event: wire("ready", 0) });
  hub.subscribe(["request.started", "request.finished"], () => heard.push("page"));
  await w.settle();
  w.send({ kind: "event", event: wire("request.finished", 1) });
  expect(w.calls.map((c) => c.cmd)).toEqual(["core_events_open"]);
  expect(w.calls[0]?.args?.types).toEqual([...PAGE_EVENTS]);
  expect(heard).toEqual(["shell", "page"]);
  Reflect.deleteProperty(globalThis, "window");
});

test("the same read asked at once is one native call, and another core's host makes its own", async () => {
  const w = streamWorld();
  const hostOf = (id: string) =>
    withSharedReads(
      appHost(connection({ mode: "local", target: "http://127.0.0.1:8400", connection: id }), () => {}),
    );
  const here = hostOf("1 here");
  const there = hostOf("2 here");
  await Promise.all([
    here.call("GET", "/accounts"),
    here.call("GET", "/accounts"),
    there.call("GET", "/accounts"),
  ]);
  expect(w.calls.map((c) => c.args?.core)).toEqual(["1 here", "2 here"]);
  Reflect.deleteProperty(globalThis, "window");
});

test("stopping closes the native stream by its id, also when stopped before the id came back, and reports nothing", async () => {
  let answer!: (id: number) => void;
  const w = streamWorld(() => new Promise((resolve) => (answer = resolve as (id: number) => void)));
  const host = appHost(connection({ mode: "managed" }), () => {});
  const got: string[] = [];
  const ends: (string | undefined)[] = [];
  const stop = host.events?.(
    [],
    (e) => got.push(e.type),
    (why) => ends.push(why),
  );
  stop?.();
  answer(41);
  await w.settle();
  expect(w.calls.map((c) => c.cmd)).toEqual(["core_events_open", "core_events_close"]);
  expect(w.calls[1]?.args).toEqual({ id: 41 });
  w.send({ kind: "event", event: wire("package.changed", 1) });
  w.send({ kind: "ended", why: null });
  expect(got).toEqual([]);
  expect(ends).toEqual([]);

  const open = streamWorld();
  const again = host.events?.(
    [],
    () => {},
    () => {},
  );
  await open.settle();
  again?.();
  again?.();
  expect(open.calls.map((c) => c.cmd)).toEqual(["core_events_open", "core_events_close"]);
  Reflect.deleteProperty(globalThis, "window");
});

test("a native refusal to open the stream ends it with the refusal's words, and a normal end has no reason", async () => {
  const refused = streamWorld(() => Promise.reject("only the app's window may call this"));
  const host = appHost(connection({ mode: "managed" }), () => {});
  const ends: (string | undefined)[] = [];
  host.events?.(
    [],
    () => {},
    (why) => ends.push(why),
  );
  await refused.settle();
  expect(ends).toEqual(["only the app's window may call this"]);

  const normal = streamWorld();
  const more: (string | undefined)[] = [];
  host.events?.(
    [],
    () => {},
    (why) => more.push(why),
  );
  await normal.settle();
  normal.send({ kind: "ended", why: null });
  expect(more).toEqual([undefined]);
  Reflect.deleteProperty(globalThis, "window");
});

test("an upload hands the file's bytes to core_upload with the path in a header, and a native failure is status 0", async () => {
  const seen: { cmd: string; args: unknown; options: unknown }[] = [];
  let answer: () => Promise<unknown> = async () => ({ status: 200, body: { id: "p" } });
  (globalThis as unknown as { window: unknown }).window = {
    __TAURI_INTERNALS__: {
      invoke: (cmd: string, args: unknown, options: unknown) => {
        seen.push({ cmd, args, options });
        return answer();
      },
      transformCallback: () => 1,
    },
  };
  const host = appHost(connection({ mode: "managed" }), () => {});
  const reply = await host.upload?.("/packages/upload?enable=true", new Blob([new Uint8Array([1, 2, 3])]));
  expect(reply).toEqual({ status: 200, body: { id: "p" } });
  expect(seen).toHaveLength(1);
  expect(seen[0]?.cmd).toBe("core_upload");
  expect(seen[0]?.args).toEqual(new Uint8Array([1, 2, 3]));
  expect(seen[0]?.options).toEqual({ headers: { "x-pluxy-path": "/packages/upload?enable=true" } });

  answer = () => Promise.reject("only the app's window may call this");
  const failed = await host.upload?.("/packages/upload", new Blob([]));
  expect(failed).toEqual({
    status: 0,
    error: { code: "unavailable", message: "only the app's window may call this" },
  });
  Reflect.deleteProperty(globalThis, "window");
});

test("sameCore ignores status and preference changes on the same core, and notices when the core changes", () => {
  const base = connection({
    mode: "managed",
    target: "http://127.0.0.1:41000",
    signed_in: true,
    keyring_pending: false,
    core: { state: "running", pid: 100, version: "0.1.0", background: false },
  });
  expect(
    sameCore(base, {
      ...base,
      keyring_pending: undefined,
      remembered: true,
      error: "minor",
      core: { state: "running", pid: 200, version: "0.2.0", background: true },
    }),
  ).toBe(true);
  expect(sameCore(base, { ...base, mode: "local" })).toBe(false);
  expect(sameCore(base, { ...base, target: "http://127.0.0.1:41001" })).toBe(false);
  expect(sameCore(base, { ...base, connection: "2 here" })).toBe(false);
  expect(sameCore(base, { ...base, other_core: true })).toBe(false);
  expect(sameCore(base, { ...base, signed_in: false })).toBe(false);
  expect(sameCore(base, { ...base, keyring_pending: true })).toBe(false);
});

test("refreshKind remounts on core changes, shows on same-core refreshes, and updates the host when remembered changes", () => {
  const base = connection({
    mode: "managed",
    target: "http://127.0.0.1:41000",
    signed_in: true,
    remembered: false,
    keyring_pending: false,
    core: { state: "running", pid: 100, version: "0.1.0", background: false },
  });
  expect(refreshKind(base, { ...base, mode: "local" })).toBe("remount");
  expect(refreshKind(base, { ...base, target: "http://127.0.0.1:41001" })).toBe("remount");
  expect(refreshKind(base, { ...base, signed_in: false })).toBe("remount");
  expect(refreshKind(base, { ...base, keyring_pending: true })).toBe("remount");
  expect(
    refreshKind(base, {
      ...base,
      keyring_pending: undefined,
      error: "minor",
      core: { state: "running", pid: 200, version: "0.2.0", background: true },
    }),
  ).toBe("show");
  expect(refreshKind(base, { ...base, remembered: true })).toBe("show-and-host");
  expect(refreshKind({ ...base, remembered: true }, { ...base, remembered: false })).toBe("show-and-host");
});

test("managed mode advertises httpOnly, followsCoreAddress and restartCore; local and remote do not", () => {
  const managed = appHost(connection({ mode: "managed", target: "http://127.0.0.1:41000" }), () => {});
  expect(managed.features.has("httpOnly")).toBe(true);
  expect(managed.features.has("followsCoreAddress")).toBe(true);
  expect(managed.restartCore).toBeDefined();

  for (const mode of ["local", "remote"] as const) {
    const host = appHost(connection({ mode, target: "https://pluxy.example" }), () => {});
    expect(host.features.has("httpOnly")).toBe(false);
    expect(host.features.has("followsCoreAddress")).toBe(false);
    expect(host.restartCore).toBeUndefined();
  }
});

test("restartCore calls core_restart, refreshes on success, and throws a plain error on failure", async () => {
  const refreshed: Connection[] = [];
  const next = connection({ mode: "managed", target: "http://127.0.0.1:41000" });
  nativeAnswers((cmd) => (cmd === "core_restart" ? Promise.resolve(next) : Promise.resolve(null)));
  const host = appHost(
    next,
    () => {},
    (c) => refreshed.push(c),
  );
  await host.restartCore?.();
  expect(refreshed).toEqual([next]);

  nativeAnswers((cmd) =>
    cmd === "core_restart"
      ? Promise.resolve({ ...next, error: "the app is quitting" })
      : Promise.resolve(null),
  );
  await expect(host.restartCore?.()).rejects.toThrow("The app is quitting.");
  expect(refreshed).toHaveLength(1);

  nativeAnswers((cmd) =>
    cmd === "core_restart" ? Promise.reject("the app is quitting") : Promise.resolve(null),
  );
  await expect(host.restartCore?.()).rejects.toThrow("The app is quitting.");
  expect(refreshed).toHaveLength(1);
  Reflect.deleteProperty(globalThis, "window");
});

test("each call and upload names the core its host was made for, so the app never sends it to another", async () => {
  const seen: { cmd: string; args: unknown; options: unknown }[] = [];
  (globalThis as unknown as { window: unknown }).window = {
    __TAURI_INTERNALS__: {
      invoke: (cmd: string, args: unknown, options: unknown) => {
        seen.push({ cmd, args, options });
        return Promise.resolve({ status: 200, body: {} });
      },
      transformCallback: () => 1,
    },
  };
  const host = appHost(
    connection({ mode: "remote", target: "http://10.0.0.5:8317/", connection: "4 remote" }),
    () => {},
  );
  await host.call("POST", "/usage/import", { records: [] });
  await host.upload?.("/packages/upload", new Blob([]));
  expect(seen[0]).toMatchObject({
    cmd: "core_call",
    args: { method: "POST", path: "/usage/import", body: { records: [] }, core: "4 remote" },
  });
  expect(seen[1]?.options).toEqual({
    headers: { "x-pluxy-path": "/packages/upload", "x-pluxy-core": "4 remote" },
  });

  seen.length = 0;
  const unconnected = appHost(connection(), () => {});
  await unconnected.call("GET", "/status");
  expect(seen[0]?.args).toEqual({ method: "GET", path: "/status", body: null, core: null });
  Reflect.deleteProperty(globalThis, "window");
});

test("a call passes its If-Match to the app and hands back the ETag the app read, and a call without one sends no ifMatch", async () => {
  const seen: { cmd: string; args: Record<string, unknown> }[] = [];
  (globalThis as unknown as { window: unknown }).window = {
    __TAURI_INTERNALS__: {
      invoke: (cmd: string, args: Record<string, unknown>) => {
        seen.push({ cmd, args });
        return Promise.resolve(
          args.ifMatch === '"old"'
            ? { status: 412, error: { code: "conflict", message: "stale" }, etag: '"new"' }
            : { status: 200, body: { chains: [] }, etag: '"v1"' },
        );
      },
      transformCallback: () => 1,
    },
  };
  const host = appHost(
    connection({ mode: "local", target: "http://127.0.0.1:8400", connection: "1 here" }),
    () => {},
  );
  const read = await host.call("GET", "/chains");
  expect(read).toEqual({ status: 200, body: { chains: [] }, etag: '"v1"' });
  const stale = await host.call("PUT", "/chains/main", { name: "main" }, { ifMatch: '"old"' });
  expect(stale).toMatchObject({ status: 412, etag: '"new"' });
  expect(seen[0]?.args).toEqual({
    method: "GET",
    path: "/chains",
    body: null,
    core: "1 here",
  });
  expect(seen[1]?.args).toEqual({
    method: "PUT",
    path: "/chains/main",
    body: { name: "main" },
    core: "1 here",
    ifMatch: '"old"',
  });
  Reflect.deleteProperty(globalThis, "window");
});

test("connection loss needs both a failed read and a failed event stream, and an ordinary read clears it", async () => {
  const io = { status: 0, error: { code: "io", message: "The connection to pluxy failed (I/O)." } };
  let next: unknown = io;
  const w = streamWorld(undefined, () => next);
  const heard: boolean[] = [];
  let current = true;
  const host = appHost(
    connection({ mode: "remote", target: "https://computer.example" }),
    () => {},
    () => {},
    () => current,
    (down) => heard.push(down),
  );
  try {
    host.events?.(
      PAGE_EVENTS,
      () => {},
      () => {},
    );
    await w.settle();
    await host.call("GET", "/accounts");
    expect(heard).toEqual([]);
    next = { status: 200, body: { accounts: [] } };
    await host.call("GET", "/accounts");
    w.send({ kind: "ended", why: "unreachable" });
    next = { status: 503, error: { code: "unreachable", message: "provider did not answer" } };
    await host.call("GET", "/packages");
    expect(heard).toEqual([false]);
    next = io;
    await host.call("GET", "/devices");
    expect(heard).toEqual([false, true]);
    next = { status: 200, body: { accounts: [] } };
    await host.call("GET", "/accounts");
    expect(heard).toEqual([false, true, false]);
    expect(w.calls.map((c) => c.cmd)).toEqual(["core_events_open", ...Array(5).fill("core_call")]);
    current = false;
    next = io;
    await host.call("GET", "/devices");
    expect(heard).toEqual([false, true, false]);
  } finally {
    Reflect.deleteProperty(globalThis, "window");
  }
});

test("the first good answer after a remember-key change clears the previous host's outage", async () => {
  const prev = connection({ mode: "remote", target: "https://computer.example" });
  const next = { ...prev, remembered: true };
  expect(refreshKind(prev, next)).toBe("show-and-host");
  let down = true;
  nativeAnswers(async () => ({ status: 200, body: { accounts: [] } }));
  try {
    const host = appHost(
      next,
      () => {},
      undefined,
      undefined,
      (value) => {
        down = value;
      },
    );
    await host.call("GET", "/accounts");
    expect(down).toBe(false);
  } finally {
    Reflect.deleteProperty(globalThis, "window");
  }
});
