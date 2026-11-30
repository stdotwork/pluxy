import type { Host } from "./host";

export interface CoreEvent {
  id: number;
  type: string;
  at: string;
  lost?: number;
  data?: unknown;
}

export interface PackageChanged {
  id: string;
  version?: string;
  old_state: string;
  state: string;
  error?: string;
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

export function createEventHub(host: Host): EventHub {
  const listeners = new Set<Listener>();
  let stop: (() => void) | undefined;
  let retry: ReturnType<typeof setTimeout> | undefined;
  let stable: ReturnType<typeof setTimeout> | undefined;
  let delay = FIRST_RETRY_MS;
  let run = 0;
  let live = false;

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
    retry = undefined;
    stable = undefined;
    const s = stop;
    stop = undefined;
    live = false;
    s?.();
  };

  const open = () => {
    if (!host.events || listeners.size === 0) return;
    const mine = ++run;
    retry = undefined;
    stop = host.events(
      [],
      (event) => {
        if (mine !== run) return;
        if (event.type === "ready") {
          clearTimeout(stable);
          stable = setTimeout(() => {
            delay = FIRST_RETRY_MS;
          }, STABLE_MS);
          setLive(true);
          tell({ kind: "resync" });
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
      }
      return () => {
        if (!listeners.delete(listener)) return;
        if (listeners.size === 0) close();
      };
    },
  };
}
