import { afterEach, expect, test } from "bun:test";
import { browserHost } from "../panel/browserHost";

class MemoryStorage {
  values = new Map<string, string>();
  getItem(name: string) {
    return this.values.get(name) ?? null;
  }
  setItem(name: string, value: string) {
    this.values.set(name, value);
  }
  removeItem(name: string) {
    this.values.delete(name);
  }
}
const originalWindow = Object.getOwnPropertyDescriptor(globalThis, "window");
const originalDocument = Object.getOwnPropertyDescriptor(globalThis, "document");
const originalFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = originalFetch;
  if (originalWindow) Object.defineProperty(globalThis, "window", originalWindow);
  else Reflect.deleteProperty(globalThis, "window");
  if (originalDocument) Object.defineProperty(globalThis, "document", originalDocument);
  else Reflect.deleteProperty(globalThis, "document");
});
const response = (status: number, body?: unknown) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status });
function tab(localStorage = new MemoryStorage(), rotationWaitMs?: number, signInTimeoutMs?: number) {
  const window = Object.assign(new EventTarget(), {
    localStorage,
    sessionStorage: new MemoryStorage(),
    location: { origin: "http://core.test:8400" },
  });
  Object.defineProperty(globalThis, "window", { configurable: true, value: window });
  const document = Object.assign(new EventTarget(), { visibilityState: "visible" });
  Object.defineProperty(globalThis, "document", { configurable: true, value: document });
  return { window, host: browserHost({ rotationWaitMs, signInTimeoutMs }) };
}
function storageEvent(window: EventTarget, storage: MemoryStorage, oldValue: string, newValue: string) {
  window.dispatchEvent(
    Object.assign(new Event("storage"), { key: "pluxy.session", storageArea: storage, oldValue, newValue }),
  );
}

test("its address is the origin that served the panel", () => {
  expect(tab().host.address).toBe("http://core.test:8400");
});

test("a call sends If-Match when given one, and the reply carries its ETag whatever the status", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", crypto.randomUUID());
  const { host } = tab(local);
  const sent: (string | null)[] = [];
  globalThis.fetch = (async (_url, init) => {
    const ifMatch = new Headers(init?.headers).get("If-Match");
    sent.push(ifMatch);
    if (ifMatch === '"old"')
      return new Response(JSON.stringify({ error: { code: "conflict", message: "stale" } }), {
        status: 412,
        headers: { ETag: '"new"' },
      });
    return new Response(JSON.stringify({ chains: [] }), { status: 200, headers: { ETag: '"v1"' } });
  }) as typeof fetch;
  const read = await host.call("GET", "/chains");
  expect(read).toEqual({ status: 200, body: { chains: [] }, etag: '"v1"' });
  const stale = await host.call("PUT", "/chains/main", { name: "main" }, { ifMatch: '"old"' });
  expect(stale.status).toBe(412);
  expect(stale.error?.code).toBe("conflict");
  expect(stale.etag).toBe('"new"');
  expect(sent).toEqual([null, '"old"']);
});

test("a call that is retried with another key sends the same If-Match again", async () => {
  const old = crypto.randomUUID();
  const next = crypto.randomUUID();
  const local = new MemoryStorage();
  local.setItem("pluxy.session", old);
  const { host } = tab(local);
  const seen: { authorization: string | null; ifMatch: string | null }[] = [];
  globalThis.fetch = (async (url, init) => {
    const headers = new Headers(init?.headers);
    if (String(url).endsWith("/management-key/rotate")) return response(200, { value: next });
    if (!String(url).endsWith("/client-keys/a")) return response(200, { key: next });
    seen.push({ authorization: headers.get("Authorization"), ifMatch: headers.get("If-Match") });
    return seen.length === 1 ? response(401) : response(200, {});
  }) as typeof fetch;
  const pending = host.call("DELETE", "/client-keys/a", undefined, { ifMatch: '"v1"' });
  await host.call("POST", "/management-key/rotate");
  expect((await pending).status).toBe(200);
  expect(seen).toEqual([
    { authorization: `Bearer ${old}`, ifMatch: '"v1"' },
    { authorization: `Bearer ${next}`, ifMatch: '"v1"' },
  ]);
});

test("an old-key 401 after rotation retries with the new key", async () => {
  const old = crypto.randomUUID();
  const next = crypto.randomUUID();
  const local = new MemoryStorage();
  local.setItem("pluxy.session", old);
  const { host } = tab(local);
  let finish!: (response: Response) => void;
  const authorizations: string[] = [];
  globalThis.fetch = (async (url, init) => {
    authorizations.push(new Headers(init?.headers).get("Authorization") ?? "");
    if (String(url).endsWith("/panel/sessions")) return response(200, { key: next });
    if (String(url).endsWith("/management-key/rotate")) return response(200, { value: next });
    if (authorizations.length === 1)
      return new Promise<Response>((resolve) => {
        finish = resolve;
      });
    return response(200, {});
  }) as typeof fetch;
  const pending = host.call("GET", "/status");
  await host.call("POST", "/management-key/rotate");
  finish(response(401));
  expect((await pending).status).toBe(200);
  expect(authorizations.at(-1) === `Bearer ${next}`).toBe(true);
  expect(host.signedIn()).toBe(true);
  expect(local.getItem("pluxy.session") === next).toBe(true);
});

