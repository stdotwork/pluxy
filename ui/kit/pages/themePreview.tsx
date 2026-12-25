import { useMemo } from "preact/hooks";
import { PlanPill } from "../base";
import { ProviderMark } from "../parts";
import { strings } from "../strings";
import { type Layout, type Theme, type TierLook, tokenProperty } from "../theme/contract";
import { type Appearance, resolve } from "../theme/engine";

const t = strings("themes.sample", {
  account: "Work",
  plan: "Ultra",
  left: "62%",
  resets: "resets in 2h",
  use: "Use",
  edit: "Edit",
});

export const SAMPLE_LEFT = 62;

export interface Sample {
  appearance: Appearance;
  layout: Layout;
  style: string;
}

export function sampleOf(theme: Theme, shown: Appearance, plans?: TierLook): Sample {
  const appearance = theme.appearance === "both" ? shown : theme.appearance;
  const r = resolve(
    theme,
    { appearance, layout: {}, css: "", safe: true, plans },
    { systemDark: appearance === "dark", reducedMotion: false },
  );
  const style = Object.entries(r.tokens)
    .map(([name, value]) => `${tokenProperty(name)}:${value};`)
    .join("");
  return { appearance: r.appearance, layout: r.layout, style };
}

export function ThemeSample(props: { theme: Theme; shown: Appearance; plans?: TierLook }) {
  const sample = useMemo(
    () => sampleOf(props.theme, props.shown, props.plans),
    [props.theme, props.shown, props.plans],
  );
  return (
    <span
      class="theme-sample"
      aria-hidden="true"
      style={sample.style}
      data-appearance={sample.appearance}
      data-nav={sample.layout.nav}
      data-frame={sample.layout.frame}
    >
      <span class="ts-nav">
        <i data-current="" />
        <i />
        <i />
      </span>
      <span class="ts-page">
        <span class="ts-card">
          <span class="ts-row">
            <ProviderMark extension="claude" size="small" />
            <span class="ts-name">{t("account")}</span>
            <PlanPill name={t("plan")} step="200" />
            <span class="ts-left">{t("left")}</span>
          </span>
          <span class="ts-meter">
            <span class="ts-fill" style={{ width: `${SAMPLE_LEFT}%` }} />
          </span>
          <span class="ts-foot">
            <span class="ts-reset">{t("resets")}</span>
            <span class="b-button" data-variant="secondary" data-size="small" data-focus="">
              {t("edit")}
            </span>
            <span class="b-button" data-variant="primary" data-size="small">
              {t("use")}
            </span>
          </span>
        </span>
      </span>
    </span>
  );
}
