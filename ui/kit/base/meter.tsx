import { meterTone, useThresholds } from "../meter";
import { strings } from "../strings";
import { clockText, shortDuration } from "../time";

const t = strings("base.meter", {
  percent: "{n}%",
  notRead: "Not read",
  value: "{n}% left",
  resets: "Resets in {duration}, {clock}",
  resetNow: "Resets now",
  named: "{label}: {value}",
});

export type MeterTone = "ok" | "warn" | "danger" | "unread" | "off";

const HOUR_MS = 3_600_000;

export function resetShort(at: number, now: number): string {
  const ms = Math.max(0, at - now);
  return ms < 24 * HOUR_MS
    ? shortDuration(ms / 1000)
    : shortDuration(Math.round(ms / (24 * HOUR_MS)) * 86_400);
}

export function Meter(props: {
  label?: string;
  left?: number;
  resetsAt?: number;
  now: number;
  note?: string;
  tone?: MeterTone;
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
  const label = props.label ? t("named", { label: props.label, value: props.note ?? value }) : value;
  return (
    <div class="b-meter" data-part="meter" data-tone={tone}>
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
            {left === undefined ? "—" : t("percent", { n: left })}
          </span>
        </>
      )}
      {props.resetsAt !== undefined && props.resetsAt > props.now && (
        <span class="b-meter-reset" title={resets} aria-hidden="true">
          {resetShort(props.resetsAt, props.now)}
        </span>
      )}
    </div>
  );
}
