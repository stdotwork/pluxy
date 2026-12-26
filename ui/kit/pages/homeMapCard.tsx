import type { ComponentChildren } from "preact";
import { useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import type { ActiveRequest } from "../api";
import type { LinkStatus } from "../api/devices";
import type { SetupClient } from "../api/setup";
import { BrandMark } from "../brand";
import { Flow, type FlowColumn, type FlowLink, type FlowNode, OTHER_COLOUR, useColours } from "../charts";
import { DEVICES_ADDRESS } from "../homeLink";
import { Icon } from "../icons";
import { meterTone, useThresholds } from "../meter";
import { ProviderMark, providerName } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useCoreEvents } from "../ui";
import { providerAccountsHash } from "./accounts.helpers";
import { shownNames } from "./computers";
import type { Counts, ProviderGlance, Verdict, VerdictKind } from "./home.helpers";
import {
  type Carried,
  HERE,
  type HomeMap,
  type MapComputer,
  type MapProvider,
  type MapTool,
  MORE,
  OTHER_TOOLS,
  shortened,
  TOOLS_SHOWN,
} from "./homeMap";
import { keepHomePlace, leaveHomeAt } from "./homeVisit";
import { finishedEvent } from "./requestsLive";
import { ServingWords } from "./servingWords";
import { ToolMark, toolHref } from "./tools";

const t = strings("home.map", {
  title: "Right now",
  running: { one: "1 request running", other: "{count} requests running" },
  idle: "Nothing is running",
  tools: "Your tools",
  computers: "Computers",
  providers: "Your AI services",
  here: "This computer",
  linkedTo: "Linked to {home}",
  requests: "{count} today",
  none: "None today",
  ready: { one: "1 account ready", other: "{count} accounts ready" },
  waiting: "{count} waiting",
  needs: { one: "1 needs you", other: "{count} need you" },
  offline: "Offline",
  otherTools: "Other",
  moreTools: { one: "1 more tool", other: "{count} more tools" },
  moreComputers: { one: "1 more computer", other: "{count} more computers" },
  moreProviders: { one: "1 more", other: "{count} more" },
  connect: "Connect a tool",
  connectNote: "So its requests go through pluxy",
  found: "Found here",
  signIn: "Sign in",
  otherServices: "Other AI services",
  runningIn: "{count} running",
  carried: "{from} to {to}: {count} today",
  hint: "Each line is one tool's requests today, wider for more. Dots are requests running now.",
  left: "{name}: {left}% left",
  notKnown: "{name}: quota not known",
});

export const LINGER_MS = 1_600;
const PIPS = 12;

export function useJustFinished(): Carried[] {
  const [recent, setRecent] = useState<{ id: number; at: Carried }[]>([]);
  const timers = useRef(new Set<ReturnType<typeof setTimeout>>());
  const next = useRef(0);
  useEffect(
    () => () => {
      for (const timer of timers.current) clearTimeout(timer);
    },
    [],
  );
  useCoreEvents(["request.finished"], (signal) => {
    if (signal.kind !== "event" || document.visibilityState !== "visible") return;
    const event = finishedEvent(signal.event);
    if (!event || event.package) return;
    const id = next.current++;
    const { key_id, provider, device, label } = event;
    setRecent((had) => [...had, { id, at: { key_id, provider, device, label } }]);
    const timer = setTimeout(() => {
      timers.current.delete(timer);
      setRecent((had) => had.filter((x) => x.id !== id));
    }, LINGER_MS);
    timers.current.add(timer);
  });
  return recent.map((x) => x.at);
}

const requestsWord = (n: number) => (n === 0 ? t("none") : t("requests", { count: n.toLocaleString() }));

const requestsHref = (by: Record<string, string>) => {
  const query = new URLSearchParams(by).toString();
  return query ? `#/requests?${query}` : "#/requests";
};

function Node(props: {
  mark?: ComponentChildren;
  name: string;
  note?: ComponentChildren;
  running?: number;
  end?: ComponentChildren;
}) {
  return (
    <span class="hm-node" data-live={props.running ? "" : undefined}>
      {props.mark}
      <span class="hm-text">
        <span class="hm-name" title={props.name}>
          {props.name}
        </span>
        {props.note && <span class="hm-note">{props.note}</span>}
      </span>
      {props.end}
    </span>
  );
}

