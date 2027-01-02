import { useEffect, useRef, useState } from "preact/hooks";
import { strings } from "../strings";
import {
  ChartLegend,
  ChartTip,
  IncompleteKey,
  Numbers,
  type Series,
  type TipRow,
  totalWord,
  useNumbers,
  useWidth,
} from "./frame";
import { columnPath, niceTop } from "./scale";

const t = strings("charts.bars", {
  column: "{name}: {total}",
  columnParts: "{name}: {total}. {parts}",
  part: "{name} {value}",
  before: "Previous period",
});

export interface BarColumn {
  key: string;
  name: string;
  tick?: string;
  values: readonly number[];
  incompleteTotal?: string;
  valueLabels?: readonly (string | undefined)[];
  before?: number;
  href?: string;
  picked?: boolean;
}

const DEFAULT_W = 720;
const TOP = 12;
const BOTTOM = 24;
const GAP = 2;
const MAX_BAR = 40;
const TICK_CHAR = 7;

const sum = (values: readonly number[]) => values.reduce((n, v) => n + v, 0);

const tickAt = (i: number, tick: string, slot: number, left: number, width: number) =>
  Math.min(left + (i + 0.5) * slot, width - (tick.length * TICK_CHAR) / 2);

function shownTicks(columns: readonly BarColumn[], slot: number, left: number, width: number): Set<number> {
  const out = new Set<number>();
  let end = Number.POSITIVE_INFINITY;
  for (let i = columns.length - 1; i >= 0; i--) {
    const tick = columns[i]?.tick;
    if (!tick) continue;
    const half = (tick.length * TICK_CHAR) / 2;
    const centre = tickAt(i, tick, slot, left, width);
    if (centre + half + 8 > end) continue;
    out.add(i);
    end = centre - half;
  }
  return out;
}