test("an old-key 401 that comes back before the rotation's reply waits for it and retries with the new key", async () => {
  const old = crypto.randomUUID();
  const next = crypto.randomUUID();
  const local = new MemoryStorage();
  local.setItem("pluxy.session", old);
  const { host } = tab(local);
  let rotated!: (response: Response) => void;
  const authorizations: string[] = [];
  globalThis.fetch = (async (url, init) => {
    const authorization = new Headers(init?.headers).get("Authorization") ?? "";
    if (String(url).endsWith("/management-key/rotate"))
      return new Promise<Response>((resolve) => {
        rotated = resolve;
      });
    authorizations.push(authorization);
    return response(authorization === `Bearer ${next}` ? 200 : 401, { key: next });
  }) as typeof fetch;
  const rotation = host.call("POST", "/management-key/rotate");
  const pending = host.call("GET", "/status");
  await Bun.sleep(10);
  rotated(response(200, { value: next }));
  expect((await rotation).status).toBe(200);
  expect((await pending).status).toBe(200);
  expect(authorizations).toEqual([`Bearer ${old}`, `Bearer ${next}`, `Bearer ${next}`]);
  expect(host.signedIn()).toBe(true);
});

test("an old-key 401 during a rotation that fails stays a 401", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", crypto.randomUUID());
  const { host } = tab(local);
  let rotated!: (response: Response) => void;
  globalThis.fetch = (async (url: RequestInfo | URL) => {
    if (String(url).endsWith("/management-key/rotate"))
      return new Promise<Response>((resolve) => {
        rotated = resolve;
      });
    return response(401);
  }) as typeof fetch;
  const rotation = host.call("POST", "/management-key/rotate");
  const pending = host.call("GET", "/status");
  await Bun.sleep(10);
  rotated(response(500, { error: { code: "internal", message: "no" } }));
  expect((await rotation).status).toBe(500);
  expect((await pending).status).toBe(401);
});

test("an old-key 401 waits for a rotation that does not answer only so long", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", crypto.randomUUID());
  const { host } = tab(local, 50);
  globalThis.fetch = (async (url: RequestInfo | URL) => {
    if (String(url).endsWith("/management-key/rotate")) return new Promise<Response>(() => {});
    return response(401);
  }) as typeof fetch;
  void host.call("POST", "/management-key/rotate");
  const started = Date.now();
  expect((await host.call("GET", "/status")).status).toBe(401);
  expect(Date.now() - started).toBeLessThan(5000);
});

test("another remembered tab adopts rotation and retries its in-flight old-key call", async () => {
  const old = crypto.randomUUID();
  const next = crypto.randomUUID();
  const local = new MemoryStorage();
  local.setItem("pluxy.session", old);
  const first = tab(local);
  const second = tab(local);
  let finish!: (response: Response) => void;
  let calls = 0;
  globalThis.fetch = (async (url, init) => {
    if (String(url).endsWith("/management-key/rotate")) return response(200, { value: next });
    if (++calls === 1)
      return new Promise<Response>((resolve) => {
        finish = resolve;
      });
    return response(new Headers(init?.headers).get("Authorization") === `Bearer ${next}` ? 200 : 401, {
      key: next,
    });
  }) as typeof fetch;
  const pending = second.host.call("GET", "/status");
  await first.host.call("POST", "/management-key/rotate");
  storageEvent(second.window, local, old, next);
  finish(response(401));
  expect((await pending).status).toBe(200);
  expect((await second.host.call("GET", "/status")).status).toBe(200);
  expect(local.getItem("pluxy.session") === next).toBe(true);
});

test("signOut after a 401 cannot erase a newer stored key before its storage event", async () => {
  const old = crypto.randomUUID();
  const next = crypto.randomUUID();
  const local = new MemoryStorage();
  local.setItem("pluxy.session", old);
  const { host } = tab(local);
  globalThis.fetch = (async () => response(401)) as unknown as typeof fetch;
  expect((await host.call("GET", "/status")).status).toBe(401);
  local.setItem("pluxy.session", next);
  host.signOut();
  expect(local.getItem("pluxy.session") === next).toBe(true);
});

test("a normal 401 still signs out and clears its rejected stored key", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", crypto.randomUUID());
  const { host } = tab(local);
  globalThis.fetch = (async () => response(401)) as unknown as typeof fetch;
  expect((await host.call("GET", "/status")).status).toBe(401);
  host.signOut();
  expect(host.signedIn()).toBe(false);
  expect(local.getItem("pluxy.session")).toBeNull();
});

