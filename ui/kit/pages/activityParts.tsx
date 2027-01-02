import { DEVICES_ADDRESS, homePanel } from "../homeLink";
import { StatePane } from "../parts";
import { strings } from "../strings";
import { useComputer } from "../ui";
import { requestsHref } from "./activityLinks";
import { addressOf, type UsageView, usualBy } from "./usageView";

const t = strings("activity.record", {
  local: "This computer only.",
  check: "Check this computer at home",
  filters: "Other filters stay here.",
  delayed: "Reports can arrive later.",
  devices: "Check link in Devices",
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

function reportRoute(device: string, view?: UsageView) {
  if (!view) return requestsHref({ device });
  const { range, day, measure } = view;
  const picks = { device };
  return `#/usage?${addressOf({ range, day, measure, picks, by: usualBy(picks) })}`;
}

function reportPanel(panel: string) {
  if (!URL.canParse(panel)) return;
  const url = new URL(panel);
  return url.href === homePanel(url.origin) ? url.href : undefined;
}

export function ActivityScope({ usage }: { usage?: UsageView }) {
  const computer = useComputer();
  if (!computer?.linked) return null;
  const { reports } = computer;
  const panel = reports && reportPanel(reports.panel);
  if (!reports || !panel)
    return (
      <p class="activity-scope">
        {t("local")} {t("delayed")} <a href={DEVICES_ADDRESS}>{t("devices")}</a>
      </p>
    );
  const route = reportRoute(reports.device, usage);
  return (
    <p class="activity-scope">
      {t("local")}{" "}
      {reports.action ? (
        reports.action(route, t("check"))
      ) : (
        <a href={panel + route} target="_blank" rel="noopener noreferrer">
          {t("check")}
        </a>
      )}{" "}
      · {t("filters")}
    </p>
  );
}
