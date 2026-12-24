import { useCallback, useContext, useEffect, useRef, useState } from "preact/hooks";
import { type Account, problem, type QuotaLimit, type QuotaReply, type QuotaReset } from "../api";
import type { Reply } from "../host";
import { usePrivacy } from "../privacy";
import { oldestOf, useRefreshSource } from "../refresh";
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
}

export const WINDOWS_KEEP_MS = 30 * 60_000;
export const WINDOWS_MIN_READ_S = 120;
export const WINDOWS_AT_ONCE = 3;
export const WINDOWS_PER_VIEW = 24;
export const WINDOWS_PAST_RESET_MS = 3 * 60_000;
const LOOK_EVERY_MS = 30_000;

const kept = new Map<string, Windows>();
type WindowRead = "read" | "failed" | "refused";

const reading = new Map<string, Promise<WindowRead>>();
const asked = new Set<string>();
const READING: Windows = { state: "reading", limits: [] };

export function expireWindows() {
  for (const [id, w] of kept) {
    if (w.unsupported) continue;
    kept.set(id, { ...w, at: 0 });
    asked.add(id);
  }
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
  const read = (async (): Promise<WindowRead> => {
    const r = await ask().catch((): Reply<QuotaReply> => ({ status: 0 }));
    if (r.status === 401) return "refused";
    const now = Date.now();
    const have = kept.get(id);
    const next = windowsOf(r, now);
    const failed = next.state === "failed";
    if (!failed || have?.state !== "read" || !windowsFresh(have, now)) kept.set(id, next);
    asked.delete(id);
    return failed ? "failed" : "read";
  })().finally(() => {
    if (reading.get(id) === read) reading.delete(id);
  });
  reading.set(id, read);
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
  const at = w.at ?? 0;
  if (now - at >= WINDOWS_KEEP_MS) return false;
  return !w.limits.some(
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
    async (due: string[], wanting: () => boolean, progress?: () => void): Promise<boolean> => {
      const left = [...due];
      let ok = true;
      let refused = false;
      const work = async () => {
        while (!refused && wanting()) {
          const id = left.shift();
          if (id === undefined) return;
          const read = await readWindow(id, () => api.quota(id, WINDOWS_MIN_READ_S));
          ok &&= read === "read";
          if (read === "refused") {
            refused = true;
            return unauthorized();
          }
          if (mounted.current) bump((n) => n + 1);
          progress?.();
        }
      };
      await Promise.all(Array.from({ length: WINDOWS_AT_ONCE }, work));
      return ok;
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
      if (again && have?.state === "failed") return true;
      return !(have && windowsFresh(have, Date.now()));
    });
    void readEach(due, () => live);
    return () => {
      live = false;
    };
  }, [key, now, refreshed, readEach]);
  const out = new Map<string, Windows>();
  for (const id of ids) out.set(id, kept.get(id) ?? READING);
  useRefreshSource(
    (progress) =>
      readEach(
        ids.filter((id) => !kept.get(id)?.unsupported),
        () => mounted.current,
        progress,
      ),
    oldestOf([...out.values()].map((w) => (w.state === "read" ? w.at : undefined))),
  );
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
