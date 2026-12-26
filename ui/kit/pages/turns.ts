import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { type Account, type ActiveRequest, isRoutePlan, type RoutePlan, type RouteStep } from "../api";
import type { UsageGroup } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { isUnanswered, useNewestRead, useRefreshSource, useTurnedSource } from "../refresh";
import { useCoreEvents, useKit, usePoll } from "../ui";
import { finishedEvent, useRunning } from "./requestsLive";

export const IN_USE_MS = 60_000;
export const TURNS_POLL_MS = 60_000;
export const MODELS_ASKED = 6;

export interface Turns {
  model: string;
  groups: string[][];
}

const sharesTurn = (plan: RoutePlan, a: RouteStep, b: RouteStep): boolean => {
  if (a.step !== b.step || a.priority !== b.priority) return false;
  if (plan.decided_by) return true;
  if (plan.strategy === "fill-first") return false;
  return plan.strategy !== "soonest-reset" || a.rank?.reset === b.rank?.reset;
};

export function turnsOf(plans: readonly RoutePlan[]): Map<string, Turns> {
  const out = new Map<string, Turns>();
  for (const plan of plans) {
    const here = new Map<string, { groups: string[][]; last: RouteStep }>();
    for (const step of plan.order) {
      const had = here.get(step.provider);
      if (!had) here.set(step.provider, { groups: [[step.id]], last: step });
      else {
        if (sharesTurn(plan, had.last, step)) had.groups.at(-1)?.push(step.id);
        else had.groups.push([step.id]);
        had.last = step;
      }
    }
    for (const [provider, { groups }] of here)
      if (!out.has(provider)) out.set(provider, { model: plan.model, groups });
  }
  return out;
}

export function nextOf(turns: Turns | undefined, inUse: (id: string) => boolean): string | undefined {
  for (const group of turns?.groups ?? []) {
    const free = group.filter((id) => !inUse(id));
    if (free.length > 0) return free.length === 1 ? free[0] : undefined;
  }
  return undefined;
}

export function placesOf(turns: Turns | undefined): Map<string, number> {
  return new Map((turns?.groups ?? []).flatMap((group, i) => group.map((id) => [id, i] as const)));
}

export const modelsAsked = (models: readonly UsageGroup[] | undefined): string[] =>
  [...(models ?? [])]
    .filter((m) => m.name && m.success_count > 0)
    .sort((a, b) => b.total_requests - a.total_requests || a.name.localeCompare(b.name))
    .slice(0, MODELS_ASKED)
    .map((m) => m.name);

const standing = (accounts: readonly Account[] | undefined) =>
  (accounts ?? []).map((a) => [a.id, a.disabled, a.priority, a.health?.state].join(" ")).join("\n");

export function useTurns(
  models: readonly UsageGroup[] | undefined,
  accounts: readonly Account[] | undefined,
): Map<string, Turns> {
  const { api } = useKit();
  const [plans, setPlans] = useState<RoutePlan[]>([]);
  const names = modelsAsked(models).join("\n");
  const state = standing(accounts);
  const newest = useNewestRead();
  const readPlans = async (isNewest: () => boolean): Promise<boolean> => {
    const asked = names ? names.split("\n") : [];
    const replies = await Promise.all(asked.map((name) => api.route(name).catch(() => undefined)));
    if (!isNewest()) return false;
    setPlans((had) =>
      replies.flatMap((r, i) => {
        const body: unknown = r?.body;
        if (isRoutePlan(body)) return [body];
        return isUnanswered(r) ? had.filter((plan) => plan.model === asked[i]) : [];
      }),
    );
    return !replies.some(isUnanswered);
  };
  const read = async () => {
    const ok = await newest.start(readPlans);
    answered(ok);
    return ok;
  };
  const answered = useRefreshSource("turns", read);
  useEffect(() => {
    void read();
    return newest.drop;
  }, [names, state]);
  usePoll(read, TURNS_POLL_MS, names !== "");
  return useMemo(() => turnsOf(plans), [plans]);
}

export interface InUse {
  running: ActiveRequest[];
  has: (a: Pick<Account, "id" | "public_id">) => boolean;
  runs: (a: Pick<Account, "id" | "public_id">) => boolean;
}

const endedAt = (e: UsageEvent) => Date.parse(e.timestamp) + (e.latency_ms || 0);

export function useInUse(active: boolean, recent: readonly UsageEvent[] = []): InUse {
  const { requests: running } = useRunning(active);
  const [ended, setEnded] = useState<ReadonlyMap<string, number>>(new Map());
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(timer.current), []);
  useCoreEvents(["request.finished"], (signal) => {
    if (signal.kind !== "event") return;
    const { account, failed } = finishedEvent(signal.event) ?? {};
    if (!account || failed) return;
    const now = Date.now();
    setEnded((had) => new Map([...had].filter(([, at]) => now - at < IN_USE_MS)).set(account, now));
    clearTimeout(timer.current);
    timer.current = setTimeout(() => setEnded(new Map()), IN_USE_MS);
  });
  const now = Date.now();
  const using = new Set<string | undefined>([
    ...running.map((r) => r.account),
    ...[...ended].filter(([, at]) => now - at < IN_USE_MS).map(([id]) => id),
    ...recent.filter((e) => !e.failed && now - endedAt(e) < IN_USE_MS).map((e) => e.account),
  ]);
  const answering = new Set(running.map((r) => r.account));
  const among = (ids: ReadonlySet<string | undefined>) => (a: Pick<Account, "id" | "public_id">) =>
    ids.has(a.id) || (a.public_id !== undefined && ids.has(a.public_id));
  return { running, has: among(using), runs: among(answering) };
}

const LATELY_READ = 50;

export function WatchInUse(props: {
  accounts: readonly Account[];
  tell: (ids: ReadonlySet<string>) => void;
}) {
  const inUse = useInUse(props.accounts.length > 0, useLately());
  const ids = props.accounts.filter(inUse.has).map((a) => a.id);
  useEffect(() => props.tell(new Set(ids)), [ids.join("\n"), props.tell]);
  return null;
}

export function useLately(): UsageEvent[] {
  const { api } = useKit();
  const [events, setEvents] = useState<UsageEvent[]>([]);
  const { turn, settle } = useTurnedSource("latest");
  useEffect(() => {
    let live = true;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const since = `${IN_USE_MS / 1000}s`;
    api.usageEventsBefore({ since }, 0, LATELY_READ).then(
      (r) => {
        const read = r.body?.events;
        if (!live) return;
        settle(turn, !isUnanswered(r));
        if (!read) return;
        setEvents(read);
        timer = setTimeout(() => setEvents([]), IN_USE_MS);
      },
      () => settle(turn, false),
    );
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [api, turn, settle]);
  return events;
}
