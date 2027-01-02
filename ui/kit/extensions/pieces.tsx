import type {
  Annotation,
  ChartData,
  ChartSeries,
  ListItem,
  MeterItem,
  Piece,
  PieceData,
  PieceShape,
  PieceTone,
  StatData,
} from "../api/pieces";
import { resetText } from "../base";
import { Icon, type IconName } from "../icons";
import { strings } from "../strings";
import { formatTime } from "../time";
import { extensionHref } from "./links";
import { TimeChart } from "./timeChart";

const t = strings("extensions.pieces", {
  from: "From {name}",
  bad: "This card got data it can't show.",
  badHelp: "pluxy left the card out and kept the page working. For the extension's author: {reason}",
  badShort: "{name} couldn't show this card.",
  badWhy: "See why",
  failed: "pluxy could not read this piece: {reason}",
  stale: "Showing the last reading. {reason}",
  used: "{n}% used",
  usedOf: "{used} of {limit}",
  pooled: "Each account reporting a limit counts equally in the average. Times show the next reset.",
  noQuota: "No quota readings yet.",
  checkAccounts: "Check accounts",
  nothing: "Nothing to show yet.",
  chartLabel: "{title}: {series}",
  chartSeries: "{label}, {n} points, last {last}",
});

function sentence(text: string): string {
  const trimmed = text.trim();
  return trimmed === "" || /[.!?…]$/.test(trimmed) ? trimmed : `${trimmed}.`;
}

const TONES: readonly PieceTone[] = ["neutral", "good", "warn", "bad", "info"];

const isObject = (v: unknown): v is Record<string, unknown> =>
  typeof v === "object" && v !== null && !Array.isArray(v);
const isNumber = (v: unknown): v is number => typeof v === "number" && Number.isFinite(v);
const isText = (v: unknown): v is string => typeof v === "string";
const optional = <T,>(v: unknown, is: (x: unknown) => x is T): v is T | undefined => v === undefined || is(v);
const isTone = (v: unknown): v is PieceTone => TONES.some((x) => x === v);

function isStat(v: unknown): v is StatData {
  return (
    isObject(v) &&
    isNumber(v.value) &&
    isText(v.label) &&
    optional(v.unit, isText) &&
    optional(v.delta, isNumber) &&
    optional(v.tone, isTone)
  );
}

function isMeter(v: unknown): v is MeterItem {
  return (
    isObject(v) &&
    isText(v.label) &&
    optional(v.used_percent, isNumber) &&
    optional(v.used, isNumber) &&
    optional(v.limit, isNumber) &&
    optional(v.unit, isText) &&
    optional(v.resets_at, isNumber) &&
    optional(v.tone, isTone)
  );
}

function isListItem(v: unknown): v is ListItem {
  return (
    isObject(v) &&
    isText(v.title) &&
    optional(v.detail, isText) &&
    optional(v.badge, isText) &&
    optional(v.tone, isTone) &&
    optional(v.href, (h): h is string => isText(h) && h.startsWith("#/"))
  );
}

function isSeries(v: unknown): v is ChartSeries {
  return (
    isObject(v) &&
    isText(v.label) &&
    Array.isArray(v.points) &&
    v.points.every((p) => Array.isArray(p) && p.length === 2 && isNumber(p[0]) && isNumber(p[1]))
  );
}

function isChart(v: unknown): v is ChartData {
  return (
    isObject(v) &&
    (v.kind === "line" || v.kind === "bar" || v.kind === "area") &&
    optional(v.unit, isText) &&
    Array.isArray(v.series) &&
    v.series.length > 0 &&
    v.series.every(isSeries)
  );
}

function isAnnotation(v: unknown): v is Annotation {
  return isObject(v) && isText(v.label) && isText(v.value) && optional(v.tone, isTone);
}

function itemsOf<T>(v: unknown, is: (x: unknown) => x is T): T[] | undefined {
  if (!isObject(v) || !Array.isArray(v.items)) return undefined;
  const items: unknown[] = v.items;
  return items.every(is) ? items.filter(is) : undefined;
}

export function pieceData(piece: Pick<Piece, "shape" | "data">): PieceData | undefined {
  const { data } = piece;
  switch (piece.shape) {
    case "stat":
      return isStat(data) ? { shape: "stat", data } : undefined;
    case "meters": {
      const items = itemsOf(data, isMeter);
      return items ? { shape: "meters", data: { items } } : undefined;
    }
    case "list": {
      const items = itemsOf(data, isListItem);
      return items ? { shape: "list", data: { items } } : undefined;
    }
    case "chart":
      return isChart(data) ? { shape: "chart", data } : undefined;
    case "annotations": {
      const items = itemsOf(data, isAnnotation);
      return items ? { shape: "annotations", data: { items } } : undefined;
    }
    default: {
      const _exhaustive: never = piece.shape;
      return _exhaustive;
    }
  }
}

