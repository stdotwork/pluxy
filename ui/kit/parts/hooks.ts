import { useCallback, useContext, useEffect, useRef, useState } from "preact/hooks";
import { type Account, problem, type QuotaLimit, type QuotaReply, type QuotaReset } from "../api";
import type { Reply } from "../host";
import { usePrivacy } from "../privacy";
import { oldestOf, type Unread, useRefreshSource } from "../refresh";
import { KitContext, useKit } from "../ui";
import { accountCondition, accountName, resetPassed } from "./account";

export function useNaming(accounts?: Account[]) {
  const p = usePrivacy();
  const of = (a: Account) => p.id(accountName(a));
  return {
    of,
    byId: (id: string, stored?: string) => {
      const a = accounts?.find((x) => x.id === id || x.public_id === id);
      return a ? of(a) : p.id(stored?.trim() || id);
    },
  };
}

export type Outcome = Reply<unknown> | string | undefined;

export function useOutcome() {
  const kit = useContext(KitContext);
  return (result: Outcome): string | undefined => {
    if (typeof result === "string") return result || undefined;
    if (!result) return undefined;
    if (result.status === 401) {
      kit?.unauthorized();
      return undefined;
    }
    return problem(result);
  };
}

export interface Windows {
  state: "reading" | "read" | "none" | "failed";
  limits: QuotaLimit[];
  plan?: string;
  tier?: string;
  resets?: QuotaReset[];
  endsAt?: number;
  error?: string;
  at?: number;
  unsupported?: boolean;
  missed?: { at: number; error?: string };
}

export interface QuotaMiss {
  readAt?: number;
  error?: string;
}

export function quotaMiss(w: Windows | undefined): QuotaMiss | undefined {
  if (w?.state === "failed") return { error: w.error };
  return w?.missed && { readAt: w.at, error: w.missed.error };
}

export const WINDOWS_KEEP_MS = 30 * 60_000;
export const WINDOWS_MIN_READ_S = 120;
export const WINDOWS_AT_ONCE = 3;
export const WINDOWS_PER_VIEW = 24;
export const WINDOWS_PAST_RESET_MS = 3 * 60_000;
export const WINDOWS_WAIT_MS = 12_000;
const LOOK_EVERY_MS = 30_000;

const kept = new Map<string, Windows>();
type WindowRead = "read" | "failed" | "unreached" | "refused" | "late";

const reading = new Map<string, Promise<WindowRead>>();
const asked = new Set<string>();
const READING: Windows = { state: "reading", limits: [] };

export function expireWindows() {
  for (const [id, w] of kept) if (!w.unsupported) asked.add(id);
}

export function forgetWindows() {
  kept.clear();
  reading.clear();
  asked.clear();
}

export function forgetWindow(id: string) {
  kept.delete(id);
  asked.add(id);
}

export function keepWindow(id: string, r: Reply<QuotaReply>) {
  kept.set(id, windowsOf(r, Date.now()));
  asked.delete(id);
}

function readWindow(id: string, ask: () => Promise<Reply<QuotaReply>>): Promise<WindowRead> {
  const already = reading.get(id);
  if (already) return already;
  const began = Date.now();
  const read: Promise<WindowRead> = ask()
    .catch((): Reply<QuotaReply> => ({ status: 0 }))
    .then((r): WindowRead => {
      if (r.status === 401) return "refused";
      const next = windowsOf(r, Date.now());
      const failed = next.state === "failed";
      const answer = !failed ? "read" : r.status === 0 ? "unreached" : "failed";
      const replaced = reading.get(id) !== read;
      if (replaced && (failed || (kept.get(id)?.at ?? 0) > began)) return answer;
      if (failed) missWindow(id, next.error);
      else kept.set(id, next);
      asked.delete(id);
      return answer;
    })
    .finally(() => {
      if (reading.get(id) === read) reading.delete(id);
    });
  reading.set(id, read);
  return read;
}

function missWindow(id: string, error?: string) {
  const now = Date.now();
  const have = kept.get(id);
  if (have?.state === "read" && !pastReset(have, now)) kept.set(id, { ...have, missed: { at: now, error } });
  else kept.set(id, { state: "failed", limits: [], error, at: now });
}

async function readWindowWithin(id: string, ask: () => Promise<Reply<QuotaReply>>): Promise<WindowRead> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const late = new Promise<WindowRead>((resolve) => {
    timer = setTimeout(() => resolve("late"), WINDOWS_WAIT_MS);
  });
  const read = await Promise.race([readWindow(id, ask), late]);
  clearTimeout(timer);
  if (read === "late") {
    reading.delete(id);
    missWindow(id);
  }
  return read;
}

export function windowsOf(r: Reply<QuotaReply>, at: number): Windows {
  if (r.status === 422) return { state: "none", limits: [], at, unsupported: true };
  const why = problem(r);
  if (why !== undefined) return { state: "failed", limits: [], error: why, at };
  const quota = r.body?.quota;
  const limits = quota?.limits ?? [];
  const plan = quota?.plan?.trim() || undefined;
  const resets = quota?.resets?.length ? quota.resets : undefined;
  const endsAt = quota?.plan_ends_at || undefined;
  const tier = quota?.plan_tier || undefined;
  return { state: limits.length > 0 ? "read" : "none", limits, plan, tier, resets, endsAt, at };
}

