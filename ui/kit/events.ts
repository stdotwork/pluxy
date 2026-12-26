import type { Host } from "./host";

export interface CoreEvent {
  id: number;
  type: string;
  at: string;
  lost?: number;
  data?: unknown;
}

export type EventSignal = { kind: "event"; event: CoreEvent } | { kind: "resync" };

export interface EventHub {
  subscribe(
    types: readonly string[],
    on: (signal: EventSignal) => void,
    following?: (live: boolean) => void,
  ): () => void;
}

export const NO_RETRY = new Set(["unauthorized", "unsupported"]);

export const FIRST_RETRY_MS = 1_000;
export const LAST_RETRY_MS = 30_000;
export const STABLE_MS = 10_000;
export const MAX_STREAM_TYPES = 16;
export const PAGE_EVENTS = [
  "account.changed",
  "client.changed",
  "computers.running",
  "config.changed",
  "core.started",
  "device.asked",
  "devices.changed",
  "link.changed",
  "notification",
  "outage.changed",
  "package.changed",
  "pieces.changed",
  "quota.updated",
  "request.finished",
  "request.started",
] as const;

interface Listener {
  types: ReadonlySet<string> | undefined;
  on: (signal: EventSignal) => void;
  following?: (live: boolean) => void;
}

export function isCoreEvent(value: unknown): value is CoreEvent {
  if (typeof value !== "object" || value === null) return false;
  const v = value as Record<string, unknown>;
  return (
    typeof v.id === "number" &&
    typeof v.type === "string" &&
    typeof v.at === "string" &&
    (v.lost === undefined || typeof v.lost === "number")
  );
}

export function createEventHub(host: Host, always: readonly string[] = []): EventHub {
  const listeners = new Set<Listener>();
  let stop: (() => void) | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let stable: ReturnType<typeof setTimeout> | undefined;
  let delay = FIRST_RETRY_MS;
  let run = 0;
  let live = false;
  let streamTypes: readonly string[] | undefined;
  let widen = false;
  let connected = false;
  let catchUp: ReturnType<typeof setTimeout> | undefined;

  const wanted = (): string[] => {
    const all = new Set<string>(always);
    for (const l of listeners) {
      if (!l.types) return [];
      for (const t of l.types) all.add(t);
    }
    return all.size > MAX_STREAM_TYPES ? [] : [...all].sort();
  };

  const covers = (have: readonly string[], want: readonly string[]) =>
    have.length === 0 || (want.length > 0 && want.every((t) => have.includes(t)));

  const setLive = (next: boolean) => {
    if (live === next) return;
    live = next;
    for (const l of [...listeners]) l.following?.(next);
  };

  const tell = (signal: EventSignal, type?: string) => {
    for (const l of [...listeners]) {
      if (signal.kind === "event" && l.types && type !== undefined && !l.types.has(type)) continue;
      l.on(signal);
    }
  };

  const close = () => {
    run++;
    clearTimeout(retry);
    clearTimeout(stable);
    clearTimeout(catchUp);
    retry = undefined;
    stable = undefined;
    const s = stop;
    stop = undefined;
    streamTypes = undefined;
    live = false;
    s?.();
  };

  const reopen = () => {
    widen = false;
    if (!stop || streamTypes === undefined || covers(streamTypes, wanted())) return;
    run++;
    const s = stop;
    stop = undefined;
    s();
    open();
  };

  const open = () => {
    if (!host.events || listeners.size === 0) return;
    const mine = ++run;
    retry = undefined;
    const types = wanted();
    streamTypes = types;
    stop = host.events(
      types,
      (event) => {
        if (mine !== run) return;
        if (event.type === "ready") {
          clearTimeout(stable);
          stable = setTimeout(() => {
            delay = FIRST_RETRY_MS;
          }, STABLE_MS);
          setLive(true);
          if (connected || !host.catchUpAfterMs) return tell({ kind: "resync" });
          connected = true;
          catchUp = setTimeout(() => tell({ kind: "resync" }), host.catchUpAfterMs);
          return;
        }
        if (event.lost) tell({ kind: "resync" });
        else tell({ kind: "event", event }, event.type);
      },
      (why) => {
        if (mine !== run) return;
        clearTimeout(stable);
        stable = undefined;
        stop = undefined;
        streamTypes = undefined;
        setLive(false);
        if (listeners.size === 0 || (why !== undefined && NO_RETRY.has(why))) return;
        retry = setTimeout(open, delay);
        delay = Math.min(delay * 2, LAST_RETRY_MS);
      },
    );
  };

  return {
    subscribe(types, on, following) {
      const listener: Listener = { types: types.length > 0 ? new Set(types) : undefined, on, following };
      listeners.add(listener);
      following?.(live);
      if (listeners.size === 1) {
        delay = FIRST_RETRY_MS;
        open();
      } else if (!widen && stop && streamTypes !== undefined && !covers(streamTypes, wanted())) {
        widen = true;
        queueMicrotask(reopen);
      }
      return () => {
        if (!listeners.delete(listener)) return;
        if (listeners.size === 0) close();
      };
    },
  };
}
