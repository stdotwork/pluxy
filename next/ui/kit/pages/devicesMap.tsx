import type { ButtonHTMLAttributes, ComponentChildren } from "preact";
import { useEffect, useId, useRef, useState } from "preact/hooks";
import type { LinkRequest } from "../api/devices";
import { Icon } from "../icons";
import { ProviderMark, providerName } from "../parts";
import { accountIdentities, usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { shortDuration, Time } from "../ui";
import {
  askedAt,
  type CoreMap,
  type DevicesLook,
  type Lane,
  type LentRow,
  laneOf,
  type MapDevice,
  type MapPick,
  mapCounts,
  osName,
  pickKey,
  pickStillThere,
  timelineSpan,
} from "./devices.helpers";

const t = strings("devicesMap", {
  map: "Your home and its devices",
  summary: "{home} is the home. {devices}",
  summaryDevices: {
    one: "{count} device: {states}.",
    other: "{count} devices: {states}.",
  },
  summaryNone: "No device is linked yet.",
  onlineCount: "{count} online",
  offlineCount: "{count} offline",
  neverCount: "{count} not connected yet",
  askingCount: { one: "{count} asks to link", other: "{count} ask to link" },
  lackingCount: { one: "{count} lacks a provider", other: "{count} lack a provider" },
  keys: "Arrow keys move between them; Enter opens one.",
  home: "Home",
  homeAbout: "Keeps the sign-ins",
  thisPluxy: "This pluxy",
  online: "Online",
  offline: "Offline",
  never: "Not connected yet",
  asking: "Asks to link",
  connected: "Connected {time}",
  lastSeen: "Last seen {time}",
  linked: "Linked {time}",
  asked: "Asked {time}",
  lends: { one: "Lends {count} account", other: "Lends {count} accounts" },
  lendsNone: "Lends no account yet",
  more: "+{count} more",
  uses: { one: "Uses {count} account", other: "Uses {count} accounts" },
  usesSome: "Uses {usable} of {lent} accounts",
  usesNone: "No account to use yet",
  none: "None",
  lacks: "Lacks {providers}",
  lacksLong: "Cannot use {providers} accounts yet: the provider is missing there",
  requests: "Requests, last hour",
  requestsNone: "Not sent to the home yet",
  requestsCount: { one: "{count} request", other: "{count} requests" },
  noDevices: "No device is linked yet. Let a device link, then approve it here.",
  nextDevice: "Your next device",
  nextDeviceAbout: "Let a device link above",
  details: "Details: {name}",
  canUse: "Accounts it can use",
  cannotUse: "Accounts it cannot use yet",
  lent: "Accounts it lends",
  notLent: "Not lent",
  device: "Device",
  state: "State",
  lastHour: "Last hour",
  now: "Now",
  ago: "{span} ago",
  legend: "How to read the map",
  legendLacks: "Lacks a provider",
  matchPhrase: "Match phrase {match}",
});

const MAX_ACCOUNTS = 5;
const NOW_EVERY_MS = 30_000;

function useNow() {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), NOW_EVERY_MS);
    return () => clearInterval(timer);
  }, []);
  return now;
}

export function rove(keys: readonly string[], current: string, key: string): string | undefined {
  if (keys.length === 0) return undefined;
  const at = Math.max(0, keys.indexOf(current));
  switch (key) {
    case "ArrowDown":
    case "ArrowRight":
      return keys[Math.min(keys.length - 1, at + 1)];
    case "ArrowUp":
    case "ArrowLeft":
      return keys[Math.max(0, at - 1)];
    case "Home":
      return keys[0];
    case "End":
      return keys[keys.length - 1];
    default:
      return undefined;
  }
}

function mapKeys(map: CoreMap): string[] {
  return [
    "home",
    ...map.devices.map((d) => pickKey({ kind: "device", id: d.device.id })),
    ...map.asking.map((r) => pickKey({ kind: "request", id: r.id })),
  ];
}