export function windowsFresh(w: Windows, now: number): boolean {
  return now - Math.max(w.at ?? 0, w.missed?.at ?? 0) < WINDOWS_KEEP_MS && !pastReset(w, now);
}

function pastReset(w: Windows, now: number): boolean {
  const at = w.at ?? 0;
  return w.limits.some(
    (l) => !!l.resets_at && l.resets_at * 1000 > at && resetPassed(l, now - WINDOWS_PAST_RESET_MS),
  );
}

export function useWindows(
  accounts: Account[] | undefined,
  running?: ReadonlySet<string>,
  refreshed?: unknown,
): Map<string, Windows> {
  const { api, unauthorized } = useKit();
  const [now, setNow] = useState(() => Date.now());
  const [, bump] = useState(0);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    const timer = setInterval(() => setNow(Date.now()), LOOK_EVERY_MS);
    return () => {
      mounted.current = false;
      clearInterval(timer);
    };
  }, []);
  const wanted = (accounts ?? []).filter((a) => {
    const group = accountCondition(a, running, now).group;
    return group === "serving" || group === "waiting";
  });
  for (const a of wanted) {
    if (a.no_quota && !asked.has(a.id) && !reading.has(a.id)) {
      const have = kept.get(a.id);
      if (!have?.unsupported || !windowsFresh(have, Date.now()))
        kept.set(a.id, { state: "none", limits: [], at: Date.now(), unsupported: true });
      continue;
    }
    if (!a.quota || asked.has(a.id)) continue;
    const at = Date.parse(a.quota.fetched_at);
    const have = kept.get(a.id);
    if (!Number.isNaN(at) && (!have || (have.at ?? 0) < at))
      kept.set(a.id, windowsOf({ status: 200, body: a.quota }, at));
  }
  const ids = wanted.map((a) => a.id);
  const key = ids.join("\n");
  const readEach = useCallback(
    async (due: string[], wanting: () => boolean, progress?: () => void): Promise<string[]> => {
      const left = [...due];
      const unread: string[] = [];
      let answeredAt = 0;
      let unreached = 0;
      let silent = false;
      let refused = false;
      const work = async () => {
        while (!refused && !silent && wanting()) {
          const id = left.shift();
          if (id === undefined) return;
          const began = Date.now();
          const ask = () => api.quota(id, WINDOWS_MIN_READ_S);
          const read = await (progress ? readWindowWithin(id, ask) : readWindow(id, ask));
          if (read !== "read") unread.push(id);
          if (read === "refused") {
            refused = true;
            return unauthorized();
          }
          unreached = read === "unreached" ? unreached + 1 : 0;
          if (unreached === WINDOWS_AT_ONCE || (read === "late" && answeredAt < began)) silent = true;
          else if (read !== "late") answeredAt = Date.now();
          if (mounted.current) bump((n) => n + 1);
          progress?.();
        }
      };
      await Promise.all(Array.from({ length: WINDOWS_AT_ONCE }, work));
      if (silent) for (const id of left) missWindow(id);
      if (silent && mounted.current) bump((n) => n + 1);
      return [...unread, ...left];
    },
    [api, unauthorized],
  );
  const retried = useRef(refreshed);
  useEffect(() => {
    let live = true;
    const again = !Object.is(retried.current, refreshed);
    retried.current = refreshed;
    const due = (key ? key.split("\n") : []).filter((id, place) => {
      const have = kept.get(id);
      if (asked.has(id)) return true;
      if (place >= WINDOWS_PER_VIEW) return false;
      if (again && quotaMiss(have)) return true;
      return !(have && windowsFresh(have, Date.now()));
    });
    void readEach(due, () => live);
    return () => {
      live = false;
    };
  }, [key, now, refreshed, readEach]);
  const out = new Map<string, Windows>();
  for (const id of ids) out.set(id, kept.get(id) ?? READING);
  const unreadOf = (missed: readonly string[]): Unread[] =>
    wanted
      .filter((a) => missed.includes(a.id))
      .map((a) => ({ what: "quota", account: { id: a.id, name: accountName(a) } }));
  const answered = useRefreshSource(
    "quota",
    async (progress) =>
      unreadOf(
        await readEach(
          ids.filter((id) => !kept.get(id)?.unsupported),
          () => mounted.current,
          progress,
        ),
      ),
    oldestOf([...out.values()].map((w) => (w.state === "read" ? w.at : undefined))),
  );
  const missed = ids.filter((id) => quotaMiss(out.get(id)));
  useEffect(() => answered(unreadOf(missed)), [missed.join("\n"), answered]);
  return out;
}

export function useNow(every = 30_000): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), every);
    return () => clearInterval(timer);
  }, [every]);
  return now;
}