const number = (n: number) => n.toLocaleString(undefined, { maximumFractionDigits: 2 });

function toneAttr(tone?: PieceTone): string | undefined {
  return tone && tone !== "neutral" ? tone : undefined;
}

function Stat(props: { data: StatData }) {
  const { data } = props;
  return (
    <div class="pc-stat" data-tone={toneAttr(data.tone)}>
      <span class="pc-stat-value">
        <span class="pc-stat-number">{number(data.value)}</span>
        {data.unit && <span class="pc-stat-unit">{data.unit}</span>}
        {data.delta !== undefined && data.delta !== 0 && (
          <span class="pc-stat-delta">
            {data.delta > 0 ? "+" : ""}
            {number(data.delta)}
          </span>
        )}
      </span>
      <span class="pc-stat-label">{data.label}</span>
    </div>
  );
}

function meterShare(m: MeterItem): number | undefined {
  if (m.used_percent !== undefined) return m.used_percent;
  if (m.used !== undefined && m.limit !== undefined && m.limit > 0) return (m.used / m.limit) * 100;
  return undefined;
}

function meterText(m: MeterItem): string {
  if (m.used !== undefined && m.limit !== undefined) {
    const unit = m.unit ? ` ${m.unit}` : "";
    return t("usedOf", { used: number(m.used), limit: `${number(m.limit)}${unit}` });
  }
  return t("used", { n: Math.round(m.used_percent ?? 0) });
}

function Meters(props: { items: MeterItem[]; now: number }) {
  if (props.items.length === 0) return <p class="pc-nothing">{t("nothing")}</p>;
  return (
    <ul class="pc-meters">
      {props.items.map((m, i) => {
        const share = Math.min(100, Math.max(0, meterShare(m) ?? 0));
        return (
          <li key={`${m.label}-${i}`} class="pc-meter" data-tone={toneAttr(m.tone)}>
            <span class="pc-meter-label">{m.label}</span>
            <span class="pc-meter-value">{meterText(m)}</span>
            {/* biome-ignore lint/a11y/useSemanticElements: custom fill keeps theme styling consistent in browser and native webviews */}
            <span
              class="pc-meter-track"
              role="meter"
              aria-label={m.label}
              aria-valuemin={0}
              aria-valuemax={100}
              aria-valuenow={Math.round(share)}
              aria-valuetext={meterText(m)}
            >
              <span class="pc-meter-fill" style={{ inlineSize: `${share}%` }} />
            </span>
            {m.resets_at !== undefined && m.resets_at > 0 && (
              <span class="pc-meter-reset">{resetText(m.resets_at * 1000, props.now)}</span>
            )}
          </li>
        );
      })}
    </ul>
  );
}

function List(props: { items: ListItem[] }) {
  if (props.items.length === 0) return <p class="pc-nothing">{t("nothing")}</p>;
  return (
    <ul class="pc-list">
      {props.items.map((it, i) => (
        <li key={`${it.title}-${i}`} class="pc-list-item" data-tone={toneAttr(it.tone)}>
          <span class="pc-list-dot" aria-hidden="true" />
          <span class="pc-list-text">
            {it.href ? (
              <a class="pc-list-title" href={it.href}>
                {it.title}
              </a>
            ) : (
              <span class="pc-list-title">{it.title}</span>
            )}
            {it.detail && <span class="pc-list-detail">{it.detail}</span>}
          </span>
          {it.badge && <span class="pc-list-badge">{it.badge}</span>}
        </li>
      ))}
    </ul>
  );
}

const CHART_W = 320;
const CHART_H = 96;

function dayText(seconds: number): string {
  return formatTime(seconds * 1000, "date");
}

const MAX_COLUMNS = 14;
const WEEKDAY_COLUMNS = 7;

function columnDay(seconds: number, count: number): string {
  const at = new Date(seconds * 1000);
  return formatTime(at, count <= WEEKDAY_COLUMNS ? "weekday" : "dayOfMonth");
}

function ChartKeys(props: { series: ChartData["series"] }) {
  if (props.series.length < 2) return null;
  return (
    <span class="pc-chart-keys">
      {props.series.map((s, i) => (
        <span key={s.label} class="pc-chart-key" style={{ "--pc-key": `var(--px-color-chart-${i + 1})` }}>
          {s.label}
        </span>
      ))}
    </span>
  );
}

