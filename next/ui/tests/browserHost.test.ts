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
const originalFetch = globalThis.fetch;
afterEach(() => {
  globalThis.fetch = originalFetch;
  if (originalWindow) Object.defineProperty(globalThis, "window", originalWindow);
  else Reflect.deleteProperty(globalThis, "window");
});
const response = (status: number, body?: unknown) =>
  new Response(body === undefined ? null : JSON.stringify(body), { status });
function tab(localStorage = new MemoryStorage(), rotationWaitMs?: number) {
  const window = Object.assign(new EventTarget(), {
    localStorage,
    sessionStorage: new MemoryStorage(),
    location: { origin: "http://core.test:8400" },
  });
  Object.defineProperty(globalThis, "window", { configurable: true, value: window });
  return { window, host: browserHost({ rotationWaitMs }) };
}
function storageEvent(window: EventTarget, storage: MemoryStorage, oldValue: string, newValue: string) {
  window.dispatchEvent(
    Object.assign(new Event("storage"), { key: "pluxy.key", storageArea: storage, oldValue, newValue }),
  );
}

test("its address is the origin that served the panel", () => {
  expect(tab().host.address).toBe("http://core.test:8400");
});

test("an old-key 401 after rotation retries with the new key", async () => {
  const old = crypto.randomUUID();
  const next = crypto.randomUUID();
  const local = new MemoryStorage();
  local.setItem("pluxy.key", old);
  const { host } = tab(local);
  let finish!: (response: Response) => void;
  const authorizations: string[] = [];
  globalThis.fetch = (async (url, init) => {
    authorizations.push(new Headers(init?.headers).get("Authorization") ?? "");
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
  expect(local.getItem("pluxy.key") === next).toBe(true);
});

test("an old-key 401 that comes back before the rotation's reply waits for it and retries with the new key", async () => {
  const old = crypto.randomUUID();
  const next = crypto.randomUUID();
  const local = new MemoryStorage();
  local.setItem("pluxy.key", old);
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
    return response(authorization === `Bearer ${next}` ? 200 : 401, {});
  }) as typeof fetch;
  const rotation = host.call("POST", "/management-key/rotate");
  const pending = host.call("GET", "/status");
  await Bun.sleep(10);
  rotated(response(200, { value: next }));
  expect((await rotation).status).toBe(200);
  expect((await pending).status).toBe(200);
  expect(authorizations).toEqual([`Bearer ${old}`, `Bearer ${next}`]);
  expect(host.signedIn()).toBe(true);
});

test("an old-key 401 during a rotation that fails stays a 401", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.key", crypto.randomUUID());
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
  local.setItem("pluxy.key", crypto.randomUUID());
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
  local.setItem("pluxy.key", old);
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
    return response(new Headers(init?.headers).get("Authorization") === `Bearer ${next}` ? 200 : 401, {});
  }) as typeof fetch;
  const pending = second.host.call("GET", "/status");
  await first.host.call("POST", "/management-key/rotate");
  storageEvent(second.window, local, old, next);
  finish(response(401));
  expect((await pending).status).toBe(200);
  expect((await second.host.call("GET", "/status")).status).toBe(200);
  expect(local.getItem("pluxy.key") === next).toBe(true);
});

test("signOut after a 401 cannot erase a newer stored key before its storage event", async () => {
  const old = crypto.randomUUID();
  const next = crypto.randomUUID();
  const local = new MemoryStorage();
  local.setItem("pluxy.key", old);
  const { host } = tab(local);
  globalThis.fetch = (async () => response(401)) as unknown as typeof fetch;
  expect((await host.call("GET", "/status")).status).toBe(401);
  local.setItem("pluxy.key", next);
  host.signOut();
  expect(local.getItem("pluxy.key") === next).toBe(true);
});

test("a normal 401 still signs out and clears its rejected stored key", async () => {
  const local = new MemoryStorage();
  local.setItem("pluxy.key", crypto.randomUUID());
  const { host } = tab(local);
  globalThis.fetch = (async () => response(401)) as unknown as typeof fetch;
  expect((await host.call("GET", "/status")).status).toBe(401);
  host.signOut();
  expect(host.signedIn()).toBe(false);
  expect(local.getItem("pluxy.key")).toBeNull();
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
    'This pluxy answers only the computer it runs on. On that computer, set "management_allow_remote": true in pluxy\'s config.json (run pluxy help there to see where the file is) and save it. It picks the change up by itself, so then just sign in again.',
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
  expect(await asked(200, {})).toBeUndefined();
});
