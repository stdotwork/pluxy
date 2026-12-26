import { useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { Icon } from "../icons";
import { ProviderMark, providerColour, providerName } from "../parts";
import { usePrivacy } from "../privacy";
import { rich, strings } from "../strings";
import { Time, useKit } from "../ui";
import {
  busiest,
  type Computer,
  flowsOf,
  groupTraffic,
  isOwnRow,
  type MapFlow,
  type MapShape,
  mapShape,
  mapSize,
  type Network,
  type ProviderNode,
  pickedProvider,
  providerPick,
  toolsOf,
} from "./computers";
import { onThisComputer } from "./devices.helpers";
import { slug } from "./requestsRunning";
import { ToolMark } from "./tools";

const t = strings("devicesMap", {
  map: "Your computers and the providers they use",
  keys: "Arrow keys move between them; Enter opens one.",
  home: "Your home",
  thisComputer: "This computer",
  thisPluxy: "This pluxy",
  online: "Online",
  offline: "Offline",
  offlineSince: "Offline, seen {time}",
  never: "Not connected yet",
  connecting: "Connecting…",
  unknown: "Not known while your home is away",
  noRequests: "No requests in 24 h",
  requests: "requests in the last 24 hours",
  day: "in 24 h",
  running: "{count} running",
  missing: "Cannot use {providers}",
  missingMany: "Cannot use {count} providers",
  adding: "Adding {providers}",
  addingMany: "Adding {count} providers",
  noAccounts: "Gets no accounts",
  failures: "{count} failed in 24 h",
  health: { one: "1 issue", other: "{count} issues" },
  outdated: "Older pluxy",
  keepsSignIns: "Keeps the sign-ins",
  accounts: { one: "{count} account", other: "{count} accounts" },
  noAccount: "No account here",
  notLent: { one: "{count} account, {held} not lent", other: "{count} accounts, {held} not lent" },
  more: { one: "{count} more computer", other: "{count} more computers" },
  moreIn: "All of them are in the list below",
  add: "Add a computer",
  addFirst: "Add another computer",
  addAbout: "Uses your accounts, no sign-in there",
  about: "{name}, {state}. {requests}, {running}.",
  aboutRequests: {
    one: "{count} request in the last 24 hours",
    other: "{count} requests in the last 24 hours",
  },
  aboutRunning: "{count} running now",
  provider: "{name}: {accounts}",
});

const DOTS_MOST = 3;
const TOOLS_MOST = 5;

export const count = (n: number) => n.toLocaleString("en");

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
    case "failures":
    case "health":
      return t(p.kind, { count: p.count });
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

export function Hours(props: { hourly: readonly number[]; top: number }) {
  return (
    <span class="dnet-hours" aria-hidden="true">
      {props.hourly.map((n, i) => (
        <span
          key={i}
          data-empty={n === 0 ? "" : undefined}
          style={{ height: `${n === 0 ? 0 : Math.max(8, (n / Math.max(1, props.top)) * 100)}%` }}
        />
      ))}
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

function ComputerCard(props: { computer: Computer; top: number }) {
  const { computer: c } = props;
  const problem = problemText(c);
  const running = c.traffic?.running.length ?? 0;
  const role = c.isHome ? t("home") : undefined;
  return (
    <>
      <span class="dnet-icon" data-state={c.state}>
        <Icon name={c.isHome ? "home" : "computer"} size={16} />
        <span class="dnet-state" />
      </span>
      <span class="dnet-name">
        <strong title={c.shown}>{c.shown}</strong>
        {role && <span class="dnet-tag">{role}</span>}
        {c.here && !c.isHome && <HereTag />}
      </span>
      <span class="dnet-figure">
        {c.traffic && (
          <>
            <strong>{count(c.traffic.requests)}</strong> <span class="dnet-muted">{t("day")}</span>
          </>
        )}
      </span>
      <span class="dnet-line">
        {c.state === "offline" ? (
          <span class="dnet-muted">
            <StateLine computer={c} />
          </span>
        ) : problem ? (
          <Problem computer={c} />
        ) : c.state !== "online" ? (
          <span class="dnet-muted">
            <StateLine computer={c} />
          </span>
        ) : c.traffic && c.traffic.requests === 0 && running === 0 ? (
          <span class="dnet-muted">{t("noRequests")}</span>
        ) : c.traffic ? (
          <Tools computer={c} />
        ) : c.isHome ? (
          <span class="dnet-muted">{t("keepsSignIns")}</span>
        ) : null}
        {running > 0 && !problem && <span class="dnet-running">{t("running", { count: running })}</span>}
        {running === 0 && !problem && c.outdated && <span class="dnet-old">{t("outdated")}</span>}
      </span>
      {c.traffic && <Hours hourly={c.traffic.hourly} top={props.top} />}
    </>
  );
}

export function useHere(): string {
  const { host } = useKit();
  return t(onThisComputer(host.address) ? "thisComputer" : "thisPluxy");
}

export const HereTag = () => <span class="dnet-tag">{useHere()}</span>;

function aboutComputer(c: Computer, here: string): string {
  const text = c.traffic
    ? t("about", {
        name: c.shown,
        state: (c.state === "offline" ? undefined : problemText(c)) ?? t(c.state),
        requests: t("aboutRequests", { count: c.traffic.requests }),
        running: t("aboutRunning", { count: c.traffic.running.length }),
      })
    : `${c.shown}, ${t(c.state)}`;
  const tags = [c.isHome && t("home"), c.here && here].filter(Boolean);
  return tags.length > 0 ? `${text} ${tags.join(", ")}.` : text;
}

export function providerAccounts(node: ProviderNode): string {
  const total = node.accounts.length;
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

function Wires(props: { shape: MapShape; shown: readonly Computer[]; pick?: string; moreId: string }) {
  const { shape, shown, pick } = props;
  const provider = pickedProvider(pick);
  const idOf = (index: number) => shown[index]?.id ?? props.moreId;
  const pulses = usePulses(shape, (f) => `${idOf(f.computer)}:${f.provider}`);
  const chosen = (f: MapFlow) =>
    pick === undefined ? undefined : f.provider === provider || idOf(f.computer) === pick;
  return (
    <>
      <svg
        class="dnet-wires"
        width={shape.width}
        height={shape.height}
        viewBox={`0 0 ${shape.width} ${shape.height}`}
        aria-hidden="true"
      >
        {shape.branches.map((b) => {
          const c = shown[b.index];
          const here = shown.some((s) => s.isHome && !s.here);
          const state = here ? shown[0]?.state : c?.state;
          return <path key={b.index} class="dnet-branch" data-state={state ?? "online"} d={b.path} />;
        })}
        {shape.flows.map((f) => (
          <path
            key={f.key}
            class="dnet-flow"
            data-on={chosen(f)}
            data-running={f.running.length > 0 ? "" : undefined}
            d={f.path}
            style={{ stroke: providerColour(f.provider), strokeWidth: `${f.width}px` }}
          />
        ))}
      </svg>
      <div class="dnet-dots" aria-hidden="true">
        {shape.flows.flatMap((f) => {
          const key = `${idOf(f.computer)}:${f.provider}`;
          const style = { offsetPath: `path("${f.path}")`, background: providerColour(f.provider) };
          const running = f.running
            .slice(0, DOTS_MOST)
            .map((r, i) => (
              <span
                key={`${key}:${r.id}`}
                class="dnet-dot"
                data-on={chosen(f)}
                style={{ ...style, animationDelay: `${i * -0.7}s` }}
              />
            ));
          const pulse = pulses.get(key);
          return pulse && running.length === 0
            ? [
                <span
                  key={`${key}#${pulse}`}
                  class="dnet-dot"
                  data-once=""
                  data-on={chosen(f)}
                  style={style}
                />,
              ]
            : running;
        })}
      </div>
    </>
  );
}

interface Spot {
  id: string;
  side: 0 | 1;
  y: number;
}

export function nextSpot(spots: readonly Spot[], current: string, key: string): string | undefined {
  const at = spots.find((s) => s.id === current) ?? spots[0];
  if (!at) return undefined;
  const same = spots.filter((s) => s.side === at.side);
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
  const [focus, setFocus] = useState<string>();
  const keysId = useId();
  const here = useHere();
  const { shown, rest } = busiest(network.computers, pick);
  const more = rest.length > 0 ? { traffic: groupTraffic(rest) } : undefined;
  const rows = more ? [...shown, more] : shown;
  const onAdd = props.alone || mapSize(width) === "narrow" ? props.onAdd : undefined;
  const shape = mapShape(
    rows,
    network.providers.map((n) => n.id),
    width,
    onAdd ? 1 : 0,
  );
  const top = Math.max(1, ...rows.flatMap((c) => c.traffic?.hourly ?? []));
  const rowIds = [...shown.map((c) => c.id), ...(more ? [MORE] : []), ...(onAdd ? [ADD] : [])];
  const spots: Spot[] = [
    ...rowIds.map((id, i): Spot => ({ id, side: 0, y: (shape.rows[i] ?? 0) + shape.row / 2 })),
    ...network.providers.map((n, i): Spot => {
      const at = shape.providers[i];
      return { id: providerPick(n.id), side: 1, y: at ? at.y + at.height / 2 : 0 };
    }),
  ];
  const tabStop = [focus, pick, spots[0]?.id].find(
    (id) => id !== undefined && spots.some((s) => s.id === id),
  );
  const before = useRef(pick);
  useLayoutEffect(() => {
    if (before.current !== undefined && pick === undefined && document.activeElement === document.body)
      box.current
        ?.querySelector<HTMLElement>(`[data-node="${CSS.escape(before.current)}"]`)
        ?.focus({ preventScroll: true });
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
    onFocus: () => setFocus(id),
    onClick: act ?? (() => props.onPick(id === pick ? undefined : id)),
  });
  const place = (row: number, child: boolean) => ({
    top: `${shape.rows[row] ?? 0}px`,
    height: `${shape.row}px`,
    left: `${child ? shape.indent : 0}px`,
    width: `${shape.computerWidth - (child ? shape.indent : 0)}px`,
  });
  return (
    // biome-ignore lint/a11y/useSemanticElements: a fieldset groups a form's fields; this groups the map's buttons
    <div
      ref={box}
      class="dnet"
      data-part="devices-map"
      data-size={shape.size}
      data-picked={pick === undefined ? undefined : ""}
      role="group"
      aria-label={t("map")}
      aria-describedby={keysId}
      style={{ height: `${shape.height}px` }}
      onKeyDown={onKeyDown}
    >
      <p class="sr-only" id={keysId}>
        {t("keys")}
      </p>
      <Wires shape={shape} shown={shown} pick={pick} moreId={MORE} />
      {shown.map((c, i) => (
        <button
          key={c.id}
          class="dnet-computer"
          data-state={c.state}
          aria-label={aboutComputer(c, here)}
          style={place(i, i > 0)}
          {...node(c.id)}
        >
          <ComputerCard computer={c} top={top} />
        </button>
      ))}
      {more && (
        <button
          class="dnet-computer dnet-more"
          style={place(shown.length, true)}
          {...node(MORE, props.onMore)}
        >
          <span class="dnet-icon">
            <Icon name="devices" size={16} />
          </span>
          <span class="dnet-name">
            <strong>{t("more", { count: rest.length })}</strong>
          </span>
          <span class="dnet-figure">
            <strong>{count(more.traffic.requests)}</strong> <span class="dnet-muted">{t("day")}</span>
          </span>
          <span class="dnet-line">
            <span class="dnet-muted">{t("moreIn")}</span>
          </span>
          <Hours hourly={more.traffic.hourly} top={top} />
        </button>
      )}
      {onAdd && (
        <button class="dnet-computer dnet-add" style={place(rows.length, true)} {...node(ADD, onAdd)}>
          <span class="dnet-icon">
            <Icon name="plus" size={16} />
          </span>
          <span class="dnet-name">
            <strong>{t(props.alone ? "addFirst" : "add")}</strong>
          </span>
          <span class="dnet-line">
            <span class="dnet-muted">{t("addAbout")}</span>
          </span>
        </button>
      )}
      {network.providers.map((n, i) => {
        const at = shape.providers[i];
        const requests = rows.reduce(
          (sum, c) => sum + (flowsOf(c).find((f) => f.provider === n.id)?.requests ?? 0),
          0,
        );
        return (
          <button
            key={n.id}
            class="dnet-provider"
            data-idle={requests === 0 ? "" : undefined}
            aria-label={`${t("provider", { name: providerName(n.id), accounts: providerAccounts(n) })}. ${t("aboutRequests", { count: requests })}`}
            style={{
              top: `${at?.y ?? 0}px`,
              height: `${at?.height ?? 0}px`,
              width: `${shape.providerWidth}px`,
              "--dnet-provider": providerColour(n.id),
            }}
            {...node(providerPick(n.id))}
          >
            <ProviderMark extension={n.id} />
            {shape.size !== "narrow" && (
              <>
                <span class="dnet-provider-text">
                  <strong>{providerName(n.id)}</strong>
                  <span class="dnet-muted">{providerAccounts(n)}</span>
                </span>
                {requests > 0 && <span class="dnet-provider-count">{count(requests)}</span>}
              </>
            )}
          </button>
        );
      })}
    </div>
  );
}