function pickName(map: CoreMap, pick: MapPick): string {
  if (pick.kind === "home") return map.home.name || t("thisPluxy");
  if (pick.kind === "device") return map.devices.find((d) => d.device.id === pick.id)?.device.name ?? "";
  return map.asking.find((r) => r.id === pick.id)?.name ?? "";
}

type NodeProps = (pick: MapPick) => ButtonHTMLAttributes<HTMLButtonElement>;

export type MapLook = Exclude<DevicesLook, "list">;

export function DevicesMap(props: {
  map: CoreMap;
  view: MapLook;
  details: (pick: MapPick) => ComponentChildren;
}) {
  const { map } = props;
  const [pick, setPick] = useState<MapPick>();
  const [focus, setFocus] = useState("home");
  const box = useRef<HTMLDivElement>(null);
  const detailsId = useId();
  const keysId = useId();
  const now = useNow();
  const shown = pickStillThere(map, pick);
  const keys = mapKeys(map);
  const tabStop = keys.includes(focus) ? focus : "home";

  const node: NodeProps = (p) => {
    const key = pickKey(p);
    const open = shown !== undefined && pickKey(shown) === key;
    return {
      type: "button",
      "data-node": key,
      "aria-expanded": open,
      "aria-controls": open ? detailsId : undefined,
      tabIndex: key === tabStop ? 0 : -1,
      onFocus: () => setFocus(key),
      onClick: () => {
        setFocus(key);
        setPick(open ? undefined : p);
      },
    };
  };

  const focusNode = (key: string) =>
    box.current?.querySelector<HTMLElement>(`[data-node="${CSS.escape(key)}"]`)?.focus();

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === "Escape" && shown) {
      e.preventDefault();
      setPick(undefined);
      focusNode(pickKey(shown));
      return;
    }
    const onNode = e.target instanceof HTMLElement && e.target.dataset.node !== undefined;
    const next = onNode ? rove(keys, tabStop, e.key) : undefined;
    if (next === undefined) return;
    e.preventDefault();
    setFocus(next);
    focusNode(next);
  };

  const details = shown && (
    <section class="dmap-details" id={detailsId} aria-label={t("details", { name: pickName(map, shown) })}>
      {props.details(shown)}
      <MapFacts map={map} pick={shown} />
    </section>
  );

  return (
    // biome-ignore lint/a11y/useSemanticElements: a fieldset groups a form's fields; this groups the map's buttons
    <div
      ref={box}
      class="dmap"
      data-part="devices-map"
      data-view={props.view}
      role="group"
      aria-label={t("map")}
      aria-describedby={keysId}
      onKeyDown={onKeyDown}
    >
      <p class="sr-only" id={keysId}>
        {summaryText(map)} {t("keys")}
      </p>
      {props.view === "graph" && (
        <>
          <Graph map={map} node={node} />
          <Legend />
          {details}
        </>
      )}
      {props.view === "timeline" && (
        <Timeline map={map} node={node} now={now} pick={shown} details={details} />
      )}
      {props.view === "cards" && (
        <>
          <Cards map={map} node={node} />
          {details}
        </>
      )}
    </div>
  );
}

export function summaryText(map: CoreMap): string {
  const c = mapCounts(map);
  const states = [
    c.online > 0 && t("onlineCount", { count: c.online }),
    c.offline > 0 && t("offlineCount", { count: c.offline }),
    c.never > 0 && t("neverCount", { count: c.never }),
    c.lacking > 0 && t("lackingCount", { count: c.lacking }),
  ].filter((s): s is string => typeof s === "string");
  const devices =
    map.devices.length === 0
      ? t("summaryNone")
      : t("summaryDevices", { count: map.devices.length, states: states.join(", ") });
  const asking = map.asking.length > 0 ? ` ${t("askingCount", { count: map.asking.length })}.` : "";
  return t("summary", { home: map.home.name || t("thisPluxy"), devices }) + asking;
}

const stateLabel = (d: MapDevice) => t(d.state);

