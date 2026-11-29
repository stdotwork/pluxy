import type { VNode } from "preact";
import { useEffect, useState } from "preact/hooks";
import { strings } from "./strings";

const t = strings("time", {
  justNow: "just now",
  minutesAgo: "{count}m ago",
  hoursAgo: "{count}h ago",
  yesterday: "yesterday {time}",
  in: "in {duration}",
  seconds: "{count}s",
  minutes: "{count}m",
  hours: "{count}h",
  hoursMinutes: "{hours}h {minutes}m",
  days: "{count}d",
  daysHours: "{days}d {hours}h",
});

const MINUTE = 60;
const HOUR = 3600;
const DAY = 86400;

export function parseTime(value?: string | number): Date | undefined {
  if (value === undefined || value === 0 || value === "") return undefined;
  const d = typeof value === "number" ? new Date(value * 1000) : new Date(value);
  return Number.isNaN(d.getTime()) ? undefined : d;
}

export function fullTime(d: Date, locale?: string): string {
  return d.toLocaleString(locale);
}

export function shortDuration(seconds: number): string {
  const s = Math.max(0, Math.ceil(seconds));
  if (s < MINUTE) return t("seconds", { count: s });
  const m = Math.ceil(s / MINUTE);
  if (m < 60) return t("minutes", { count: m });
  if (m < 24 * 60) {
    const [hours, minutes] = [Math.floor(m / 60), m % 60];
    return minutes ? t("hoursMinutes", { hours, minutes }) : t("hours", { count: hours });
  }
  const h = Math.ceil(s / HOUR);
  const [days, hours] = [Math.floor(h / 24), h % 24];
  return hours ? t("daysHours", { days, hours }) : t("days", { count: days });
}

export const LONGEST_COUNTDOWN_DAYS = 99;

const HOURS_AGO_INTO_YESTERDAY = 6;

const startOfDay = (ms: number, daysBack = 0) => {
  const d = new Date(ms);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate() - daysBack).getTime();
};

const clock = (d: Date, locale?: string) =>
  d.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit" });

function shortDate(d: Date, now: number, locale?: string): string {
  const year = d.getFullYear() === new Date(now).getFullYear() ? undefined : "numeric";
  return d.toLocaleDateString(locale, { month: "short", day: "numeric", year });
}

export function relativeTime(d: Date, now: number, locale?: string): string {
  const ago = (now - d.getTime()) / 1000;
  if (ago <= -1) {
    return -ago > LONGEST_COUNTDOWN_DAYS * DAY
      ? shortDate(d, now, locale)
      : t("in", { duration: shortDuration(-ago) });
  }
  if (ago < MINUTE) return t("justNow");
  if (ago < HOUR) return t("minutesAgo", { count: Math.floor(ago / MINUTE) });
  if (d.getTime() >= startOfDay(now) || ago < HOURS_AGO_INTO_YESTERDAY * HOUR) {
    return t("hoursAgo", { count: Math.floor(ago / HOUR) });
  }
  if (d.getTime() >= startOfDay(now, 1)) return t("yesterday", { time: clock(d, locale) });
  return shortDate(d, now, locale);
}

export function compactTime(d: Date, now: number, locale?: string): string {
  if (d.getTime() >= startOfDay(now) && d.getTime() < startOfDay(now, -1))
    return d.toLocaleTimeString(locale);
  const year = d.getFullYear() === new Date(now).getFullYear() ? undefined : "numeric";
  return d.toLocaleString(locale, {
    month: "short",
    day: "numeric",
    year,
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
  });
}

const machineTime = (value: string | number, d: Date) =>
  typeof value === "string" ? value : d.toISOString();

export type TimeMode = "relative" | "exact";

const text = (d: Date, mode: TimeMode, now: number) =>
  mode === "exact" ? compactTime(d, now) : relativeTime(d, now);

export function whenText(value?: string | number, mode: TimeMode = "relative"): string | undefined {
  const d = parseTime(value);
  return d && text(d, mode, Date.now());
}

const shown = new Set<() => void>();
let timer: ReturnType<typeof setInterval> | undefined;
const tick = () => {
  if (typeof document !== "undefined" && document.hidden) return;
  for (const update of shown) update();
};

function eachSecond(update: () => void): () => void {
  shown.add(update);
  if (shown.size === 1) {
    timer = setInterval(tick, 1000);
    document.addEventListener("visibilitychange", tick);
  }
  return () => {
    shown.delete(update);
    if (shown.size > 0) return;
    clearInterval(timer);
    document.removeEventListener("visibilitychange", tick);
  };
}

export function Time(props: { value: string | number; mode?: TimeMode }) {
  const d = parseTime(props.value);
  const at = d?.getTime();
  const mode = props.mode ?? "relative";
  const read = () => (at === undefined ? "" : text(new Date(at), mode, Date.now()));
  const [, setShown] = useState(read);
  useEffect(() => {
    if (at === undefined) return;
    return eachSecond(() => setShown(read()));
  }, [at, mode]);
  if (!d) return null;
  return (
    <time dateTime={machineTime(props.value, d)} title={fullTime(d)} data-part="time">
      {read()}
    </time>
  );
}

export function when(value?: string | number, mode?: TimeMode): VNode | undefined {
  return parseTime(value) ? <Time value={value as string | number} mode={mode} /> : undefined;
}
