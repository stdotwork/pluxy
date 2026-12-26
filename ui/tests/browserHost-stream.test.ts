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

function tab(key: string | null = "k1", heard?: (answered: boolean) => void) {
  const local = new MemoryStorage();
  if (key) local.setItem("pluxy.session", key);
  const window = Object.assign(new EventTarget(), {
    localStorage: local,
    sessionStorage: new MemoryStorage(),
    location: { origin: "http://core.test:8400" },
  });
  Object.defineProperty(globalThis, "window", { configurable: true, value: window });
  return browserHost({ heard, rotationWaitMs: 10 });
}

function ndjson(chunks: string[], status = 200) {
  const encoder = new TextEncoder();
  let at = 0;
  const body = new ReadableStream<Uint8Array>({
    pull(controller) {
      const chunk = chunks[at++];
      if (chunk === undefined) controller.close();
      else controller.enqueue(encoder.encode(chunk));
    },
  });
  return new Response(body, { status, headers: { "Content-Type": "application/x-ndjson" } });
}

const RUN = "/extensions/commands/run";

test("it posts the body as JSON with the key, and hands over each line across chunks cut anywhere", async () => {
  const host = tab();
  const seen: { url: string; method?: string; authorization: string | null; body: unknown }[] = [];
  const whole = '{"type":"start"}\n{"type":"out","text":"1\\n"}\n{"type":"exit","code":3}\n';
  globalThis.fetch = (async (url: RequestInfo | URL, init?: RequestInit) => {
    seen.push({
      url: String(url),
      method: init?.method,
      authorization: new Headers(init?.headers).get("Authorization"),
      body: JSON.parse(String(init?.body)),
    });
    return ndjson([whole.slice(0, 5), whole.slice(5, 40), whole.slice(40)]);
  }) as unknown as typeof fetch;
  const got: unknown[] = [];
  const end = await host.stream?.(
    RUN,
    { command: "c", stream: true },
    (l) => got.push(l),
    new AbortController().signal,
  );
  expect(end).toEqual({ status: 200 });
  expect(got).toEqual([{ type: "start" }, { type: "out", text: "1\n" }, { type: "exit", code: 3 }]);
  expect(seen).toEqual([
    {
      url: "/v0/management/extensions/commands/run",
      method: "POST",
      authorization: "Bearer k1",
      body: { command: "c", stream: true },
    },
  ]);
});

test("a refusal before the run ends it with the status and the error, and no lines", async () => {
  const host = tab();
  globalThis.fetch = (async () =>
    new Response(JSON.stringify({ error: { code: "not_found", message: 'no package declares "x"' } }), {
      status: 404,
    })) as unknown as typeof fetch;
  const got: unknown[] = [];
  const end = await host.stream?.(RUN, {}, (l) => got.push(l), new AbortController().signal);
  expect(end).toEqual({ status: 404, error: { code: "not_found", message: 'no package declares "x"' } });
  expect(got).toEqual([]);
});

test("a refusal with no JSON body still gives its status", async () => {
  const host = tab();
  globalThis.fetch = (async () => new Response("<html>", { status: 502 })) as unknown as typeof fetch;
  const end = await host.stream?.(RUN, {}, () => {}, new AbortController().signal);
  expect(end).toEqual({ status: 502, error: undefined });
});

test("with no key it answers 401 without asking core", async () => {
  const host = tab(null);
  let asked = false;
  globalThis.fetch = (async () => {
    asked = true;
    return ndjson([]);
  }) as unknown as typeof fetch;
  const end = await host.stream?.(RUN, {}, () => {}, new AbortController().signal);
  expect(end?.status).toBe(401);
  expect(asked).toBe(false);
});

test("a rejected key ends it with 401, as a call does", async () => {
  const host = tab("old");
  globalThis.fetch = (async () =>
    new Response(JSON.stringify({ error: { code: "unauthorized", message: "no" } }), {
      status: 401,
    })) as unknown as typeof fetch;
  const end = await host.stream?.(RUN, {}, () => {}, new AbortController().signal);
  expect(end?.status).toBe(401);
});

test("a key that was rotated while it waited is tried once more", async () => {
  const host = tab("old");
  const used: (string | null)[] = [];
  globalThis.fetch = (async (_url: RequestInfo | URL, init?: RequestInit) => {
    used.push(new Headers(init?.headers).get("Authorization"));
    if (used.length === 1) {
      await host.call("POST", "/management-key/rotate");
      return new Response(null, { status: 401 });
    }
    if (String(_url).endsWith("/panel/sessions")) return new Response(JSON.stringify({ key: "new" }));
    if (String(_url).endsWith("/management-key/rotate"))
      return new Response(JSON.stringify({ value: "new" }), { status: 200 });
    return ndjson(['{"type":"exit"}\n']);
  }) as unknown as typeof fetch;
  const got: unknown[] = [];
  const end = await host.stream?.(RUN, {}, (l) => got.push(l), new AbortController().signal);
  expect(end).toEqual({ status: 200 });
  expect(used.at(-1)).toBe("Bearer new");
  expect(got).toEqual([{ type: "exit" }]);
});

test("aborting ends it with status 0 at once, passes the signal on, and hands over nothing more", async () => {
  const host = tab();
  const control = new AbortController();
  let signal: AbortSignal | null | undefined;
  globalThis.fetch = (async (_url: RequestInfo | URL, init?: RequestInit) => {
    signal = init?.signal;
    const encoder = new TextEncoder();
    const body = new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(encoder.encode('{"type":"out","text":"1\\n"}\n'));
        init?.signal?.addEventListener("abort", () => c.error(new DOMException("aborted", "AbortError")));
      },
    });
    return new Response(body, { status: 200 });
  }) as unknown as typeof fetch;
  const got: unknown[] = [];
  const ended = host.stream?.(
    RUN,
    {},
    (l) => {
      got.push(l);
      control.abort();
    },
    control.signal,
  );
  expect(await ended).toEqual({ status: 0 });
  expect(signal).toBe(control.signal);
  expect(got).toEqual([{ type: "out", text: "1\n" }]);
});

test("aborting before core answers ends it with status 0 and does not say core is unreachable", async () => {
  const heard: boolean[] = [];
  const host = tab("k1", (answered) => heard.push(answered));
  const control = new AbortController();
  globalThis.fetch = ((_url: RequestInfo | URL, init?: RequestInit) =>
    new Promise((_resolve, reject) => {
      init?.signal?.addEventListener("abort", () => reject(new DOMException("aborted", "AbortError")));
    })) as unknown as typeof fetch;
  const ended = host.stream?.(RUN, {}, () => {}, control.signal);
  control.abort();
  expect(await ended).toEqual({ status: 0 });
  expect(heard).toEqual([]);
});

test("when core cannot be reached it ends with status 0 and says so", async () => {
  const heard: boolean[] = [];
  const host = tab("k1", (answered) => heard.push(answered));
  globalThis.fetch = (async () => {
    throw new TypeError("fetch failed");
  }) as unknown as typeof fetch;
  expect(await host.stream?.(RUN, {}, () => {}, new AbortController().signal)).toEqual({ status: 0 });
  expect(heard).toEqual([false]);
});

test("a path that climbs out of the management API is refused before any request", async () => {
  const host = tab();
  let asked = false;
  globalThis.fetch = (async () => {
    asked = true;
    return ndjson([]);
  }) as unknown as typeof fetch;
  const end = await host.stream?.("/../x", {}, () => {}, new AbortController().signal);
  expect(end?.status).toBe(400);
  expect(asked).toBe(false);
});
