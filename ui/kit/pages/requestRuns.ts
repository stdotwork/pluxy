import type { UsageEvent } from "../api/usageEvents";
import { type RequestCost, requestCost } from "../parts/cost";
import { detourOf } from "./activity";

export const RUN_GAP_MS = 10 * 60_000;

export interface Run {
  key: number;
  events: UsageEvent[];
  newest: UsageEvent;
  oldest: UsageEvent;
}

const kindOf = (e: UsageEvent) =>
  JSON.stringify([
    e.package ?? e.key_id ?? "",
    e.label ?? "",
    e.device ?? "",
    e.model,
    e.account ?? "",
    e.account_kind ?? "",
    e.paid_extra ?? false,
    e.provider ?? "",
    e.failed ? [e.error_code, e.status] : "",
    detourOf(e) ?? "",
  ]);

const one = (e: UsageEvent): Run => ({ key: e.seq, events: [e], newest: e, oldest: e });

export function runsOf(events: readonly UsageEvent[], separate = false): Run[] {
  if (separate) return events.map(one);
  const runs: Run[] = [];
  const latest = new Map<string, Run>();
  for (const e of events) {
    const kind = kindOf(e);
    const run = latest.get(kind);
    if (run && Date.parse(run.oldest.timestamp) - Date.parse(e.timestamp) <= RUN_GAP_MS) {
      run.events.push(e);
      run.oldest = e;
      run.key = e.seq;
    } else {
      const fresh = one(e);
      runs.push(fresh);
      latest.set(kind, fresh);
    }
  }
  return runs;
}

export interface Figures {
  took: number;
  tokens?: number;
  cost: RequestCost;
}

export function figuresFor(events: readonly UsageEvent[]): Figures {
  const tokens = events.flatMap((e) => e.tokens?.total_tokens ?? []);
  const costs = events.map(requestCost);
  const known = costs.flatMap((c) => (c.kind === "charged" || c.kind === "subscription" ? [c] : []));
  const [first] = known;
  return {
    took: events.reduce((sum, e) => sum + e.latency_ms, 0) / Math.max(1, events.length),
    tokens: tokens.length > 0 ? tokens.reduce((a, b) => a + b, 0) : undefined,
    cost: first
      ? { kind: first.kind, usd: known.reduce((sum, c) => sum + c.usd, 0) }
      : (costs.find((c) => c.kind === "unpriced") ?? { kind: "none" }),
  };
}
