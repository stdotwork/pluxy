import { useCallback, useContext, useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import { type Account, problem, type QuotaLimit, type QuotaReply, type QuotaReset } from "../api";
import type { Reply } from "../host";
import { accountIdentities, usePrivacy } from "../privacy";
import { oldestOf, type Unread, useRefreshSource } from "../refresh";
import { strings } from "../strings";
import { relativeTime } from "../time";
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
  fetchedAt?: number;
  checking?: boolean;
  unsupported?: boolean;
  missed?: { at: number; error?: string };
}

export interface QuotaMiss {
  readAt?: number;
  error?: string;
}

export function quotaMiss(w: Windows | undefined): QuotaMiss | undefined {
  if (w?.state === "failed") return { error: w.error };
  return w?.missed && { readAt: w.fetchedAt ?? w.at, error: w.missed.error };
}

export const WINDOWS_KEEP_MS = 30 * 60_000;
export const WINDOWS_MIN_READ_S = 120;
export const WINDOWS_AT_ONCE = 3;
export const WINDOWS_PER_VIEW = 24;
export const WINDOWS_PAST_RESET_MS = 3 * 60_000;
export const WINDOWS_WAIT_MS = 12_000;
export const PROVIDER_LATE_IN_A_ROW = 6;
const PLUXY_WAIT_MS = 4_000;
const LOOK_EVERY_MS = 30_000;

const QUOTA_PREFIX = "pluxy.quota.";
const kept = new Map<string, Windows>();
const owners = new Map<string, { key: string; persist: boolean; missed?: number }>();
type WindowRead = "changed" | "read" | "failed" | "unreached" | "refused" | "late" | "left";

interface Reading {
  answer: Promise<WindowRead>;
  stop: AbortController;
}

interface QuotaCheck {
  quota: Windows;
  joined: boolean;
  previous?: number;
}

type CheckListener = (id: string, result?: QuotaCheck) => void;

const reading = new Map<string, Reading>();
const checking = new Set<string>();
const checkListeners = new Set<CheckListener>();
const slow = new Set<string>();
const asked = new Set<string>();
let generation = 0;
const READING: Windows = { state: "reading", limits: [] };

export function expireWindows() {
  for (const [id, w] of kept) if (!w.unsupported) asked.add(id);
}

export const windowsGeneration = (id: string) => owners.get(id) ?? generation;

function observeProvider({ id, extension, public_id, created_at, settings_identity }: Account) {
  const key = QUOTA_PREFIX + JSON.stringify([public_id, extension, settings_identity ?? created_at]);
  const previous = owners.get(id);
  if (previous?.key === key) return previous;
  if (previous) dropWindow(id);
  let missed: number | undefined;
  try {
    if (public_id) missed = Number(sessionStorage.getItem(key)) || undefined;
  } catch {}
  const owner = { key, persist: !!public_id, missed };
  owners.set(id, owner);
  return owner;
}

function markMiss(id: string, at?: number) {
  const owner = owners.get(id);
  if (!owner || owner.missed === at) return;
  owner.missed = at;
  if (!owner.persist) return;
  try {
    if (at) sessionStorage.setItem(owner.key, String(at));
    else sessionStorage.removeItem(owner.key);
  } catch {}
}

export function missedReading(a: Account) {
  const { missed } = observeProvider(a);
  if (!missed || !a.quota) return false;
  if (!(Date.parse(a.quota.fetched_at) > missed)) return true;
  markMiss(a.id);
  return false;
}

function dropWindow(id: string) {
  markMiss(id);
  owners.delete(id);
  kept.delete(id);
  asked.delete(id);
  slow.delete(id);
  checking.delete(id);
  reading.get(id)?.stop.abort();
  reading.delete(id);
}

const quotaSessionListeners = new Set<() => void>();

export function useQuotaMembership(allAccounts: readonly Account[] | undefined) {
  const [, bump] = useState(0);
  useLayoutEffect(() => {
    const redraw = () => bump((n) => n + 1);
    quotaSessionListeners.add(redraw);
    return () => {
      quotaSessionListeners.delete(redraw);
    };
  }, []);
  useLayoutEffect(() => {
    if (!allAccounts || !owners.size) return;
    const present = new Set(allAccounts.map((a) => a.id));
    for (const id of owners.keys()) if (!present.has(id)) dropWindow(id);
  }, [allAccounts]);
}

export function forgetWindows() {
  generation++;
  owners.clear();
  kept.clear();
  reading.clear();
  checking.clear();
  slow.clear();
  asked.clear();
  try {
    for (const key of Object.keys(sessionStorage))
      if (key.startsWith(QUOTA_PREFIX)) sessionStorage.removeItem(key);
  } catch {}
}