test("sign-in says why core refused it, and keeps the words for the cases it already named", async () => {
  const error = (code: string, message: string) => ({ error: { code, message } });
  const asked = async (status: number, body?: unknown) => {
    const { host } = tab();
    globalThis.fetch = (async () => response(status, body)) as unknown as typeof fetch;
    return host.signIn("k", false);
  };
  const off = await asked(403, error("remote_disabled", "remote management is off: ..."));
  expect(off).toBe(
    "This pluxy answers only the computer it runs on. On that computer, open pluxy's panel and turn on Settings › Access › Let other computers manage pluxy, or set \"management_allow_remote\": true in pluxy's config.json (run pluxy help there to see where the file is). pluxy picks the change up by itself, so then just sign in again.",
  );
  expect(
    await asked(
      403,
      error("blocked", "too many failed management keys from this address; try again in 29m58s"),
    ),
  ).toBe(
    "The reply from pluxy was 403: too many failed management keys from this address; try again in 29m58s",
  );
  expect(await asked(502)).toBe("The reply from pluxy was 502.");
  expect(await asked(401, error("unauthorized", "invalid management key"))).toBe(
    "This management key was not accepted.",
  );
  expect(await asked(404)).toBe("No pluxy answered at this address.");
  expect(await asked(200, { key: "session" })).toBeUndefined();
  expect(await asked(200, {})).toContain("session");
});

test("a sign-in code from the app signs this tab in with the key core gives, and leaves a remembered key alone", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "remembered-key");
  const { window, host } = tab(local);
  const sent: { url: string; method?: string; authorization: string | null; body?: unknown }[] = [];
  globalThis.fetch = (async (url, init) => {
    const headers = new Headers(init?.headers);
    sent.push({
      url: String(url),
      method: init?.method,
      authorization: headers.get("Authorization"),
      body: typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
    });
    return String(url).endsWith("/panel/sign-in") ? response(200, { key: "given-key" }) : response(200, {});
  }) as typeof fetch;
  expect(await host.signInWithCode("ABCDEFGHIJKLMNOPQRSTUVWXYZ")).toBeUndefined();
  expect(host.signedIn()).toBe(true);
  expect(window.sessionStorage.getItem("pluxy.session")).toBe("given-key");
  expect(local.getItem("pluxy.session")).toBe("remembered-key");
  await host.call("GET", "/status");
  expect(sent).toEqual([
    {
      url: "/v0/management/panel/sign-in",
      method: "POST",
      authorization: null,
      body: { code: "ABCDEFGHIJKLMNOPQRSTUVWXYZ" },
    },
    { url: "/v0/management/status", method: "GET", authorization: "Bearer given-key", body: undefined },
  ]);
});

test("a sign-in code core refuses leaves the tab signed out and says what to do", async () => {
  const asked = async (status: number, body?: unknown) => {
    const { window, host } = tab();
    globalThis.fetch = (async () => response(status, body)) as unknown as typeof fetch;
    const why = await host.signInWithCode("ABCDEFGHIJKLMNOPQRSTUVWXYZ");
    expect(host.signedIn()).toBe(false);
    expect(window.sessionStorage.values.size).toBe(0);
    return why;
  };
  expect(await asked(401, { error: { code: "unauthorized", message: "used" } })).toBe(
    "This sign-in link was already used or is more than a minute old. Open the panel from the pluxy app or with pluxy panel again, or sign in with the management key.",
  );
  expect(await asked(403, { error: { code: "local_only", message: "taken only by pluxy's panel" } })).toBe(
    "The reply from pluxy was 403: taken only by pluxy's panel",
  );
  expect(await asked(200, {})).toBe("The reply from pluxy was 200.");
  expect(await asked(200, { key: "" })).toBe("The reply from pluxy was 200.");
});

test("a sign-in code that core never answers gives up after the timeout and leaves the tab signed out", async () => {
  const { window, host } = tab(new MemoryStorage(), undefined, 20);
  let waited: AbortSignal | undefined;
  globalThis.fetch = ((_url, init) => {
    waited = init?.signal ?? undefined;
    return new Promise((_resolve, reject) => {
      init?.signal?.addEventListener("abort", () => reject(init.signal?.reason));
    });
  }) as typeof fetch;
  expect(await host.signInWithCode("ABCDEFGHIJKLMNOPQRSTUVWXYZ")).toBe("Could not reach pluxy.");
  expect(waited).toBeDefined();
  expect(host.signedIn()).toBe(false);
  expect(window.sessionStorage.values.size).toBe(0);
});

test("the refusal probe asks status with no key and reports the text only for remote_disabled", async () => {
  const asked = async (status: number, body?: unknown) => {
    const { host, window } = tab();
    const seen: { url: string; headers: Headers }[] = [];
    globalThis.fetch = (async (url, init) => {
      seen.push({ url: String(url), headers: new Headers(init?.headers) });
      return response(status, body);
    }) as typeof fetch;
    const refusal = await host.managementRefusal?.();
    expect(seen).toHaveLength(1);
    expect(seen[0]?.url).toBe("/v0/management/status");
    expect(seen[0]?.headers.has("Authorization")).toBe(false);
    expect(window.localStorage.values.size).toBe(0);
    expect(window.sessionStorage.values.size).toBe(0);
    return refusal;
  };
  expect(
    await asked(403, { error: { code: "remote_disabled", message: "remote management is off" } }),
  ).toStartWith("This pluxy answers only the computer it runs on.");
  expect(await asked(401, { error: { code: "unauthorized", message: "missing management key" } })).toBe(
    undefined,
  );
  expect(await asked(403, { error: { code: "blocked", message: "too many failed" } })).toBe(undefined);
  expect(await asked(404)).toBe(undefined);
  expect(await asked(200, {})).toBe(undefined);
});

