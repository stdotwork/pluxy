import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import { useWidth } from "./frame";
import { type Box, bracket, curve, portsOn, stackedY } from "./scale";

export interface FlowNode {
  id: string;
  height: number;
  body: ComponentChildren;
  label?: string;
  href?: string;
  title?: string;
  quiet?: boolean;
  attrs?: Readonly<Record<`data-${string}`, string | undefined>>;
  onOpen?: (el: HTMLElement) => void;
}

export interface FlowColumn {
  name: string;
  share: number;
  narrow?: number;
  nodes: readonly FlowNode[];
}

export interface FlowLink {
  id: string;
  from: string;
  to: string;
  value: number;
  colour: string;
  live?: number;
  note?: string;
  lights?: readonly string[];
}

const NARROW = 560;
const NODE_GAP = 8;
const DOTS = 3;
const RUN_MS = 1800;
const THIN = 1.5;
const THICK = 9;

export function flowBoxes(
  columns: readonly FlowColumn[],
  width: number,
): { boxes: Map<string, Box>; height: number } {
  const height = Math.max(
    0,
    ...columns.map(
      (c) => c.nodes.reduce((sum, n) => sum + n.height, 0) + NODE_GAP * Math.max(0, c.nodes.length - 1),
    ),
  );
  const boxes = new Map<string, Box>();
  const shareOf = (c: FlowColumn) => (width < NARROW ? (c.narrow ?? c.share) : c.share);
  const free = 1 - columns.reduce((sum, c) => sum + shareOf(c), 0);
  const between = columns.length > 1 ? (free * width) / (columns.length - 1) : 0;
  let x = 0;
  for (const column of columns) {
    const heights = column.nodes.map((n) => n.height);
    const tops = stackedY(heights, NODE_GAP, height);
    for (const [i, node] of column.nodes.entries())
      boxes.set(node.id, { x, y: tops[i] ?? 0, width: shareOf(column) * width, height: node.height });
    x += shareOf(column) * width + between;
  }
  return { boxes, height };
}

export interface FlowPath {
  link: FlowLink;
  d: string;
  width: number;
}

export function flowPaths(links: readonly FlowLink[], boxes: ReadonlyMap<string, Box>): FlowPath[] {
  const all = links.filter((l) => boxes.has(l.from) && boxes.has(l.to));
  const beside = (l: FlowLink) => boxes.get(l.from)?.x === boxes.get(l.to)?.x;
  const known = all.filter((l) => !beside(l));
  const top = Math.max(1, ...known.map((l) => l.value));
  const portsAt = new Map<string, number>();
  const end = (side: "from" | "to") => {
    const other = side === "from" ? "to" : "from";
    const byNode = new Map<string, FlowLink[]>();
    for (const l of known) byNode.set(l[side], [...(byNode.get(l[side]) ?? []), l]);
    for (const [id, list] of byNode) {
      const box = boxes.get(id);
      if (!box) continue;
      const sorted = [...list].sort((a, b) => (boxes.get(a[other])?.y ?? 0) - (boxes.get(b[other])?.y ?? 0));
      const ports = portsOn(box, sorted.length);
      for (const [i, l] of sorted.entries()) portsAt.set(`${side}:${l.id}`, ports[i] ?? box.y);
    }
  };
  end("from");
  end("to");
  return all.flatMap((link) => {
    const from = boxes.get(link.from);
    const to = boxes.get(link.to);
    if (!from || !to) return [];
    if (beside(link)) return [{ link, width: THIN, d: bracket(from, to) }];
    const width = link.value > 0 ? THIN + (THICK - THIN) * Math.sqrt(link.value / top) : THIN;
    const d = curve(
      { x: from.x + from.width, y: portsAt.get(`from:${link.id}`) ?? from.y },
      { x: to.x, y: portsAt.get(`to:${link.id}`) ?? to.y },
    );
    return [{ link, width, d }];
  });
}

export function Flow(props: { label: string; columns: readonly FlowColumn[]; links: readonly FlowLink[] }) {
  const [box, width] = useWidth(900);
  const [near, setNear] = useState<string>();
  const { boxes, height } = flowBoxes(props.columns, width);
  const paths = flowPaths(props.links, boxes);
  const lit = (l: FlowLink) =>
    near === undefined || l.from === near || l.to === near || (l.lights?.includes(near) ?? false);
  const notes = props.links.filter((l) => l.note);
  return (
    <div class="ch-flow" data-part="chart-flow">
      <div class="ch-flow-box" ref={box} style={{ height: `${height}px` }}>
        <svg
          viewBox={`0 0 ${width} ${Math.max(1, height)}`}
          width={width}
          height={height}
          aria-hidden="true"
          focusable="false"
        >
          {paths.map(({ link, d, width: thick }) => (
            <path
              key={link.id}
              class="ch-flow-link"
              d={d}
              style={{ "--ch-colour": link.colour, strokeWidth: `${thick}px` }}
              data-idle={link.value === 0 && !link.live ? "" : undefined}
              data-live={link.live ? "" : undefined}
              data-dim={lit(link) ? undefined : ""}
            />
          ))}
        </svg>
        {paths.flatMap(({ link, d }) =>
          Array.from({ length: Math.min(DOTS, link.live ?? 0) }, (_, i) => (
            <i
              key={`${link.id}:${i}`}
              class="ch-flow-dot"
              aria-hidden="true"
              style={{
                "--ch-colour": link.colour,
                offsetPath: `path("${d}")`,
                animationDelay: `${(-i * RUN_MS) / Math.min(DOTS, link.live ?? 1)}ms`,
                animationDuration: `${RUN_MS}ms`,
              }}
            />
          )),
        )}
        {props.columns.map((column) => (
          <ul key={column.name} aria-label={column.name}>
            {column.nodes.map((node) => {
              const at = boxes.get(node.id);
              const near = {
                onPointerEnter: () => setNear(node.id),
                onPointerLeave: () => setNear(undefined),
                onFocus: () => setNear(node.id),
                onBlur: () => setNear(undefined),
              };
              return (
                <li
                  key={node.id}
                  class="ch-flow-node"
                  data-quiet={node.quiet ? "" : undefined}
                  style={
                    at && {
                      left: `${at.x}px`,
                      top: `${at.y}px`,
                      width: `${at.width}px`,
                      height: `${at.height}px`,
                    }
                  }
                >
                  {node.href ? (
                    <a
                      href={node.href}
                      aria-label={node.label}
                      title={node.title}
                      data-flow={node.id}
                      {...node.attrs}
                      onClick={(e) => node.onOpen?.(e.currentTarget)}
                      {...near}
                    >
                      {node.body}
                    </a>
                  ) : (
                    <div title={node.title} data-flow={node.id} {...node.attrs} {...near}>
                      {node.body}
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        ))}
      </div>
      {notes.length > 0 && (
        <ul class="sr-only" aria-label={props.label}>
          {notes.map((l) => (
            <li key={l.id}>{l.note}</li>
          ))}
        </ul>
      )}
    </div>
  );
}
