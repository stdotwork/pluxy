import { type CoreEvent, isCoreEvent } from "../kit/events";
import type { CallOptions, Feature, Host, Method, Reply, ReplyError, StreamEnd } from "../kit/host";
import { isLoopbackHost } from "../kit/loopback";
import { endQuotaSession } from "../kit/parts/hooks";
import { ndjsonParser } from "./ndjson";
import { API, CATCH_UP_AFTER_MS, forgetEarly, hasEarly, KEY, type PanelResponse, takeEarly } from "./places";
import { sseParser } from "./sse";

const ROTATE = "/management-key/rotate";
const ROTATION_WAIT_MS = 10_000;
export const HIDDEN_STREAM_MS = 5_000;
const SESSIONS = "/panel/sessions";
const QUOTA_SESSION = "pluxy.quotaSession";
const PREFS = "pluxy.";
const REPLACED_AGAIN = {
  code: "key_replaced",
  message:
    "The key was replaced again, by another window or program, before this window could start using the new one, so that key no longer works. Sign in again with the newest key.",
};

export function refusal(status: number, error?: { code: string; message: string }): string {
  if (status === 403 && error?.code === "remote_disabled") {
    return "This pluxy answers only the computer it runs on. On that computer, open pluxy's panel and turn on Settings › Access › Let other computers manage pluxy, or set \"management_allow_remote\": true in pluxy's config.json (run pluxy help there to see where the file is). pluxy picks the change up by itself, so then just sign in again.";
  }
  return error?.message
    ? `The reply from pluxy was ${status}: ${error.message}`
    : `The reply from pluxy was ${status}.`;
}

function store(kind: "localStorage" | "sessionStorage"): Storage | undefined {
  try {
    return window[kind];
  } catch {
    return undefined;
  }
}

function read(s: Storage | undefined, name: string): string | null {
  try {
    return s?.getItem(name) ?? null;
  } catch {
    return null;
  }
}

function write(s: Storage | undefined, name: string, value: string | null) {
  try {
    if (value === null) s?.removeItem(name);
    else s?.setItem(name, value);
  } catch {}
}

export function watchPref(name: string, fn: (value: string | null) => void) {
  window.addEventListener("storage", (event) => {
    if (event.storageArea === store("localStorage") && event.key === PREFS + name) fn(event.newValue);
  });
}

const SIGN_IN = "/panel/sign-in";
const SIGN_IN_TIMEOUT_MS = 10_000;
const LINK_REFUSED =
  "This sign-in link was already used or is more than a minute old. Open the panel from the pluxy app or with pluxy panel again, or sign in with the management key.";

export interface BrowserHost extends Host {
  whenSignedIn(): Promise<void>;
  signInWithCode(code: string): Promise<string | undefined>;
}

function givenKey(body: unknown): string | undefined {
  if (typeof body !== "object" || body === null || !("key" in body)) return undefined;
  return typeof body.key === "string" && body.key !== "" ? body.key : undefined;
}

