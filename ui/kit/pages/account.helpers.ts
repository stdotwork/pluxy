import type { QuotaLimit } from "../api/quota";
import { leftPercent, resetPassed, resetsIn, windowName } from "../parts/account";
import { strings } from "../strings";
import { clockText, shortDuration } from "../time";

const t = strings("account.helpers", {
  resetsAt: "Resets {when} · in {duration}",
  resetAvailable: "Reset available",
  balanceLeft: "{amount} left",
  balanceTitle: "Credit balance",
  paidUsageHeld:
    "Not spent: the plan's limits are used up, so pluxy leaves this account out until they reset. Turn on “Use paid extra usage when the plan runs out” in its settings to let it in.",
  paidUsageSpending:
    "Being spent: the plan's limits are used up and “Use paid extra usage when the plan runs out” is on, so the provider bills for this account's requests.",
});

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

export const isUnreadWindow = (l: QuotaLimit, now = Date.now()): boolean =>
  !l.unlimited &&
  (l.window_seconds ?? 0) > 0 &&
  l.used === undefined &&
  l.remaining === undefined &&
  leftPercent(l) === undefined &&
  !resetPassed(l, now);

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
