import { createContext } from "preact";
import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";

export type RefreshRead = (progress: () => void) => Promise<boolean>;

export type RefreshPhase = "idle" | "running" | "done" | "failed";

export interface RefreshPage {
  disabled: boolean;
  asks?: (go: () => void) => boolean;
}

export interface RefreshSource {
  read: RefreshRead;
  at?: number;
}

export type RefreshState =
  | { offered: false }
  | { offered: true; at?: number; disabled: boolean; phase: RefreshPhase };

export interface RefreshHub {
  offer(page: RefreshPage | undefined): void;
  setSource(key: object, source: RefreshSource): void;
  dropSource(key: object): void;
  refresh(): Promise<void>;
  state(): RefreshState;
  subscribe(changed: () => void): () => void;
}

export const REFRESH_WAIT_MS = 15_000;
export const REFRESH_DONE_SHOWS_MS = 1_500;
export const REFRESH_FAILED_SHOWS_MS = 6_000;

const settledWithin = (read: RefreshRead, ms: number): Promise<boolean> =>
  new Promise((resolve) => {
    let late: ReturnType<typeof setTimeout>;
    let ended = false;
    const end = (ok: boolean) => {
      ended = true;
      clearTimeout(late);
      resolve(ok);
    };
    const progress = () => {
      clearTimeout(late);
      if (!ended) late = setTimeout(() => end(false), ms);
    };
    progress();
    read(progress).then(end, () => end(false));
  });

export const isUnanswered = (r: { status: number } | undefined): boolean =>
  !r || r.status === 0 || r.status === 401 || r.status >= 500;

export const oldestOf = (times: readonly (number | undefined)[]): number | undefined => {
  const known = times.filter((at): at is number => at !== undefined && at > 0);
  return known.length > 0 ? Math.min(...known) : undefined;
};

export function createRefreshHub(): RefreshHub {
  const sources = new Map<object, RefreshSource>();
  const listeners = new Set<() => void>();
  let page: RefreshPage | undefined;
  let phase: RefreshPhase = "idle";
  let turn = 0;
  let resting: ReturnType<typeof setTimeout> | undefined;

  const tell = () => {
    for (const changed of [...listeners]) changed();
  };
  const enter = (next: RefreshPhase) => {
    clearTimeout(resting);
    phase = next;
    if (next === "done" || next === "failed")
      resting = setTimeout(
        () => enter("idle"),
        next === "done" ? REFRESH_DONE_SHOWS_MS : REFRESH_FAILED_SHOWS_MS,
      );
    tell();
  };

  const start = async () => {
    if (!page || phase === "running") return;
    const mine = ++turn;
    enter("running");
    const reads = [...sources.values()].map((source) => settledWithin(source.read, REFRESH_WAIT_MS));
    const ok = await Promise.all(reads);
    if (mine === turn) enter(ok.every(Boolean) ? "done" : "failed");
  };

  return {
    offer(next) {
      const changed = page?.disabled !== next?.disabled;
      page = next;
      if (!next) {
        turn++;
        clearTimeout(resting);
        phase = "idle";
      }
      if (changed) tell();
    },
    setSource(key, source) {
      const moved = sources.get(key)?.at !== source.at;
      sources.set(key, source);
      if (moved) tell();
    },
    dropSource(key) {
      const timed = sources.get(key)?.at !== undefined;
      sources.delete(key);
      if (timed) tell();
    },
    async refresh() {
      if (!page || page.disabled || phase === "running") return;
      if (page.asks?.(() => void start())) return;
      await start();
    },
    state: () =>
      page
        ? {
            offered: true,
            at: oldestOf([...sources.values()].map((source) => source.at)),
            disabled: page.disabled,
            phase,
          }
        : { offered: false },
    subscribe(changed) {
      listeners.add(changed);
      return () => {
        listeners.delete(changed);
      };
    },
  };
}

export const RefreshContext = createContext<RefreshHub | undefined>(undefined);

export function usePageRefresh(page: Partial<RefreshPage> & { offered?: boolean } = {}): void {
  const hub = useContext(RefreshContext);
  const { disabled = false, offered = true } = page;
  const asks = useRef(page.asks);
  asks.current = page.asks;
  useLayoutEffect(
    () => hub?.offer(offered ? { disabled, asks: (go) => asks.current?.(go) ?? false } : undefined),
    [hub, disabled, offered],
  );
  useLayoutEffect(() => () => hub?.offer(undefined), [hub]);
}

export function useRefreshSource(read: RefreshRead, at?: number): void {
  const hub = useContext(RefreshContext);
  const latest = useRef(read);
  latest.current = read;
  useLayoutEffect(
    () => hub?.setSource(latest, { read: (progress) => latest.current(progress), at }),
    [hub, at],
  );
  useLayoutEffect(() => () => hub?.dropSource(latest), [hub]);
}

export interface NewestRead {
  start(read: (isNewest: () => boolean) => Promise<boolean>): Promise<boolean>;
  drop(): void;
}

export function createNewestRead(): NewestRead {
  let newest: object | undefined;
  let reading: Promise<boolean> | undefined;
  return {
    start(read) {
      const mine = {};
      newest = mine;
      const settled = (async () => {
        const ok = await read(() => newest === mine);
        if (newest === mine) return ok;
        return newest === undefined || reading === undefined ? true : reading;
      })();
      reading = settled;
      return settled;
    },
    drop() {
      newest = undefined;
      reading = undefined;
    },
  };
}

export function useNewestRead(): NewestRead {
  const [read] = useState(createNewestRead);
  return read;
}

export interface Settling {
  wait(turn: number): Promise<boolean>;
  settle(turn: number, ok: boolean): void;
}

export function useSettling(): Settling {
  const settling = useMemo(() => {
    let waiting: { turn: number; resolve: (ok: boolean) => void }[] = [];
    return {
      wait: (turn: number) => new Promise<boolean>((resolve) => waiting.push({ turn, resolve })),
      settle(turn: number, ok: boolean) {
        const done = waiting.filter((w) => w.turn <= turn);
        waiting = waiting.filter((w) => w.turn > turn);
        for (const { resolve } of done) resolve(ok);
      },
    };
  }, []);
  useEffect(() => () => settling.settle(Number.POSITIVE_INFINITY, true), [settling]);
  return settling;
}

export interface Turned extends Settling {
  turn: number;
  next(): number;
  again(): Promise<boolean>;
}

export function useTurned(): Turned {
  const { wait, settle } = useSettling();
  const [turn, setTurn] = useState(0);
  const asked = useRef(0);
  const next = useCallback(() => {
    asked.current++;
    setTurn(asked.current);
    return asked.current;
  }, []);
  const again = useCallback(() => wait(next()), [wait, next]);
  return { turn, next, again, wait, settle };
}
