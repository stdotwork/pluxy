import { useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { TravellingDot } from "../charts";
import { Icon } from "../icons";
import { ProviderMark, providerColour, providerName } from "../parts";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Time, useKit } from "../ui";
import {
  busiest,
  type Computer,
  failures,
  groupTraffic,
  isOwnRow,
  joinedTo,
  type MapFlow,
  type MapRow,
  type MapShape,
  mapShape,
  mapSize,
  type Network,
  needsUpdate,
  type ProviderNode,
  passes,
  pickedProvider,
  providerPick,
  toolsOf,
} from "./computers";
import { accessSummary } from "./deviceAccess";
import { onThisComputer } from "./devices.helpers";
import { count } from "./hourly";
import { Machine } from "./machine";
import { slug } from "./requestsRunning";
import { ToolMark } from "./toolMark";

const t = strings("devicesMap", {
  map: "Your home, its computers and the AI services they use",
  keys: "Arrow keys move between them; Enter opens one.",
  home: "Your home",
  thisComputer: "This computer",
  thisPluxy: "This pluxy",
  online: "Online",
  offline: "Offline",
  offlineSince: "Offline, seen {time}",
  linkDown: "Home link offline",
  never: "Not connected yet",
  connecting: "Connecting…",
  unknown: "Unknown",
  homeLink: "Home link",
  access: "Account access",
  allAccounts: "All accounts",
  traffic: "Recent requests",
  without: {
    one: "1 request with no provider shown",
    other: "{count} requests with no provider shown",
  },
  moreOnline: "{count} online",
  moreUnknown: "{count} unknown",
  moreProblems: { one: "1 needs attention", other: "{count} need attention" },
  running: "{count} running",
  missing: "Cannot use {providers}",
  missingMany: "Cannot use {count} providers",
  adding: "Adding {providers}",
  addingMany: "Adding {count} providers",
  noAccounts: "Gets no accounts",
  noneSelected: "No accounts selected",
  failures: "{count} failed",
  health: { one: "1 issue", other: "{count} issues" },
  outdated: "Older pluxy",
  tool: "Reconnect a tool",
  extension: "Check extension",
  account: "Check account",
  accounts: { one: "{count} account", other: "{count} accounts" },
  noAccount: "No account here",
  turnedOff: { one: "{count} account turned off", other: "{count} accounts turned off" },
  someOff: "{off} of {count} turned off",
  notLent: "{held} of {count} not lent",
  more: { one: "{count} more computer", other: "{count} more computers" },
  moreIn: "Show all computers",
  add: "Add a computer",
  addFirst: "Add another computer",
  addAbout: "Uses your accounts, no sign-in there",
  about: "{name}, {state}. {requests}, {running}.",
  requests: { one: "{total} request", other: "{total} requests" },
  aboutRunning: "{count} running now",
  provider: "{name}: {accounts}",
});

const DOTS_MOST = 3;
const RUN_MS = 2_700;
const ONCE_MS = 1_200;
const TOOL_DOT = 22;
const TOOLS_MOST = 5;

export const requestCount = (n: number) => t("requests", { count: n, total: count(n) });

export function failedText(c: Pick<Computer, "traffic">) {
  const n = failures(c);
  return n ? t("failures", { count: count(n) }) : undefined;
}

export function useWidth<T extends HTMLElement>(first: number) {
  const box = useRef<T>(null);
  const [width, setWidth] = useState(first);
  useLayoutEffect(() => {
    const at = box.current;
    if (!at) return;
    const read = () => at.clientWidth > 0 && setWidth(at.clientWidth);
    read();
    if (typeof ResizeObserver !== "function") return;
    const watch = new ResizeObserver(read);
    watch.observe(at);
    return () => watch.disconnect();
  }, []);
  return { box, width };
}

export function StateLine(props: { computer: Computer }) {
  const c = props.computer;
  if (c.state === "offline" && c.isHome) return <>{t("linkDown")}</>;
  if (c.state === "offline" && c.since)
    return <>{rich(t("offlineSince"), { time: <Time value={c.since} /> })}</>;
  return <>{t(c.state)}</>;
}

