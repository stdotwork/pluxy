import { useContext, useEffect, useState } from "preact/hooks";
import { TOKENS } from "./theme/contract";
import { KitContext, type Tone } from "./ui";

export interface MeterThresholds {
  mid: number;
  low: number;
}

export const DEFAULT_THRESHOLDS: MeterThresholds = {
  mid: Number(TOKENS["meter.mid-below"].light),
  low: Number(TOKENS["meter.low-below"].light),
};

export function meterTone(percent: number, thresholds: MeterThresholds = DEFAULT_THRESHOLDS): Tone {
  if (percent <= 0 || percent < thresholds.low) return "danger";
  return percent < thresholds.mid ? "warn" : "ok";
}

export function useThresholds(): MeterThresholds {
  const kit = useContext(KitContext);
  const themes = kit?.themes;
  const [, bump] = useState(0);
  useEffect(() => themes?.subscribe(() => bump((n) => n + 1)), [themes]);
  const tokens = themes?.resolved.tokens;
  if (!tokens) return DEFAULT_THRESHOLDS;
  return { mid: Number(tokens["meter.mid-below"]), low: Number(tokens["meter.low-below"]) };
}

export function Meter(props: { label: string; percent: number; mode?: "left"; valueText?: string }) {
  const percent = Math.max(0, Math.min(100, props.percent));
  const thresholds = useThresholds();
  return (
    // biome-ignore lint/a11y/useSemanticElements: custom fill keeps theme styling consistent in browser and native webviews
    <div
      class="meter"
      data-part="meter"
      data-tone={meterTone(percent, thresholds)}
      data-mode="left"
      role="meter"
      aria-label={props.label}
      aria-valuemin={0}
      aria-valuemax={100}
      aria-valuenow={percent}
      aria-valuetext={props.valueText}
    >
      <span aria-hidden="true" style={{ width: `${percent}%` }} />
    </div>
  );
}