export function browserHost(options?: {
  heard?: (answered: boolean) => void;
  rotationWaitMs?: number;
  signInTimeoutMs?: number;
}): BrowserHost {
  const local = store("localStorage");
  const session = store("sessionStorage");
  write(local, "pluxy.key", null);
  write(session, "pluxy.key", null);
  let key = read(session, KEY) ?? read(local, KEY);
  let remember = read(session, KEY) === null && read(local, KEY) !== null;

  let quotaSession = read(session, QUOTA_SESSION);
  function resetQuotaSession(next: string | null) {
    endQuotaSession();
    quotaSession = next;
    write(session, QUOTA_SESSION, next);
  }
  function followRememberedSession() {
    const current = read(local, QUOTA_SESSION) ?? "remembered";
    if (current !== quotaSession) resetQuotaSession(current);
  }
  if (!key) resetQuotaSession(null);
  else if (remember) followRememberedSession();
  window.addEventListener("pageshow", (event) => {
    if (event.persisted && remember) followRememberedSession();
  });

  let rejectedKey: string | undefined;
  let rotatedKey: string | undefined;
  let keyChanges = 0;
  let storedKeyWrites = 0;
  const sessionWatchers = new Set<() => void>();
  const keyWatchers = new Set<() => void>();
  function useKey(candidate: string) {
    key = candidate;
    keyChanges++;
    for (const watcher of [...keyWatchers]) watcher();
  }
  window.addEventListener("storage", (event) => {
    if (event.storageArea === local && event.key === KEY) storedKeyWrites++;
    if (remember && event.storageArea === local && event.key === QUOTA_SESSION) followRememberedSession();
    if (remember && event.storageArea === local && event.key === KEY && event.newValue) {
      if (event.newValue !== rejectedKey) rejectedKey = undefined;
      useKey(event.newValue);
    }
  });

  function accepted(used: string | null) {
    if (used !== null && used === key) rejectedKey = undefined;
  }

  function keep(candidate: string) {
    useKey(candidate);
    rejectedKey = undefined;
    write(remember ? local : session, KEY, candidate);
    write(remember ? session : local, KEY, null);
  }

  async function restore(rejected: string): Promise<string | undefined> {
    const own = rotatedKey;
    if (own === undefined || own === rejected) return undefined;
    if (key !== own) {
      const before = keyChanges;
      const checked = await send("GET", "/status", undefined, own);
      if (checked.status === 401 && rotatedKey === own) rotatedKey = undefined;
      if (checked.status !== 200 || keyChanges !== before || rotatedKey !== own) return undefined;
      keep(own);
    }
    return own;
  }

  const badPath = (path: string) => !path.startsWith("/") || path.split("/").includes("..");

  async function send<T>(
    method: Method,
    path: string,
    body: unknown,
    withKey: string | undefined,
    ifMatch?: string,
    signal?: AbortSignal,
  ): Promise<Reply<T>> {
    if (badPath(path)) {
      return { status: 400, error: { code: "invalid_request", message: `bad management path ${path}` } };
    }
    const headers: Record<string, string> =
      withKey === undefined
        ? { "X-Pluxy-Client": "panel" }
        : { Authorization: `Bearer ${withKey}`, "X-Pluxy-Client": "panel" };
    const raw = body instanceof Blob;
    if (ifMatch !== undefined) headers["If-Match"] = ifMatch;
    if (raw) headers["Content-Type"] = "application/gzip";
    else if (body !== undefined) headers["Content-Type"] = "application/json";
    if (method !== "GET") forgetEarly();
    const early = method === "GET" && ifMatch === undefined && !signal ? takeEarly(path, withKey) : undefined;
    let resp: PanelResponse;
    try {
      resp = await (early ??
        fetch(API + path, {
          method,
          headers,
          body: raw ? body : body === undefined ? undefined : JSON.stringify(body),
          credentials: "omit",
          cache: "no-store",
          redirect: "error",
          referrerPolicy: "no-referrer",
          signal,
        }));
    } catch {
      if (!signal?.aborted) options?.heard?.(false);
      return { status: 0 };
    }
    options?.heard?.(true);
    let text: string;
    try {
      text = await resp.text();
    } catch {
      return { status: 0 };
    }
    let json: unknown;
    try {
      json = text ? JSON.parse(text) : undefined;
    } catch {
      json = undefined;
    }
    const err = (json as { error?: ReplyError } | undefined)?.error;
    const etag = resp.headers.get("ETag");
    const tag = etag === null ? {} : { etag };
    return resp.ok
      ? { status: resp.status, body: json as T, ...tag }
      : { status: resp.status, error: err, ...(json === undefined ? {} : { details: json }), ...tag };
  }

  function keyOtherThan(rejected: string | null, signal?: AbortSignal): Promise<boolean> {
    return new Promise((resolve) => {
      const settle = (changed: boolean) => {
        keyWatchers.delete(watcher);
        signal?.removeEventListener("abort", aborted);
        resolve(changed);
      };
      const watcher = () => {
        if (key !== null && key !== rejected) settle(true);
      };
      const aborted = () => settle(false);
      if (signal?.aborted) return resolve(false);
      keyWatchers.add(watcher);
      signal?.addEventListener("abort", aborted);
      watcher();
    });
  }

  async function follow(
    types: readonly string[],
    on: (event: CoreEvent) => void,
    ended: (why?: string) => void,
    signal: AbortSignal,
  ) {
    const query = types.length > 0 ? `?types=${encodeURIComponent(types.join(","))}` : "";
    let resp: Response | undefined;
    let usedKey = key;
    for (let attempt = 0; attempt < 2; attempt++) {
      if (!usedKey) return ended("unauthorized");
      try {
        resp = await fetch(`${API}/events${query}`, {
          headers: { Authorization: `Bearer ${usedKey}`, Accept: "text/event-stream" },
          credentials: "omit",
          cache: "no-store",
          redirect: "error",
          referrerPolicy: "no-referrer",
          signal,
        });
      } catch {
        if (signal.aborted) return;
        options?.heard?.(false);
        return ended("unreachable");
      }
      options?.heard?.(true);
      if (resp.status !== 401 || !key || key === usedKey) break;
      await resp.body?.cancel().catch(() => {});
      usedKey = key;
    }
    if (!resp) return ended("unreachable");
    if (resp.status === 401) {
      await resp.body?.cancel().catch(() => {});
      if (usedKey && (await restore(usedKey))) return signal.aborted ? undefined : ended("key_changed");
      rejectedKey = usedKey ?? undefined;
      if (await keyOtherThan(usedKey, signal)) ended("key_changed");
      return;
    }
    if (resp.ok) accepted(usedKey);
    if (resp.status === 404 || !resp.ok || !resp.body) {
      await resp.body?.cancel().catch(() => {});
      return ended(resp.status === 404 ? "unsupported" : `status ${resp.status}`);
    }
    const parser = sseParser((frame) => {
      if (signal.aborted) return;
      let parsed: unknown;
      try {
        parsed = JSON.parse(frame.data);
      } catch {
        return;
      }
      if (!isCoreEvent(parsed)) return;
      if (parsed.type !== "ready") forgetEarly();
      on(parsed);
    });
    const reader = resp.body.pipeThrough(new TextDecoderStream()).getReader();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        parser.push(value);
      }
    } catch {
      if (signal.aborted) return;
    }
    if (!signal.aborted) ended();
  }

  const rotations = new Set<Promise<unknown>>();
  const rotationWait = options?.rotationWaitMs ?? ROTATION_WAIT_MS;

  async function rotationsSettled(others: Iterable<Promise<unknown>>) {
    let timer: ReturnType<typeof setTimeout> | undefined;
    const late = new Promise<void>((resolve) => {
      timer = setTimeout(resolve, rotationWait);
    });
    await Promise.race([Promise.all(others), late]);
    clearTimeout(timer);
  }

  async function call<T>(
    method: Method,
    path: string,
    body: unknown,
    usedKey: string,
    others: Iterable<Promise<unknown>>,
    ifMatch?: string,
    signal?: AbortSignal,
  ): Promise<Reply<T>> {
    let reply = await send<T>(method, path, body, usedKey, ifMatch, signal);
    if (reply.status === 401 && key === usedKey) await rotationsSettled(others);
    if (reply.status === 401 && key && key !== usedKey) {
      usedKey = key;
      reply = await send<T>(method, path, body, usedKey, ifMatch, signal);
    }
    if (reply.status === 401) {
      const own = await restore(usedKey);
      if (own) {
        usedKey = own;
        reply = await send<T>(method, path, body, usedKey, ifMatch, signal);
      }
    }
    if (reply.status === 401 && usedKey === key) {
      rejectedKey = usedKey;
      if (path === "/status") {
        for (const ended of sessionWatchers) ended();
      }
    } else if (reply.status !== 0) accepted(usedKey);
    return reply;
  }

  async function begin(
    path: string,
    body: unknown,
    usedKey: string,
    signal: AbortSignal,
  ): Promise<Response | undefined> {
    try {
      const resp = await fetch(API + path, {
        method: "POST",
        headers: {
          Authorization: `Bearer ${usedKey}`,
          "Content-Type": "application/json",
          Accept: "application/x-ndjson",
        },
        body: JSON.stringify(body),
        credentials: "omit",
        cache: "no-store",
        redirect: "error",
        referrerPolicy: "no-referrer",
        signal,
      });
      options?.heard?.(true);
      return resp;
    } catch {
      if (!signal.aborted) options?.heard?.(false);
      return undefined;
    }
  }

  async function refused(resp: Response): Promise<StreamEnd> {
    let error: { code: string; message: string } | undefined;
    try {
      const json: unknown = JSON.parse(await resp.text());
      error = (json as { error?: { code: string; message: string } } | undefined)?.error;
    } catch {
      error = undefined;
    }
    return { status: resp.status, error };
  }

  async function stream(
    path: string,
    body: unknown,
    on: (line: unknown) => void,
    signal: AbortSignal,
  ): Promise<StreamEnd> {
    if (!key) return { status: 401, error: { code: "unauthorized", message: "not signed in" } };
    if (badPath(path)) {
      return { status: 400, error: { code: "invalid_request", message: `bad management path ${path}` } };
    }
    let usedKey = key;
    let resp = await begin(path, body, usedKey, signal);
    if (resp?.status === 401 && key === usedKey) await rotationsSettled(rotations);
    if (resp?.status === 401 && key && key !== usedKey) {
      await resp.body?.cancel().catch(() => {});
      usedKey = key;
      resp = await begin(path, body, usedKey, signal);
    }
    if (resp?.status === 401) {
      const own = await restore(usedKey);
      if (own) {
        await resp.body?.cancel().catch(() => {});
        usedKey = own;
        resp = await begin(path, body, usedKey, signal);
      }
    }
    if (!resp) return { status: 0 };
    if (resp.status === 401) rejectedKey = usedKey;
    else accepted(usedKey);
    if (!resp.ok) return refused(resp);
    if (!resp.body) return { status: 0 };
    const lines = ndjsonParser((line) => {
      if (!signal.aborted) on(line);
    });
    const reader = resp.body.pipeThrough(new TextDecoderStream()).getReader();
    try {
      for (;;) {
        const { done, value } = await reader.read();
        if (done) break;
        if (!lines.push(value)) {
          await reader.cancel().catch(() => {});
          return {
            status: 502,
            error: { code: "invalid_reply", message: "pluxy sent a line too long to read." },
          };
        }
      }
    } catch {
      if (!signal.aborted) options?.heard?.(false);
      return { status: 0 };
    }
    lines.end();
    return { status: resp.status };
  }

  async function rotate<T>(usedKey: string): Promise<Reply<T>> {
    const changes = () => keyChanges + storedKeyWrites;
    const before = changes();
    const reply = await call<T>("POST", ROTATE, undefined, usedKey, []);
    if (reply.status !== 200) return reply;
    const value = (reply.body as { value?: unknown } | undefined)?.value;
    if (typeof value !== "string" || value.length === 0) return reply;
    const checked = await send("POST", SESSIONS, { remember }, value);
    const issued = givenKey(checked.body);
    if (key === null) return { status: 401, error: { code: "unauthorized", message: "signed out" } };
    if (checked.status === 401) return { status: 409, error: REPLACED_AGAIN };
    if (checked.status === 200 && issued) rotatedKey = issued;
    if (changes() !== before) {
      const seen = changes();
      const current = checked.status === 200 ? await send("GET", "/status", undefined, key) : undefined;
      if (current?.status !== 401 || changes() !== seen || key === null)
        return { status: 409, error: REPLACED_AGAIN };
    }
    if (!issued) return reply;
    keep(issued);
    rotatedKey = issued;
    return reply;
  }

  const host: BrowserHost = {
    catchUpAfterMs: hasEarly() ? CATCH_UP_AFTER_MS : 0,
    events(types, on, ended) {
      let stream: AbortController | undefined;
      let hiding: ReturnType<typeof setTimeout> | undefined;
      const hidden = () => document.visibilityState === "hidden";
      const close = () => {
        stream?.abort();
        stream = undefined;
      };
      const open = () => {
        const mine = new AbortController();
        stream = mine;
        const lost = (why?: string) => {
          if (mine.signal.aborted) return;
          stop();
          ended(why);
        };
        void follow(types, on, lost, mine.signal);
      };
      const visibilityChanged = () => {
        clearTimeout(hiding);
        if (hidden()) hiding = setTimeout(close, HIDDEN_STREAM_MS);
        else if (!stream) open();
      };
      const stop = () => {
        clearTimeout(hiding);
        document.removeEventListener("visibilitychange", visibilityChanged);
        close();
      };
      document.addEventListener("visibilitychange", visibilityChanged);
      if (!hidden()) open();
      return stop;
    },
    async call<T>(method: Method, path: string, body?: unknown, callOptions?: CallOptions) {
      if (!key) return { status: 401, error: { code: "unauthorized", message: "not signed in" } };
      if (method !== "POST" || path !== ROTATE) {
        return call<T>(method, path, body, key, rotations, callOptions?.ifMatch, callOptions?.signal);
      }
      const rotation = rotate<T>(key);
      rotations.add(rotation);
      try {
        return await rotation;
      } finally {
        rotations.delete(rotation);
      }
    },
    async upload<T>(path: string, data: Blob) {
      if (!key) return { status: 401, error: { code: "unauthorized", message: "not signed in" } };
      return call<T>("POST", path, data, key, rotations);
    },
    stream,
    signedIn: () => key !== null,
    async whenSignedIn() {
      await keyOtherThan(null);
    },
    onSessionEnded(ended) {
      sessionWatchers.add(ended);
      return () => sessionWatchers.delete(ended);
    },
    async managementRefusal() {
      if (servedFromLoopback()) return undefined;
      const r = await send("GET", "/status", undefined, undefined);
      return r.status === 403 && r.error?.code === "remote_disabled" ? refusal(r.status, r.error) : undefined;
    },
    async signIn(candidate, keepOnDevice) {
      const r = await send("POST", SESSIONS, { remember: keepOnDevice }, candidate);
      if (r.status === 401) return "This management key was not accepted.";
      if (r.status === 404) return "No pluxy answered at this address.";
      if (r.status !== 200) return r.status === 0 ? "Could not reach pluxy." : refusal(r.status, r.error);
      remember = keepOnDevice;
      rotatedKey = undefined;
      const issued = givenKey(r.body);
      if (!issued) return "Could not start a panel session.";
      keep(issued);
      const scope = remember ? crypto.getRandomValues(new Uint32Array(4)).join("-") : null;
      resetQuotaSession(scope);
      write(local, QUOTA_SESSION, scope);
      return undefined;
    },
    async signInWithCode(code) {
      const r = await send<unknown>(
        "POST",
        SIGN_IN,
        { code },
        undefined,
        undefined,
        AbortSignal.timeout(options?.signInTimeoutMs ?? SIGN_IN_TIMEOUT_MS),
      );
      const given = r.status === 200 ? givenKey(r.body) : undefined;
      if (given === undefined) {
        if (r.status === 0) return "Could not reach pluxy.";
        return r.status === 401 ? LINK_REFUSED : refusal(r.status, r.error);
      }
      remember = false;
      rotatedKey = undefined;
      useKey(given);
      rejectedKey = undefined;
      write(session, KEY, given);
      resetQuotaSession(null);
      return undefined;
    },
    signOut() {
      resetQuotaSession(null);
      const failed = rejectedKey ?? key;
      if (failed && !rejectedKey) void send("DELETE", `${SESSIONS}/current`, undefined, failed);
      key = null;
      keyChanges++;
      rejectedKey = undefined;
      rotatedKey = undefined;
      if (read(session, KEY) === failed) write(session, KEY, null);
      if (read(local, KEY) === failed) {
        write(local, KEY, null);
        write(local, QUOTA_SESSION, null);
      }
    },
    prefs: {
      get: (name) => read(local, PREFS + name),
      set: (name, value) => write(local, PREFS + name, value),
    },
    features: new Set<Feature>(["signOut", "rotateManagementKey"]),
    address: window.location.origin,
  };
  return host;
}

function servedFromLoopback(): boolean {
  try {
    return isLoopbackHost(new URL(window.location.origin).hostname);
  } catch {
    return false;
  }
}