export function problemText(c: Computer): string | undefined {
  const p = c.problem;
  if (!p) return undefined;
  switch (p.kind) {
    case "missing":
      return p.providers.length > 2
        ? t("missingMany", { count: p.providers.length })
        : t("missing", { providers: p.providers.map((id) => providerName(id)).join(", ") });
    case "adding":
      return p.providers.length > 2
        ? t("addingMany", { count: p.providers.length })
        : t("adding", { providers: p.providers.map((id) => providerName(id)).join(", ") });
    case "health":
      return p.count === 1 ? t(p.area) : t(p.kind, { count: p.count });
    case "noAccounts":
      return t("noAccounts");
    default: {
      const _exhaustive: never = p;
      return _exhaustive;
    }
  }
}

export function Problem(props: { computer: Computer }) {
  const adding = props.computer.problem?.kind === "adding";
  return (
    <span class="dnet-problem" data-kind={props.computer.problem?.kind}>
      <Icon name={adding ? "download" : "alert"} size={13} />
      <span>{problemText(props.computer)}</span>
    </span>
  );
}

export function Tools(props: { computer: Pick<Computer, "traffic"> }) {
  const p = usePrivacy();
  const tools = toolsOf(props.computer).filter((tool) => tool.label !== "");
  const shown = tools.slice(0, TOOLS_MOST);
  return (
    <span class="dnet-tools">
      {shown.map((tool) => (
        <span
          key={tool.label}
          class="dnet-tool"
          title={p.on ? undefined : tool.label}
          data-running={tool.running > 0 ? "" : undefined}
        >
          {p.on ? <Icon name="key" size={12} /> : <ToolMark id={slug(tool.label)} name={tool.label} />}
        </span>
      ))}
      {tools.length > shown.length && <span class="dnet-muted">+{tools.length - shown.length}</span>}
    </span>
  );
}

function accountAccess(c: Computer) {
  if (!c.device || (c.problem?.kind === "noAccounts" && c.state !== "offline")) return;
  if (c.state === "offline" && c.device.limited_to?.length === 0) return t("noneSelected");
  return accessSummary(c.device.limited_to) ?? t("allAccounts");
}

function ComputerText({ computer: c }: { computer: Computer }) {
  const running = c.traffic?.running.length ?? 0;
  const requests = c.traffic?.requests ?? 0;
  const failed = failedText(c);
  const problem = c.state !== "offline" && c.problem !== undefined;
  const access = accountAccess(c);
  return (
    <span class="dnet-text">
      <span class="dnet-name">
        <strong>{c.shown}</strong>
        <ComputerTags computer={c} />
        {access && <span class="dnet-tag">{access}</span>}
      </span>
      <span class="dnet-line">
        <span class="dnet-is" data-state={c.state}>
          <span class="dnet-state" />
          <StateLine computer={c} />
        </span>
        {requests > 0 && <span class="b-num">{requestCount(requests)}</span>}
        {failed && <span class="device-failed">{failed}</span>}
        {running > 0 && (
          <strong class="dnet-running">
            <Icon name="pulse" size={14} />
            {t("running", { count: running })}
          </strong>
        )}
        {c.routing?.issue && <span class="dnet-problem">{c.routing.issue}</span>}
        {problem && <Problem computer={c} />}
        {needsUpdate(c) && <span class="dnet-problem">{t("outdated")}</span>}
      </span>
    </span>
  );
}

export function useHere(): string {
  const { host } = useKit();
  return t(onThisComputer(host.address) ? "thisComputer" : "thisPluxy");
}

export function ComputerTags({ computer }: { computer: Computer }) {
  const here = useHere();
  return (
    <>
      {computer.isHome && (
        <span class="dnet-tag">
          <Icon name="home" size={12} />
          {t("home")}
        </span>
      )}
      {computer.here && (
        <span class="dnet-tag" data-here>
          {here}
        </span>
      )}
    </>
  );
}

