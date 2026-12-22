import { meterTone, useThresholds } from "../meter";
import { strings } from "../strings";
import { clockText, shortDuration } from "../time";

const t = strings("base.meter", {
  percent: "{n}%",
  notRead: "Not read",
  value: "{n}% left",
  resets: "Resets in {duration}, {clock}",
  resetNow: "Resets now",
  outIn: "Out in {duration}",
  runsOut: "Runs out at this pace in {duration}, {clock}",
  both: "{out}. {resets}",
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

export function outShort(at: number, now: number): string {
  const ms = Math.max(60_000, at - now);
  const unit = ms < HOUR_MS ? 60_000 : ms < 24 * HOUR_MS ? HOUR_MS : 24 * HOUR_MS;
  return t("outIn", { duration: shortDuration((Math.floor(ms / unit) * unit) / 1000) });
}

export function Meter(props: {
  label?: string;
  left?: number;
  resetsAt?: number;
  runsOutAt?: number;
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
  const ahead = (at: number) => ({
    duration: shortDuration((at - props.now) / 1000),
    clock: clockText(at, props.now),
  });
  const out = props.runsOutAt !== undefined && props.runsOutAt > props.now ? props.runsOutAt : undefined;
  const reset =
    props.resetsAt === undefined
      ? undefined
      : props.resetsAt <= props.now
        ? t("resetNow")
        : t("resets", ahead(props.resetsAt));
  const runsOut = out === undefined ? undefined : t("runsOut", ahead(out));
  const resets = runsOut && reset ? t("both", { out: runsOut, resets: reset }) : (runsOut ?? reset);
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
        <span
          class="b-meter-reset"
          data-out={out === undefined ? undefined : ""}
          title={resets}
          aria-hidden="true"
        >
          {out === undefined ? resetShort(props.resetsAt, props.now) : outShort(out, props.now)}
        </span>
      )}
    </div>
  );
}
