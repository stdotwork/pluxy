import { useEffect, useId, useMemo, useRef, useState } from "preact/hooks";
import type { ChartData } from "../api/pieces";
import { Button, SegmentedControl } from "../base";
import { strings } from "../strings";
import { formatTime } from "../time";
import { TableFrame } from "../ui";
import {
  defaultRange,
  envelope,
  nearest,
  type Point,
  type Range,
  rangeStart,
  rangesFor,
  segments,
  ticks,
  times,
  valueAt,
} from "./timeChart.helpers";

const t = strings("extensions.timeChart", {
  range: "Range",
  h24: "24 hours",
  d7: "7 days",
  d30: "30 days",
  all: "All",
  at: "{time}: {values}",
  latest: "Latest, {time}: {values}",
  value: "{label} {value}",
  noValue: "{label} no reading",
  showNumbers: "Show the numbers",
  hideNumbers: "Hide the numbers",
  time: "Time",
  keys: "Use the arrow keys to move through the readings.",
});

const DEFAULT_W = 600;
const MIN_W = 280;
const H = 180;
const TOP = 10;
const BOTTOM = 22;
const RIGHT = 8;
const LABEL_CHAR_W = 7;
const COLUMN_PX = 3;

const rangeLabel = (r: Range) =>
  r === "24h" ? t("h24") : r === "7d" ? t("d7") : r === "30d" ? t("d30") : t("all");

const number = (n: number) => n.toLocaleString(undefined, { maximumFractionDigits: 1 });

const whenText = (at: number) => `${formatTime(at * 1000, "day")}, ${formatTime(at * 1000, "clock")}`;

const pointsText = (points: readonly Point[]) =>
  points.map(([px, py]) => `${px.toFixed(1)},${py.toFixed(1)}`).join(" ");

