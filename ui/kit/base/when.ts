import { strings } from "../strings";
import { clockText, shortDuration } from "../time";

const t = strings("base.when", {
  resetsIn: "resets in {duration} · {clock}",
  resetAvailable: "Reset available",
  backIn: "{gain}% more comes back in {duration} · {clock}",
});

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
