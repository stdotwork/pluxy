import type { ComponentChildren } from "preact";
import type { SetupClient } from "../api/setup";
import { BrandMark } from "../brand";
import { Flow, type FlowNode, OTHER_COLOUR } from "../charts";
import { Icon } from "../icons";
import { ProviderMark } from "../parts";
import { strings } from "../strings";
import { ToolMark, toolHref } from "./toolMark";

const t = strings("home.start", {
  title: "How requests will travel",
  tools: "Your tools",
  computers: "Computers",
  providers: "Your AI services",
  here: "This computer",
  connect: "Connect a tool",
  connectNote: "So its requests go through pluxy",
  found: "Found here",
  signIn: "Sign in",
  otherServices: "Other AI services",
});

const NODE = 44;
const TOOLS_SHOWN = 5;
const HERE = "computer:here";
const MORE = "more";
const toolNode = (id: string) => `tool:${id}`;
const providerNode = (id: string) => `provider:${id}`;

function Node(props: { mark?: ComponentChildren; name: string; note?: ComponentChildren }) {
  return (
    <span class="hm-node">
      {props.mark}
      <span class="hm-text">
        <span class="hm-name" title={props.name}>
          {props.name}
        </span>
        {props.note && <span class="hm-note">{props.note}</span>}
      </span>
    </span>
  );
}

export interface MapStart {
  extension?: string;
  name: string;
  href: string;
}

export function HomeStartMap(props: { tools: readonly SetupClient[]; starts: readonly MapStart[] }) {
  const found = props.tools.slice(0, TOOLS_SHOWN);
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
  const idle = { value: 0, colour: OTHER_COLOUR };
  return (
    <Flow
      label={t("title")}
      columns={[
        { ...COLUMNS.tools, name: t("tools"), nodes: tools },
        {
          ...COLUMNS.computers,
          name: t("computers"),
          nodes: [{ id: HERE, height: NODE * 2, body: <Node mark={<HereMark />} name={t("here")} /> }],
        },
        { ...COLUMNS.providers, name: t("providers"), nodes: starts },
      ]}
      links={[
        ...tools.map((x) => ({ ...idle, id: x.id, from: x.id, to: HERE })),
        ...starts.map((x) => ({ ...idle, id: x.id, from: HERE, to: x.id })),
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
