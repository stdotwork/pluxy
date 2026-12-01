import { strings } from "../strings";
import { shortDuration } from "../time";

const t = strings("base.when", {
  resetsIn: "resets in {duration} · {clock}",
  resetAvailable: "Reset available",
  backIn: "{gain}% more comes back in {duration} · {clock}",
  weekdayClock: "{day} {time}",
});

const DAY_MS = 86_400_000;

function startOfDay(ms: number): number {
  const d = new Date(ms);
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

export function clockText(at: number, now: number, locale?: string): string {
  const d = new Date(at);
  const time = d.toLocaleTimeString(locale, { timeStyle: "short" });
  const days = Math.round((startOfDay(at) - startOfDay(now)) / DAY_MS);
  if (days === 0) return time;
  if (days > 0 && days < 7)
    return t("weekdayClock", { day: d.toLocaleDateString(locale, { weekday: "short" }), time });
  return d.toLocaleDateString(locale, { day: "numeric", month: "short" });
}

export function resetText(at: number, now: number, locale?: string): string {
  if (at <= now) return t("resetAvailable");
  return t("resetsIn", { duration: shortDuration((at - now) / 1000), clock: clockText(at, now, locale) });
}

export function backText(gain: number, at: number, now: number, locale?: string): string {
  return t("backIn", {
    gain,
    duration: shortDuration(Math.max(0, at - now) / 1000),
    clock: clockText(at, now, locale),
  });
}
