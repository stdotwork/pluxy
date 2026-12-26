import type { ChainStep, RouteLeftOut, RoutePlan, RouteStep } from "../api";

export const OUT_REASONS = [
  "cooling",
  "exhausted",
  "paid_usage",
  "paused",
  "busy",
  "needs_login",
  "waiting_for_home",
  "banned",
  "disabled",
  "quota_only",
] as const;

export type OutReason = (typeof OUT_REASONS)[number];

export const isOutReason = (reason: string): reason is OutReason =>
  (OUT_REASONS as readonly string[]).includes(reason);

export const triesOf = (plan: RoutePlan): number =>
  plan.tries_at_most ? Math.min(plan.order.length, plan.tries_at_most) : plan.order.length;

const untilOf = (row: RouteLeftOut, now: number) => {
  const at = row.until ? Date.parse(row.until) : Number.NaN;
  return Number.isFinite(at) && at > now ? at : undefined;
};

export function firstBack(plan: RoutePlan, now: number): RouteLeftOut | undefined {
  let best: { row: RouteLeftOut; at: number } | undefined;
  for (const row of plan.left_out) {
    const at = isOutReason(row.reason) ? untilOf(row, now) : undefined;
    if (at !== undefined && (best === undefined || at < best.at)) best = { row, at };
  }
  return best?.row;
}

export type Answer =
  | { kind: "virtual"; router: string }
  | { kind: "goes"; first: RouteStep; more: number; steps: number }
  | { kind: "pinned-out" }
  | { kind: "out"; back?: RouteLeftOut }
  | { kind: "kept" }
  | { kind: "unoffered"; ruled: number };

export function answerOf(plan: RoutePlan, now: number): Answer {
  if (plan.virtual && !plan.chain?.length) return { kind: "virtual", router: plan.virtual };
  const [first] = plan.order;
  if (first) {
    const steps = new Set(plan.order.slice(0, triesOf(plan)).map((s) => s.step ?? 0)).size;
    return { kind: "goes", first, more: triesOf(plan) - 1, steps };
  }
  if (plan.account) return { kind: "pinned-out" };
  if (plan.left_out.some((row) => isOutReason(row.reason)))
    return { kind: "out", back: firstBack(plan, now) };
  if (plan.left_out.some((row) => row.reason === "kept_for_others")) return { kind: "kept" };
  return {
    kind: "unoffered",
    ruled: plan.left_out.filter((row) => row.reason !== "not_offered" && row.reason !== "not_pinned").length,
  };
}

export interface Placed {
  entry: RouteStep;
  position: number;
  beyond: boolean;
  stopBefore: boolean;
}

export interface StepBlock {
  step?: number;
  chain?: ChainStep;
  rows: Placed[];
}

export function blocksOf(plan: RoutePlan): StepBlock[] {
  const tries = plan.tries_at_most;
  const placed: Placed[] = plan.order.map((entry, i) => ({
    entry,
    position: i + 1,
    beyond: tries !== undefined && tries > 0 && i >= tries,
    stopBefore: tries !== undefined && tries > 0 && i === tries,
  }));
  if (!plan.chain?.length) return [{ rows: placed }];
  return plan.chain.map((chain, i) => ({
    step: i + 1,
    chain,
    rows: placed.filter((p) => p.entry.step === i + 1),
  }));
}