function Seen(props: { d: MapDevice }) {
  const { device, state } = props.d;
  if (state === "online")
    return device.since ? rich(t("connected"), { time: <Time value={device.since} /> }) : null;
  if (state === "offline" && device.last_seen)
    return rich(t("lastSeen"), { time: <Time value={device.last_seen} /> });
  return rich(t("linked"), { time: <Time value={device.linked_at} /> });
}

const providerList = (ids: readonly string[]) => ids.map((id) => providerName(id)).join(", ");

function usesText(d: MapDevice): string {
  const lent = d.usable.length + d.blocked.length;
  if (lent === 0) return t("usesNone");
  if (d.blocked.length === 0) return t("uses", { count: lent });
  return t("usesSome", { usable: d.usable.length, lent });
}

function Usage(props: { count?: number }) {
  if (props.count === undefined)
    return (
      <span class="dmap-usage" data-part="device-usage" data-empty="" title={t("requestsNone")}>
        <span aria-hidden="true">–</span>
        <span class="sr-only">{t("requestsNone")}</span>
      </span>
    );
  return (
    <span class="dmap-usage" data-part="device-usage">
      {t("requestsCount", { count: props.count })}
    </span>
  );
}

function Dot(props: { state: MapDevice["state"] | "asking" | "home" }) {
  return <span class="dmap-dot" data-state={props.state} aria-hidden="true" />;
}

function AccountChip(props: { row: LentRow; quiet?: boolean }) {
  const p = usePrivacy();
  const ids = props.row.account ? accountIdentities(props.row.account) : [];
  return (
    <span class="dmap-account" data-quiet={props.quiet ? "" : undefined}>
      <ProviderMark extension={props.row.extension} size="small" />
      <span class="dmap-account-name">{p.text(props.row.name, ids)}</span>
    </span>
  );
}

function Marks(props: { rows: readonly LentRow[] }) {
  const shown = props.rows.slice(0, MAX_ACCOUNTS);
  const more = props.rows.length - shown.length;
  return (
    <span class="dmap-marks" aria-hidden="true">
      {shown.map((r) => (
        <ProviderMark key={r.id} extension={r.extension} size="small" />
      ))}
      {more > 0 && <span class="dmap-marks-more">{t("more", { count: more })}</span>}
    </span>
  );
}

const lendsText = (map: CoreMap) =>
  map.home.lent.length === 0 ? t("lendsNone") : t("lends", { count: map.home.lent.length });

function MapFacts(props: { map: CoreMap; pick: MapPick }) {
  const { map, pick } = props;
  if (pick.kind === "home") {
    return (
      <div class="dmap-facts">
        <FactList title={t("lent")} rows={map.home.lent} empty={t("lendsNone")} />
        {map.home.notLent.length > 0 && <FactList title={t("notLent")} rows={map.home.notLent} quiet />}
      </div>
    );
  }
  if (pick.kind === "request") return null;
  const d = map.devices.find((x) => x.device.id === pick.id);
  if (!d) return null;
  return (
    <div class="dmap-facts">
      <FactList title={t("canUse")} rows={d.usable} empty={t("none")} />
      {d.blocked.length > 0 && <FactList title={t("cannotUse")} rows={d.blocked} quiet />}
      <div class="dmap-fact">
        <span class="dmap-fact-title">{t("requests")}</span>
        <span class="dmap-fact-value">
          {d.requests === undefined ? (
            t("requestsNone")
          ) : (
            <a href={`#/usage?device=${encodeURIComponent(d.device.id)}`}>
              {t("requestsCount", { count: d.requests })}
            </a>
          )}
        </span>
      </div>
    </div>
  );
}

function FactList(props: { title: string; rows: readonly LentRow[]; empty?: string; quiet?: boolean }) {
  return (
    <div class="dmap-fact">
      <span class="dmap-fact-title">{props.title}</span>
      {props.rows.length === 0 ? (
        <span class="dmap-fact-value">{props.empty}</span>
      ) : (
        <span class="dmap-fact-value dmap-fact-accounts">
          {props.rows.map((r) => (
            <AccountChip key={r.id} row={r} quiet={props.quiet} />
          ))}
        </span>
      )}
    </div>
  );
}

