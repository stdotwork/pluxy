import type { ComponentChildren, RefObject } from "preact";
import { useEffect, useRef, useState } from "preact/hooks";
import { Button } from "../base";
import { strings } from "../strings";
import { TableFrame } from "../ui";

const t = strings("charts.frame", {
  showNumbers: "Show the numbers",
  hideNumbers: "Hide the numbers",
  total: "Total",
  only: "Show only {name}",
});

export interface Series {
  id: string;
  name: string;
  colour: string;
}

export function useWidth(initial: number, least = 0): [RefObject<HTMLDivElement | null>, number] {
  const box = useRef<HTMLDivElement>(null);
  const [width, setWidth] = useState(initial);
  useEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const seen = new ResizeObserver(() => {
      const now = Math.round(el.clientWidth);
      if (now > 0) setWidth(Math.max(least, now));
    });
    seen.observe(el);
    return () => seen.disconnect();
  }, [least]);
  return [box, width];
}

export interface TipRow {
  id: string;
  name: string;
  value: string;
  colour?: string;
  strong?: boolean;
}

export function IncompleteKey({ label }: { label: string }) {
  return (
    <span class="ch-legend-item">
      <i class="ch-incomplete-key" aria-hidden="true" />
      {label}
    </span>
  );
}

export function ChartTip(props: {
  title: string;
  rows: readonly TipRow[];
  x: number;
  y?: number;
  width: number;
}) {
  const side = props.x > props.width / 2 ? "left" : "right";
  const offset = side === "left" ? props.width - props.x : props.x;
  return (
    <div
      class="ch-tip"
      role="tooltip"
      data-side={side}
      style={{
        [side === "left" ? "right" : "left"]: `clamp(0px, ${offset}px, 100% - var(--tip-min))`,
        top: `${props.y ?? 0}px`,
      }}
    >
      <p class="ch-tip-title">{props.title}</p>
      <dl class="ch-tip-rows">
        {props.rows.map((row) => (
          <div key={row.id} data-strong={row.strong ? "" : undefined}>
            <dt>
              {row.colour && <i class="ch-key" style={{ "--ch-colour": row.colour }} />}
              {row.name}
            </dt>
            <dd>{row.value}</dd>
          </div>
        ))}
      </dl>
    </div>
  );
}

export function ChartLegend(props: {
  series: readonly Series[];
  onHover?: (id?: string) => void;
  onPick?: (id: string) => void;
  canPick?: (id: string) => boolean;
  extra?: ComponentChildren;
}) {
  const { onHover, onPick } = props;
  return (
    <ul class="ch-legend">
      {props.series.map((s) => {
        const body = (
          <>
            <i class="ch-swatch" style={{ "--ch-colour": s.colour }} />
            <span>{s.name}</span>
          </>
        );
        const hover = onHover && {
          onPointerEnter: () => onHover(s.id),
          onPointerLeave: () => onHover(undefined),
          onFocus: () => onHover(s.id),
          onBlur: () => onHover(undefined),
        };
        return (
          <li key={s.id}>
            {onPick && (props.canPick?.(s.id) ?? true) ? (
              <button
                type="button"
                class="ch-legend-item"
                title={t("only", { name: s.name })}
                onClick={() => onPick(s.id)}
                {...hover}
              >
                {body}
              </button>
            ) : (
              <span class="ch-legend-item" {...hover}>
                {body}
              </span>
            )}
          </li>
        );
      })}
      {props.extra && <li>{props.extra}</li>}
    </ul>
  );
}

export interface NumbersRow {
  key: string;
  name: string;
  href?: string;
  cells: readonly string[];
}

export function useNumbers(): { shown: boolean; toggle: ComponentChildren } {
  const [shown, setShown] = useState(false);
  return {
    shown,
    toggle: (
      <Button variant="ghost" size="small" icon="list" onClick={() => setShown(!shown)}>
        {shown ? t("hideNumbers") : t("showNumbers")}
      </Button>
    ),
  };
}

export function Numbers(props: { head: string; columns: readonly string[]; rows: readonly NumbersRow[] }) {
  return (
    <TableFrame>
      <table class="table" data-part="chart-numbers">
        <thead>
          <tr>
            <th scope="col">{props.head}</th>
            {props.columns.map((name) => (
              <th scope="col" class="num" key={name}>
                {name}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {props.rows.map((row) => (
            <tr key={row.key}>
              <th scope="row">{row.href ? <a href={row.href}>{row.name}</a> : row.name}</th>
              {row.cells.map((cell, i) => (
                <td class="num" key={props.columns[i]}>
                  {cell}
                </td>
              ))}
            </tr>
          ))}
        </tbody>
      </table>
    </TableFrame>
  );
}

export const totalWord = () => t("total");