export function endQuotaSession() {
  forgetWindows();
  for (const redraw of quotaSessionListeners) redraw();
}

export function forgetWindow(id: string) {
  kept.delete(id);
  asked.add(id);
}

function saveWindow(id: string, next: Windows) {
  const missed = owners.get(id)?.missed;
  if (missed && next.state === "read" && (next.fetchedAt ?? 0) <= missed) {
    if (!kept.has(id)) kept.set(id, { ...next, missed: { at: missed } });
    return false;
  }
  markMiss(id);
  kept.set(id, next);
  return true;
}

export function keepWindow(id: string, r: Reply<QuotaReply>) {
  const next = windowsOf(r, Date.now());
  if (next.state === "failed") return missWindow(id, next.error);
  saveWindow(id, next);
  asked.delete(id);
}

type AskQuota = (signal: AbortSignal) => Promise<Reply<QuotaReply>>;

function readWindow(id: string, ask: AskQuota): Reading {
  const already = reading.get(id);
  if (already) return already;
  const stop = new AbortController();
  const began = Date.now();
  const from = generation;
  const owner = owners.get(id);
  const answer = ask(stop.signal)
    .catch((): Reply<QuotaReply> => ({ status: 0 }))
    .then((r): WindowRead => {
      if (from !== generation) return "left";
      if (owners.get(id) !== owner) return "changed";
      const replaced = reading.get(id) !== mine;
      if (!replaced) reading.delete(id);
      if (stop.signal.aborted && r.status === 0) return "late";
      if (r.status === 401) return "refused";
      const next = windowsOf(r, Date.now());
      const failed = next.state === "failed";
      const read = !failed ? "read" : r.status === 0 ? "unreached" : "failed";
      if (replaced && (failed || (kept.get(id)?.at ?? 0) > began)) return read;
      asked.delete(id);
      if (failed) missWindow(id, next.error);
      else if (!saveWindow(id, next)) return "failed";
      if (!failed) slow.delete(id);
      return read;
    });
  const mine: Reading = { answer, stop };
  reading.set(id, mine);
  return mine;
}

function missWindow(id: string, error?: string) {
  const now = Date.now();
  const have = kept.get(id);
  asked.delete(id);
  if (have?.state === "read") markMiss(id, have.fetchedAt);
  if (have?.state === "read" && !pastReset(have, now)) {
    kept.set(id, { ...have, missed: { at: now, error } });
  } else kept.set(id, { state: "failed", limits: [], error, at: now });
}

async function readWindowWithin(id: string, ask: AskQuota): Promise<WindowRead> {
  const from = generation;
  const owner = owners.get(id);
  const { answer, stop } = readWindow(id, ask);
  const read = await within<WindowRead>(answer, WINDOWS_WAIT_MS, "late");
  if (from !== generation) return "left";
  if (owner !== owners.get(id)) return "changed";
  if (read === "late") {
    stop.abort();
    slow.add(id);
    missWindow(id);
  }
  return read;
}

async function within<T>(answer: Promise<T>, ms: number, late: T): Promise<T> {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const over = new Promise<T>((resolve) => {
    timer = setTimeout(() => resolve(late), ms);
  });
  const first = await Promise.race([answer, over]);
  clearTimeout(timer);
  return first;
}

const slowLast = (ids: readonly string[]) => [
  ...ids.filter((id) => !slow.has(id)),
  ...ids.filter((id) => slow.has(id)),
];

export function useQuotaRead() {
  const { api, unauthorized } = useKit();
  return async (id: string) => {
    if (checking.has(id)) return;
    const from = windowsGeneration(id);
    const previous = kept.get(id)?.fetchedAt;
    const joined = reading.has(id);
    checking.add(id);
    for (const changed of checkListeners) changed(id);
    const read = await readWindowWithin(id, (signal) => api.quota(id, undefined, signal));
    if (from !== windowsGeneration(id)) return;
    checking.delete(id);
    const quota = kept.get(id);
    const result = quota && read !== "refused" ? { quota, joined, previous } : undefined;
    for (const changed of checkListeners) changed(id, result);
    if (read === "refused") unauthorized();
  };
}

const t = strings("quotaCheck", {
  checked: "Quota checked for {name}",
  saved: "Showing saved quota for {name}",
  joined: "Used the check already in progress for {name}",
  untimed: "Quota reported for {name} without a reading time",
  failed: "Could not check quota for {name}",
  unavailable: "No quota reported for {name}",
  read: "Read {when}",
});

function checkTitle({ quota, previous, joined }: QuotaCheck) {
  if (quotaMiss(quota)) return "failed";
  if (quota.state === "none") return "unavailable";
  if (quota.fetchedAt === undefined) return "untimed";
  if (previous !== undefined && quota.fetchedAt <= previous) return "saved";
  return joined ? "joined" : "checked";
}