const GRAPH = { node: 52, gap: 12, account: 30, accountGap: 8, home: 116 };

type End = { kind: "device"; d: MapDevice } | { kind: "request"; r: LinkRequest };

function ends(map: CoreMap): End[] {
  return [
    ...map.devices.map((d): End => ({ kind: "device", d })),
    ...map.asking.map((r): End => ({ kind: "request", r })),
  ];
}

const centres = (count: number, size: number, gap: number, height: number): number[] => {
  const block = count * size + Math.max(0, count - 1) * gap;
  const top = (height - block) / 2;
  return Array.from({ length: count }, (_, i) => top + i * (size + gap) + size / 2);
};

const wire = (from: number, to: number) => `M0 ${from} C50 ${from} 50 ${to} 100 ${to}`;

const PORT_GAP = 5;
const PORT_SPAN = 56;

export function ports(count: number, mid: number): number[] {
  const step = count > 1 ? Math.min(PORT_GAP, PORT_SPAN / (count - 1)) : 0;
  return Array.from({ length: count }, (_, i) => mid + (i - (count - 1) / 2) * step);
}

function Graph(props: { map: CoreMap; node: NodeProps }) {
  const { map, node } = props;
  const list = ends(map);
  const accounts = map.home.lent.slice(0, MAX_ACCOUNTS);
  const more = map.home.lent.length - accounts.length;
  const accountSlots = Math.max(1, accounts.length + (more > 0 ? 1 : 0));
  const endSlots = Math.max(1, list.length);
  const height = Math.max(
    GRAPH.home,
    endSlots * GRAPH.node + (endSlots - 1) * GRAPH.gap,
    accountSlots * GRAPH.account + (accountSlots - 1) * GRAPH.accountGap,
  );
  const mid = height / 2;
  const outPorts = ports(list.length, mid);
  const endYs = centres(endSlots, GRAPH.node, GRAPH.gap, height);
  const accountYs = centres(accountSlots, GRAPH.account, GRAPH.accountGap, height);
  return (
    <div
      class="dgraph"
      style={{
        "--dgraph-h": `${height}px`,
        "--dgraph-ports": `${(outPorts[outPorts.length - 1] ?? mid) - (outPorts[0] ?? mid) + 7}px`,
      }}
    >
      <ul class="dgraph-accounts" aria-label={lendsText(map)}>
        {accounts.length === 0 ? (
          <li class="dmap-account dgraph-account" data-ghost="">
            {t("lendsNone")}
          </li>
        ) : (
          accounts.map((r) => (
            <li key={r.id} class="dgraph-account">
              <AccountChip row={r} />
            </li>
          ))
        )}
        {more > 0 && (
          <li class="dgraph-account dgraph-account-more">
            <span class="dmap-account" data-quiet="">
              {t("more", { count: more })}
            </span>
          </li>
        )}
      </ul>
      <svg
        class="dgraph-wires"
        data-side="in"
        viewBox={`0 0 100 ${height}`}
        preserveAspectRatio="none"
        aria-hidden="true"
        focusable="false"
      >
        {accountYs.map((y) => (
          <path
            key={y}
            class="dwire"
            data-state={accounts.length === 0 ? "ghost" : "lend"}
            d={wire(y, mid)}
            vector-effect="non-scaling-stroke"
          />
        ))}
      </svg>
      <div class="dgraph-home">
        <button class="dnode dnode-home" {...node({ kind: "home" })}>
          <span class="dnode-home-icon">
            <Icon name="home" size={18} />
          </span>
          <span class="dnode-text">
            <span class="dnode-name">{map.home.name || t("thisPluxy")}</span>
            <span class="dnode-sub">
              {t("home")} · {lendsText(map)}
            </span>
          </span>
        </button>
      </div>
      <svg
        class="dgraph-wires"
        data-side="out"
        viewBox={`0 0 100 ${height}`}
        preserveAspectRatio="none"
        aria-hidden="true"
        focusable="false"
      >
        {list.length === 0 ? (
          <path
            class="dwire"
            data-state="ghost"
            d={wire(mid, endYs[0] ?? mid)}
            vector-effect="non-scaling-stroke"
          />
        ) : (
          list.map((e, i) => (
            <path
              key={e.kind === "device" ? e.d.device.id : e.r.id}
              class="dwire"
              data-state={e.kind === "device" ? e.d.state : "asking"}
              d={wire(outPorts[i] ?? mid, endYs[i] ?? mid)}
              vector-effect="non-scaling-stroke"
            />
          ))
        )}
      </svg>
      <ul class="dgraph-ends">
        {list.length === 0 ? (
          <li class="dgraph-end">
            <div class="dnode" data-state="ghost">
              <span class="dnode-icon">
                <Icon name="plus" size={14} />
              </span>
              <span class="dnode-text">
                <span class="dnode-name">{t("nextDevice")}</span>
                <span class="dnode-sub">{t("nextDeviceAbout")}</span>
              </span>
            </div>
          </li>
        ) : (
          list.map((e) =>
            e.kind === "device" ? (
              <li key={e.d.device.id} class="dgraph-end" data-state={e.d.state}>
                <GraphDevice d={e.d} node={node} />
              </li>
            ) : (
              <li key={e.r.id} class="dgraph-end" data-state="asking">
                <GraphRequest r={e.r} node={node} />
              </li>
            ),
          )
        )}
      </ul>
    </div>
  );
}

