import type { ComputersTraffic, Device, LinkStatus } from "../api/devices";
import { StateChip } from "../base";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { clockText } from "../time";
import { devicesHash, HERE, HOME, shownNames } from "./computers";
import { deviceState } from "./devices.helpers";

const t = strings("home.computers", {
  title: "Computers",
  since: "Reported since {time}",
  manage: "Manage devices",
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
  away: "Unreachable",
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
              {" · "}
              {state === "online" ? t("share") : t("check")}
            </span>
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
      count: time ? report?.requests : undefined,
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
          <a key={id} href={devicesHash({ pick: id })}>
            <Icon name={id === HERE ? "home" : "computer"} size={20} />
            <span class="hc-copy">
              <strong title={names.get(id)}>{names.get(id)}</strong>
              <span>
                {state ? <StateChip tone={online ? "good" : "muted"}>{state}</StateChip> : t("here")}
                {running > 0 && <> · {t("running", { count: running })}</>}
              </span>
            </span>
            {count !== undefined && (
              <span class="hc-count">
                {t("requests", { count })}
                <span aria-hidden="true">
                  <i style={{ width: `${(count / most) * 100}%` }} />
                </span>
              </span>
            )}
            <Icon name="chevron" size={12} />
          </a>
        ))}
      </div>
    </div>
  );
}
