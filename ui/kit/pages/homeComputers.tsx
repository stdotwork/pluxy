import type { ComputersTraffic, Device, LinkStatus, MissingProvider } from "../api/devices";
import { StateChip } from "../base";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { clockText } from "../time";
import { useKit } from "../ui";
import { requestsHref } from "./activity";
import {
  type ComputerProblem,
  devicesHash,
  HERE,
  HOME,
  olderThan,
  problemOf,
  routingReport,
  shownNames,
} from "./computers";
import { deviceState, onThisComputer } from "./devices.helpers";

const t = strings("home.computers", {
  title: "Computers",
  since: "Reported since {time}",
  manage: "Manage devices",
  delay: "Offline usage may arrive later.",
  missing: "No usage report",
  on: "Requests on {computer} since {time}",
  all: "All {count} computers",
  offlineCount: "{count} offline",
  neverCount: "{count} not connected yet",
  onlineOf: "{online} of {count} online",
  here: "This computer is your home",
  linked: "This computer is linked",
  remote: "Viewing your home",
  device: "Linked device",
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
  attention: { one: "1 needs attention", other: "{count} need attention" },
  approval: "Provider needs approval",
  provider: "Check provider",
  adding: "Adding provider",
  noAccounts: "No shared accounts",
  tool: "Reconnect a tool",
  extension: "Check extension",
  account: "Check account",
  signIn: "Account needs sign-in",
  health: "{count} issues",
  update: "Older pluxy",
});

const SHOWN = 6;

function providerNote(details?: MissingProvider[]) {
  if (details?.some((p) => p.state === "needs_ok")) return t("approval");
  return t("provider");
}

function issue(d: Device, problem: ComputerProblem | undefined, version?: string) {
  switch (problem?.kind) {
    case "missing":
      return providerNote(problem.details);
    case "health":
      if (problem.count > 1) return t("health", { count: problem.count });
      if (
        problem.area === "account" &&
        d.status?.accounts.some(
          (a) => !a.disabled && (a.state === "needs_login" || a.state === "reauth_required"),
        )
      )
        return t("signIn");
      return t(problem.area);
    case "noAccounts":
      return t("noAccounts");
    case "adding":
    case undefined:
      return olderThan(d.version, d.update?.latest || version) ? t("update") : undefined;
  }
}

export function HomeComputers(props: {
  link: LinkStatus;
  version?: string;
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
  const local = onThisComputer(useKit().host.address);
  const byId = new Map(traffic?.computers.map((c) => [c.computer, c]));
  const here = byId.get("");
  const time = props.counted && traffic && clockText(Date.parse(traffic.since), now);
  const last = props.staleAt !== undefined && t("last", { time: clockText(props.staleAt, now) });
  if (link.state === "linked") {
    const state = props.staleLink ? "unknown" : (link.connection ?? "unknown");
    const home = link.home?.name ? t("named", { name: privacy.id(link.home.name) }) : t("home");
    const viewing = privacy.id(link.name);
    const providers = !props.staleLink && link.providers;
    return (
      <div class="hc-strip home-card">
        <a href={devicesHash({ pick: HERE })}>
          <Icon name="computer" size={20} />
          <span class="hc-copy">
            <strong title={viewing}>{viewing}</strong>
            <span>{t(local ? "linked" : "device")}</span>
            {providers &&
              providers.length > 0 &&
              (providers.every((p) => p.state === "installing" || p.state === "queued") ? (
                <span>{t("adding")}</span>
              ) : (
                <span class="hc-issue">{providerNote(providers)}</span>
              ))}
            <span>
              {time && here ? t("localCount", { count: here.requests, time }) : t("local")}
              {time && last && <> · {last}</>}
            </span>
            {state === "offline" && <span>{t("direct")}</span>}
          </span>
          <Icon name="chevron" size={12} />
        </a>
        <a href={devicesHash({ pick: state === "offline" ? undefined : HOME })}>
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
    const problem = props.staleDevices ? undefined : problemOf(d);
    return {
      id: d.id,
      name: d.name,
      state,
      online: state === "online",
      issue: props.staleDevices ? undefined : (routingReport(d)?.issue ?? issue(d, problem, props.version)),
      adding: problem?.kind === "adding",
      count: time && (state === "online" || report?.requests) ? report?.requests : undefined,
      running: state === "online" && !last ? (report?.running.length ?? 0) : 0,
    } as const;
  });
  const more = others.length >= SHOWN;
  const attention = others.filter((row) => row.issue).length;
  if (more || attention) {
    others.sort((a, b) => {
      if (!!a.issue !== !!b.issue) return a.issue ? -1 : 1;
      if (more && a.running !== b.running) return b.running - a.running;
      if (a.online !== b.online) return a.online ? 1 : -1;
      return more ? (b.count ?? 0) - (a.count ?? 0) : 0;
    });
  }
  const rows = [
    {
      id: HERE,
      name: link.name,
      state: undefined,
      online: true,
      count: time ? here?.requests : undefined,
      running: props.localRunning,
      adding: false,
      issue: undefined,
    },
    ...others,
  ];
  const shown = rows.slice(0, SHOWN);
  const names = shownNames(rows, privacy);
  const online = rows.filter((row) => row.online).length;

  const statusLink = (filter: "offline" | "never" | "attention") => {
    const help = filter === "attention";
    const count = help ? attention : others.filter((row) => row.state === filter).length;
    if (!count) return null;
    return (
      <a class={help ? "home-section-link hc-issue" : "home-section-link"} href={devicesHash({ filter })}>
        <span class="sr-only">{t("title")} · </span>
        {t(help ? "attention" : `${filter}Count`, { count })}
        <Icon name="chevron" size={12} />
      </a>
    );
  };
  return (
    <div class="hc-computers">
      <header class="home-section-head">
        <h2 class="home-section-title">
          {t("title")}{" "}
          {!props.staleDevices && (
            <span class="home-section-note">{t("onlineOf", { online, count: rows.length })}</span>
          )}
        </h2>
        <div class="home-section-links">
          {more && statusLink("offline")}
          {more && statusLink("never")}
          {statusLink("attention")}
          <a class="home-section-link" href={devicesHash({ view: rows.length > 3 ? "list" : "map" })}>
            {more ? t("all", { count: rows.length }) : t("manage")}
            <Icon name="chevron" size={12} />
          </a>
        </div>
      </header>
      <div class="hc-strip home-card">
        {shown.map(({ id, state, online, running, count, issue, adding }) => (
          <div class="hc-machine" key={id}>
            <a href={devicesHash({ pick: id })}>
              <Icon name={id === HERE ? "home" : "computer"} size={20} />
              <span class="hc-copy">
                <strong title={names.get(id)}>{names.get(id)}</strong>
                <span>
                  {state ? (
                    <StateChip tone={online ? "good" : "muted"}>{t(state)}</StateChip>
                  ) : (
                    t(local ? "here" : "remote")
                  )}
                  {issue ? <span class="hc-issue"> · {issue}</span> : adding && <> · {t("adding")}</>}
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
              </a>
            )}
          </div>
        ))}
      </div>
      {time && (
        <p class="hc-since">
          {t("since", { time })}
          {last && <> · {last}</>}
          {!props.staleDevices && online < rows.length && ` · ${t("delay")}`}
        </p>
      )}
    </div>
  );
}