function Columns(props: { data: ChartData; times: number[]; label: string; unit: string }) {
  const { data, times, unit } = props;
  const valueAt = (i: number, at: number) => data.series[i]?.points.find((p) => p[0] === at)?.[1] ?? 0;
  const top = Math.max(0, ...data.series.flatMap((s) => s.points.map((p) => p[1])));
  const single = data.series.length === 1;
  return (
    <figure class="pc-chart" data-kind="columns">
      <div class="pc-cols" role="img" aria-label={props.label}>
        {times.map((at) => (
          <div
            key={at}
            class="pc-col"
            title={`${dayText(at)}: ${data.series.map((_, i) => `${number(valueAt(i, at))}${unit}`).join(", ")}`}
          >
            {single && <span class="pc-col-value">{number(valueAt(0, at))}</span>}
            <span class="pc-col-bars">
              {data.series.map((s, i) => {
                const v = Math.max(0, valueAt(i, at));
                return (
                  <span
                    key={s.label}
                    class="pc-col-bar"
                    data-zero={v === 0 ? "" : undefined}
                    style={{
                      height: `${top > 0 ? (v / top) * 100 : 0}%`,
                      "--pc-key": `var(--px-color-chart-${i + 1})`,
                    }}
                  />
                );
              })}
            </span>
            <span class="pc-col-day">{columnDay(at, times.length)}</span>
          </div>
        ))}
      </div>
      {!single && (
        <figcaption class="pc-chart-axis">
          <ChartKeys series={data.series} />
        </figcaption>
      )}
    </figure>
  );
}

function Chart(props: { data: ChartData; title: string; now: number }) {
  const { data } = props;
  const points = data.series.flatMap((s) => s.points);
  if (points.length === 0) return <p class="pc-nothing">{t("nothing")}</p>;
  if (data.kind !== "bar") return <TimeChart data={data} title={props.title} now={props.now} />;
  const times = points.map((p) => p[0]);
  const t0 = Math.min(...times);
  const t1 = Math.max(...times);
  const top = Math.max(0, ...points.map((p) => p[1]));
  const span = t1 - t0 || 1;
  const x = (at: number) => (t1 === t0 ? CHART_W / 2 : ((at - t0) / span) * CHART_W);
  const y = (v: number) => CHART_H - (top > 0 ? (Math.max(0, v) / top) * CHART_H : 0);
  const unit = data.unit ? ` ${data.unit}` : "";
  const label = t("chartLabel", {
    title: props.title,
    series: data.series
      .map((s) =>
        t("chartSeries", {
          label: s.label,
          n: s.points.length,
          last: `${number(s.points.at(-1)?.[1] ?? 0)}${unit}`,
        }),
      )
      .join("; "),
  });
  const columns = [...new Set(times)].sort((a, b) => a - b);
  if (columns.length <= MAX_COLUMNS) {
    return <Columns data={data} times={columns} label={label} unit={unit} />;
  }
  const slots = Math.max(...data.series.map((s) => s.points.length));
  const barW = Math.max(2, CHART_W / Math.max(1, slots) / (data.series.length + 0.6));
  return (
    <figure class="pc-chart" data-kind={data.kind}>
      <svg
        viewBox={`-6 -4 ${CHART_W + 12} ${CHART_H + 8}`}
        role="img"
        aria-label={label}
        preserveAspectRatio="none"
      >
        <line class="pc-chart-base" x1={-6} x2={CHART_W + 6} y1={CHART_H} y2={CHART_H} />
        {data.series.map((s, i) => (
          <g key={s.label} style={{ fill: `var(--px-color-chart-${i + 1})` }}>
            {s.points.map(([at, v]) => (
              <rect
                key={at}
                x={x(at) - (barW * data.series.length) / 2 + i * barW}
                y={y(v)}
                width={barW * 0.85}
                height={CHART_H - y(v)}
                rx={1.5}
              >
                <title>{`${dayText(at)}: ${number(v)}${unit}`}</title>
              </rect>
            ))}
          </g>
        ))}
      </svg>
      <figcaption class="pc-chart-axis">
        <span>{dayText(t0)}</span>
        <ChartKeys series={data.series} />
        <span>{dayText(t1)}</span>
      </figcaption>
    </figure>
  );
}

