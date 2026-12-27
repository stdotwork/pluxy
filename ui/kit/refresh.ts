import { createContext } from "preact";
import { useCallback, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import type { ReadName } from "./reads";

export interface Unread {
  what: ReadName;
  account?: { id: string; name: string };
}

export type RefreshOutcome = boolean | readonly Unread[];

export type RefreshRead = (progress: () => void) => Promise<RefreshOutcome>;

export type RefreshPhase = "idle" | "running" | "done" | "failed";

export interface RefreshPage {
  disabled: boolean;
  paused?: string;
  stale?: boolean;
  asks?: (go: () => void) => boolean;
}

export interface RefreshSource {
  what: ReadName;
  read: RefreshRead;
  at?: number;
}

export type RefreshState =
  | { offered: false }
  | {
      offered: true;
      at?: number;
      disabled: boolean;
      phase: RefreshPhase;
      unread: readonly Unread[];
      live: boolean;
      paused?: string;
      stale?: boolean;
    };

export interface RefreshHub {
  offer(page: RefreshPage | undefined): void;
  setSource(key: object, source: RefreshSource): void;
  dropSource(key: object): void;
  follow(key: object, following: boolean): void;
  answered(key: object, outcome: RefreshOutcome, asked?: readonly ReadName[]): void;
  refresh(): Promise<void>;
  state(): RefreshState;
  subscribe(changed: () => void): () => void;
}

export const REFRESH_WAIT_MS = 18_000;
export const REFRESH_DONE_SHOWS_MS = 1_500;

const NOTHING_UNREAD: readonly Unread[] = [];

const sameRead = (a: Unread, b: Unread) => a.what === b.what && a.account?.id === b.account?.id;

const unreadOf = (what: ReadName, outcome: RefreshOutcome): readonly Unread[] =>
  outcome === true ? NOTHING_UNREAD : outcome === false ? [{ what }] : outcome;

const settledWithin = (reading: (progress: () => void) => Promise<RefreshOutcome>, ms: number) =>
  new Promise<RefreshOutcome>((resolve) => {
    let late: ReturnType<typeof setTimeout>;
    let ended = false;
    const end = (outcome: RefreshOutcome) => {
      ended = true;
      clearTimeout(late);
      resolve(outcome);
    };
    const progress = () => {
      clearTimeout(late);
      if (!ended) late = setTimeout(() => end(false), ms);
    };
    progress();
    reading(progress).then(end, () => end(false));
  });

export const unreadParts = <W extends ReadName>(parts: Partial<Record<W, boolean>>): Unread[] =>
  (Object.keys(parts) as W[]).filter((what) => parts[what] === false).map((what) => ({ what }));

export const isUnanswered = (r: { status: number } | undefined): boolean =>
  !r || r.status === 0 || r.status === 401 || r.status >= 500;

export const oldestOf = (times: readonly (number | undefined)[]): number | undefined => {
  const known = times.filter((at): at is number => at !== undefined && at > 0);
  return known.length > 0 ? Math.min(...known) : undefined;
};

export function createRefreshHub(): RefreshHub {
  const sources = new Map<object, RefreshSource>();
  const listeners = new Set<() => void>();
  const followers = new Set<object>();
  let page: RefreshPage | undefined;
  let phase: RefreshPhase = "idle";
  let turn = 0;
  let resting: ReturnType<typeof setTimeout> | undefined;
  const failed = new Map<object, readonly Unread[]>();
  let unread = NOTHING_UNREAD;

  const tell = () => {
    for (const changed of [...listeners]) changed();
  };
  const count = () => {
    const all: Unread[] = [];
    for (const one of [...failed.values()].flat()) if (!all.some((u) => sameRead(u, one))) all.push(one);
    unread = all;
  };
  const enter = (next: RefreshPhase) => {
    clearTimeout(resting);
    phase = next;
    if (next === "done") resting = setTimeout(() => enter("idle"), REFRESH_DONE_SHOWS_MS);
    tell();
  };
  const answered: RefreshHub["answered"] = (key, outcome, asked) => {
    const had = failed.get(key);
    const source = sources.get(key);
    if (!had || phase === "running") return;
    const still = source ? unreadOf(source.what, outcome) : NOTHING_UNREAD;
    const left = had.filter((u) => (asked && !asked.includes(u.what)) || still.some((s) => sameRead(s, u)));
    if (left.length === had.length) return;
    if (left.length > 0) failed.set(key, left);
    else failed.delete(key);
    count();
    enter(unread.length > 0 ? "failed" : "idle");
  };

  const start = async () => {
    if (!page || phase === "running") return;
    const mine = ++turn;
    enter("running");
    const reads = [...sources].map(async ([key, { what, read }]) => {
      const reading = async (progress: () => void) => {
        const outcome = await read(progress);
        if (mine === turn) answered(key, outcome);
        return outcome;
      };
      return [key, unreadOf(what, await settledWithin(reading, REFRESH_WAIT_MS))] as const;
    });
    const read = await Promise.all(reads);
    if (mine !== turn) return;
    failed.clear();
    for (const [key, left] of read) if (left.length > 0 && sources.has(key)) failed.set(key, left);
    count();
    enter(unread.length > 0 ? "failed" : "done");
  };

  return {
    offer(next) {
      const changed =
        page?.disabled !== next?.disabled || page?.paused !== next?.paused || page?.stale !== next?.stale;
      page = next;
      if (!next) {
        turn++;
        clearTimeout(resting);
        phase = "idle";
        failed.clear();
        count();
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
      if (failed.has(key)) answered(key, true);
      if (timed) tell();
    },
    follow(key, following) {
      if (followers.has(key) === following) return;
      if (following) followers.add(key);
      else followers.delete(key);
      tell();
    },
    answered,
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
            unread,
            live: followers.size > 0,
            paused: page.paused,
            stale: page.stale,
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
  const { disabled = false, offered = true, paused, stale } = page;
  const asks = useRef(page.asks);
  asks.current = page.asks;
  useLayoutEffect(
    () =>
      hub?.offer(
        offered ? { disabled, paused, stale, asks: (go) => asks.current?.(go) ?? false } : undefined,
      ),
    [hub, disabled, offered, paused, stale],
  );
  useLayoutEffect(() => () => hub?.offer(undefined), [hub]);
}

export function useFollowing(following: boolean): void {
  const hub = useContext(RefreshContext);
  const key = useRef({});
  useLayoutEffect(() => {
    const mine = key.current;
    hub?.follow(mine, following);
    return () => hub?.follow(mine, false);
  }, [hub, following]);
}

export function useRefreshState(): RefreshState {
  const hub = useContext(RefreshContext);
  return useHubState(hub);
}

export function useHubState(hub: RefreshHub | undefined): RefreshState {
  const [state, setState] = useState<RefreshState>(() => hub?.state() ?? { offered: false });
  useEffect(() => {
    if (!hub) return;
    const read = () => setState(hub.state());
    read();
    return hub.subscribe(read);
  }, [hub]);
  return state;
}

export function useSaidInHeader(whats: readonly ReadName[]): boolean {
  const state = useRefreshState();
  return (
    whats.length > 0 &&
    state.offered &&
    (state.phase === "running" ||
      whats.every((what) => state.unread.some((u) => u.what === what && !u.account)))
  );
}

export type Answered = (outcome: RefreshOutcome, asked?: readonly ReadName[]) => void;

export function useRefreshSource(what: ReadName, read: RefreshRead, at?: number): Answered {
  const hub = useContext(RefreshContext);
  const latest = useRef(read);
  latest.current = read;
  useLayoutEffect(
    () => hub?.setSource(latest, { what, read: (progress) => latest.current(progress), at }),
    [hub, what, at],
  );
  useLayoutEffect(() => () => hub?.dropSource(latest), [hub]);
  return useCallback((outcome, asked) => hub?.answered(latest, outcome, asked), [hub]);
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

export function useTurnedSource(what: ReadName, at?: number): Turned {
  const turned = useTurned();
  const answered = useRefreshSource(what, turned.again, at);
  const settle = useCallback(
    (turn: number, ok: boolean) => {
      turned.settle(turn, ok);
      answered(ok);
    },
    [turned.settle, answered],
  );
  return { ...turned, settle };
}