function aboutComputer(c: Computer, here: string): string {
  const state = t(c.isHome && c.state === "offline" ? "linkDown" : c.state);
  const problem = c.state !== "offline" && problemText(c);
  const status = [state, accountAccess(c), c.routing?.issue, problem, needsUpdate(c) && t("outdated")]
    .filter(Boolean)
    .join(", ");
  const text =
    c.traffic && c.state !== "unknown"
      ? t("about", {
          name: c.shown,
          state: status,
          requests: [requestCount(c.traffic.requests), failedText(c)].filter(Boolean).join(", "),
          running: t("aboutRunning", { count: c.traffic.running.length }),
        })
      : `${c.shown}, ${status}`;
  const tags = [c.isHome && t("home"), c.here && here].filter(Boolean);
  return tags.length > 0 ? `${text} ${tags.join(", ")}.` : text;
}

export function providerAccounts(node: ProviderNode): string {
  const total = node.accounts.length;
  const off = node.disabled.length;
  if (off) return total ? t("someOff", { count: total + off, off }) : t("turnedOff", { count: off });
  if (total === 0) return t("noAccount");
  const held = node.accounts.filter((a) => isOwnRow(a) && !a.lent).length;
  return held > 0 && held < total ? t("notLent", { count: total, held }) : t("accounts", { count: total });
}

function usePulses(shape: MapShape, keyOf: (f: MapFlow) => string): Map<string, number> {
  const seen = useRef<Map<string, number>>(new Map());
  const pulses = useRef<Map<string, number>>(new Map());
  for (const f of shape.flows) {
    const key = keyOf(f);
    const before = seen.current.get(key);
    if (before !== undefined && f.requests > before)
      pulses.current.set(key, (pulses.current.get(key) ?? 0) + 1);
    seen.current.set(key, f.requests);
  }
  return pulses.current;
}

function Wires(props: {
  shape: MapShape;
  width: number;
  ids: readonly string[];
  shown: readonly Computer[];
  joined: (id: string) => boolean;
  pick?: string;
}) {
  const { shape, ids, shown, pick } = props;
  const p = usePrivacy();
  const provider = pickedProvider(pick);
  const idOf = (computer: number) => ids[computer] ?? "";
  const pulses = usePulses(shape, (f) => `${idOf(f.computer)}:${f.provider}`);
  const lit = (computer: number, to?: string) =>
    pick === undefined ? undefined : idOf(computer) === pick || (to !== undefined && to === provider);
  return (
    <>
      <svg class="dnet-wires" width={props.width} height={shape.height} aria-hidden="true">
        {shape.cables.map((c) => {
          const states = [shown[0]?.state, shown[c.computer]?.state ?? "online"];
          const state = states.find((state) => state !== "online") ?? "online";
          const isNew = state === "online" && props.joined(idOf(c.computer));
          return (
            <path
              key={idOf(c.computer)}
              class="dnet-cable"
              data-state={state}
              data-on={pick === ids[0] || lit(c.computer)}
              data-joined={isNew ? "" : undefined}
              pathLength={isNew ? 1 : undefined}
              d={c.path}
            />
          );
        })}
        {shape.joins.map((j) => (
          <path
            key={`${idOf(j.computer)}:${j.provider}`}
            class="dnet-join"
            data-on={lit(j.computer, j.provider)}
            d={j.path}
          />
        ))}
        {shape.flows.map((f) => (
          <path
            key={`${idOf(f.computer)}:${f.provider}`}
            class="dnet-flow"
            data-on={lit(f.computer, f.provider)}
            data-running={f.running.length > 0 ? "" : undefined}
            d={f.path}
            style={{ stroke: providerColour(f.provider), strokeWidth: `${f.width}px` }}
          />
        ))}
      </svg>
      <div class="dnet-dots" aria-hidden="true">
        {shape.flows.flatMap((f) => {
          const key = `${idOf(f.computer)}:${f.provider}`;
          const on = lit(f.computer, f.provider);
          const dot = {
            class: "dnet-dot",
            "data-on": on,
            style: { "--dnet-provider": providerColour(f.provider) },
            path: f.path,
            grows: true,
          };
          const running = f.running.slice(0, DOTS_MOST).map((r, i) => {
            const tool = p.on ? undefined : r.label?.trim();
            return (
              <TravellingDot
                key={`${key}:${r.id}`}
                {...dot}
                data-tool={tool ? "" : undefined}
                size={tool ? TOOL_DOT : undefined}
                ms={RUN_MS}
                part={i / DOTS_MOST}
              >
                {tool && <ToolMark id={slug(tool)} name={tool} />}
              </TravellingDot>
            );
          });
          const pulse = pulses.get(key);
          return pulse && running.length === 0
            ? [<TravellingDot key={`${key}#${pulse}`} {...dot} ms={ONCE_MS} once />]
            : running;
        })}
      </div>
    </>
  );
}

