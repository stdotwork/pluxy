import { useId, useLayoutEffect, useRef, useState } from "preact/hooks";
import { OTHER_COLOUR, useColours } from "../charts";
import { toolSlug } from "../charts/colours";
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
  MAP_GAP,
  MAP_INDENT,
  mapShape,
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
  map: "Your computers, what each one does and how it is",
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
  outdated: "Older pluxy",
  keepsSignIns: "Keeps the sign-ins",
  accounts: { one: "{count} account", other: "{count} accounts" },
  noAccount: "No account here",
  notLent: { one: "{count} account, {held} not lent", other: "{count} accounts, {held} not lent" },
  more: { one: "{count} more computer", other: "{count} more computers" },
  moreIn: "All of them are in the list below",
  otherTools: "Other",
  services: "AI services they use",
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
const DOING_MOST = 3;
const NARROW = 620;
const MEDIUM = 900;
const ROW = 68;
const ROW_NARROW = 104;
const ROW_NARROW_IDLE = 64;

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

function Doing(props: { computer: Pick<Computer, "traffic"> }) {
  const p = usePrivacy();
  const colours = useColours();
  const used = toolsOf(props.computer).filter((tool) => tool.requests > 0);
  const named = used.filter((tool) => tool.label !== "");
  const shown = named.slice(0, used.length > DOING_MOST ? DOING_MOST - 1 : DOING_MOST);
  const rest = used.filter((tool) => !shown.includes(tool)).reduce((sum, tool) => sum + tool.requests, 0);
  const parts = [
    ...shown.map((tool) => ({
      key: tool.label,
      name: p.id(tool.label),
      requests: tool.requests,
      colour: colours("tool", toolSlug(tool.label)),
    })),
    ...(rest > 0 ? [{ key: "", name: t("otherTools"), requests: rest, colour: OTHER_COLOUR }] : []),
  ];
  return (
    <>
      <span class="dnet-share" aria-hidden="true">
        {parts.map((x) => (
          <i key={x.key} style={{ flexGrow: x.requests, background: x.colour }} />
        ))}
      </span>
      <span class="dnet-shares">
        {parts.map((x) => (
          <span key={x.key} class="dnet-share-name">
            <i style={{ background: x.colour }} />
            <span>{x.name}</span>
            <b class="b-num">{count(x.requests)}</b>
          </span>
        ))}
      </span>
    </>
  );
}