export function TimeChart(props: { data: ChartData; title: string; now: number }) {
  const { data } = props;
  const series = useMemo(
    () => data.series.map((s) => ({ label: s.label, points: [...s.points].sort((a, b) => a[0] - b[0]) })),
    [data],
  );
  const runs = useMemo(() => series.map((s) => segments(s.points)), [series]);
  const unit = data.unit ?? "";
  const percent = unit === "%";
  const withUnit = (v: number) => (percent ? `${number(v)}%` : unit ? `${number(v)} ${unit}` : number(v));
  const all = series.flatMap((s) => s.points);
  const first = Math.min(...all.map((p) => p[0]));
  const newest = Math.max(...all.map((p) => p[0]));
  const end = Math.max(props.now / 1000, newest);
  const ranges = rangesFor(first, end);
  const [picked, setPicked] = useState<Range | undefined>(undefined);
  const range = picked !== undefined && ranges.includes(picked) ? picked : defaultRange(ranges, newest, end);
  const from = rangeStart(range, first, end);
  const span = Math.max(1, end - from);

  const box = useRef<HTMLDivElement>(null);
  const [W, setW] = useState(DEFAULT_W);
  useEffect(() => {
    const el = box.current;
    if (!el || typeof ResizeObserver === "undefined") return;
    const seen = new ResizeObserver(() => {
      const width = Math.round(el.clientWidth);
      if (width > 0) setW(Math.max(MIN_W, width));
    });
    seen.observe(el);
    return () => seen.disconnect();
  }, []);

  const visible = series.flatMap((s) => s.points.filter((p) => p[0] >= from && p[0] <= end));
  const top = percent ? 100 : Math.max(1, ...visible.map((p) => p[1]));
  const topText = withUnit(top);
  const left = Math.max(30, topText.length * LABEL_CHAR_W + 6);
  const plotW = W - left - RIGHT;
  const plotH = H - TOP - BOTTOM;
  const x = (at: number) => left + ((at - from) / span) * plotW;
  const column = span / Math.max(1, Math.floor(plotW / COLUMN_PX));
  const y = (v: number) => TOP + plotH - (Math.min(top, Math.max(0, v)) / top) * plotH;

  const stops = useMemo(
    () =>
      times(
        series.map((s) => s.points),
        from,
        end,
      ),
    [series, from, end],
  );
  const [shown, setShown] = useState<number>();
  const [touched, setTouched] = useState(false);
  const [numbers, setNumbers] = useState(false);
  const [spoken, setSpoken] = useState("");
  const active = shown !== undefined && stops.includes(shown) ? shown : undefined;

  const valuesAt = (at: number) =>
    series
      .map((s, i) => {
        const v = valueAt(runs[i] ?? [], at);
        return v === undefined
          ? t("noValue", { label: s.label })
          : t("value", { label: s.label, value: withUnit(v) });
      })
      .join(", ");
  const latest = stops.at(-1);
  const summary =
    latest === undefined
      ? ""
      : t("latest", {
          time: whenText(latest),
          values: series
            .map((s) => {
              const last = s.points.at(-1);
              return last
                ? t("value", { label: s.label, value: withUnit(last[1]) })
                : t("noValue", { label: s.label });
            })
            .join(", "),
        });
  const readout =
    active === undefined ? summary : t("at", { time: whenText(active), values: valuesAt(active) });

  const show = (at: number | undefined, speak: boolean) => {
    setShown(at);
    if (speak && at !== undefined) setSpoken(t("at", { time: whenText(at), values: valuesAt(at) }));
  };
  const inspect = (svg: SVGSVGElement, clientX: number) => {
    const rect = svg.getBoundingClientRect();
    if (!rect.width) return;
    const px = ((clientX - rect.left) / rect.width) * W;
    show(nearest(stops, from + ((px - left) / plotW) * span), false);
  };
  const step = (by: number | "first" | "last") => {
    if (stops.length === 0) return;
    const i = active === undefined ? stops.length - 1 : stops.indexOf(active);
    const to =
      by === "first" ? 0 : by === "last" ? stops.length - 1 : Math.max(0, Math.min(stops.length - 1, i + by));
    show(stops[to], true);
  };
  const clip = `pc-time-clip${useId()}`;
  const table = useMemo(
    () =>
      numbers ? (
        <TableFrame>
          <table class="table" data-part="time-chart-numbers">
            <thead>
              <tr>
                <th scope="col">{t("time")}</th>
                {series.map((s) => (
                  <th key={s.label} scope="col" class="num">
                    {s.label}
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {[...stops].reverse().map((at) => (
                <tr key={at}>
                  <th scope="row">{whenText(at)}</th>
                  {series.map((s, i) => {
                    const v = valueAt(runs[i] ?? [], at);
                    return (
                      <td key={s.label} class="num">
                        {v === undefined ? "—" : withUnit(v)}
                      </td>
                    );
                  })}
                </tr>
              ))}
            </tbody>
          </table>
        </TableFrame>
      ) : null,
    [numbers, series, runs, stops, unit],
  );

  return (
    <div class="pc-time" data-part="time-chart" data-range={range ?? "all"}>
      {range !== undefined && (
        <div class="pc-time-head">
          <SegmentedControl
            label={t("range")}
            value={range}
            choices={ranges.map((r) => ({ value: r, label: rangeLabel(r) }))}
            onChange={(v) => {
              setPicked(v);
              setShown(undefined);
            }}
          />
        </div>
      )}
      <div class="pc-time-box" ref={box}>
        {/* biome-ignore lint/a11y/useSemanticElements: an SVG cannot be a fieldset; the group names the whole chart */}
        <svg
          viewBox={`0 0 ${W} ${H}`}
          width={W}
          height={H}
          role="group"
          aria-label={`${props.title}. ${summary} ${t("keys")}`}
          tabindex={0}
          onPointerMove={(e) => {
            if (e.pointerType === "touch") return;
            setTouched(false);
            inspect(e.currentTarget, e.clientX);
          }}
          onPointerDown={(e) => {
            setTouched(e.pointerType === "touch");
            e.currentTarget.focus({ preventScroll: true });
            inspect(e.currentTarget, e.clientX);
          }}
          onFocus={() => setShown((at) => at ?? latest)}
          onPointerLeave={(e) => {
            if (e.pointerType !== "touch") setShown(undefined);
          }}
          onBlur={() => {
            setShown(undefined);
            setTouched(false);
          }}
          onKeyDown={(e) => {
            if (e.key === "Escape") {
              setShown(undefined);
              return;
            }
            const by =
              e.key === "ArrowRight"
                ? 1
                : e.key === "ArrowLeft"
                  ? -1
                  : e.key === "Home"
                    ? "first"
                    : e.key === "End"
                      ? "last"
                      : undefined;
            if (by === undefined) return;
            e.preventDefault();
            setTouched(false);
            step(by);
          }}
        >
          <defs>
            <clipPath id={clip}>
              <rect x={left} y={0} width={plotW} height={H - BOTTOM + 1} />
            </clipPath>
          </defs>
          <line class="pc-time-grid" x1={left} x2={W - RIGHT} y1={y(top)} y2={y(top)} />
          <line
            class="pc-time-grid pc-time-grid-mid"
            x1={left}
            x2={W - RIGHT}
            y1={y(top / 2)}
            y2={y(top / 2)}
          />
          <line class="pc-time-axis" x1={left} x2={W - RIGHT} y1={y(0)} y2={y(0)} />
          <text class="pc-time-label" x={left - 6} y={y(top)} text-anchor="end" dominant-baseline="middle">
            {topText}
          </text>
          <text class="pc-time-label" x={left - 6} y={y(0)} text-anchor="end" dominant-baseline="middle">
            {withUnit(0)}
          </text>
          {ticks(from, end).map((tick) => {
            const tx = x(tick.at);
            const label = formatTime(tick.at * 1000, tick.style);
            const half = (label.length * LABEL_CHAR_W) / 2;
            if (tx - half < left - 4 || tx + half > W) return null;
            return (
              <g key={tick.at}>
                <line class="pc-time-tick" x1={tx} x2={tx} y1={y(0)} y2={y(0) + 4} />
                <text class="pc-time-label" x={tx} y={H - 6} text-anchor="middle">
                  {label}
                </text>
              </g>
            );
          })}
          <g clip-path={`url(#${clip})`}>
            {series.map((s, i) => (
              <g
                key={s.label}
                class="pc-time-series"
                style={{ "--pc-key": `var(--px-color-chart-${i + 1})` }}
              >
                {(runs[i] ?? []).map((run) => {
                  const firstPoint = run[0];
                  const lastPoint = run.at(-1);
                  if (!firstPoint || !lastPoint || lastPoint[0] < from) return null;
                  const placed = envelope(run, from, column).map(([at, v]): Point => [x(at), y(v)]);
                  if (placed.length === 1) {
                    const [px, py] = placed[0] ?? [0, 0];
                    return <circle key={firstPoint[0]} class="pc-time-dot" cx={px} cy={py} r={2.5} />;
                  }
                  return (
                    <g key={firstPoint[0]}>
                      {data.kind === "area" && (
                        <polygon
                          class="pc-time-area"
                          points={`${x(firstPoint[0])},${y(0)} ${pointsText(placed)} ${x(lastPoint[0])},${y(0)}`}
                        />
                      )}
                      <polyline class="pc-time-line" points={pointsText(placed)} />
                    </g>
                  );
                })}
              </g>
            ))}
          </g>
          {active !== undefined && (
            <g class="pc-time-cursor">
              <line class="pc-time-crosshair" x1={x(active)} x2={x(active)} y1={TOP} y2={y(0)} />
              {series.map((s, i) => {
                const v = valueAt(runs[i] ?? [], active);
                if (v === undefined) return null;
                return (
                  <circle
                    key={s.label}
                    class="pc-time-marker"
                    style={{ "--pc-key": `var(--px-color-chart-${i + 1})` }}
                    cx={x(active)}
                    cy={y(v)}
                    r={4}
                  />
                );
              })}
            </g>
          )}
        </svg>
        {active !== undefined && !touched && (
          <div
            class="chart-tooltip"
            role="tooltip"
            data-left={x(active) > W / 2 ? "" : undefined}
            style={{ "--chart-cursor": `${(x(active) / W) * 100}%` }}
          >
            {readout}
          </div>
        )}
        <p class="sr-only" aria-live="polite">
          {spoken}
        </p>
      </div>
      <p class="pc-time-readout" aria-hidden="true">
        {readout}
      </p>
      <div class="pc-time-foot">
        {series.length > 1 && (
          <p class="pc-time-legend">
            {series.map((s, i) => (
              <span key={s.label}>
                <i
                  class="pc-time-swatch"
                  style={{ "--pc-key": `var(--px-color-chart-${i + 1})` }}
                  aria-hidden="true"
                />
                {s.label}
              </span>
            ))}
          </p>
        )}
        <Button variant="ghost" size="small" onClick={() => setNumbers(!numbers)}>
          {numbers ? t("hideNumbers") : t("showNumbers")}
        </Button>
      </div>
      {table}
    </div>
  );
}
