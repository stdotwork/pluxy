import type { ComponentChildren } from "preact";
import type { SetupClient } from "../api/setup";
import { useMedia } from "../appFrame";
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
  found: "Found here",
  signIn: "Sign in",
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
  const phone = useMedia("(max-width: 760px)");
  const tools: FlowNode[] = props.tools.slice(0, TOOLS_SHOWN).map((c) => ({
    id: toolNode(c.id),
    height: NODE,
    quiet: true,
    href: toolHref(c.id),
    body: <Node mark={<ToolMark id={c.id} name={c.name} />} name={c.name} note={t("found")} />,
  }));
  const starts: FlowNode[] = props.starts.map((x) => ({
    id: providerNode(x.extension ?? MORE),
    height: NODE,
    href: x.href,
    attrs: { "data-part": "home-start", "data-extension": x.extension },
    body: (
      <Node
        mark={x.extension ? <ProviderMark extension={x.extension} /> : <PlusMark />}
        name={x.name}
        note={x.extension && t("signIn")}
      />
    ),
  }));
  if (phone || !starts.length) {
    return (
      <>
        {choices(t("providers"), starts)}
        {choices(t("tools"), tools)}
      </>
    );
  }
  if (!tools.length) tools.push(connectNode());
  const idle = { value: 0, colour: OTHER_COLOUR };
  return (
    <Flow
      label={t("title")}
      columns={[
        { share: 0.29, name: t("tools"), nodes: tools },
        {
          share: 0.25,
          name: t("computers"),
          nodes: [{ id: HERE, height: NODE * 2, body: <Node mark={<HereMark />} name={t("here")} /> }],
        },
        { share: 0.31, name: t("providers"), nodes: starts },
      ]}
      links={[
        ...tools.map((x) => ({ ...idle, id: x.id, from: x.id, to: HERE })),
        ...starts.map((x) => ({ ...idle, id: x.id, from: HERE, to: x.id })),
      ]}
    />
  );
}

function choices(label: string, nodes: FlowNode[]) {
  if (!nodes.length) return null;
  return (
    <ul class="hm-choices" aria-label={label}>
      {nodes.map((node) => (
        <li key={node.id}>
          <a href={node.href} {...node.attrs}>
            {node.body}
          </a>
        </li>
      ))}
    </ul>
  );
}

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
  body: <Node mark={<PlusMark />} name={t("connect")} />,
});
