import { StatePane } from "../parts";
import { strings } from "../strings";

const t = strings("activity.record", {
  title: "pluxy is not keeping a record of requests.",
  text: "Turn it on, and requests show here from then on.",
  turnOn: "Turn it on in Config",
});

export const recordOffReason = () => t("title");

export function RecordOff() {
  return (
    <StatePane kind="empty" title={t("title")} primary={{ label: t("turnOn"), href: "#/settings/logging" }}>
      {t("text")}
    </StatePane>
  );
}
