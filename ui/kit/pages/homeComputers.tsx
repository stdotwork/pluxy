import type { ComputersTraffic, Device, LinkStatus } from "../api/devices";
import { StateChip } from "../base";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { clockText } from "../time";
import { requestsHref } from "./activity";
import { devicesHash, HERE, HOME, shownNames } from "./computers";
import { deviceState } from "./devices.helpers";

const t = strings("home.computers", {
  title: "Computers",
  since: "Reported since {time}",
  manage: "Manage devices",
  delay: "Usage may be incomplete. Check the offline computers.",
  missing: "No report",
  on: "Requests on {computer} since {time}",
  all: "All {count} computers",
  onlineOf: "{online} of {count} online",
  here: "Viewing your home",
  viewing: "Viewing {name}",
  home: "Your home",
  named: "Your home · {name}",
  last: "Last read {time}",
  localCount: { one: "1 request since {time}", other: "{count} requests since {time}" },
  share: "Manage shared accounts",
  offline: "Offline",
  away: "Unreachable · Retrying",
  direct: "Requests go straight to providers.",
  existing: "Existing sign-ins may work until they expire.",
  check: "Check connection",
  connecting: "Connecting…",
  online: "Online",
  never: "Not connected yet",
  unknown: "Unknown",
  requests: { one: "1 request", other: "{count} requests" },
  running: "{count} running",
  local: "Local activity only",
});

const SHOWN = 3;

export function HomeComputers(props: {
  link: LinkStatus;
  devices: Device[];
  staleLink: boolean;
  staleDevices: boolean;
  traffic?: ComputersTraffic;
  counted: boolean;
  staleAt?: number;
  localRunning: number;
  now: number;
}) {
  const { link, devices, traffic, now } = props;
  const privacy = usePrivacy();
  const byId = new Map(traffic?.computers.map((c) => [c.computer, c]));
  const here = byId.get("");
  const time = props.counted && traffic && clockText(Date.parse(traffic.since), now);
  const last = props.staleAt !== undefined && t("last", { time: clockText(props.staleAt, now) });
  if (link.state === "linked") {
    const state = props.staleLink ? "unknown" : (link.connection ?? "unknown");
    const home = link.home?.name ? t("named", { name: privacy.id(link.home.name) }) : t("home");
    const viewing = t("viewing", { name: privacy.id(link.name) });
    return (
      <div class="hc-strip home-card">
        <a href={devicesHash({ pick: HERE })}>
          <Icon name="computer" size={20} />
          <span class="hc-copy">
            <strong title={viewing}>{viewing}</strong>
            <span>
              {time && here ? t("localCount", { count: here.requests, time }) : t("local")}
              {time && last && <> · {last}</>}
            </span>
            {state === "offline" && <span>{t("direct")}</span>}
          </span>
          <Icon name="chevron" size={12} />
        </a>
        <a href={devicesHash({ pick: HOME })}>
          <Icon name="home" size={20} />
          <span class="hc-copy">
            <strong title={home}>{home}</strong>
            <span>
              <StateChip tone={state === "online" ? "good" : "warn"}>
                {t(state === "offline" ? "away" : state)}
              </StateChip>
              {state !== "offline" && <> · {state === "online" ? t("share") : t("check")}</>}
            </span>
            {state === "offline" && (
              <>
                <span>{t("existing")}</span>
                <span class="hc-check">{t("check")}</span>
              </>
            )}
          </span>
          <Icon name="chevron" size={12} />
        </a>
      </div>
    );
  }

  const others = devices.map((d) => {
    const state = props.staleDevices ? "unknown" : deviceState(d);
    const report = byId.get(d.id);
    return {
      id: d.id,
      name: d.name,
      state: t(state),
      online: state === "online",
      count: time && (state === "online" || report?.requests) ? report?.requests : undefined,
      running: state === "online" && !last ? (report?.running.length ?? 0) : 0,
    };
  });
  const more = others.length >= SHOWN;
  if (more) others.sort((a, b) => b.running - a.running || (b.count ?? 0) - (a.count ?? 0));
  const rows = [
    {
      id: HERE,
      name: link.name,
      state: undefined,
      online: true,
      count: time ? here?.requests : undefined,
      running: props.localRunning,
    },
    ...others,
  ];
  const shown = rows.slice(0, SHOWN);
  const names = shownNames(shown, privacy);
  const onlineCount = rows.filter((row) => row.online).length;
  const most = Math.max(1, ...shown.map((r) => r.count ?? 0));
  return (
    <div class="hc-computers">
      <header class="home-section-head">
        <h2 class="home-section-title">
          {t("title")}
          {time && (
            <span class="home-section-note">
              {t("since", { time })}
              {last && <> · {last}</>}
              {devices.some((d) => d.online === false) && ` · ${t("delay")}`}
            </span>
          )}
        </h2>
        <a class="home-section-link" href={devicesHash({ view: more ? "list" : "map" })}>
          {more && !props.staleDevices
            ? t("onlineOf", { online: onlineCount, count: rows.length })
            : more
              ? t("all", { count: rows.length })
              : t("manage")}
          <Icon name="chevron" size={12} />
        </a>
      </header>
      <div class="hc-strip home-card">
        {shown.map(({ id, state, online, running, count }) => (
          <div class="hc-machine" key={id}>
            <a href={devicesHash({ pick: id })}>
              <Icon name={id === HERE ? "home" : "computer"} size={20} />
              <span class="hc-copy">
                <strong title={names.get(id)}>{names.get(id)}</strong>
                <span>
                  {state ? <StateChip tone={online ? "good" : "muted"}>{state}</StateChip> : t("here")}
                  {running > 0 && <> · {t("running", { count: running })}</>}
                </span>
              </span>
              {time && count === undefined && t("missing")}
              <Icon name="chevron" size={12} />
            </a>
            {count !== undefined && time && traffic && (
              <a
                class="hc-count"
                aria-label={`${t("on", { computer: names.get(id) ?? "", time })} · ${t("requests", { count })}`}
                href={requestsHref({ device: id === HERE ? link.core_id : id, since: traffic.since })}
              >
                {t("requests", { count })}
                <span aria-hidden="true">
                  <i style={{ width: `${(count / most) * 100}%` }} />
                </span>
              </a>
            )}
          </div>
        ))}
      </div>
    </div>
  );
}