export function StackedBars(props: {
  label: string;
  step: string;
  series: readonly Series[];
  columns: readonly BarColumn[];
  format: (value: number) => string;
  axis?: (value: number) => string;
  whole?: boolean;
  height?: number;
  beforeName?: string;
  incompleteLabel?: string;
  onPick?: (id: string) => void;
  canPick?: (id: string) => boolean;
  partHref?: (column: number, id: string) => string | undefined;
}) {
  const { series, columns, format } = props;
  const H = props.height ?? 220;
  const axis = props.axis ?? format;
  const [box, W] = useWidth(DEFAULT_W, 200);
  const [hover, setHover] = useState<number>();
  const [focused, setFocused] = useState<number>();
  const [lit, setLit] = useState<string>();
  const last = Math.max(0, columns.length - 1);
  const [stop, setStop] = useState(last);
  useEffect(() => setStop((i) => Math.min(i, last)), [last]);
  const refs = useRef<(SVGGElement | null)[]>([]);
  const numbers = useNumbers();
  const compared = columns.some((c) => c.before !== undefined);
  const beforeName = props.beforeName ?? t("before");
  const top = niceTop(
    Math.max(0, ...columns.map((c) => Math.max(sum(c.values), c.before ?? 0))),
    2,
    props.whole ?? true,
  );
  const ticks = [top, top / 2, 0];
  const left = Math.max(...ticks.map((v) => axis(v).length)) * TICK_CHAR + 12;
  const slot = Math.max(1, (W - left) / Math.max(1, columns.length));
  const width = Math.max(2, Math.min(MAX_BAR, slot * 0.7));
  const y = (v: number) => TOP + (H - TOP - BOTTOM) * (1 - v / top);
  const marked = shownTicks(columns, slot, left, W);
  const at = hover ?? focused;
  const active = at === undefined ? undefined : columns[at];
  const rowsOf = (c: BarColumn): TipRow[] => [
    ...series
      .map((s, i) => ({
        id: s.id,
        name: s.name,
        colour: s.colour,
        raw: c.values[i] ?? 0,
        label: c.valueLabels?.[i],
      }))
      .filter((s) => s.raw > 0 || s.label)
      .sort((a, b) => b.raw - a.raw)
      .map((s) => ({ id: s.id, name: s.name, colour: s.colour, value: s.label ?? format(s.raw) })),
    { id: "total", name: totalWord(), value: c.incompleteTotal ?? format(sum(c.values)), strong: true },
    ...(c.before === undefined ? [] : [{ id: "before", name: beforeName, value: format(c.before) }]),
  ];
  const nameOf = (c: BarColumn) => {
    const parts = rowsOf(c).filter((r) => r.id !== "total");
    const total = c.incompleteTotal ?? format(sum(c.values));
    return parts.length === 0
      ? t("column", { name: c.name, total })
      : t("columnParts", {
          name: c.name,
          total,
          parts: parts.map((r) => t("part", { name: r.name, value: r.value })).join(", "),
        });
  };
  const move = (to: number) => {
    const i = Math.max(0, Math.min(last, to));
    setHover(undefined);
    refs.current[i]?.focus();
  };
  return (
    <div class="ch-bars" data-part="chart-bars">
      <div class="ch-box" ref={box}>
        {/* biome-ignore lint/a11y/useSemanticElements: an SVG cannot be a fieldset; the group names the whole chart */}
        <svg
          viewBox={`0 0 ${W} ${H}`}
          width={W}
          height={H}
          role="group"
          aria-label={props.label}
          onPointerLeave={() => setHover(undefined)}
        >
          {ticks.map((v) => (
            <g key={v}>
              <line class={v === 0 ? "ch-axis" : "ch-grid"} x1={left} x2={W} y1={y(v)} y2={y(v)} />
              <text class="ch-tick-value" x={left - 8} y={y(v)} text-anchor="end" dominant-baseline="middle">
                {axis(v)}
              </text>
            </g>
          ))}
          {columns.map((c, i) => {
            const x = left + i * slot + (slot - width) / 2;
            const topAt = c.values.reduce((at, v, n) => (v > 0 ? n : at), -1);
            let base = 0;
            return (
              // biome-ignore lint/a11y/noStaticElementInteractions: the rule reads only a literal role; this one is a link or an image
              <g
                key={c.key}
                class="ch-column"
                ref={(el) => {
                  refs.current[i] = el;
                }}
                role={c.href ? "link" : "img"}
                aria-label={nameOf(c)}
                tabindex={i === Math.min(stop, last) ? 0 : -1}
                data-active={at === i ? "" : undefined}
                data-picked={c.picked ? "" : undefined}
                aria-current={c.picked ? "true" : undefined}
                onPointerMove={() => setHover(i)}
                onFocus={() => {
                  setStop(i);
                  setFocused(i);
                }}
                onBlur={() => setFocused(undefined)}
                onClick={(e) => {
                  if (!c.href || e.detail === 0) return;
                  const id = e.target instanceof Element && e.target.getAttribute("data-series");
                  location.hash = (id && props.partHref?.(i, id)) || c.href;
                }}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && c.href) location.hash = c.href;
                  else if (e.key === "Escape") setFocused(undefined);
                  else if (e.key === "ArrowRight") move(i + 1);
                  else if (e.key === "ArrowLeft") move(i - 1);
                  else if (e.key === "Home") move(0);
                  else if (e.key === "End") move(last);
                  else return;
                  e.preventDefault();
                }}
              >
                <rect class="ch-hit" x={left + i * slot} y={0} width={slot} height={H - BOTTOM} rx={4} />
                {c.values.map((v, n) => {
                  const s = series[n];
                  if (!s || v <= 0) return null;
                  const bottom = y(base) - (base > 0 ? GAP : 0);
                  base += v;
                  return (
                    <path
                      key={s.id}
                      class="ch-mark"
                      data-dim={lit !== undefined && lit !== s.id ? "" : undefined}
                      style={{ "--ch-colour": s.colour }}
                      d={columnPath(x, width, Math.min(y(base), bottom - 1), bottom, n === topAt ? 4 : 0)}
                      data-series={s.id}
                    />
                  );
                })}
                {c.incompleteTotal && (
                  <circle
                    class="ch-incomplete"
                    cx={x + width / 2}
                    cy={y(base) - 6}
                    r={Math.min(3.5, slot * 0.35)}
                  />
                )}
                {c.before !== undefined && (
                  <line
                    class="ch-before"
                    x1={left + i * slot + 1}
                    x2={left + (i + 1) * slot - 1}
                    y1={y(c.before)}
                    y2={y(c.before)}
                  />
                )}
                {marked.has(i) && (
                  <text
                    class="ch-tick-value"
                    x={tickAt(i, c.tick ?? "", slot, left, W)}
                    y={H - 6}
                    text-anchor="middle"
                  >
                    {c.tick}
                  </text>
                )}
              </g>
            );
          })}
        </svg>
        {active && at !== undefined && (
          <ChartTip
            title={active.name}
            rows={rowsOf(active)}
            x={left + (at + 0.5) * slot + (left + (at + 0.5) * slot > W / 2 ? -1 : 1) * (width / 2 + 10)}
            width={W}
          />
        )}
      </div>
      <div class="ch-foot">
        <ChartLegend
          series={series}
          onHover={setLit}
          onPick={props.onPick}
          canPick={props.canPick}
          extra={
            props.incompleteLabel ? (
              <IncompleteKey label={props.incompleteLabel} />
            ) : (
              compared && (
                <span class="ch-legend-item">
                  <i class="ch-key" data-before="" />
                  {beforeName}
                </span>
              )
            )
          }
        />
        {numbers.toggle}
      </div>
      {numbers.shown && (
        <Numbers
          head={props.step}
          columns={[totalWord(), ...(compared ? [beforeName] : []), ...series.map((s) => s.name)]}
          rows={columns.map((c) => ({
            key: c.key,
            name: c.name,
            href: c.href,
            cells: [
              c.incompleteTotal ?? format(sum(c.values)),
              ...(compared ? [c.before === undefined ? "—" : format(c.before)] : []),
              ...series.map((_, i) => c.valueLabels?.[i] ?? format(c.values[i] ?? 0)),
            ],
          }))}
        />
      )}
    </div>
  );
}
