import type { UsageEvent } from "../api/usageEvents";
import type { FailureGroup } from "../states";
import { strings } from "../strings";

export interface Filters {
  failed: boolean;
  slow: boolean;
  reason?: FailureGroup;
  provider: string;
  account: string;
  model: string;
  key: string;
  device: string;
  within?: Within;
  since?: string;
  until?: string;
  at?: WeekHour;
}

export const WITHIN = ["today", "7d", "30d"] as const;
export type Within = (typeof WITHIN)[number];

export const SLOW_MS = 20_000;

export interface WeekHour {
  weekday: number;
  hour: number;
  basis?: "utc" | "bucket";
}

export const NO_FILTERS: Filters = {
  failed: false,
  slow: false,
  provider: "",
  account: "",
  model: "",
  key: "",
  device: "",
};

export const PICKED = ["provider", "account", "model", "key", "device"] as const;
export type Picked = (typeof PICKED)[number];

export function queryOf(f: Filters): string {
  const q = new URLSearchParams();
  if (f.failed) q.set("failed", "1");
  if (f.failed && f.reason) q.set("reason", f.reason);
  if (f.slow) q.set("slow", "1");
  if (f.within) q.set("when", f.within);
  for (const key of PICKED) if (f[key]) q.set(key, f[key]);
  if (f.since) q.set("since", f.since);
  if (f.until) q.set("until", f.until);
  if (f.at) {
    const suffix = f.at.basis === "utc" ? "Z" : f.at.basis === "bucket" ? "-bucket" : "";
    q.set("at", `${f.at.weekday}-${f.at.hour}${suffix}`);
  }
  return q.toString();
}

export const requestsHref = (by: Partial<Filters>): string => {
  const query = queryOf({ ...NO_FILTERS, ...by });
  return query ? `#/requests?${query}` : "#/requests";
};

export const hereZone = (): string => Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";

export const lower = (word: string) => word.charAt(0).toLowerCase() + word.slice(1);

const two = (n: number) => String(n).padStart(2, "0");

export const dayValue = (day: Date): string =>
  `${day.getFullYear()}-${two(day.getMonth() + 1)}-${two(day.getDate())}`;

export function dayFrom(value: string | null, now = new Date()): Date | undefined {
  const [year, month, date] = (value ?? "").split("-").map(Number);
  if (!year || !month || !date) return undefined;
  const day = new Date(year, month - 1, date);
  return dayValue(day) === value && day <= now ? day : undefined;
}

const compact = new Intl.NumberFormat("en", { notation: "compact", maximumFractionDigits: 1 });
export const shortCount = (n: number) => compact.format(n);

export function succeededPercent(success: number, total: number): string {
  return `${Math.floor((success * 1000) / total) / 10}%`;
}

const t = strings("activity.detour", {
  detourLater: "5th try or later",
  detourFallback: "fallback {step}",
  detourBackup: "via backup",
});

const ORDINALS = ["2nd try", "3rd try", "4th try"];

export function detourOf(e: UsageEvent): string | undefined {
  if (e.failed) return undefined;
  const others = (e.tried ?? []).slice(0, -1).filter((x) => x.result !== "ok").length;
  if (others > 0) return ORDINALS[others - 1] ?? t("detourLater");
  if ((e.chain_step ?? 0) > 1) return t("detourFallback", { step: e.chain_step ?? 0 });
  if (e.why === "backup") return t("detourBackup");
  return undefined;
}
