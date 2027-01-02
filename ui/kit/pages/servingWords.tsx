import { clockText } from "../base";
import { showsModelGroups } from "../parts/account";
import { strings } from "../strings";
import type { ProviderGlance } from "./home.helpers";

const t = strings("servingWords", {
  serving: "Ready",
  grouped: "Model group with least left",
  servingAll: "{n} ready",
  servingOf: "{serving} of {total} ready",
  outUntil: "Out until {when}",
  out: "None ready",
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
  const grouped = props.glance.members.some(
    ({ windows }) => windows?.state === "read" && showsModelGroups(windows.limits),
  );
  return (
    <span class="serving-words" data-tone={props.glance.state === "out" ? "bad" : undefined}>
      {words(props.glance, props.now)}
      {grouped && (
        <>
          <br />
          {t("grouped")}
        </>
      )}
    </span>
  );
}
