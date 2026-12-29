import type { UsageEvent } from "../api";
import type { Host } from "../host";
import { splitHash } from "../nav";

const ADDRESS = "requests";
export const KEPT_VIEWS = 8;

interface Mark {
  view: string;
  pushed: boolean;
  fromSearch?: string;
  nearby?: { seq: number; at: number };
}

export interface Visit extends Mark {
  query: URLSearchParams;
}

export interface List {
  key: string;
  rows: UsageEvent[];
  more: boolean;
  gap?: { before: number; through: number };
  at: number;
  revision: number;
  answer?: { want: string; seq?: number };
  older?: boolean;
  stale?: boolean;
  limited?: boolean;
}

export interface Held {
  key: string;
  top: number;
}

export interface KeptView {
  list?: List;
  expanded?: ReadonlySet<number>;
  held?: Held;
  failed?: { key: string; events: UsageEvent[] };
  listTop?: number;
  pane?: { seq: number; scroll: number };
  leftBy?: { href: string; trace: boolean };
  requestLog?: boolean;
}

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;

function markOf(state: unknown): Mark | undefined {
  const mark = isRecord(state) ? state[ADDRESS] : undefined;
  if (!isRecord(mark) || typeof mark.view !== "string") return undefined;
  const { nearby } = mark;
  return {
    view: mark.view,
    pushed: mark.pushed === true,
    fromSearch: typeof mark.fromSearch === "string" ? mark.fromSearch : undefined,
    nearby:
      isRecord(nearby) && typeof nearby.seq === "number" && typeof nearby.at === "number"
        ? { seq: nearby.seq, at: nearby.at }
        : undefined,
  };
}

let made = 0;
export const newView = (): string => `${performance.timeOrigin}-${++made}`;

const stateOf = ({ view, pushed, nearby, fromSearch }: Mark) => ({
  [ADDRESS]: { view, pushed, nearby, fromSearch },
});

export function visitHere(last?: Visit): Visit | undefined {
  const { path, query: raw } = splitHash(location.hash);
  if (path !== ADDRESS && !path.startsWith(`${ADDRESS}/`)) return undefined;
  const query = new URLSearchParams(raw);
  const mark = markOf(history.state);
  if (mark) return { query, ...mark };
  const sameAddress = last?.query.toString() === query.toString();
  const visit = { query, view: last && sameAddress ? last.view : newView(), pushed: false };
  history.replaceState(stateOf(visit), "");
  return visit;
}

export function recordVisit(visit: Visit, how: "push" | "replace"): void {
  const query = visit.query.toString();
  const address = `#/${ADDRESS}${query ? `?${query}` : ""}`;
  if (how === "push") history.pushState(stateOf(visit), "", address);
  else history.replaceState(stateOf(visit), "", address);
}

const kept = new WeakMap<Host, Map<string, KeptView>>();

export function keptView(host: Host, view: string): KeptView {
  const views = kept.get(host) ?? new Map<string, KeptView>();
  kept.set(host, views);
  const found = views.get(view) ?? {};
  views.delete(view);
  views.set(view, found);
  for (const oldest of views.keys()) {
    if (views.size <= KEPT_VIEWS) break;
    views.delete(oldest);
  }
  return found;
}

export const lastMissingLog = new WeakMap<Host, string>();

export function leaveForLog(href: string) {
  window.addEventListener(
    "hashchange",
    () => {
      if (location.hash === href) history.replaceState({ ...history.state, requestLog: href }, "");
    },
    { once: true },
  );
}
