export const CHANNEL_VERSION = 0;
export const MAX_MESSAGE_BYTES = 64 * 1024;
export const MAX_CALLS_PER_SECOND = 30;
export const MAX_WAITING = 8;
const MAX_ID = 64;

export type ErrorCode =
  | "bad_request"
  | "too_large"
  | "unknown_method"
  | "forbidden"
  | "rate_limited"
  | "invalid_config"
  | "not_found"
  | "unavailable";

export interface CallError {
  code: ErrorCode;
  message: string;
}

export type Outcome = { result: unknown } | { error: CallError };

export interface Services {
  theme(): unknown;
  configGet(): Promise<Outcome>;
  configSet(values: Record<string, unknown>): Promise<Outcome>;
  dataGet(piece: string): Promise<Outcome>;
}

export interface Binding {
  extension: string;
  permissions: readonly string[];
}

export interface Port {
  postMessage(message: unknown): void;
  onmessage: ((e: MessageEvent) => void) | null;
  start?(): void;
  close(): void;
}

interface Method {
  permission?: string;
  params: "none" | "values" | "piece";
  run(s: Services, params: Record<string, unknown> | null): Outcome | Promise<Outcome>;
}

const METHODS: Record<string, Method> = {
  "theme.get": { params: "none", run: (s) => ({ result: s.theme() }) },
  "config.get": { permission: "config.read", params: "none", run: (s) => s.configGet() },
  "config.set": {
    permission: "config.write",
    params: "values",
    run: (s, p) => s.configSet((p as { values: Record<string, unknown> }).values),
  },
  "data.get": { params: "piece", run: (s, p) => s.dataGet(String(p?.piece)) },
};

const PIECE_ID = /^[a-z0-9][a-z0-9_-]{0,63}$/;

const PARAMS_HELP: Record<Method["params"], string> = {
  none: "params must be null",
  values: "params must be {values: {...}}",
  piece: 'params must be {piece: "<id of one of the package\'s pieces>"}',
};

function paramsFit(kind: Method["params"], params: Record<string, unknown> | null): boolean {
  switch (kind) {
    case "none":
      return params === null;
    case "values":
      return params !== null && sameKeys(params, ["values"]) && isPlainObject(params.values);
    case "piece":
      return (
        params !== null &&
        sameKeys(params, ["piece"]) &&
        typeof params.piece === "string" &&
        PIECE_ID.test(params.piece)
      );
    default: {
      const _exhaustive: never = kind;
      return _exhaustive;
    }
  }
}

export function isPlainObject(v: unknown): v is Record<string, unknown> {
  if (typeof v !== "object" || v === null || Array.isArray(v)) return false;
  const proto = Object.getPrototypeOf(v);
  return proto === Object.prototype || proto === null;
}

export function jsonBytes(v: unknown): number | undefined {
  try {
    const text = JSON.stringify(v);
    return text === undefined ? undefined : new TextEncoder().encode(text).length;
  } catch {
    return undefined;
  }
}

function validId(id: unknown): id is string {
  return typeof id === "string" && id.length >= 1 && id.length <= MAX_ID;
}

function sameKeys(o: Record<string, unknown>, keys: string[]): boolean {
  const own = Object.keys(o);
  return own.length === keys.length && keys.every((k) => Object.hasOwn(o, k));
}

export interface Channel {
  event(name: string, data: unknown): void;
  close(): void;
  readonly closed: boolean;
}

export function serve(port: Port, binding: Binding, services: Services, now = () => Date.now()): Channel {
  let closed = false;
  let waiting = 0;
  const recent: number[] = [];

  const send = (m: unknown) => {
    if (!closed) port.postMessage(m);
  };
  const fail = (id: string, code: ErrorCode, message: string) =>
    send({ v: CHANNEL_VERSION, id, error: { code, message } });

  port.onmessage = (e) => {
    if (closed) return;
    const m = e.data;
    const id = isPlainObject(m) && validId(m.id) ? m.id : undefined;
    const size = jsonBytes(m);
    if (size === undefined || size > MAX_MESSAGE_BYTES) {
      if (id) fail(id, size === undefined ? "bad_request" : "too_large", "the message is not small JSON");
      return;
    }
    if (
      !isPlainObject(m) ||
      !id ||
      !sameKeys(m, ["v", "id", "method", "params"]) ||
      m.v !== CHANNEL_VERSION
    ) {
      if (id) fail(id, "bad_request", "a call is exactly {v: 0, id, method, params}");
      return;
    }
    if (typeof m.method !== "string" || (m.params !== null && !isPlainObject(m.params))) {
      fail(id, "bad_request", "method must be a string and params an object or null");
      return;
    }
    const t = now();
    while (recent.length > 0 && (recent[0] ?? 0) <= t - 1000) recent.shift();
    if (recent.length >= MAX_CALLS_PER_SECOND || waiting >= MAX_WAITING) {
      fail(id, "rate_limited", "too many calls");
      return;
    }
    recent.push(t);
    const method = Object.hasOwn(METHODS, m.method) ? METHODS[m.method] : undefined;
    if (!method) {
      fail(id, "unknown_method", "there is no such method");
      return;
    }
    if (method.permission && !binding.permissions.includes(method.permission)) {
      fail(id, "forbidden", `the extension did not declare ${method.permission}`);
      return;
    }
    const params = m.params as Record<string, unknown> | null;
    if (!paramsFit(method.params, params)) {
      fail(id, "bad_request", PARAMS_HELP[method.params]);
      return;
    }
    let out: Outcome | Promise<Outcome>;
    try {
      out = method.run(services, params);
    } catch {
      out = { error: { code: "unavailable", message: "the call failed" } };
    }
    if (!(out instanceof Promise)) {
      send({ v: CHANNEL_VERSION, id, ...out });
      return;
    }
    waiting++;
    out
      .catch((): Outcome => ({ error: { code: "unavailable", message: "the call failed" } }))
      .then((o) => {
        waiting--;
        send({ v: CHANNEL_VERSION, id, ...o });
      });
  };
  port.start?.();

  return {
    event(name, data) {
      send({ v: CHANNEL_VERSION, event: name, data });
    },
    close() {
      if (closed) return;
      closed = true;
      port.onmessage = null;
      port.close();
    },
    get closed() {
      return closed;
    },
  };
}

export function pickVersion(hello: Record<string, unknown>): number | undefined {
  const versions = hello.versions;
  if (!Array.isArray(versions) || versions.length > 16) return undefined;
  return versions.includes(CHANNEL_VERSION) ? CHANNEL_VERSION : undefined;
}

export function isHello(m: unknown): m is Record<string, unknown> {
  return isPlainObject(m) && m.pluxy === "page" && m.type === "hello";
}