function useQuotaChecks(accounts: Account[], windows: Map<string, Windows>, redraw: () => void) {
  const { toasts } = useKit();
  const privacy = usePrivacy();
  const notices = useRef(new Map<string, { toast: number; quota: Windows }>());
  useLayoutEffect(
    () => () => {
      for (const { toast } of notices.current.values()) toasts?.dismiss(toast);
      notices.current.clear();
    },
    [toasts, privacy.on],
  );
  useLayoutEffect(() => {
    for (const [id, { toast, quota }] of notices.current) {
      if (windows.get(id) === quota) continue;
      toasts?.dismiss(toast);
      notices.current.delete(id);
    }
    const changed: CheckListener = (id, result) => {
      const account = accounts.find((a) => a.id === id);
      if (!account) return;
      redraw();
      if (!result || !toasts) return;
      const { quota } = result;
      const title = checkTitle(result);
      let body: string | undefined;
      if (title === "failed")
        body = privacy.text(quotaMiss(quota)?.error, [...accountIdentities(account), account.id]);
      else if ((title === "saved" || title === "joined") && quota.fetchedAt !== undefined)
        body = t("read", { when: relativeTime(new Date(quota.fetchedAt), Date.now()) });
      const toast = toasts.show({
        kind: "note",
        tone: title === "failed" ? "bad" : title === "checked" ? "good" : "info",
        title: t(title, { name: privacy.id(accountName(account)) }),
        body,
      });
      notices.current.set(id, { toast, quota });
    };
    checkListeners.add(changed);
    return () => {
      checkListeners.delete(changed);
    };
  });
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
  const fetched = Date.parse(r.body?.fetched_at ?? "");
  const fetchedAt = Number.isFinite(fetched) ? fetched : undefined;
  return { state: limits.length > 0 ? "read" : "none", limits, plan, tier, resets, endsAt, at, fetchedAt };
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

export interface QuotaList {
  started: number;
  reply: Promise<Reply<{ accounts: Account[] }>>;
}

function takeListedQuota(account: Account, started: number, now: number): boolean {
  const { id, quota } = account;
  const elapsed = now - started;
  if (!quota?.fresh_for_ms || elapsed < 0 || elapsed >= quota.fresh_for_ms) return false;
  const have = kept.get(id);
  if (account.no_quota || asked.has(id) || reading.has(id) || quotaMiss(have)) return false;
  const next = windowsOf({ status: 200, body: quota }, now);
  if (!next.fetchedAt || next.fetchedAt < (have?.fetchedAt ?? 0)) return false;
  return saveWindow(id, next);
}

export function useWindows(
  accounts: Account[] | undefined,
  running?: ReadonlySet<string>,
  refreshed?: unknown,
  refreshingList?: () => QuotaList | undefined,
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
    observeProvider(a);
    const group = accountCondition(a, running, now).group;
    return group === "serving" || group === "waiting";
  });
  for (const a of wanted) {
    if (a.no_quota && !asked.has(a.id) && !reading.has(a.id)) {
      const have = kept.get(a.id);
      if (!have?.unsupported || !windowsFresh(have, Date.now()))
        saveWindow(a.id, { state: "none", limits: [], at: Date.now(), unsupported: true });
      continue;
    }
    if (!a.quota || asked.has(a.id)) continue;
    const at = Date.parse(a.quota.fetched_at);
    const have = kept.get(a.id);
    const previous = have?.missed ? have.fetchedAt : have?.at;
    if (!Number.isNaN(at) && (!have || (previous ?? 0) < at))
      saveWindow(a.id, windowsOf({ status: 200, body: a.quota }, at));
  }
  const ids = wanted.map((a) => a.id);
  const providers = useRef(new Map<string, string | undefined>());
  providers.current = new Map(wanted.map((a) => [a.id, a.extension]));
  const key = JSON.stringify([generation, ...providers.current]);
  const readEach = useCallback(
    async (due: string[], wanting: () => boolean, progress?: () => void): Promise<string[]> => {
      if (!due.length) return [];
      const initial = new Map(due.map((id) => [id, owners.get(id)]));
      const current = (id: string) => owners.has(id) && owners.get(id) === initial.get(id);
      const left = slowLast(due);
      const unread: string[] = [];
      let answeredAt = 0;
      let unreached = 0;
      const late = new Map<string | undefined, number>();
      let given = false;
      let gone = false;
      let refused = false;
      let looking: Promise<boolean> | undefined;
      const pluxyAnswers = () => {
        looking ??= within(
          api.status().then(
            (r) => r.status !== 0,
            () => false,
          ),
          PLUXY_WAIT_MS,
          false,
        ).finally(() => {
          looking = undefined;
        });
        return looking;
      };
      const leaveProvider = (provider: string | undefined) => {
        const rest = left.filter((id) => providers.current.get(id) === provider);
        for (const id of rest) {
          left.splice(left.indexOf(id), 1);
          if (current(id)) missWindow(id);
        }
        unread.push(...rest);
      };
      const work = async () => {
        while (!refused && !given && !gone && wanting()) {
          const id = left.shift();
          if (id === undefined) return;
          if (!current(id)) continue;
          const began = Date.now();
          const ask: AskQuota = (signal) => api.quota(id, WINDOWS_MIN_READ_S, signal);
          const read = await (progress ? readWindowWithin(id, ask) : readWindow(id, ask).answer);
          if (read === "left") {
            gone = true;
            return;
          }
          if (read === "changed") continue;
          if (read !== "read") unread.push(id);
          if (read === "refused") {
            refused = true;
            return unauthorized();
          }
          const provider = providers.current.get(id);
          late.set(provider, read === "late" ? (late.get(provider) ?? 0) + 1 : 0);
          if ((late.get(provider) ?? 0) >= PROVIDER_LATE_IN_A_ROW) leaveProvider(provider);
          if (mounted.current) bump((n) => n + 1);
          progress?.();
          unreached = read === "unreached" ? unreached + 1 : 0;
          if (read === "read" || read === "failed") answeredAt = Date.now();
          if (unreached >= WINDOWS_AT_ONCE) given = true;
          else if (read === "late" && left.length > 0 && answeredAt < began && !(await pluxyAnswers()))
            given = true;
        }
      };
      await Promise.all(Array.from({ length: WINDOWS_AT_ONCE }, work));
      if (gone) return [];
      if (given) for (const id of left) if (current(id)) missWindow(id);
      if (given && mounted.current) bump((n) => n + 1);
      return [...unread, ...left].filter(current);
    },
    [api, unauthorized],
  );
  const retried = useRef(refreshed);
  useEffect(() => {
    let live = true;
    const again = !Object.is(retried.current, refreshed);
    retried.current = refreshed;
    let room = WINDOWS_PER_VIEW;
    const due = ids.filter((id) => {
      const have = kept.get(id);
      if (asked.has(id)) return true;
      const old = (again && quotaMiss(have)) || !(have && windowsFresh(have, Date.now()));
      return old && room-- > 0;
    });
    void readEach(due, () => live);
    return () => {
      live = false;
    };
  }, [key, now, refreshed, readEach]);
  const out = new Map<string, Windows>();
  for (const id of ids) {
    const quota = kept.get(id) ?? READING;
    out.set(id, checking.has(id) ? { ...quota, checking: true } : quota);
  }
  useQuotaChecks(wanted, out, () => bump((n) => n + 1));
  const unreadOf = (missed: readonly string[]): Unread[] =>
    wanted
      .filter((a) => providers.current.has(a.id) && missed.includes(a.id))
      .map((a) => ({ what: "quota", account: { id: a.id, name: accountName(a) } }));
  const answered = useRefreshSource(
    "quota",
    async (progress) => {
      let due = ids;
      const list = refreshingList?.();
      const failed: string[] = [];
      if (list && due.length) {
        const from = generation;
        const previous = new Map(due.map((id) => [id, { quota: kept.get(id), pending: reading.has(id) }]));
        const extensions = providers.current;
        const reply = await within(
          list.reply.catch(() => undefined),
          1_000,
          undefined,
        );
        if (from !== generation || !mounted.current) return [];
        const listed = reply?.status === 200 ? reply.body?.accounts : undefined;
        const accounts = new Map(listed?.map((a) => [a.id, a]));
        const now = Date.now();
        due = due.filter((id) => {
          const account = accounts.get(id);
          if (listed && !account) return false;
          if (account && account.extension !== extensions.get(id)) {
            observeProvider(account);
            const group = accountCondition(account).group;
            return !account.no_quota && (group === "serving" || group === "waiting");
          }
          const current = kept.get(id);
          const before = previous.get(id);
          if (current !== before?.quota) {
            if (quotaMiss(current)) {
              failed.push(id);
              return false;
            }
            if (before?.pending && !reading.has(id)) return false;
          }
          return !account || !takeListedQuota(account, list.started, now);
        });
        bump((n) => n + 1);
      }
      const check = due.filter((id) => !kept.get(id)?.unsupported);
      return unreadOf(failed.concat(await readEach(check, () => mounted.current, progress)));
    },
    oldestOf([...out.values()].map((w) => (w.state === "read" ? (w.fetchedAt ?? w.at) : undefined))),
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
