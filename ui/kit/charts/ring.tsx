import type { ComponentChildren } from "preact";
import { meterTone, useThresholds } from "../meter";
import { strings } from "../strings";

const t = strings("charts.ring", {
  left: "{name}: {n}% left",
  unread: "{name}: not read",
});

const R = 15.5;
const ROUND = 2 * Math.PI * R;

export function Ring(props: { name: string; left?: number; size?: number; children?: ComponentChildren }) {
  const thresholds = useThresholds();
  const left = props.left === undefined ? undefined : Math.max(0, Math.min(100, Math.round(props.left)));
  const tone = left === undefined ? "unread" : (meterTone(left, thresholds) ?? "ok");
  const size = props.size ?? 36;
  return (
    <span
      class="ch-ring"
      data-part="chart-ring"
      data-tone={tone}
      style={{ width: `${size}px`, height: `${size}px` }}
    >
      {/* biome-ignore lint/a11y/useSemanticElements: <meter> cannot be drawn as a ring */}
      <svg
        viewBox="0 0 36 36"
        role="meter"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={left ?? 0}
        aria-label={
          left === undefined ? t("unread", { name: props.name }) : t("left", { name: props.name, n: left })
        }
      >
        <circle class="ch-ring-track" cx="18" cy="18" r={R} />
        {left !== undefined && left > 0 && (
          <circle
            class="ch-ring-fill"
            cx="18"
            cy="18"
            r={R}
            transform="rotate(-90 18 18)"
            stroke-dasharray={`${((left / 100) * ROUND).toFixed(2)} ${ROUND.toFixed(2)}`}
          />
        )}
      </svg>
      <span class="ch-ring-value" aria-hidden="true">
        {props.children ?? left ?? "?"}
      </span>
    </span>
  );
}