test("the refusal probe sends nothing when the panel was served from this computer", async () => {
  for (const origin of ["http://127.0.0.1:8317", "http://localhost:8317", "http://[::1]:8317"]) {
    const { host, window } = tab();
    window.location.origin = origin;
    let asked = 0;
    globalThis.fetch = (async () => {
      asked++;
      return response(403, { error: { code: "remote_disabled", message: "remote management is off" } });
    }) as unknown as typeof fetch;
    expect(await host.managementRefusal?.()).toBeUndefined();
    expect(asked).toBe(0);
  }
});

test("the refusal probe finds nothing when pluxy cannot be reached", async () => {
  const { host } = tab();
  globalThis.fetch = (async () => {
    throw new TypeError("network down");
  }) as unknown as typeof fetch;
  expect(await host.managementRefusal?.()).toBeUndefined();
});

function sse(chunks: string[], status = 200) {
  const encoder = new TextEncoder();
  let at = 0;
  const body = new ReadableStream<Uint8Array>({
    pull(controller) {
      const chunk = chunks[at++];
      if (chunk === undefined) controller.close();
      else controller.enqueue(encoder.encode(chunk));
    },
  });
  return new Response(body, { status, headers: { "Content-Type": "text/event-stream" } });
}

const eventLine = (type: string, id: number) =>
  `id: ${id}\nevent: ${type}\ndata: ${JSON.stringify({ id, type, at: "2026-12-01T10:00:00Z" })}\n\n`;

async function eventsOf(host: ReturnType<typeof browserHost>, types: string[] = []) {
  const got: string[] = [];
  const ends: (string | undefined)[] = [];
  const ended = new Promise<void>((resolve) => {
    host.events?.(
      types,
      (e) => got.push(e.type),
      (why) => {
        ends.push(why);
        resolve();
      },
    );
  });
  return { got, ends, ended };
}

test("events reads the stream with the key in the header, across split chunks and CRLF", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "k1");
  const { host } = tab(local);
  const seen: { url: string; authorization: string | null }[] = [];
  const whole = `${eventLine("ready", 0)}: keep-alive\n\n${eventLine("package.changed", 7)}`.replaceAll(
    "\n",
    "\r\n",
  );
  const cut = whole.indexOf("package") + 3;
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    seen.push({ url: String(url), authorization: new Headers(init?.headers).get("Authorization") });
    return sse([whole.slice(0, 20), whole.slice(20, cut), whole.slice(cut)]);
  }) as unknown as typeof fetch;
  const run = await eventsOf(host, ["package.changed", "other"]);
  await run.ended;
  expect(seen).toEqual([
    { url: "/v0/management/events?types=package.changed%2Cother", authorization: "Bearer k1" },
  ]);
  expect(run.got).toEqual(["ready", "package.changed"]);
  expect(run.ends).toEqual([undefined]);
});

test("events ends as unsupported on a 404 and with the status otherwise, without reading", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "k1");
  const { host } = tab(local);
  for (const [status, why] of [
    [404, "unsupported"],
    [502, "status 502"],
  ] as const) {
    let calls = 0;
    globalThis.fetch = (async () => {
      calls++;
      return response(status);
    }) as unknown as typeof fetch;
    const run = await eventsOf(host);
    await run.ended;
    expect(run.ends).toEqual([why]);
    expect(calls).toBe(1);
  }
});

const tick = () => new Promise((r) => setTimeout(r, 5));

test("a 401 stream waits for a new key, then ends so it can reopen with it", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "old");
  const { host } = tab(local);
  const auth: (string | null)[] = [];
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    auth.push(new Headers(init?.headers).get("Authorization"));
    if (String(url).endsWith("/management-key/rotate")) return response(200, { value: "rotated" });
    if (String(url).endsWith("/panel/sessions"))
      return response(200, { key: new Headers(init?.headers).get("Authorization")?.slice(7) });
    if (String(url).endsWith("/status")) return response(200, {});
    return response(401);
  }) as unknown as typeof fetch;
  const run = await eventsOf(host);
  await tick();
  expect(run.ends).toEqual([]);
  await host.call("POST", "/management-key/rotate");
  await run.ended;
  expect(run.ends).toEqual(["key_changed"]);
  expect(auth).toEqual(["Bearer old", "Bearer old", "Bearer rotated"]);

  const other = await eventsOf(host);
  await tick();
  host.signOut();
  await tick();
  expect(other.ends).toEqual([]);
  await host.signIn("signed-in-again", true);
  await other.ended;
  expect(other.ends).toEqual(["key_changed"]);
});

