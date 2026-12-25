import { useEffect, useRef, useState } from "preact/hooks";
import type { SetupClient, UsageEvent, UsageSummary } from "../api";
import { useCoreEvents, useKit } from "../ui";
import { finishedEvent } from "./requestsLive";

const HOUR_MS = 3_600_000;
const HOURS = 24;
const RECENT = 20;

export const ACTIVITY_QUERY = "since=7d&bucket=1h&split=key";

export interface ToolActivity {
  hours: number[];
  day: number;
}

export function activityOf(
  usage: Pick<UsageSummary, "split"> | undefined,
  keyId: string | undefined,
  now: number,
): ToolActivity | undefined {
  if (!usage?.split || !keyId) return undefined;
  const last = Math.floor(now / HOUR_MS) * HOUR_MS;
  const from = last - (HOURS - 1) * HOUR_MS;
  const hours = Array.from({ length: HOURS }, () => 0);
  for (const bucket of usage.split.find((s) => s.name === keyId)?.series ?? []) {
    const at = Math.floor((Date.parse(bucket.start) - from) / HOUR_MS);
    if (at >= 0 && at < HOURS) hours[at] = (hours[at] ?? 0) + bucket.requests;
  }
  return { hours, day: hours.reduce((sum, n) => sum + n, 0) };
}

export function answeringAccounts(events: readonly UsageEvent[]): UsageEvent[] {
  const seen = new Set<string>();
  return events.filter((e) => {
    if (e.failed || !e.account || seen.has(e.account)) return false;
    seen.add(e.account);
    return true;
  });
}

const newestFirst = (events: readonly UsageEvent[]): UsageEvent[] => {
  const seen = new Set<string>();
  return [...events]
    .sort((a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp))
    .filter((e) => {
      const id = e.id ?? String(e.seq);
      if (seen.has(id)) return false;
      seen.add(id);
      return true;
    })
    .slice(0, RECENT);
};

export function useToolRequests(
  clients: readonly SetupClient[],
  onFinished: () => void,
): ReadonlyMap<string, UsageEvent[]> {
  const { api } = useKit();
  const [byKey, setByKey] = useState<ReadonlyMap<string, UsageEvent[]>>(new Map());
  const keys = clients.flatMap((c) => (c.state === "configured" && c.key_id ? [c.key_id] : []));
  const wanted = keys.join(" ");
  const add = (key: string, events: readonly UsageEvent[]) =>
    setByKey((now) => new Map(now).set(key, newestFirst([...events, ...(now.get(key) ?? [])])));
  useEffect(() => {
    let live = true;
    for (const key of keys)
      void api.usageEventsBefore({ key_id: key }, 0, RECENT).then((r) => {
        if (live && r.body) add(key, r.body.events ?? []);
      });
    return () => {
      live = false;
    };
  }, [wanted]);
  const due = useRef<ReturnType<typeof setTimeout>>(undefined);
  useEffect(() => () => clearTimeout(due.current), []);
  useCoreEvents(["request.finished"], (signal) => {
    const e = signal.kind === "event" ? finishedEvent(signal.event) : undefined;
    if (!e?.key_id || !keys.includes(e.key_id)) return;
    add(e.key_id, [e]);
    clearTimeout(due.current);
    due.current = setTimeout(onFinished, 1_500);
  });
  return byKey;
}
