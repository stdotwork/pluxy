import { clockText } from "../base";
import { strings } from "../strings";
import type { ProviderGlance } from "./home.helpers";

const t = strings("servingWords", {
  serving: "Serving",
  servingAll: "{n} serving",
  servingOf: "{serving} of {total} serving",
  outUntil: "Out until {when}",
  out: "None serving",
  off: "Turned off",
  quotaOnly: "Quota only",
  notChecked: "Not checked",
});

function words(g: ProviderGlance, now: number): string {
  const { back } = g.provider;
  switch (g.state) {
    case "watch":
      return t("quotaOnly");
    case "off":
      return t("off");
    case "out":
      return back !== undefined && back > now ? t("outUntil", { when: clockText(back, now) }) : t("out");
    case "ok":
      if (g.serving === 0 && g.members.some((m) => m.unchecked)) return t("notChecked");
      if (g.serving < g.counted) return t("servingOf", { serving: g.serving, total: g.counted });
      return g.counted === 1 ? t("serving") : t("servingAll", { n: g.counted });
  }
}

export function ServingWords(props: { glance: ProviderGlance; now: number }) {
  return (
    <span class="serving-words" data-tone={props.glance.state === "out" ? "bad" : undefined}>
      {words(props.glance, props.now)}
    </span>
  );
}