test("a key another tab stored wakes a waiting stream when the key is remembered", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "old");
  const { host, window } = tab(local);
  globalThis.fetch = (async () => response(401)) as unknown as typeof fetch;
  const run = await eventsOf(host);
  await tick();
  storageEvent(window, local, "old", "new");
  await run.ended;
  expect(run.ends).toEqual(["key_changed"]);
});

test("after another tab's rotation, signing out removes the key that replaced the rejected one", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "A");
  const { host, window } = tab(local);
  globalThis.fetch = (async (_url: RequestInfo | URL, init?: RequestInit) =>
    new Headers(init?.headers).get("Authorization") === "Bearer B"
      ? sse([eventLine("ready", 0)])
      : response(401)) as unknown as typeof fetch;
  const parked = await eventsOf(host);
  await tick();
  local.setItem("pluxy.session", "B");
  storageEvent(window, local, "A", "B");
  await parked.ended;
  const reopened = await eventsOf(host);
  await reopened.ended;
  expect(reopened.got).toEqual(["ready"]);
  host.signOut();
  expect(local.getItem("pluxy.session")).toBeNull();
  expect(tab(local).host.signedIn()).toBe(false);
});

test("a call that succeeds with an adopted key lets sign-out remove it", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "A");
  const { host, window } = tab(local);
  globalThis.fetch = (async (_url: RequestInfo | URL, init?: RequestInit) =>
    response(
      new Headers(init?.headers).get("Authorization") === "Bearer B" ? 200 : 401,
      {},
    )) as unknown as typeof fetch;
  expect((await host.call("GET", "/status")).status).toBe(401);
  local.setItem("pluxy.session", "B");
  storageEvent(window, local, "A", "B");
  expect((await host.call("GET", "/status")).status).toBe(200);
  host.signOut();
  expect(local.getItem("pluxy.session")).toBeNull();
});

test("signing out right after adopting another tab's key removes that key", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "A");
  const { host, window } = tab(local);
  globalThis.fetch = (async () => response(401)) as unknown as typeof fetch;
  expect((await host.call("GET", "/status")).status).toBe(401);
  local.setItem("pluxy.session", "B");
  storageEvent(window, local, "A", "B");
  host.signOut();
  expect(local.getItem("pluxy.session")).toBeNull();
});

test("stopping a stream that waits for a new key reports nothing", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "old");
  const { host, window } = tab(local);
  globalThis.fetch = (async () => response(401)) as unknown as typeof fetch;
  const ends: (string | undefined)[] = [];
  const stop = host.events?.(
    [],
    () => {},
    (why) => ends.push(why),
  );
  await tick();
  stop?.();
  storageEvent(window, local, "old", "new");
  await tick();
  expect(ends).toEqual([]);
});

test("events without a key ends as unauthorized and sends nothing", async () => {
  const { host } = tab();
  let calls = 0;
  globalThis.fetch = (async () => {
    calls++;
    return response(200);
  }) as unknown as typeof fetch;
  const run = await eventsOf(host);
  await run.ended;
  expect(run.ends).toEqual(["unauthorized"]);
  expect(calls).toBe(0);
});

test("events retries once with a key another tab rotated to", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "old");
  const { host, window } = tab(local);
  const auth: (string | null)[] = [];
  globalThis.fetch = (async (_url: RequestInfo | URL, init?: RequestInit) => {
    auth.push(new Headers(init?.headers).get("Authorization"));
    if (auth.length === 1) {
      storageEvent(window, local, "old", "new");
      return response(401);
    }
    return sse([eventLine("ready", 0)]);
  }) as unknown as typeof fetch;
  const run = await eventsOf(host);
  await run.ended;
  expect(auth).toEqual(["Bearer old", "Bearer new"]);
  expect(run.got).toEqual(["ready"]);
});

test("stopping aborts the request, and nothing is reported afterwards", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "k1");
  const { host } = tab(local);
  let aborted = false;
  globalThis.fetch = (async (_url: RequestInfo | URL, init?: RequestInit) => {
    init?.signal?.addEventListener("abort", () => {
      aborted = true;
    });
    const body = new ReadableStream<Uint8Array>({
      start(controller) {
        controller.enqueue(new TextEncoder().encode(eventLine("ready", 0)));
        init?.signal?.addEventListener("abort", () => controller.error(new DOMException("x", "AbortError")));
      },
    });
    return new Response(body, { status: 200 });
  }) as unknown as typeof fetch;
  const got: string[] = [];
  const ends: (string | undefined)[] = [];
  const stop = host.events?.(
    [],
    (e) => got.push(e.type),
    (why) => ends.push(why),
  );
  while (got.length === 0) await new Promise((r) => setTimeout(r, 1));
  stop?.();
  await new Promise((r) => setTimeout(r, 20));
  expect(aborted).toBe(true);
  expect(ends).toEqual([]);
});