function Pips(props: { glance: ProviderGlance }) {
  const thresholds = useThresholds();
  const seats = props.glance.members.map((m) => {
    const lefts = props.glance.pools
      .flatMap((pool) => pool.windows)
      .flatMap((w) => w.members.filter((x) => x.id === m.account.id && x.usedPercent !== undefined))
      .map((x) => 100 - (x.usedPercent ?? 0));
    const left =
      m.condition.group === "waiting" ? 0 : lefts.length > 0 && !m.unchecked ? Math.min(...lefts) : undefined;
    return { id: m.account.id, name: m.name, left };
  });
  if (seats.length === 0) return null;
  return (
    <span class="hm-pips" aria-hidden="true">
      {seats.slice(0, PIPS).map((s) => (
        <i
          key={s.id}
          data-tone={s.left === undefined ? "unread" : (meterTone(s.left, thresholds) ?? "ok")}
          title={
            s.left === undefined
              ? t("notKnown", { name: s.name })
              : t("left", { name: s.name, left: Math.round(s.left) })
          }
        >
          <b style={{ height: `${s.left ?? 0}%` }} />
        </i>
      ))}
    </span>
  );
}

export interface MapStart {
  extension?: string;
  name: string;
  href: string;
}

export function HomeStartMap(props: { tools: readonly SetupClient[]; starts: readonly MapStart[] }) {
  const found = shortened(props.tools, TOOLS_SHOWN).shown;
  const tools: FlowNode[] =
    found.length > 0
      ? found.map((c) => ({
          id: toolNode(c.id),
          height: NODE,
          quiet: true,
          href: toolHref(c.id),
          body: <Node mark={<ToolMark id={c.id} name={c.name} />} name={c.name} note={t("found")} />,
        }))
      : [connectNode()];
  const starts: FlowNode[] = props.starts.map((x) => ({
    id: providerNode(x.extension ?? MORE),
    height: NODE,
    href: x.href,
    attrs: { "data-part": "home-start", "data-extension": x.extension },
    body: (
      <Node
        mark={x.extension ? <ProviderMark extension={x.extension} /> : <PlusMark />}
        name={x.name}
        note={x.extension ? t("signIn") : t("otherServices")}
      />
    ),
  }));
  const here = computerNode(HERE);
  const idle = { value: 0, colour: OTHER_COLOUR };
  return (
    <Flow
      label={t("title")}
      columns={[
        { ...COLUMNS.tools, name: t("tools"), nodes: tools },
        {
          ...COLUMNS.computers,
          name: t("computers"),
          nodes: [{ id: here, height: NODE * 2, body: <Node mark={<HereMark />} name={t("here")} /> }],
        },
        { ...COLUMNS.providers, name: t("providers"), nodes: starts },
      ]}
      links={[
        ...tools.map((x) => ({ ...idle, id: x.id, from: x.id, to: here })),
        ...starts.map((x) => ({ ...idle, id: x.id, from: here, to: x.id })),
      ]}
    />
  );
}

const COLUMNS = {
  tools: { share: 0.24, narrow: 0.41 },
  computers: { share: 0.19, narrow: 0.11 },
  providers: { share: 0.31, narrow: 0.42 },
};

const PlusMark = () => (
  <span class="hm-add" aria-hidden="true">
    <Icon name="plus" size={14} />
  </span>
);

const HereMark = () => (
  <span class="hm-brand" aria-hidden="true">
    <BrandMark />
  </span>
);

const connectNode = (): FlowNode => ({
  id: toolNode("connect"),
  height: NODE,
  quiet: true,
  href: "#/tools",
  body: <Node mark={<PlusMark />} name={t("connect")} note={t("connectNote")} />,
});

const NODE = 44;
const COUNTED: readonly VerdictKind[] = ["needs-you", "waiting", "provider-out", "nothing-serving"];
const toolNode = (id: string) => `tool:${id}`;
const computerNode = (id: string) => `computer:${id}`;
export const providerNode = (id: string) => `provider:${id}`;

