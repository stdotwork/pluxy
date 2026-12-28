import type { VNode } from "preact";
import { useEffect, useState } from "preact/hooks";
import { strings } from "./strings";

const t = strings("time", {
  justNow: "just now",
  minutesAgo: "{count}m ago",
  hoursAgo: "{count}h ago",
  yesterday: "yesterday {time}",
  tomorrow: "tomorrow {time}",
  weekdayClock: "{day} {time}",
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

const CLOCK = { hour: "numeric", minute: "numeric" } as const;
const SECONDS = { ...CLOCK, second: "numeric" } as const;

const STYLES = {
  clock: CLOCK,
  clockSeconds: SECONDS,
  hour: { hour: "numeric" },
  weekday: { weekday: "short" },
  dayOfMonth: { day: "numeric" },
  date: { day: "numeric", month: "short" },
  dateYear: { day: "numeric", month: "short", year: "numeric" },
  day: { weekday: "short", day: "numeric", month: "short" },
  longDay: { weekday: "long", day: "numeric", month: "long" },
  moment: { day: "numeric", month: "short", ...SECONDS },
  momentYear: { day: "numeric", month: "short", year: "numeric", ...SECONDS },
  full: { year: "numeric", month: "numeric", day: "numeric", ...SECONDS },
} as const satisfies Record<string, Intl.DateTimeFormatOptions>;

export type TimeStyle = keyof typeof STYLES;

const formatters = new Map<string, Intl.DateTimeFormat>();
let madeFor = "";

function formatter(style: TimeStyle, locale = ""): Intl.DateTimeFormat {
  const year = new Date().getFullYear();
  const zone = `${new Date(year, 0, 1).getTimezoneOffset()} ${new Date(year, 6, 1).getTimezoneOffset()}`;
  if (zone !== madeFor) formatters.clear();
  madeFor = zone;
  const id = `${style} ${locale}`;
  const made = formatters.get(id) ?? new Intl.DateTimeFormat(locale || undefined, STYLES[style]);
  formatters.set(id, made);
  return made;
}

export function formatTime(at: Date | number, style: TimeStyle, locale?: string): string {
  const d = new Date(at);
  return Number.isNaN(d.getTime()) ? "" : formatter(style, locale).format(d);
}

export const formatRange = (from: Date | number, to: Date | number, locale?: string): string =>
  formatter("clock", locale).formatRange(new Date(from), new Date(to));

export const clockRange = (start: Date, end: Date, locale?: string): string =>
  start.getDate() === end.getDate()
    ? formatRange(start, end, locale)
    : `${formatTime(start, "clock", locale)} – ${formatTime(end, "clock", locale)}`;

export const hourRange = (from: Date | number, locale?: string): string => {
  const start = new Date(from);
  return clockRange(start, new Date(start.getTime() + HOUR * 1000), locale);
};

export function fullTime(d: Date, locale?: string): string {
  return formatTime(d, "full", locale);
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

const startOfDay = (ms: number) => {
  const d = new Date(ms);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
};

export const daysFrom = (at: Date | number, now: number) =>
  Math.round((startOfDay(new Date(at).getTime()) - startOfDay(now)) / (DAY * 1000));

const sameYear = (at: Date | number, now: number) =>
  new Date(at).getFullYear() === new Date(now).getFullYear();

export const dateText = (at: Date | number, now: number, locale?: string) =>
  formatTime(at, sameYear(at, now) ? "date" : "dateYear", locale);

export function clockText(at: Date | number, now: number, locale?: string): string {
  const days = daysFrom(at, now);
  const time = formatTime(at, "clock", locale);
  if (days === 0) return time;
  if (days === -1) return t("yesterday", { time });
  if (days === 1) return t("tomorrow", { time });
  if (Math.abs(days) < 7) return t("weekdayClock", { day: formatTime(at, "weekday", locale), time });
  return dateText(at, now, locale);
}

export function relativeTime(d: Date, now: number, locale?: string): string {
  const ago = (now - d.getTime()) / 1000;
  if (ago <= -1) {
    return -ago > LONGEST_COUNTDOWN_DAYS * DAY
      ? dateText(d, now, locale)
      : t("in", { duration: shortDuration(-ago) });
  }
  if (ago < MINUTE) return t("justNow");
  if (ago < HOUR) return t("minutesAgo", { count: Math.floor(ago / MINUTE) });
  const days = daysFrom(d, now);
  if (days === 0 || ago < HOURS_AGO_INTO_YESTERDAY * HOUR)
    return t("hoursAgo", { count: Math.floor(ago / HOUR) });
  return days === -1 ? clockText(d, now, locale) : dateText(d, now, locale);
}

export function compactTime(d: Date, now: number, locale?: string): string {
  if (daysFrom(d, now) === 0) return formatTime(d, "clockSeconds", locale);
  return formatTime(d, sameYear(d, now) ? "moment" : "momentYear", locale);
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
