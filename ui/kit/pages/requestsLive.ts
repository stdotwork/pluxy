import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type ActiveRequest, problem, type UsageEvent, type UsageFilters } from "../api";
import type { CoreEvent, EventSignal } from "../events";
import { answerWithin } from "../host";
import { isUnanswered, useRefreshSource } from "../refresh";
import { isInView } from "../scroll";
import { strings } from "../strings";
import { useCoreEvents, useKit, usePoll } from "../ui";
import type { List } from "./requestsVisit";

const t = strings("requests.live", {
  readLate: "Core did not list the requests in time",
});

export const RUNNING_SETTLE_MS = 500;
export const FOLLOW_POLL_MS = 15_000;
export const WAITING_POLL_MS = 3_000;
export const LIVE_ROWS = 200;
const READ_MS = 15_000;
const FINISHED_MEMORY_MS = 10_000;

const isRecord = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null;
const isText = (v: unknown): v is string => typeof v === "string" && v !== "";

export function finishedEvent(event: CoreEvent): UsageEvent | undefined {
  const { type, data } = event;
  if (type !== "request.finished" || !isRecord(data)) return undefined;
  if (typeof data.seq !== "number" || data.seq <= 0) return undefined;
  if (!isText(data.timestamp) || typeof data.model !== "string" || typeof data.failed !== "boolean")
    return undefined;
  return data as unknown as UsageEvent;
}

export function startedRequest(event: CoreEvent): ActiveRequest | undefined {
  const { type, data } = event;
  if (type !== "request.started" || !isRecord(data)) return undefined;
  return isText(data.id) && isText(data.started_at) ? (data as unknown as ActiveRequest) : undefined;
}

function inWindow(e: UsageEvent, f: UsageFilters): boolean {
  const time = Date.parse(e.timestamp);
  const at = new Date(time);
  if (f.hour_basis === "utc_hour") at.setUTCMinutes(0, 0, 0);
  const utc = f.zone === "UTC";
  return (
    (!f.since || time >= Date.parse(f.since)) &&
    (!f.until || time < Date.parse(f.until)) &&
    (!f.weekday || (utc ? at.getUTCDay() : at.getDay()) === Number(f.weekday)) &&
    (!f.hour || (utc ? at.getUTCHours() : at.getHours()) === Number(f.hour))
  );
}

export function matchesFilters(e: UsageEvent, f: UsageFilters, here?: string): boolean {
  return (
    inWindow(e, f) &&
    (!f.model || e.model === f.model) &&
    (!f.provider || e.provider === f.provider) &&
    (!f.account || e.account === f.account) &&
    (!f.key_id || e.key_id === f.key_id) &&
    (!f.device ||
      (f.device === here
        ? !e.device
        : !!e.device && (e.device === f.device || e.device_name === f.device))) &&
    (!f.failed || String(e.failed) === f.failed) &&
    (!f.min_wait_ms || (e.ttft_ms ?? e.latency_ms) >= Number(f.min_wait_ms)) &&
    (!f.error_code || (!!e.error_code && f.error_code.split(",").includes(e.error_code)))
  );
}

export function withNewer(rows: UsageEvent[], arrived: readonly UsageEvent[]): UsageEvent[] {
  const top = rows[0]?.seq ?? 0;
  const newer = new Map(arrived.filter((e) => e.seq > top).map((e) => [e.seq, e]));
  return newer.size === 0 ? rows : [...[...newer.values()].sort((a, b) => b.seq - a.seq), ...rows];
}

export function trimmed<T extends { rows: UsageEvent[]; more: boolean }>(list: T): T {
  return list.rows.length <= LIVE_ROWS
    ? list
    : { ...list, rows: list.rows.slice(0, LIVE_ROWS / 2), more: true };
}

export function caughtUp(
  have: { rows: UsageEvent[]; more: boolean },
  newest: { events: UsageEvent[]; more: boolean },
): { rows: UsageEvent[]; more: boolean } {
  const top = have.rows[0]?.seq ?? 0;
  const oldest = newest.events[newest.events.length - 1]?.seq ?? 0;
  if (newest.more && oldest > top) return { rows: newest.events, more: true };
  return { rows: withNewer(have.rows, newest.events), more: have.more };
}

type NearbyRows = Pick<List, "rows" | "more" | "gap">;

export function nearbyPage(
  have: NearbyRows,
  page: Pick<List, "rows" | "more"> & { before?: number },
  top = have.rows[0]?.seq,
): NearbyRows {
  const newest = Math.max(top ?? 0, page.rows[0]?.seq ?? 0);
  const newer = have.rows.filter((e) => (page.before ? e.seq >= page.before : e.seq > newest));
  const last = page.rows.at(-1);
  const older = last && page.more ? have.rows.filter((e) => e.seq < last.seq) : [];
  const rows = [...newer, ...page.rows, ...older];
  const more = older.length ? have.more : page.more;
  const through = have.gap?.through ?? top;
  if (!last || !page.more || through === undefined || last.seq <= through + 1)
    return { rows, more, gap: undefined };
  const before =
    have.gap && top !== undefined && last.seq <= top ? Math.min(have.gap.before, last.seq) : last.seq;
  return { rows, more, gap: { before, through } };
}