function Annotations(props: { items: Annotation[] }) {
  if (props.items.length === 0) return <p class="pc-nothing">{t("nothing")}</p>;
  return (
    <dl class="pc-notes">
      {props.items.map((a, i) => (
        <div key={`${a.label}-${i}`} class="pc-note" data-tone={toneAttr(a.tone)}>
          <dt>{a.label}</dt>
          <dd>{a.value}</dd>
        </div>
      ))}
    </dl>
  );
}

function Body(props: { data: PieceData; title: string; now: number }) {
  const { data } = props;
  switch (data.shape) {
    case "stat":
      return <Stat data={data.data} />;
    case "meters":
      return <Meters items={data.data.items} now={props.now} />;
    case "list":
      return <List items={data.data.items} />;
    case "chart":
      return <Chart data={data.data} title={props.title} now={props.now} />;
    case "annotations":
      return <Annotations items={data.data.items} />;
    default: {
      const _exhaustive: never = data;
      return _exhaustive;
    }
  }
}

type View =
  | { kind: "ok"; data: PieceData; note?: string }
  | { kind: "bad"; reason: string }
  | { kind: "failed"; reason: string };

function viewOf(piece: Piece): View {
  if (piece.bad !== undefined) return { kind: "bad", reason: piece.bad };
  const data = piece.data === undefined ? undefined : pieceData(piece);
  if (piece.data !== undefined && data === undefined)
    return { kind: "bad", reason: `the data is not a ${piece.shape}` };
  if (data)
    return { kind: "ok", data, note: piece.error && t("stale", { reason: sentence(piece.error.message) }) };
  return { kind: "failed", reason: piece.error?.message ?? "" };
}

const PIECE_ICONS: Record<PieceShape, IconName> = {
  stat: "activity",
  meters: "gauge",
  list: "list",
  chart: "usage",
  annotations: "file",
};

export function PieceCard(props: {
  piece: Piece;
  now: number;
  showPackage?: boolean;
  detail?: boolean;
  home?: boolean;
}) {
  const { piece } = props;
  const view = viewOf(piece);
  const pooled =
    view.kind === "ok" && piece.source === "quota.pool" && view.data.shape === "meters"
      ? view.data.data.items
      : undefined;
  const showFrom =
    props.showPackage !== false && piece.package_title !== "" && piece.package_title !== piece.title;
  const linkToPackage = props.home && !props.detail && view.kind !== "bad";
  const title = (
    <h3 class="pc-title">
      {linkToPackage ? (
        <a href={extensionHref(piece.package)} class="pc-title-link">
          {piece.title}
          <Icon name="arrowUpRight" size={13} />
        </a>
      ) : (
        piece.title
      )}
    </h3>
  );
  const from = showFrom && <span class="pc-from">{t("from", { name: piece.package_title })}</span>;
  return (
    <article
      class="pc"
      data-part="piece"
      data-piece={`${piece.package}/${piece.id}`}
      data-shape={piece.shape}
      data-state={view.kind}
      aria-label={piece.title}
    >
      <header class="pc-head">
        {props.home ? (
          <>
            <span class="pc-mark" aria-hidden="true">
              <Icon name={view.kind === "ok" ? PIECE_ICONS[piece.shape] : "alert"} size={16} />
            </span>
            <div class="pc-identity">
              {title}
              {from}
            </div>
          </>
        ) : (
          <>
            {title}
            {from}
          </>
        )}
      </header>
      {pooled && pooled.length > 0 && <p class="pc-note-line">{t("pooled")}</p>}
      {view.kind === "ok" &&
        (pooled?.length === 0 ? (
          <p class="pc-nothing">
            {t("noQuota")} <a href="#/accounts">{t("checkAccounts")}</a>
          </p>
        ) : (
          <Body data={view.data} title={piece.title} now={props.now} />
        ))}
      {view.kind === "ok" && view.note && <p class="pc-note-line">{view.note}</p>}
      {view.kind === "bad" &&
        (props.detail ? (
          <div class="pc-problem" data-part="piece-bad" data-detail="">
            <p class="pc-problem-title">{t("bad")}</p>
            <p class="pc-problem-line">{t("badHelp", { reason: sentence(view.reason) })}</p>
          </div>
        ) : (
          <div class="pc-problem" data-part="piece-bad">
            <p class="pc-problem-line">
              {t("badShort", { name: piece.package_title || piece.package })}{" "}
              <a href={extensionHref(piece.package)}>{t("badWhy")}</a>
            </p>
          </div>
        ))}
      {view.kind === "failed" && (
        <div class="pc-problem" data-part="piece-failed">
          <p class="pc-problem-line">{t("failed", { reason: sentence(view.reason) })}</p>
        </div>
      )}
    </article>
  );
}