function GraphDevice(props: { d: MapDevice; node: NodeProps }) {
  const { d } = props;
  const lacking = d.missing.length > 0;
  return (
    <button
      class="dnode"
      data-state={d.state}
      data-lacking={lacking ? "" : undefined}
      {...props.node({ kind: "device", id: d.device.id })}
    >
      <span class="dnode-icon">
        <Icon name="computer" size={16} />
        <Dot state={d.state} />
      </span>
      <span class="dnode-text">
        <span class="dnode-name">{d.device.name}</span>
        <span class="dnode-sub">
          {stateLabel(d)}
          {d.state !== "never" && (
            <>
              {" · "}
              <Seen d={d} />
            </>
          )}
        </span>
      </span>
      {lacking && (
        <span class="dnode-flag" title={t("lacks", { providers: providerList(d.missing) })}>
          <Icon name="needsYou" size={14} />
          <span class="sr-only">{t("lacks", { providers: providerList(d.missing) })}</span>
        </span>
      )}
    </button>
  );
}

function GraphRequest(props: { r: LinkRequest; node: NodeProps }) {
  const { r } = props;
  return (
    <button class="dnode" data-state="asking" {...props.node({ kind: "request", id: r.id })}>
      <span class="dnode-icon">
        <Icon name="computer" size={16} />
        <Dot state="asking" />
      </span>
      <span class="dnode-text">
        <span class="dnode-name">{r.name}</span>
        <span class="dnode-sub">
          {t("asking")} · <span class="dnode-match">{r.match}</span>
        </span>
      </span>
    </button>
  );
}

function Legend() {
  const items: [string, string][] = [
    ["online", t("online")],
    ["never", t("never")],
    ["offline", t("offline")],
    ["asking", t("asking")],
  ];
  return (
    <ul class="dmap-legend" aria-label={t("legend")}>
      {items.map(([state, label]) => (
        <li key={state}>
          <svg viewBox="0 0 24 4" class="dmap-legend-wire" aria-hidden="true" focusable="false">
            <path class="dwire" data-state={state} d="M1 2H23" />
          </svg>
          {label}
        </li>
      ))}
      <li>
        <span class="dmap-legend-flag" aria-hidden="true">
          <Icon name="needsYou" size={12} />
        </span>
        {t("legendLacks")}
      </li>
    </ul>
  );
}