function forgetFinished(finished: Map<string, number>, now: number) {
  for (const [id, at] of finished) {
    if (at >= now - FINISHED_MEMORY_MS) break;
    finished.delete(id);
  }
}

export function useRunning(active: boolean): { requests: ActiveRequest[]; reload: () => Promise<boolean> } {
  const { api, unauthorized } = useKit();
  const [running, setRunning] = useState<ActiveRequest[]>([]);
  const finished = useRef(new Map<string, number>());
  const starts = useRef(new Map<string, ActiveRequest>());
  const reading = useRef<Promise<boolean>>(undefined);
  const soon = useRef<ReturnType<typeof setTimeout>>(undefined);
  const live = useRef(true);
  const readRunning = useCallback(async (): Promise<boolean> => {
    starts.current.clear();
    forgetFinished(finished.current, Date.now());
    const control = new AbortController();
    try {
      const r = await answerWithin(api.requestsNow(control.signal), READ_MS, t("readLate"));
      if (!live.current) return false;
      if (r.status === 401) {
        unauthorized();
        return false;
      }
      const list = r.body?.requests;
      if (problem(r) !== undefined || !Array.isArray(list)) return !isUnanswered(r);
      const known = new Set(list.map((x) => x.id));
      const started = [...starts.current.values()].filter((x) => !known.has(x.id));
      setRunning([...list, ...started].filter((x) => !finished.current.has(x.id)));
      return true;
    } catch {
      return false;
    } finally {
      forgetFinished(finished.current, Date.now());
      control.abort();
    }
  }, [api, unauthorized]);
  const load = useCallback((): Promise<boolean> => {
    reading.current ??= readRunning()
      .then((ok) => {
        answered(ok);
        return ok;
      })
      .finally(() => {
        reading.current = undefined;
      });
    return reading.current;
  }, [readRunning]);
  const loadAfter = async () => {
    await reading.current;
    return load();
  };
  const answered = useRefreshSource("running", async () => (active ? loadAfter() : true));
  useEffect(() => {
    live.current = true;
    return () => {
      live.current = false;
      clearTimeout(soon.current);
    };
  }, []);
  useEffect(() => {
    if (active) void load();
  }, [active, load]);
  const readSoon = () => {
    if (soon.current !== undefined) return;
    soon.current = setTimeout(() => {
      soon.current = undefined;
      if (starts.current.size > 0) void load();
    }, RUNNING_SETTLE_MS);
  };
  const following = useCoreEvents(["request.started", "request.finished"], (signal: EventSignal) => {
    if (!active) return;
    if (signal.kind === "resync") return void loadAfter();
    const started = startedRequest(signal.event);
    if (started) {
      starts.current.set(started.id, started);
      setRunning((now) => (now.some((x) => x.id === started.id) ? now : [...now, started]));
      readSoon();
      return;
    }
    const { data } = signal.event;
    const id = isRecord(data) ? data.id : undefined;
    if (!isText(id)) return;
    starts.current.delete(id);
    const at = Date.now();
    if (!reading.current) forgetFinished(finished.current, at);
    finished.current.delete(id);
    finished.current.set(id, at);
    setRunning((now) => (now.some((x) => x.id === id) ? now.filter((x) => x.id !== id) : now));
  });
  const waiting = running.some((x) => !x.replying);
  usePoll(load, waiting ? WAITING_POLL_MS : FOLLOW_POLL_MS, active && (!following || running.length > 0));
  return { requests: active ? running : [], reload: loadAfter };
}

export function useInView(el: HTMLElement | null): { known: () => boolean; measure: () => boolean } {
  const watched = useRef<{ el: HTMLElement | null; seen?: boolean }>({ el });
  if (watched.current.el !== el) watched.current = { el };
  const [, setSeen] = useState(true);
  useEffect(() => {
    if (!el || typeof IntersectionObserver === "undefined") return;
    const watch = new IntersectionObserver((entries) => {
      const seen = entries.at(-1)?.isIntersecting ?? true;
      watched.current = { el, seen };
      setSeen(seen);
    });
    watch.observe(el);
    return () => watch.disconnect();
  }, [el]);
  const measure = () => {
    const seen = isInView(watched.current.el);
    watched.current.seen = seen;
    return seen;
  };
  return { known: () => watched.current.seen ?? isInView(watched.current.el), measure };
}
