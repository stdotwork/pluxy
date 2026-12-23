import type { UsageEvent } from "../api/usageEvents";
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
    e.provider ?? "",
    e.failed ? [e.error_code, e.status] : "",
    detourOf(e) ?? "",
  ]);

export function runsOf(events: readonly UsageEvent[]): Run[] {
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
      const fresh: Run = { key: e.seq, events: [e], newest: e, oldest: e };
      runs.push(fresh);
      latest.set(kind, fresh);
    }
  }
  return runs;
}