function Timeline(props: {
  map: CoreMap;
  node: NodeProps;
  now: number;
  pick: MapPick | undefined;
  details: ComponentChildren;
}) {
  const { map, node, now, pick } = props;
  const span = timelineSpan(map, now);
  const open = (p: MapPick) => pick !== undefined && pickKey(pick) === pickKey(p);
  return (
    <div class="dtl">
      <div class="dtl-head" aria-hidden="true">
        <span />
        <span>{t("device")}</span>
        <span>{t("state")}</span>
        <span class="dtl-axis">
          <span>{t("ago", { span: shortDuration(span / 1000) })}</span>
          <span>{t("ago", { span: shortDuration(span / 2000) })}</span>
          <span>{t("now")}</span>
        </span>
        <span class="dtl-usage-head">{t("lastHour")}</span>
      </div>
      <ul class="dtl-rows">
        <li>
          <button class="dtl-row" data-state="home" {...node({ kind: "home" })}>
            <Dot state="home" />
            <span class="dtl-name">
              <Icon name="home" size={14} />
              <span class="dtl-name-text">{map.home.name || t("thisPluxy")}</span>
            </span>
            <span class="dtl-state">
              {t("home")} · {lendsText(map)}
            </span>
            <span class="dtl-lane" aria-hidden="true">
              <Marks rows={map.home.lent} />
            </span>
            <span class="dtl-usage" />
          </button>
          {open({ kind: "home" }) && props.details}
        </li>
        {map.devices.map((d) => {
          const p: MapPick = { kind: "device", id: d.device.id };
          return (
            <li key={d.device.id}>
              <button class="dtl-row" data-state={d.state} {...node(p)}>
                <Dot state={d.state} />
                <span class="dtl-name">
                  <span class="dtl-name-text" title={d.device.name}>
                    {d.device.name}
                  </span>
                  {d.missing.length > 0 && (
                    <span class="dtl-lacks" title={t("lacks", { providers: providerList(d.missing) })}>
                      <Icon name="needsYou" size={12} />
                      {t("lacks", { providers: providerList(d.missing) })}
                    </span>
                  )}
                </span>
                <span class="dtl-state">
                  <span class="dtl-state-word">{stateLabel(d)}</span>
                  <span class="dtl-seen">
                    <Seen d={d} />
                  </span>
                </span>
                <span class="dtl-lane" aria-hidden="true">
                  <LaneBar lane={laneOf(d, now, span)} />
                </span>
                <Usage count={d.requests} />
              </button>
              {open(p) && props.details}
            </li>
          );
        })}
        {map.asking.map((r) => {
          const p: MapPick = { kind: "request", id: r.id };
          return (
            <li key={r.id}>
              <button class="dtl-row" data-state="asking" {...node(p)}>
                <Dot state="asking" />
                <span class="dtl-name">
                  <span class="dtl-name-text">{r.name}</span>
                  <span class="dtl-match">{r.match}</span>
                </span>
                <span class="dtl-state">
                  <span class="dtl-state-word">{t("asking")}</span>
                  <span class="dtl-seen">{rich(t("asked"), { time: <Time value={r.asked_at} /> })}</span>
                </span>
                <span class="dtl-lane" aria-hidden="true">
                  <span class="dtl-track" />
                  <span class="dtl-bar" data-kind="asking" style={{ left: pct(askedAt(r, now, span)) }} />
                </span>
                <span class="dtl-usage" />
              </button>
              {open(p) && props.details}
            </li>
          );
        })}
        {map.devices.length === 0 && map.asking.length === 0 && <li class="dtl-empty">{t("noDevices")}</li>}
      </ul>
    </div>
  );
}

const pct = (x: number) => `${(x * 100).toFixed(2)}%`;

function LaneBar(props: { lane: Lane }) {
  const { lane } = props;
  switch (lane.kind) {
    case "online":
      return (
        <>
          <span class="dtl-track" />
          <span
            class="dtl-bar"
            data-kind="online"
            data-clipped={lane.clipped ? "" : undefined}
            style={{ left: pct(lane.from) }}
          />
          <span class="dtl-now" />
        </>
      );
    case "offline":
      return (
        <>
          <span class="dtl-track" />
          <span class="dtl-bar" data-kind="offline" style={{ left: pct(lane.seen) }} />
          <span class="dtl-seen-mark" style={{ left: pct(lane.seen) }} />
        </>
      );
    case "never":
      return (
        <>
          <span class="dtl-track" />
          <span class="dtl-bar" data-kind="never" style={{ left: pct(lane.from) }} />
        </>
      );
    case "unknown":
      return <span class="dtl-track" />;
    default: {
      const _exhaustive: never = lane;
      return _exhaustive;
    }
  }
}

