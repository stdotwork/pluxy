import type { Feature, Host, Method, Reply } from "../kit/host";

const API = "/v0/management";
const ROTATE = "/management-key/rotate";
const ROTATION_WAIT_MS = 10_000;
const KEY = "pluxy.key";
const PREFS = "pluxy.";

export function refusal(status: number, error?: { code: string; message: string }): string {
  if (status === 403 && error?.code === "remote_disabled") {
    return 'This pluxy answers only the computer it runs on. On that computer, set "management_allow_remote": true in pluxy\'s config.json (run pluxy help there to see where the file is) and save it. It picks the change up by itself, so then just sign in again.';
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

export function browserHost(options?: {
  heard?: (answered: boolean) => void;
  rotationWaitMs?: number;
}): Host {
  const local = store("localStorage");
  const session = store("sessionStorage");
  let key = read(session, KEY) ?? read(local, KEY);
  let remember = read(session, KEY) === null && read(local, KEY) !== null;
  let rejectedKey: string | undefined;
  window.addEventListener("storage", (event) => {
    if (remember && event.storageArea === local && event.key === KEY && event.newValue) {
      key = event.newValue;
    }
  });

  function keep(candidate: string) {
    key = candidate;
    rejectedKey = undefined;
    write(remember ? local : session, KEY, candidate);
    write(remember ? session : local, KEY, null);
  }

  async function send<T>(method: Method, path: string, body: unknown, withKey: string): Promise<Reply<T>> {
    if (!path.startsWith("/") || path.split("/").includes("..")) {
      return { status: 400, error: { code: "invalid_request", message: `bad management path ${path}` } };
    }
    const headers: Record<string, string> = { Authorization: `Bearer ${withKey}` };
    if (body !== undefined) headers["Content-Type"] = "application/json";
    let resp: Response;
    try {
      resp = await fetch(API + path, {
        method,
        headers,
        body: body === undefined ? undefined : JSON.stringify(body),
        credentials: "omit",
        cache: "no-store",
        redirect: "error",
        referrerPolicy: "no-referrer",
      });
    } catch {
      options?.heard?.(false);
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
    const err = (json as { error?: { code: string; message: string } } | undefined)?.error;
    return resp.ok ? { status: resp.status, body: json as T } : { status: resp.status, error: err };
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
  ): Promise<Reply<T>> {
    let reply = await send<T>(method, path, body, usedKey);
    if (reply.status === 401 && key === usedKey) await rotationsSettled(others);
    if (reply.status === 401 && key && key !== usedKey) {
      usedKey = key;
      reply = await send<T>(method, path, body, usedKey);
    }
    if (reply.status === 401) rejectedKey = usedKey;
    return reply;
  }

  async function rotate<T>(usedKey: string): Promise<Reply<T>> {
    const reply = await call<T>("POST", ROTATE, undefined, usedKey, []);
    if (reply.status === 200) {
      const value = (reply.body as { value?: unknown } | undefined)?.value;
      if (typeof value === "string" && value.length > 0) keep(value);
    }
    return reply;
  }

  const host: Host = {
    async call<T>(method: Method, path: string, body?: unknown) {
      if (!key) return { status: 401, error: { code: "unauthorized", message: "not signed in" } };
      if (method !== "POST" || path !== ROTATE) return call<T>(method, path, body, key, rotations);
      const rotation = rotate<T>(key);
      rotations.add(rotation);
      try {
        return await rotation;
      } finally {
        rotations.delete(rotation);
      }
    },
    signedIn: () => key !== null,
    async signIn(candidate, keepOnDevice) {
      const r = await send("GET", "/status", undefined, candidate);
      if (r.status === 401) return "This management key was not accepted.";
      if (r.status === 404) return "No pluxy answered at this address.";
      if (r.status !== 200) return r.status === 0 ? "Could not reach pluxy." : refusal(r.status, r.error);
      remember = keepOnDevice;
      keep(candidate);
      return undefined;
    },
    signOut() {
      const failed = rejectedKey ?? key;
      key = null;
      rejectedKey = undefined;
      if (read(session, KEY) === failed) write(session, KEY, null);
      if (read(local, KEY) === failed) write(local, KEY, null);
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