test("a stream cut by the network ends without a reason, and an unreachable core as unreachable", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", "k1");
  const { host } = tab(local);
  globalThis.fetch = (async () =>
    new Response(
      new ReadableStream<Uint8Array>({
        start(controller) {
          controller.error(new TypeError("network"));
        },
      }),
      { status: 200 },
    )) as unknown as typeof fetch;
  const cut = await eventsOf(host);
  await cut.ended;
  expect(cut.ends).toEqual([undefined]);
  globalThis.fetch = (async () => {
    throw new TypeError("offline");
  }) as unknown as typeof fetch;
  const down = await eventsOf(host);
  await down.ended;
  expect(down.ends).toEqual(["unreachable"]);
});

class LinkedStorage extends MemoryStorage {
  constructor(
    shared: Map<string, string>,
    private readonly announce: (
      from: LinkedStorage,
      name: string,
      was: string | null,
      now: string | null,
    ) => void,
  ) {
    super();
    this.values = shared;
  }
  override setItem(name: string, value: string) {
    const was = this.getItem(name);
    super.setItem(name, value);
    this.announce(this, name, was, value);
  }
  override removeItem(name: string) {
    const was = this.getItem(name);
    super.removeItem(name);
    this.announce(this, name, was, null);
  }
}

function device() {
  const shared = new Map<string, string>();
  const windows = new Map<LinkedStorage, EventTarget>();
  const announce = (from: LinkedStorage, key: string, oldValue: string | null, newValue: string | null) => {
    for (const [area, window] of windows) {
      if (area !== from)
        window.dispatchEvent(
          Object.assign(new Event("storage"), { key, storageArea: area, oldValue, newValue }),
        );
    }
  };
  return {
    shared,
    open() {
      const local = new LinkedStorage(shared, announce);
      const opened = tab(local);
      windows.set(local, opened.window);
      return { host: opened.host, local };
    },
  };
}

function core(first: string) {
  const state = { current: first, issued: 0, delays: [] as Promise<void>[], checked: [] as string[] };
  const fetcher = (async (url: RequestInfo | URL, init?: RequestInit) => {
    const bearer = new Headers(init?.headers).get("Authorization") ?? "";
    const accepted = bearer === `Bearer ${state.current}`;
    if (String(url).endsWith("/management-key/rotate")) {
      if (!accepted) return response(401);
      state.current = `K${++state.issued}`;
      const reply = response(200, { value: state.current });
      await state.delays.shift();
      return reply;
    }
    state.checked.push(bearer);
    if (String(url).endsWith("/events")) return accepted ? sse([eventLine("ready", 0)]) : response(401);
    return response(accepted ? 200 : 401, { key: state.current });
  }) as unknown as typeof fetch;
  return { state, fetcher };
}

test("two tabs replacing the key at once, with the replies out of order, end on the key core accepts", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const first = world.open().host;
  const second = world.open().host;
  const fake = core("K0");
  globalThis.fetch = fake.fetcher;
  let release!: () => void;
  fake.state.delays.push(
    new Promise<void>((resolve) => {
      release = resolve;
    }),
  );
  const slow = first.call<{ value?: string }>("POST", "/management-key/rotate");
  await tick();
  expect(fake.state.current).toBe("K1");
  expect(await second.signIn("K1", true)).toBeUndefined();
  const quick = await second.call<{ value?: string }>("POST", "/management-key/rotate");
  expect(quick.status).toBe(200);
  expect(fake.state.current).toBe("K2");
  release();
  const late = await slow;
  expect(late.status).toBe(409);
  expect(late.body).toBeUndefined();
  expect(late.error?.code).toBe("key_replaced");
  expect(late.error?.message).toContain("replaced again");
  expect(world.shared.get("pluxy.session")).toBe("K2");
  for (const host of [first, second]) {
    expect(host.signedIn()).toBe(true);
    expect((await host.call("GET", "/status")).status).toBe(200);
  }
});

test("a replaced key is checked with core before a tab keeps it", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const { host } = world.open();
  const fake = core("K0");
  globalThis.fetch = fake.fetcher;
  const reply = await host.call<{ value?: string }>("POST", "/management-key/rotate");
  expect(reply.status).toBe(200);
  expect(reply.body?.value).toBe("K1");
  expect(fake.state.checked).toEqual(["Bearer K1"]);
  expect(world.shared.get("pluxy.session")).toBe("K1");
});

test("a rotation with no session reply shows the new key once without storing it", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const { host } = world.open();
  globalThis.fetch = (async (url: RequestInfo | URL) => {
    if (String(url).endsWith("/management-key/rotate")) return response(200, { value: "K1" });
    throw new TypeError("offline");
  }) as unknown as typeof fetch;
  const reply = await host.call<{ value?: string }>("POST", "/management-key/rotate");
  expect(reply.status).toBe(200);
  expect(reply.body?.value).toBe("K1");
  expect(world.shared.get("pluxy.session")).not.toBe("K1");
});