export function HomeMapCard(props: {
  map: HomeMap;
  running: readonly ActiveRequest[];
  verdict: Verdict;
  counts: Counts;
  link?: LinkStatus;
  now: number;
}) {
  const p = usePrivacy();
  const colours = useColours();
  const box = useRef<HTMLElement>(null);
  useLayoutEffect(() => (box.current ? keepHomePlace(box.current) : undefined), []);
  const { map, now } = props;
  const nameOfTool = (tool: MapTool) => (tool.name ? p.id(tool.name) : t("otherTools"));
  const colourOf = (id: string | undefined) =>
    id === undefined || id === MORE || id === OTHER_TOOLS ? OTHER_COLOUR : colours("tool", id);

  const tools: FlowNode[] = map.tools.shown.map((tool) => ({
    id: toolNode(tool.id),
    height: NODE,
    quiet: tool.requests === 0 && tool.running === 0,
    href:
      tool.requests === 0 && tool.client
        ? toolHref(tool.client)
        : requestsHref(tool.keys.length === 1 && tool.keys[0] ? { key: tool.keys[0] } : {}),
    attrs: { "data-part": "home-tool" },
    body: (
      <Node
        mark={
          tool.labelled && !p.on ? (
            <ToolMark id={tool.client ?? tool.id} name={nameOfTool(tool)} />
          ) : (
            <span class="hm-key" aria-hidden="true">
              <Icon name="key" size={14} />
            </span>
          )
        }
        name={nameOfTool(tool)}
        note={tool.running > 0 ? t("runningIn", { count: tool.running }) : requestsWord(tool.requests)}
        running={tool.running}
      />
    ),
  }));
  if (map.tools.rest.length > 0)
    tools.push({
      id: toolNode(MORE),
      height: NODE,
      href: "#/usage",
      body: (
        <Node
          name={t("moreTools", { count: map.tools.rest.length })}
          note={requestsWord(map.tools.rest.reduce((sum, x) => sum + x.requests, 0))}
        />
      ),
    });
  const start = map.tools.shown.length === 0 ? connectNode() : undefined;
  if (start) tools.push(start);

  const alone = map.computers.shown.length === 1;
  const home = props.link?.state === "linked" ? props.link.home?.name : undefined;
  const computerNames = shownNames(
    map.computers.shown.map((c) => ({ id: c.id, name: c.name ?? c.id })),
    p,
  );
  const computerName = (c: MapComputer) =>
    c.id === HERE ? t("here") : (computerNames.get(c.id) ?? p.id(c.name ?? c.id));
  const computers: FlowNode[] = map.computers.shown.map((c) => ({
    id: computerNode(c.id),
    height: alone ? NODE * 2 : NODE,
    quiet: !c.online,
    href: c.id === HERE ? (home ? DEVICES_ADDRESS : undefined) : requestsHref({ device: c.id }),
    attrs: { "data-part": "home-computer", "data-computer": c.id },
    body: (
      <Node
        mark={
          c.id === HERE ? (
            <HereMark />
          ) : (
            <span class="hm-brand" aria-hidden="true">
              <Icon name="devices" size={16} />
            </span>
          )
        }
        name={computerName(c)}
        note={
          c.running > 0
            ? t("runningIn", { count: c.running })
            : !c.online
              ? t("offline")
              : home && c.id === HERE
                ? t("linkedTo", { home: p.id(home) })
                : requestsWord(c.requests)
        }
        running={c.running}
      />
    ),
  }));
  if (map.computers.rest.length > 0)
    computers.push({
      id: computerNode(MORE),
      height: NODE,
      href: DEVICES_ADDRESS,
      body: <Node name={t("moreComputers", { count: map.computers.rest.length })} />,
    });

  const nameOfProvider = (x: MapProvider) => x.glance?.provider.name ?? providerName(x.extension);
  const providers: FlowNode[] = map.providers.shown.map((x) => ({
    id: providerNode(x.extension),
    height: NODE,
    quiet: x.glance?.state === "off",
    href: providerAccountsHash(x.extension),
    attrs: {
      "data-part": "home-provider",
      "data-provider": x.extension,
      "data-state": x.glance?.state,
    },
    onOpen: (el) => leaveHomeAt(el, x.extension),
    body: (
      <Node
        mark={<ProviderMark extension={x.extension} />}
        name={nameOfProvider(x)}
        note={x.glance ? <ServingWords glance={x.glance} now={now} /> : requestsWord(x.requests)}
        running={x.running}
        end={x.glance && <Pips glance={x.glance} />}
      />
    ),
  }));
  if (map.providers.rest.length > 0)
    providers.push({
      id: providerNode(MORE),
      height: NODE,
      href: "#/accounts",
      body: (
        <Node
          name={t("moreProviders", { count: map.providers.rest.length })}
          note={map.providers.rest.map(nameOfProvider).join(", ")}
        />
      ),
    });

  const names = new Map<string, string>([
    ...map.tools.shown.map((x) => [toolNode(x.id), nameOfTool(x)] as const),
    ...map.computers.shown.map((x) => [computerNode(x.id), computerName(x)] as const),
    ...map.providers.shown.map((x) => [providerNode(x.extension), nameOfProvider(x)] as const),
  ]);
  const order = new Map([...map.tools.shown.map((x) => x.id), MORE].map((id, i) => [id, i]));
  const strands = [...map.strands].sort(
    (a, b) => (order.get(a.tool ?? "") ?? order.size) - (order.get(b.tool ?? "") ?? order.size),
  );
  const intake = new Map<string, FlowLink & { lights: string[] }>();
  const outlet: FlowLink[] = [];
  for (const s of strands) {
    const computer = computerNode(s.computer);
    if (s.tool !== undefined) {
      const id = `${s.tool} ${s.computer}`;
      const had = intake.get(id) ?? {
        id,
        from: toolNode(s.tool),
        to: computer,
        value: 0,
        live: 0,
        colour: colourOf(s.tool),
        lights: [],
      };
      if (s.provider) had.lights.push(providerNode(s.provider));
      intake.set(id, { ...had, value: had.value + s.requests, live: (had.live ?? 0) + s.running });
    }
    if (!s.provider || (s.requests === 0 && s.running === 0 && s.tool !== undefined)) continue;
    const to = providerNode(s.provider);
    const from = s.tool && names.get(toolNode(s.tool));
    const name = names.get(to);
    outlet.push({
      id: `${s.tool ?? ""} ${s.computer} ${s.provider}`,
      from: computer,
      to,
      value: s.requests,
      live: s.running,
      colour: colourOf(s.tool),
      ...(s.tool ? { lights: [toolNode(s.tool)] } : {}),
      ...(from && name && s.requests > 0
        ? { note: t("carried", { from, to: name, count: s.requests.toLocaleString() }) }
        : {}),
    });
  }

  const quiet = { value: 0, colour: OTHER_COLOUR };
  const kin: FlowLink[] = map.computers.shown
    .filter((c) => c.id !== HERE)
    .map((c) => ({
      id: `kin ${c.id}`,
      from: computerNode(HERE),
      to: computerNode(c.id),
      ...quiet,
    }));
  if (start) kin.push({ id: start.id, from: start.id, to: computerNode(HERE), ...quiet });

  const { serving, waiting, needs } = props.counts;
  const headline = COUNTED.includes(props.verdict.kind)
    ? [
        t("ready", { count: serving }),
        waiting > 0 && t("waiting", { count: waiting }),
        needs > 0 && t("needs", { count: needs }),
      ]
        .filter(Boolean)
        .join(", ")
    : props.verdict.headline;
  const columns: FlowColumn[] = [
    { name: t("tools"), ...COLUMNS.tools, nodes: tools },
    { name: t("computers"), ...COLUMNS.computers, nodes: computers },
    { name: t("providers"), ...COLUMNS.providers, nodes: providers },
  ];
  return (
    <section class="home-map" data-part="home-map" aria-label={t("title")} ref={box}>
      <header class="hm-head">
        <span class="hm-verdict" data-tone={props.verdict.tone} data-verdict={props.verdict.kind}>
          <i aria-hidden="true" />
          <span>
            <strong>{headline}</strong>
            {props.verdict.kind === "unchecked" && ` ${props.verdict.note}`}
          </span>
        </span>
        <a class="home-section-link" href="#/requests" data-live={props.running.length > 0 ? "" : undefined}>
          {props.running.length > 0 ? t("running", { count: props.running.length }) : t("idle")}
          <Icon name="chevron" size={12} />
        </a>
      </header>
      <Flow label={t("title")} columns={columns} links={[...kin, ...intake.values(), ...outlet]} />
      {map.strands.some((s) => s.requests > 0 || s.running > 0) && <p class="hm-hint">{t("hint")}</p>}
    </section>
  );
}