export interface Spot {
  id: string;
  side: 0 | 1;
  y: number;
}

export function nextSpot(spots: readonly Spot[], current: string, key: string): string | undefined {
  const at = spots.find((s) => s.id === current);
  if (!at) return undefined;
  const same = spots.filter((s) => s.side === at.side).sort((a, b) => a.y - b.y);
  const i = same.indexOf(at);
  const across = (side: 0 | 1) =>
    spots
      .filter((s) => s.side === side)
      .reduce<Spot | undefined>(
        (best, s) => (!best || Math.abs(s.y - at.y) < Math.abs(best.y - at.y) ? s : best),
        undefined,
      )?.id;
  switch (key) {
    case "ArrowDown":
      return same[i + 1]?.id;
    case "ArrowUp":
      return same[i - 1]?.id;
    case "ArrowRight":
      return at.side === 0 ? across(1) : undefined;
    case "ArrowLeft":
      return at.side === 1 ? across(0) : undefined;
    case "Home":
      return same[0]?.id;
    case "End":
      return same.at(-1)?.id;
    default:
      return undefined;
  }
}

function useJoined(computers: readonly Computer[]): (id: string) => boolean {
  const known = useRef<Set<string>>(undefined);
  const joined = useRef(new Set<string>());
  if (known.current) for (const c of computers) if (!known.current.has(c.id)) joined.current.add(c.id);
  known.current = new Set([...(known.current ?? []), ...computers.map((c) => c.id)]);
  return (id) => joined.current.has(id);
}

const MORE = "more";
const ADD = "add";

