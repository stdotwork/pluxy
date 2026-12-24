import { meterTone, useThresholds } from "../meter";
import { strings } from "../strings";
import { clockText, dateText, daysFrom, formatTime, shortDuration } from "../time";

const t = strings("base.meter", {
  percent: "{n}%",
  notRead: "Not read",
  value: "{n}% left",
  resets: "Resets in {duration}, {clock}",
  resetNow: "Resets now",
  resetsAt: "resets {when}",
  named: "{label}: {value}",
});

export type MeterTone = "ok" | "warn" | "danger" | "unread" | "off";

const HOUR_MS = 3_600_000;

export function resetWhen(at: number, now: number, locale?: string): string {
  if (at - now < 24 * HOUR_MS) return formatTime(at, "clock", locale);
  return daysFrom(at, now) < 7 ? formatTime(at, "weekday", locale) : dateText(at, now, locale);
}

export function Meter(props: {
  label?: string;
  left?: number;
  resetsAt?: number;
  now: number;
  note?: string;
  tone?: MeterTone;
  stacked?: boolean;
  name?: string;
}) {
  const thresholds = useThresholds();
  const left = props.left === undefined ? undefined : Math.max(0, Math.min(100, Math.round(props.left)));
  const level = left === undefined ? undefined : meterTone(left, thresholds);
  const tone: MeterTone =
    props.tone ??
    (props.note
      ? "off"
      : level === undefined
        ? "unread"
        : level === "danger" || level === "warn"
          ? level
          : "ok");
  const value = left === undefined ? t("notRead") : t("value", { n: left });
  const resets =
    props.resetsAt === undefined
      ? undefined
      : props.resetsAt <= props.now
        ? t("resetNow")
        : t("resets", {
            duration: shortDuration((props.resetsAt - props.now) / 1000),
            clock: clockText(props.resetsAt, props.now),
          });
  const named = props.label ?? props.name;
  const label = named ? t("named", { label: named, value: props.note ?? value }) : value;
  return (
    <div class="b-meter" data-part="meter" data-tone={tone} data-stacked={props.stacked ? "" : undefined}>
      {props.label && <span class="b-meter-label">{props.label}</span>}
      {props.note ? (
        <span class="b-meter-note" title={resets}>
          {props.note}
        </span>
      ) : (
        <>
          {/* biome-ignore lint/a11y/useSemanticElements: <meter> cannot be styled the same in every webview the app runs in */}
          <span
            class="b-meter-bar"
            role="meter"
            aria-label={label}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={left ?? 0}
            aria-valuetext={resets ? `${value}, ${resets}` : value}
          >
            {left !== undefined && left > 0 && <i style={{ width: `${left}%` }} />}
          </span>
          <span class="b-meter-value" aria-hidden="true">
            {left === undefined ? "—" : t(props.stacked ? "value" : "percent", { n: left })}
          </span>
        </>
      )}
      {props.resetsAt !== undefined && props.resetsAt > props.now && (
        <span class="b-meter-reset" title={resets} aria-hidden="true">
          {props.stacked
            ? t("resetsAt", { when: resetWhen(props.resetsAt, props.now) })
            : resetWhen(props.resetsAt, props.now)}
        </span>
      )}
    </div>
  );
}