function heldCheck(newKey: string) {
  let release: () => void = () => {};
  const held = new Promise<void>((r) => {
    release = r;
  });
  let checking: () => void = () => {};
  const started = new Promise<void>((r) => {
    checking = r;
  });
  const fetcher = (async (url: RequestInfo | URL) => {
    if (String(url).endsWith("/management-key/rotate")) return response(200, { value: newKey });
    checking();
    await held;
    return response(200, {});
  }) as unknown as typeof fetch;
  return { fetcher, started, release };
}

test("a key another tab kept while this tab's check was answered late is not overwritten", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const first = world.open();
  const second = world.open();
  const check = heldCheck("K1");
  globalThis.fetch = check.fetcher;
  const rotation = first.host.call<{ value?: string }>("POST", "/management-key/rotate");
  await check.started;
  second.local.setItem("pluxy.session", "K2");
  check.release();
  const reply = await rotation;
  expect(reply.status).toBe(409);
  expect(reply.error?.code).toBe("key_replaced");
  expect(world.shared.get("pluxy.session")).toBe("K2");
});

test("signing out while a rotation's key is being checked keeps the tab signed out", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const { host } = world.open();
  const check = heldCheck("K1");
  globalThis.fetch = check.fetcher;
  const rotation = host.call("POST", "/management-key/rotate");
  await check.started;
  host.signOut();
  check.release();
  expect((await rotation).status).toBe(401);
  expect(host.signedIn()).toBe(false);
  expect(world.shared.get("pluxy.session")).toBeUndefined();
});

test("a tab that adopted a key core refuses goes back to the key it rotated to and checked", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const first = world.open();
  const second = world.open();
  const fake = core("K0");
  globalThis.fetch = fake.fetcher;
  expect((await first.host.call("POST", "/management-key/rotate")).status).toBe(200);
  second.local.setItem("pluxy.session", "stale");
  expect(world.shared.get("pluxy.session")).toBe("stale");
  expect((await first.host.call("GET", "/status")).status).toBe(200);
  expect(world.shared.get("pluxy.session")).toBe("K1");
  expect(first.host.signedIn()).toBe(true);
  expect((await second.host.call("GET", "/status")).status).toBe(200);
});

test("a stream that the adopted key does not open ends so it can reopen with the key this tab checked", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const first = world.open();
  const second = world.open();
  globalThis.fetch = core("K0").fetcher;
  expect((await first.host.call("POST", "/management-key/rotate")).status).toBe(200);
  second.local.setItem("pluxy.session", "stale");
  const run = await eventsOf(first.host);
  await run.ended;
  expect(run.ends).toEqual(["key_changed"]);
  expect(world.shared.get("pluxy.session")).toBe("K1");
  const reopened = await eventsOf(first.host);
  await reopened.ended;
  expect(reopened.got).toEqual(["ready"]);
});

test("a tab whose own checked key core has replaced since still ends up signed out", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const first = world.open();
  const fake = core("K0");
  globalThis.fetch = fake.fetcher;
  expect((await first.host.call("POST", "/management-key/rotate")).status).toBe(200);
  fake.state.current = "program";
  expect((await first.host.call("GET", "/status")).status).toBe(401);
  expect((await first.host.call("GET", "/status")).status).toBe(401);
  expect(fake.state.checked).toEqual(["Bearer K1", "Bearer K1", "Bearer K1"]);
  first.host.signOut();
  expect(first.host.signedIn()).toBe(false);
  expect(world.shared.has("pluxy.session")).toBe(false);
});

function heldRotation(newKey: string, check: () => Response | Promise<Response>, current?: () => string) {
  let release: () => void = () => {};
  const held = new Promise<void>((r) => {
    release = r;
  });
  let rotating: () => void = () => {};
  const started = new Promise<void>((r) => {
    rotating = r;
  });
  const fetcher = (async (url: RequestInfo | URL, init?: RequestInit) => {
    if (String(url).endsWith("/management-key/rotate")) {
      rotating();
      await held;
      return response(200, { value: newKey });
    }
    const bearer = new Headers(init?.headers).get("Authorization") ?? "";
    if (current && bearer !== `Bearer ${newKey}`)
      return response(bearer === `Bearer ${current()}` ? 200 : 401, {});
    return check();
  }) as unknown as typeof fetch;
  return { fetcher, started, release };
}

test("a key another tab kept while this tab's rotation was out is not overwritten when the new key cannot be checked", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const first = world.open();
  const second = world.open();
  const rotation = heldRotation("K1", () => {
    throw new TypeError("offline");
  });
  globalThis.fetch = rotation.fetcher;
  const pending = first.host.call("POST", "/management-key/rotate");
  await rotation.started;
  second.local.setItem("pluxy.session", "K2");
  rotation.release();
  const reply = await pending;
  expect(reply.status).toBe(409);
  expect(world.shared.get("pluxy.session")).toBe("K2");
});