function ComputerCard(props: { computer: Computer; top: number }) {
  const { computer: c } = props;
  const problem = problemText(c);
  const running = c.traffic?.running.length ?? 0;
  const requests = c.traffic?.requests ?? 0;
  return (
    <>
      <span class="dnet-icon" data-state={c.state} data-running={running > 0 ? "" : undefined}>
        <Icon name={c.isHome ? "home" : "computer"} size={18} />
        <span class="dnet-state" />
      </span>
      <span class="dnet-who">
        <span class="dnet-name">
          <strong title={c.shown}>{c.shown}</strong>
          {c.isHome && <span class="dnet-tag">{t("home")}</span>}
          {c.here && !c.isHome && <HereTag />}
        </span>
        <span class="dnet-line">
          {problem && c.state !== "offline" ? (
            <Problem computer={c} />
          ) : (
            <span class="dnet-muted">
              <StateLine computer={c} />
              {c.state === "online" && c.outdated && ` · ${t("outdated")}`}
            </span>
          )}
        </span>
      </span>
      <span class="dnet-doing">
        {requests > 0 ? (
          <Doing computer={c} />
        ) : c.traffic && c.state === "online" ? (
          <span class="dnet-muted">{t("noRequests")}</span>
        ) : c.isHome && !c.traffic ? (
          <span class="dnet-muted">{t("keepsSignIns")}</span>
        ) : null}
      </span>
      {c.traffic && requests > 0 && <Hours hourly={c.traffic.hourly} top={props.top} />}
      <span class="dnet-figure">
        {c.traffic && (requests > 0 || running > 0) && (
          <>
            <strong>{count(requests)}</strong>
            <span class={running > 0 ? "dnet-running" : "dnet-muted"}>
              {running > 0 ? t("running", { count: running }) : t("day")}
            </span>
          </>
        )}
      </span>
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

export function nextSpot(ids: readonly string[], current: string, key: string): string | undefined {
  const at = ids.indexOf(current);
  switch (key) {
    case "ArrowDown":
    case "ArrowRight":
      return ids[at + 1];
    case "ArrowUp":
    case "ArrowLeft":
      return at > 0 ? ids[at - 1] : undefined;
    case "Home":
      return ids[0];
    case "End":
      return ids.at(-1);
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
  const [focus, setFocus] = useState<string>();
  const keysId = useId();
  const here = useHere();
  const joined = useJoined(network.computers);
  const { shown, rest } = busiest(network.computers, pick);
  const more = rest.length > 0 ? { traffic: groupTraffic(rest) } : undefined;
  const rows = more ? [...shown, more] : shown;
  const onAdd = props.alone ? props.onAdd : undefined;
  const narrow = width < NARROW;
  const heights = [...rows.map((c) => c.traffic?.requests ?? 0), ...(onAdd ? [0] : [])].map((requests) =>
    narrow ? (requests > 0 ? ROW_NARROW : ROW_NARROW_IDLE) : ROW,
  );
  const shape = mapShape(heights);
  const top = Math.max(1, ...rows.flatMap((c) => c.traffic?.hourly ?? []));
  const provider = pickedProvider(pick);
  const uses = (c: Pick<Computer, "traffic">) =>
    provider === undefined || flowsOf(c).some((f) => f.provider === provider);
  const spots = [
    ...shown.map((c) => c.id),
    ...(more ? [MORE] : []),
    ...(onAdd ? [ADD] : []),
    ...network.providers.map((n) => providerPick(n.id)),
  ];
  const tabStop = [focus, pick, spots[0]].find((id) => id !== undefined && spots.includes(id));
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
  const place = (i: number) => ({
    height: `${heights[i] ?? ROW}px`,
    marginInlineStart: i > 0 ? `${MAP_INDENT}px` : undefined,
  });
  const live = shape.branches.flatMap((b) => {
    const c = shown[b.index];
    return (c?.traffic?.running ?? []).slice(0, DOTS_MOST).map((r, i) => (
      <span
        key={`${c?.id}:${r.id}`}
        class="dnet-dot"
        style={{
          offsetPath: `path("${b.path}")`,
          background: r.provider ? providerColour(r.provider) : undefined,
          animationDelay: `${i * -0.7}s`,
        }}
      />
    ));
  });
  return (
    // biome-ignore lint/a11y/useSemanticElements: a fieldset groups a form's fields; this groups the map's buttons
    <div
      ref={box}
      class="dnet"
      data-part="devices-map"
      data-size={narrow ? "narrow" : width < MEDIUM ? "medium" : "wide"}
      role="group"
      aria-label={t("map")}
      aria-describedby={keysId}
      onKeyDown={onKeyDown}
    >
      <p class="sr-only" id={keysId}>
        {t("keys")}
      </p>
      <div class="dnet-tree" style={{ gap: `${MAP_GAP}px` }}>
        <svg class="dnet-wires" width={MAP_INDENT} height={shape.height} aria-hidden="true">
          {shape.branches.map((b) => {
            const c = shown[b.index];
            return (
              <path
                key={c?.id ?? b.index}
                class="dnet-branch"
                data-state={c?.state ?? "online"}
                data-joined={c && joined(c.id) ? "" : undefined}
                pathLength={c && joined(c.id) ? 1 : undefined}
                d={b.path}
              />
            );
          })}
        </svg>
        <div class="dnet-dots" aria-hidden="true">
          {live}
        </div>
        {shown.map((c, i) => (
          <button
            key={c.id}
            class="dnet-computer"
            data-state={c.state}
            data-dim={uses(c) ? undefined : ""}
            data-joined={joined(c.id) ? "" : undefined}
            aria-label={aboutComputer(c, here)}
            style={place(i)}
            {...node(c.id)}
          >
            <ComputerCard computer={c} top={top} />
          </button>
        ))}
        {more && (
          <button class="dnet-computer dnet-more" style={place(shown.length)} {...node(MORE, props.onMore)}>
            <span class="dnet-icon">
              <Icon name="devices" size={18} />
            </span>
            <span class="dnet-who">
              <span class="dnet-name">
                <strong>{t("more", { count: rest.length })}</strong>
              </span>
              <span class="dnet-line">
                <span class="dnet-muted">{t("moreIn")}</span>
              </span>
            </span>
            <span class="dnet-doing">{more.traffic.requests > 0 && <Doing computer={more} />}</span>
            {more.traffic.requests > 0 && <Hours hourly={more.traffic.hourly} top={top} />}
            <span class="dnet-figure">
              <strong>{count(more.traffic.requests)}</strong>
              <span class="dnet-muted">{t("day")}</span>
            </span>
          </button>
        )}
        {onAdd && (
          <button class="dnet-computer dnet-add" style={place(rows.length)} {...node(ADD, onAdd)}>
            <span class="dnet-icon">
              <Icon name="plus" size={18} />
            </span>
            <span class="dnet-who">
              <span class="dnet-name">
                <strong>{t("addFirst")}</strong>
              </span>
              <span class="dnet-line">
                <span class="dnet-muted">{t("addAbout")}</span>
              </span>
            </span>
          </button>
        )}
      </div>
      {network.providers.length > 0 && (
        <div class="dnet-services">
          <span class="dnet-muted">{t("services")}</span>
          {network.providers.map((n) => {
            const requests = rows.reduce(
              (sum, c) => sum + (flowsOf(c).find((f) => f.provider === n.id)?.requests ?? 0),
              0,
            );
            return (
              <button
                key={n.id}
                class="dnet-service"
                aria-label={`${t("provider", { name: providerName(n.id), accounts: providerAccounts(n) })}. ${t("aboutRequests", { count: requests })}`}
                {...node(providerPick(n.id))}
              >
                <ProviderMark extension={n.id} size="small" />
                <span>{providerName(n.id)}</span>
                {requests > 0 && <b class="b-num">{count(requests)}</b>}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
