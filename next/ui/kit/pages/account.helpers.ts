import type { QuotaLimit } from "../api/quota";
import { leftPercent, resetPassed, resetsIn, windowName } from "../parts/account";
import { strings } from "../strings";
import { clockText, daysFrom, shortDuration } from "../time";

const t = strings("account.helpers", {
  resetsAt: "Resets {when} · in {duration}",
  resetAvailable: "Reset available",
  paceRunsOutAt: "At this pace it runs out at {when}, {before} before it resets.",
  paceRunsOutOn: "At this pace it runs out {when}, {before} before it resets.",
  paceRunsOutWithinMinute: "At this pace it runs out within a minute of the reset.",
  balanceLeft: "{amount} left",
  balanceTitle: "Credit balance",
  paidUsageHeld:
    "Not spent: the plan's limits are used up, so pluxy leaves this account out until they reset. Turn on “Use paid extra usage when the plan runs out” in its settings to let it in.",
  paidUsageSpending:
    "Being spent: the plan's limits are used up and “Use paid extra usage when the plan runs out” is on, so the provider bills for this account's requests.",
});

const MINUTE_MS = 60_000;
const MIN_PACE_ELAPSED_MS = 5 * MINUTE_MS;
const MIN_PACE_FRACTION = 0.02;
const SHORT_WINDOW_PACE_FRACTION = 0.1;

export interface ResetInfo {
  text: string;
  at?: Date;
  passed?: boolean;
}

export function resetLabel(l: QuotaLimit, now = Date.now()): ResetInfo | undefined {
  const left = resetsIn(l, now);
  if (left === undefined) {
    return resetPassed(l, now) ? { text: t("resetAvailable"), passed: true } : undefined;
  }
  const at = new Date((l.resets_at as number) * 1000);
  const when = clockText(at.getTime(), now);
  const duration = shortDuration(left / 1000);
  return { text: t("resetsAt", { when, duration }), at };
}

export interface PaceInfo {
  evenLeft: number;
  showTick: boolean;
  kind: "fast" | "ok" | "even";
  text?: string;
}

export function paceOf(l: QuotaLimit, now = Date.now()): PaceInfo | undefined {
  if (l.unlimited) return undefined;
  const left = leftPercent(l);
  if (left === undefined || left <= 0) return undefined;
  if (!l.window_seconds || l.window_seconds <= 0 || !l.resets_at) return undefined;
  const windowMs = l.window_seconds * 1000;
  const remainingMs = l.resets_at * 1000 - now;
  if (remainingMs <= 0 || remainingMs >= windowMs) return undefined;
  const elapsedMs = windowMs - remainingMs;
  const evenLeft = Math.max(0, Math.min(100, (remainingMs / windowMs) * 100));
  const showTick = evenLeft >= 2 && evenLeft <= 98;
  const minElapsed = Math.min(
    Math.max(MIN_PACE_ELAPSED_MS, windowMs * MIN_PACE_FRACTION),
    windowMs * SHORT_WINDOW_PACE_FRACTION,
  );
  const used = 100 - left;
  if (used <= 0 || elapsedMs < minElapsed) {
    return { evenLeft, showTick, kind: "even" };
  }
  if (left < evenLeft) {
    const timeToEmptyMs = (left / used) * elapsedMs;
    const beforeResetMs = remainingMs - timeToEmptyMs;
    if (beforeResetMs >= MINUTE_MS) {
      const runsOutAt = new Date(now + timeToEmptyMs);
      const sameDay = daysFrom(runsOutAt, now) === 0;
      const when = clockText(runsOutAt, now);
      const before = shortDuration(beforeResetMs / 1000);
      return {
        evenLeft,
        showTick,
        kind: "fast",
        text: sameDay ? t("paceRunsOutAt", { when, before }) : t("paceRunsOutOn", { when, before }),
      };
    }
    if (beforeResetMs > 0) {
      return { evenLeft, showTick, kind: "fast", text: t("paceRunsOutWithinMinute") };
    }
  }
  return { evenLeft, showTick, kind: "ok" };
}

export function limitTitle(l: QuotaLimit): string {
  const base = windowName(l);
  if (l.models?.length && !l.label?.trim()) return `${base} · ${l.models.join(", ")}`;
  return base;
}

export function isBalanceLimit(l: QuotaLimit): boolean {
  return (
    !l.feature &&
    !l.models?.length &&
    !(l.window_seconds && l.window_seconds > 0) &&
    !!l.unit?.trim() &&
    l.remaining !== undefined &&
    leftPercent(l) === undefined
  );
}

const USD = new Intl.NumberFormat("en-US", { style: "currency", currency: "USD" });
const AMOUNT = new Intl.NumberFormat("en-US", { maximumFractionDigits: 2 });

function balanceAmount(l: QuotaLimit): string {
  const unit = l.unit?.trim() ?? "";
  if (unit.toLowerCase() === "usd") return USD.format(l.remaining ?? 0);
  return `${AMOUNT.format(l.remaining ?? 0)} ${unit}`;
}

export function balanceLabel(l: QuotaLimit): { title: string; value: string } {
  return {
    title: l.label?.trim() || t("balanceTitle"),
    value: t("balanceLeft", { amount: balanceAmount(l) }),
  };
}

function hasRoom(l: QuotaLimit): boolean {
  if (l.unlimited) return true;
  if (l.used_percent !== undefined) return l.used_percent < 100;
  return l.remaining !== undefined && l.remaining > 0;
}

function usedUp(l: QuotaLimit, now: number): boolean {
  return (
    !l.feature &&
    !l.paid &&
    !l.models?.length &&
    !l.unlimited &&
    (l.resets_at ?? 0) * 1000 > now &&
    ((l.used_percent !== undefined && l.used_percent >= 100) ||
      (l.remaining !== undefined && l.remaining <= 0))
  );
}

export function paidUsageReason(limits: QuotaLimit[], spend: boolean, now = Date.now()): string | undefined {
  if (!limits.some((l) => l.paid && hasRoom(l)) || !limits.some((l) => usedUp(l, now))) return undefined;
  return spend ? t("paidUsageSpending") : t("paidUsageHeld");
}
