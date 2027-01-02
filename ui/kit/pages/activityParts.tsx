import { DEVICES_ADDRESS, homePanel } from "../homeLink";
import { Icon } from "../icons";
import { isEveryHost, isLoopbackHost } from "../loopback";
import { StatePane } from "../parts";
import { strings } from "../strings";
import { useComputer, useKit } from "../ui";
import { requestsHref } from "./activityLinks";
import { onThisComputer } from "./devices.helpers";
import { addressOf, type UsageView, usualBy } from "./usageView";

const t = strings("activity.record", {
  local: "History saved here.",
  check: "See what home received",
  usageFilters: "Same period and measure. Other filters stay here.",
  requestFilters: "Search and filters stay here.",
  delayed: "Reports can arrive later.",
  unavailable: "Home history can’t be opened from here.",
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

function reportPanel(panel: string, reachedAt: string | undefined) {
  if (!URL.canParse(panel)) return;
  const url = new URL(panel);
  if (isEveryHost(url.hostname) || (isLoopbackHost(url.hostname) && !onThisComputer(reachedAt))) return;
  return url.href === homePanel(url.origin) ? url.href : undefined;
}

export function ActivityScope({ usage, filtered }: { usage?: UsageView; filtered?: boolean }) {
  const computer = useComputer();
  const { host } = useKit();
  if (!computer?.linked) return null;
  const { reports } = computer;
  const panel = reports && reportPanel(reports.panel, host.address);
  if (!reports || !panel)
    return (
      <p class="activity-scope">
        <span>
          {t("local")} {t(computer.homeAway ? "delayed" : "unavailable")}
        </span>{" "}
        <a href={DEVICES_ADDRESS}>{t("devices")}</a>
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
          {t("check")} <Icon name="arrowUpRight" size={13} />
        </a>
      )}{" "}
      {(filtered || (usage && Object.values(usage.picks).some(Boolean))) && (
        <span>{t(usage ? "usageFilters" : "requestFilters")}</span>
      )}
    </p>
  );
}