test("a tab that keeps its key for this tab only does not erase a key another tab remembered meanwhile", async () => {
  const world = device();
  const remembered = world.open();
  const sessionOnly = world.open();
  globalThis.fetch = (async () => response(200, { key: "K0" })) as unknown as typeof fetch;
  expect(await sessionOnly.host.signIn("K0", false)).toBeUndefined();
  const rotation = heldRotation("K1", () => {
    throw new TypeError("offline");
  });
  globalThis.fetch = rotation.fetcher;
  const pending = sessionOnly.host.call("POST", "/management-key/rotate");
  await rotation.started;
  remembered.local.setItem("pluxy.session", "K2");
  rotation.release();
  expect((await pending).status).toBe(409);
  expect(world.shared.get("pluxy.session")).toBe("K2");
});

test("a rotation that core answered after another tab's keeps its own key when the other tab's key no longer works", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const first = world.open();
  const second = world.open();
  const rotation = heldRotation(
    "K2",
    () => response(200, { key: "K2" }),
    () => "K2",
  );
  globalThis.fetch = rotation.fetcher;
  const pending = first.host.call<{ value?: string }>("POST", "/management-key/rotate");
  await rotation.started;
  second.local.setItem("pluxy.session", "K1");
  rotation.release();
  const reply = await pending;
  expect(reply.status).toBe(200);
  expect(reply.body?.value).toBe("K2");
  expect(world.shared.get("pluxy.session")).toBe("K2");
});

test("another tab removing a stale key while this tab checks its own rotated key does not lose it", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const first = world.open();
  const second = world.open();
  let current = "K0";
  let release: () => void = () => {};
  let holding = false;
  let held: Promise<void> = Promise.resolve();
  let checking: () => void = () => {};
  let started: Promise<void> = Promise.resolve();
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    const bearer = new Headers(init?.headers).get("Authorization") ?? "";
    if (String(url).endsWith("/management-key/rotate")) {
      current = "K1";
      return response(200, { value: "K1" });
    }
    if (holding && bearer === "Bearer K1") {
      checking();
      await held;
    }
    return response(bearer === `Bearer ${current}` ? 200 : 401, { key: current });
  }) as unknown as typeof fetch;
  expect((await first.host.call("POST", "/management-key/rotate")).status).toBe(200);
  second.local.setItem("pluxy.session", "stale");
  holding = true;
  held = new Promise<void>((r) => {
    release = r;
  });
  started = new Promise<void>((r) => {
    checking = r;
  });
  const pending = first.host.call("GET", "/status");
  await started;
  second.local.removeItem("pluxy.session");
  release();
  expect((await pending).status).toBe(200);
  expect(world.shared.get("pluxy.session")).toBe("K1");
});

test("a rotated key core accepted is recovered after the check of another tab's key could not be made", async () => {
  const world = device();
  world.shared.set("pluxy.session", "K0");
  const first = world.open();
  const second = world.open();
  let stage = "rotating";
  let release: () => void = () => {};
  const held = new Promise<void>((r) => {
    release = r;
  });
  let rotating: () => void = () => {};
  const started = new Promise<void>((r) => {
    rotating = r;
  });
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    const bearer = new Headers(init?.headers).get("Authorization") ?? "";
    if (String(url).endsWith("/management-key/rotate")) {
      rotating();
      await held;
      return response(200, { value: "K1" });
    }
    if (bearer === "Bearer K1") return response(200, { key: "K1" });
    if (stage === "offline") throw new TypeError("offline");
    return response(401, {});
  }) as unknown as typeof fetch;
  const pending = first.host.call("POST", "/management-key/rotate");
  await started;
  second.local.setItem("pluxy.session", "stale");
  stage = "offline";
  release();
  expect((await pending).status).toBe(409);
  stage = "online";
  expect((await first.host.call("GET", "/status")).status).toBe(200);
  expect(first.host.signedIn()).toBe(true);
  expect(world.shared.get("pluxy.session")).toBe("K1");
});

test("a call given an abort signal stops its fetch when aborted, and that is not counted as core not answering", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", crypto.randomUUID());
  Object.defineProperty(globalThis, "window", {
    configurable: true,
    value: Object.assign(new EventTarget(), {
      localStorage: local,
      sessionStorage: new MemoryStorage(),
      location: { origin: "http://core.test:8400" },
    }),
  });
  const heard: boolean[] = [];
  const host = browserHost({ heard: (answered) => heard.push(answered) });
  globalThis.fetch = ((_url, init) =>
    new Promise((_resolve, reject) => {
      init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
    })) as typeof fetch;
  const control = new AbortController();
  const read = host.call("GET", "/requests", undefined, { signal: control.signal });
  control.abort();
  expect(await read).toEqual({ status: 0 });
  expect(heard).toEqual([]);
});

test("a rejected status check ends the active session but losing contact keeps it", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.session", crypto.randomUUID());
  const { host } = tab(local);
  const stop = host.onSessionEnded?.(() => host.signOut());
  let offline = true;
  globalThis.fetch = (async (_url) => {
    if (offline) throw new TypeError("offline");
    return response(401);
  }) as typeof fetch;
  await host.call("GET", "/status");
  expect(host.signedIn()).toBe(true);
  offline = false;
  await host.call("GET", "/status");
  expect(host.signedIn()).toBe(false);
  expect(local.getItem("pluxy.session")).toBeNull();
  stop?.();
});