function Cards(props: { map: CoreMap; node: NodeProps }) {
  const { map, node } = props;
  return (
    <div class="dcards">
      <div class="dcards-top">
        <button class="dcards-home" {...node({ kind: "home" })}>
          <span class="dcards-home-icon">
            <Icon name="home" size={22} />
          </span>
          <span class="dcards-home-text">
            <span class="dcards-home-name">{map.home.name || t("thisPluxy")}</span>
            <span class="dcards-home-about">
              {t("home")} · {t("homeAbout")}
            </span>
          </span>
          <span class="dcards-home-lends">
            <Marks rows={map.home.lent} />
            <span>{lendsText(map)}</span>
          </span>
        </button>
      </div>
      <ul class="dcards-grid" data-count={Math.min(3, map.devices.length + map.asking.length) || undefined}>
        {map.devices.map((d) => (
          <li key={d.device.id} class="dcards-slot">
            <span class="dcards-cable" data-state={d.state} aria-hidden="true" />
            <DeviceCard d={d} node={node} />
          </li>
        ))}
        {map.asking.map((r) => (
          <li key={r.id} class="dcards-slot">
            <span class="dcards-cable" data-state="asking" aria-hidden="true" />
            <button class="dcard" data-state="asking" {...node({ kind: "request", id: r.id })}>
              <span class="dcard-head">
                <span class="dcard-icon">
                  <Icon name="computer" size={18} />
                </span>
                <span class="dcard-name">{r.name}</span>
              </span>
              <span class="dcard-status">
                <Dot state="asking" />
                {t("asking")}
              </span>
              <span class="dcard-line">{t("matchPhrase", { match: r.match })}</span>
              <span class="dcard-line dcard-quiet">
                {rich(t("asked"), { time: <Time value={r.asked_at} /> })}
              </span>
            </button>
          </li>
        ))}
        {map.devices.length === 0 && map.asking.length === 0 && (
          <li class="dcards-slot">
            <span class="dcards-cable" data-state="ghost" aria-hidden="true" />
            <div class="dcard" data-state="ghost">
              <span class="dcard-head">
                <span class="dcard-icon">
                  <Icon name="plus" size={18} />
                </span>
                <span class="dcard-name">{t("nextDevice")}</span>
              </span>
              <span class="dcard-line dcard-quiet">{t("noDevices")}</span>
            </div>
          </li>
        )}
      </ul>
    </div>
  );
}

function DeviceCard(props: { d: MapDevice; node: NodeProps }) {
  const { d } = props;
  const meta = [osName(d.device.os), d.device.version && `pluxy ${d.device.version}`]
    .filter(Boolean)
    .join(" · ");
  return (
    <button class="dcard" data-state={d.state} {...props.node({ kind: "device", id: d.device.id })}>
      <span class="dcard-head">
        <span class="dcard-icon">
          <Icon name="computer" size={18} />
        </span>
        <span class="dcard-title">
          <span class="dcard-name">{d.device.name}</span>
          {meta && <span class="dcard-meta">{meta}</span>}
        </span>
      </span>
      <span class="dcard-status">
        <Dot state={d.state} />
        <span class="dcard-word">{stateLabel(d)}</span>
        <span class="dcard-seen">
          <Seen d={d} />
        </span>
      </span>
      {d.missing.length > 0 ? (
        <span class="dcard-line dcard-warn">
          <Icon name="needsYou" size={13} />
          {t("lacksLong", { providers: providerList(d.missing) })}
        </span>
      ) : (
        <span class="dcard-line">{usesText(d)}</span>
      )}
      <span class="dcard-foot">
        <span>{t("requests")}</span>
        <Usage count={d.requests} />
      </span>
    </button>
  );
}