export function DevicesMap(props: {
  network: Network;
  pick?: string;
  onPick: (id: string | undefined) => void;
  onMore: () => void;
  onAdd?: () => void;
  alone?: boolean;
}) {
  const { network, pick } = props;
  const { box, width } = useWidth<HTMLDivElement>(1000);
  const [highlight, setHighlight] = useState<string>();
  const [focus, setFocus] = useState<string>();
  const [measured, setMeasured] = useState<Record<string, number>>({});
  const keysId = useId();
  const here = useHere();
  const joined = useJoined(network.computers);
  const { shown, rest } = busiest(network.computers, pick, focus);
  const more = rest.length > 0 ? { traffic: groupTraffic(rest) } : undefined;
  const size = mapSize(width);
  const onAdd = props.alone || size === "narrow" ? props.onAdd : undefined;
  const rows: MapRow[] = [
    ...shown.map((c) => ({ traffic: c.traffic, joined: joinedTo(c, network.providers) })),
    ...(more ? [more] : []),
    ...(onAdd ? [{}] : []),
  ];
  const ids = [...shown.map((c) => c.id), ...(more ? [MORE] : []), ...(onAdd ? [ADD] : [])];
  const unknown = rest.filter((c) => c.state === "unknown").length;
  const troubles = rest.filter((c) => passes(c, "attention")).length;
  const connected = shown[0]?.state === "online" && shown.slice(1).some((c) => c.state === "online");
  const shape = mapShape({
    rows,
    providers: network.providers.map((n) => n.id),
    width,
    computerCount: shown.length,
    heights: ids.map((id) => measured[`${size}:${id}`] ?? 68),
    serviceHeights: network.providers.map((n) => measured[`${size}:${providerPick(n.id)}`] ?? 72),
  });
  useLayoutEffect(() => {
    const read: Record<string, number> = {};
    for (const at of box.current?.querySelectorAll<HTMLElement>("[data-node]") ?? [])
      if (at.offsetHeight > 0) read[`${size}:${at.dataset.node}`] = at.offsetHeight;
    if (Object.entries(read).some(([id, height]) => measured[id] !== height))
      setMeasured({ ...measured, ...read });
  });
  const related = (row: number, to: string) =>
    rows[row]?.joined?.includes(to) || shape.flows.some((f) => f.computer === row && f.provider === to);
  const provider = pickedProvider(pick);
  const uses = (row: number) =>
    pick === undefined || ids[row] === pick || (provider !== undefined && related(row, provider));
  const withoutProvider =
    rows.reduce((total, row) => total + (row.traffic?.requests ?? 0), 0) -
    shape.flows.reduce((sum, f) => sum + f.requests, 0);
  const pickedRow = pick === undefined ? -1 : ids.indexOf(pick);
  const spots: Spot[] = [
    ...ids.map((id, i): Spot => ({ id, side: 0, y: shape.computers[i]?.y ?? 0 })),
    ...network.providers.map(
      (n, i): Spot => ({ id: providerPick(n.id), side: 1, y: shape.providers[i]?.y ?? 0 }),
    ),
  ];
  const tabStop = [focus, pick, spots[0]?.id].find(
    (id) => id !== undefined && spots.some((s) => s.id === id),
  );
  const before = useRef(pick);
  useLayoutEffect(() => {
    if (before.current !== undefined && pick === undefined && document.activeElement === document.body) {
      const id = rest.some((c) => c.id === before.current) ? MORE : before.current;
      box.current?.querySelector<HTMLElement>(`[data-node="${CSS.escape(id)}"]`)?.focus();
    }
    before.current = pick;
  }, [pick]);
  const onKeyDown = (e: KeyboardEvent) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return;
    if (e.key === "Escape" && pick !== undefined) {
      e.preventDefault();
      return props.onPick(undefined);
    }
    const next = tabStop && nextSpot(spots, tabStop, e.key);
    if (!next) return;
    e.preventDefault();
    setFocus(next);
    box.current?.querySelector<HTMLElement>(`[data-node="${CSS.escape(next)}"]`)?.focus();
  };
  const node = (id: string, act?: () => void) => ({
    type: "button" as const,
    "data-node": id,
    "aria-pressed": act ? undefined : id === pick,
    tabIndex: id === tabStop ? 0 : -1,
    onFocus: (e: FocusEvent) => {
      setFocus(id);
      if (!act && e.currentTarget instanceof HTMLElement && e.currentTarget.matches(":focus-visible"))
        setHighlight(id);
    },
    onBlur: () => {
      setHighlight(undefined);
      setFocus(undefined);
    },
    onPointerEnter: (e: PointerEvent) => {
      if (!act && e.pointerType === "mouse") setHighlight(id);
    },
    onPointerLeave: () => setHighlight(undefined),
    onClick: act ?? (() => props.onPick(id === pick ? undefined : id)),
  });
  const place = (row: number) => {
    const at = shape.computers[row];
    return { left: `${at?.x ?? 0}px`, top: `${at?.y ?? 0}px`, width: `${at?.width ?? 0}px` };
  };
  return (
    <>
      <div class="dnet-legend">
        {shape.cables.length > 0 && (
          <span>
            <i class="dnet-link-key" data-down={connected ? undefined : ""} />
            {t("homeLink")}
          </span>
        )}
        {shape.joins.length > 0 && (
          <span>
            <i class="dnet-access-key" />
            {t("access")}
          </span>
        )}
        {shape.flows.length > 0 && (
          <span>
            <i class="dnet-traffic-key" style={{ borderColor: providerColour(shape.flows[0]?.provider) }} />
            {t("traffic")}
          </span>
        )}
        {withoutProvider > 0 && <span>{t("without", { count: withoutProvider })}</span>}
      </div>
      {/* biome-ignore lint/a11y/useSemanticElements: a fieldset groups a form's fields; this groups the map's buttons */}
      <div
        ref={box}
        class="dnet"
        data-part="devices-map"
        data-size={size}
        role="group"
        aria-label={t("map")}
        aria-describedby={keysId}
        style={{ height: `${shape.height}px` }}
        onKeyDown={onKeyDown}
      >
        <p class="sr-only" id={keysId}>
          {t("keys")}
        </p>
        <Wires shape={shape} width={width} ids={ids} shown={shown} joined={joined} pick={pick ?? highlight} />
        {shown.map((c, i) => (
          <button
            key={c.id}
            class="dnet-computer"
            data-centre={c.isHome ? "" : undefined}
            data-here={c.here ? "" : undefined}
            data-state={c.state}
            data-attention={passes(c, "attention") ? "" : undefined}
            data-dim={uses(i) ? undefined : ""}
            data-joined={joined(c.id) ? "" : undefined}
            aria-label={aboutComputer(c, here)}
            style={place(i)}
            {...node(c.id)}
          >
            <Machine computer={c} />
            <ComputerText computer={c} />
            <Tools computer={c} />
          </button>
        ))}
        {more && (
          <button
            class="dnet-computer dnet-more"
            data-dim={uses(shown.length) ? undefined : ""}
            style={place(shown.length)}
            {...node(MORE, props.onMore)}
          >
            <span class="dnet-text">
              <span class="dnet-name">
                <strong>{t("more", { count: rest.length })}</strong>
              </span>
              <span class="dnet-line">
                {unknown > 0 ? (
                  <span>{t("moreUnknown", { count: unknown })}</span>
                ) : (
                  <span>{t("moreOnline", { count: rest.filter((c) => c.state === "online").length })}</span>
                )}
                {troubles > 0 && <span class="dnet-problem">{t("moreProblems", { count: troubles })}</span>}
                {more.traffic.running.length > 0 && (
                  <span class="dnet-running">{t("running", { count: more.traffic.running.length })}</span>
                )}
                {more.traffic.requests > 0 && <span>{requestCount(more.traffic.requests)}</span>}
                {failedText(more)}
                <span>{t("moreIn")}</span>
              </span>
            </span>
            <Icon name="chevron" />
          </button>
        )}
        {onAdd && (
          <button class="dnet-computer dnet-add" style={place(rows.length - 1)} {...node(ADD, onAdd)}>
            <span class="dnet-text">
              <span class="dnet-name">
                <strong>{t(props.alone ? "addFirst" : "add")}</strong>
              </span>
              <span class="dnet-line">
                <span>{t("addAbout")}</span>
              </span>
            </span>
            <Icon name="plus" />
          </button>
        )}
        {network.providers.map((n, i) => {
          const at = shape.providers[i];
          const flows = shape.flows.filter((f) => f.provider === n.id);
          const requests = flows.reduce((sum, f) => sum + f.requests, 0);
          const running = flows.reduce((sum, f) => sum + f.running.length, 0);
          const failed = flows.reduce((sum, f) => sum + f.failed, 0);
          const activity = running > 0 ? t("running", { count: running }) : undefined;
          const errors = failed > 0 ? t("failures", { count: count(failed) }) : undefined;
          const on = pick === undefined || provider === n.id || (pickedRow >= 0 && related(pickedRow, n.id));
          return (
            <button
              key={n.id}
              class="dnet-service"
              data-dim={on ? undefined : ""}
              aria-label={`${t("provider", { name: providerName(n.id), accounts: providerAccounts(n) })}. ${requestCount(requests)}${activity ? `, ${activity}` : ""}${errors ? `, ${errors}` : ""}`}
              style={{
                left: `${at?.x ?? 0}px`,
                top: `${at?.y ?? 0}px`,
                width: `${at?.width ?? 0}px`,
                minHeight: `${at?.minHeight ?? 0}px`,
              }}
              {...node(providerPick(n.id))}
            >
              <ProviderMark extension={n.id} />
              <span class="dnet-service-text">
                <strong>{providerName(n.id)}</strong>
                {size !== "narrow" && <span class="dnet-muted">{providerAccounts(n)}</span>}
                {activity && <span class="dnet-running">{activity}</span>}
                {requests > 0 && <span class="dnet-total b-num">{requestCount(requests)}</span>}
                {errors && <span class="device-failed">{errors}</span>}
              </span>
            </button>
          );
        })}
      </div>
    </>
  );
}
