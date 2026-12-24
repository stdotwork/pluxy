import { useEffect, useRef, useState } from "preact/hooks";
import { Button } from "../base";
import { exactMoney, money } from "../parts/cost";
import { strings } from "../strings";
import { formatTime } from "../time";
import { TableFrame } from "../ui";
import { type Bar, shortCount, succeededPercent } from "./activity";

const t = strings("usage.chart", {
  succeeded: "Succeeded",
  failed: "Failed",
  tokensLegend: "Tokens",
  partRequests: "{requests} requests",
  partRequestsOne: "1 request",
  partFailed: "{failed} failed",
  partThrough: "{percent} went through",
  partOf: "of {requests} requests",
  partOfOne: "of 1 request",
  partNone: "no requests",
  partTokens: "{tokens} tokens",
  partCharged: "{charged} paid on API keys",
  partSubscription: "{subscription} covered by subscriptions",
  partNoPrice: "no price",
  sum: "{requests} requests {when}, {failed} failed",
  sumOne: "1 request {when}, {failed} failed",
  sumThrough: "{percent} went through {when}",
  sumTokens: "{tokens} tokens {when}",
  today: "Today",
  showNumbers: "Show the numbers",
  hideNumbers: "Hide the numbers",
  day: "Day",
  hour: "Hour",
  requests: "Requests",
  tokens: "Tokens",
  charged: "Paid on API keys",
  subscription: "Covered by subscriptions",
  sumSpend: "{charged} paid on API keys {when}, and {subscription} covered by your subscriptions",
  sumNoPrice: "pluxy knows no price for the models used {when}",
  noPrice: "No price",
});

export type Metric = "requests" | "through" | "tokens" | "spend";

const DEFAULT_W = 600;
const MIN_W = 200;
const H = 200;
const LEFT = 34;
const TOP = 14;
const BOTTOM = 22;

function column(x: number, width: number, top: number, bottom: number, round = true) {
  const r = round ? Math.min(2, width / 2, bottom - top) : 0;
  return `M${x},${bottom}V${top + r}q0,-${r} ${r},-${r}h${width - 2 * r}q${r},0 ${r},${r}V${bottom}Z`;
}

export const barName = (bar: Bar, unit: "hour" | "day") =>
  unit === "hour"
    ? `${formatTime(bar.start, "day")}, ${formatTime(bar.start, "clock")}`
    : formatTime(bar.start, "day");

type Outcome = "success" | "failure" | "charged" | "subscription";
type FigurePart = { text: string; mark?: Outcome };

export function barParts(bar: Bar, metric: Metric = "requests", noPrice = false): FigurePart[] {
  switch (metric) {
    case "spend":
      return noPrice
        ? [{ text: t("partNoPrice") }]
        : [
            { mark: "charged", text: t("partCharged", { charged: exactMoney(bar.cost) }) },
            {
              mark: "subscription",
              text: t("partSubscription", { subscription: exactMoney(bar.subscription) }),
            },
          ];
    case "tokens":
      return [{ mark: "success", text: t("partTokens", { tokens: bar.tokens.toLocaleString() }) }];
    case "through":
      if (bar.requests === 0) return [{ text: t("partNone") }];
      return [
        {
          mark: "success",
          text: t("partThrough", { percent: succeededPercent(bar.requests - bar.failed, bar.requests) }),
        },
        { text: bar.requests === 1 ? t("partOfOne") : t("partOf", { requests: bar.requests }) },
      ];
    case "requests":
      return [
        { text: bar.requests === 1 ? t("partRequestsOne") : t("partRequests", { requests: bar.requests }) },
        { mark: "failure", text: t("partFailed", { failed: bar.failed }) },
      ];
    default: {
      const exhaustive: never = metric;
      return exhaustive;
    }
  }
}

export const barFigures = (bar: Bar, unit: "hour" | "day", metric: Metric = "requests", noPrice = false) =>
  `${barName(bar, unit)}: ${barParts(bar, metric, noPrice)
    .map((part) => part.text)
    .join(", ")}`;

function Tip(props: { bar: Bar; unit: "hour" | "day"; metric: Metric; noPrice: boolean }) {
  return (
    <>
      <span class="chart-tip-day">
        {barName(props.bar, props.unit)}
        <span class="chart-tip-sep">: </span>
      </span>
      {barParts(props.bar, props.metric, props.noPrice).map((part, i) => (
        <span class="chart-tip-row" key={part.text}>
          {i > 0 && <span class="chart-tip-sep">, </span>}
          <i class="chart-swatch" data-outcome={part.mark} aria-hidden="true" />
          {part.text}
        </span>
      ))}
    </>
  );
}

export function barLabel(bar: Bar, index: number, count: number, unit: "hour" | "day"): string | undefined {
  const fromEnd = count - 1 - index;
  if (unit === "hour") return bar.start.getHours() % 6 === 0 ? formatTime(bar.start, "clock") : undefined;
  if (fromEnd === 0) return t("today");
  if (count <= 8) return fromEnd === 7 ? formatTime(bar.start, "date") : formatTime(bar.start, "weekday");
  return fromEnd % 7 === 0 ? formatTime(bar.start, "date") : undefined;
}

const LABEL_CHAR_W = 7;
const AXIS_CHAR_W = 7.5;
const LABEL_GAP = 12;

function axisLabels(bars: Bar[], unit: "hour" | "day", width: number, slot: number) {
  const labels = bars.map((bar, i) => {
    const text = barLabel(bar, i, bars.length, unit);
    if (!text) return undefined;
    const half = (text.length * LABEL_CHAR_W) / 2;
    const centre = width - (bars.length - i - 0.5) * slot;
    const x = Math.min(centre, width - half);
    return { text, x, left: x - half, right: x + half };
  });
  const last = labels.filter(Boolean).at(-1);
  let next = 0;
  return labels.map((label) => {
    if (!label || label.left < next) return undefined;
    if (last && label !== last && label.right + LABEL_GAP > last.left) return undefined;
    next = label.right + LABEL_GAP;
    return label;
  });
}

export function UsageChart(props: {
  bars: Bar[];
  unit: "hour" | "day";
  when: string;
  dayHref?: (day: Date) => string;
  metric?: Metric;
  noPrice?: boolean;
}) {
  const noPrice = props.noPrice ?? false;
  const hrefOf = (bar: Bar) => (bar.requests > 0 ? props.dayHref?.(bar.start) : undefined);
  const { bars, unit } = props;
  const metric = props.metric ?? "requests";
  const last = Math.max(0, bars.length - 1);
  const [hover, setHover] = useState<number>();
  const [focused, setFocused] = useState<number>();
  const [tapped, setTapped] = useState<number>();
  const shown = hover ?? tapped ?? focused;
  const [numbers, setNumbers] = useState(false);
  const [stop, setStop] = useState(last);
  const refs = useRef<(SVGGElement | null)[]>([]);
  const box = useRef<HTMLDivElement>(null);
  const [W, setW] = useState(DEFAULT_W);
  useEffect(() => {
    setStop((i) => Math.max(0, Math.min(i, last)));
  }, [last]);
  const tabStop = Math.max(0, Math.min(stop, last));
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
  const requests = bars.reduce((n, b) => n + b.requests, 0);
  const failed = bars.reduce((n, b) => n + b.failed, 0);
  const tokens = bars.reduce((n, b) => n + b.tokens, 0);
  const charged = bars.reduce((n, b) => n + b.cost, 0);
  const subscription = bars.reduce((n, b) => n + b.subscription, 0);
  const height = (b: Bar) =>
    metric === "tokens" ? b.tokens : metric === "spend" ? Math.max(b.cost, b.subscription) : b.requests;
  const peak =
    metric === "through"
      ? 1
      : metric === "spend"
        ? Math.max(...bars.map(height)) || 0.01
        : Math.max(1, ...bars.map(height));
  const plotH = H - TOP - BOTTOM;
  const y = (n: number) => TOP + plotH - (n / peak) * plotH;
  const sum =
    metric === "spend" && noPrice
      ? t("sumNoPrice", { when: props.when })
      : metric === "spend"
        ? t("sumSpend", { charged: money(charged), subscription: money(subscription), when: props.when })
        : metric === "tokens"
          ? t("sumTokens", { tokens: tokens.toLocaleString(), when: props.when })
          : metric === "through"
            ? t("sumThrough", {
                percent: requests === 0 ? "0%" : succeededPercent(requests - failed, requests),
                when: props.when,
              })
            : requests === 1
              ? t("sumOne", { when: props.when, failed })
              : t("sum", { requests, when: props.when, failed });
  const top =
    metric === "through"
      ? "100%"
      : metric === "tokens"
        ? shortCount(peak)
        : metric === "spend"
          ? noPrice
            ? "—"
            : money(peak)
          : peak.toLocaleString();
  const left = Math.max(LEFT, Math.ceil(top.length * AXIS_CHAR_W) + 12);
  const slot = (W - left) / Math.max(1, bars.length);
  const barW = Math.min(slot * 0.62, 64);
  const labels = axisLabels(bars, unit, W, slot);
  const move = (to: number) => {
    const i = Math.max(0, Math.min(bars.length - 1, to));
    setHover(undefined);
    setTapped(undefined);
    setFocused(i);
    refs.current[i]?.focus();
  };
  const active = shown === undefined ? undefined : bars[shown];
  const readout = active ? barFigures(active, unit, metric, noPrice) : sum;
  const centre = left + ((shown ?? 0) + 0.5) * slot;
  return (
    <div class="usage-chart" data-part="usage-chart" data-metric={metric}>
      <div class="usage-chart-head">
        <p class="usage-readout" aria-hidden="true">
          {readout}
        </p>
      </div>
      <div class="usage-chart-box" ref={box}>
        {/* biome-ignore lint/a11y/useSemanticElements: an SVG cannot be a fieldset; the group names the whole chart */}
        <svg
          viewBox={`0 0 ${W} ${H}`}
          width={W}
          height={H}
          role="group"
          aria-label={sum}
          onPointerLeave={(e) => {
            if (e.pointerType !== "touch") setHover(undefined);
          }}
        >
          <line class="chart-grid" x1={left} x2={W} y1={y(peak)} y2={y(peak)} />
          <line class="chart-grid chart-grid-mid" x1={left} x2={W} y1={y(peak / 2)} y2={y(peak / 2)} />
          <line class="chart-axis" x1={left} x2={W} y1={y(0)} y2={y(0)} />
          <text class="chart-label" x={left - 6} y={y(peak)} text-anchor="end" dominant-baseline="middle">
            {top}
          </text>
          <text class="chart-label" x={left - 6} y={y(0)} text-anchor="end" dominant-baseline="middle">
            {0}
          </text>
          {bars.map((b, i) => {
            const x = left + i * slot + (slot - barW) / 2;
            const ok = b.requests - b.failed;
            const first =
              metric === "tokens"
                ? b.tokens
                : metric === "spend"
                  ? b.cost
                  : metric === "through"
                    ? b.requests
                      ? ok / b.requests
                      : 0
                    : ok;
            const second =
              metric === "tokens"
                ? 0
                : metric === "spend"
                  ? b.subscription
                  : metric === "through"
                    ? b.requests
                      ? b.failed / b.requests
                      : 0
                    : b.failed;
            const firstTop = y(first);
            const paired = metric === "spend";
            const gap = Math.min(3, barW * 0.16);
            const width = paired ? (barW - gap) / 2 : barW;
            const secondTop = y(paired ? second : first + second);
            const label = labels[i];
            const text = barFigures(b, unit, metric, noPrice);
            const href = hrefOf(b);
            return (
              // biome-ignore lint/a11y/noStaticElementInteractions: the rule reads only a literal role; this one is a link or an image
              <g
                key={b.start.getTime()}
                class="chart-bar"
                ref={(el) => {
                  refs.current[i] = el;
                }}
                role={href ? "link" : "img"}
                aria-label={text}
                tabindex={i === tabStop ? 0 : -1}
                data-active={shown === i ? "" : undefined}
                onPointerEnter={(e) => {
                  if (e.pointerType !== "touch") setHover(i);
                }}
                onPointerDown={(e) => {
                  if (e.pointerType === "touch") {
                    setHover(undefined);
                    e.currentTarget.focus({ preventScroll: true });
                    setTapped(i);
                  }
                }}
                onFocus={() => {
                  setStop(i);
                  setFocused(i);
                }}
                onBlur={() => {
                  setFocused(undefined);
                  setTapped(undefined);
                }}
                onClick={() => {
                  if (href) location.hash = href;
                }}
                onKeyDown={(e) => {
                  if (e.key === "Enter" && href) {
                    location.hash = href;
                    return;
                  }
                  if (e.key === "Escape") {
                    setHover(undefined);
                    setTapped(undefined);
                    setFocused(undefined);
                    return;
                  }
                  const to =
                    e.key === "ArrowRight"
                      ? i + 1
                      : e.key === "ArrowLeft"
                        ? i - 1
                        : e.key === "Home"
                          ? 0
                          : e.key === "End"
                            ? bars.length - 1
                            : undefined;
                  if (to === undefined) return;
                  e.preventDefault();
                  move(to);
                }}
              >
                <rect
                  class="chart-hit"
                  x={left + i * slot}
                  y={TOP - 4}
                  width={slot}
                  height={plotH + 4}
                  rx={4}
                />
                {first > 0 && (
                  <path
                    data-outcome={paired ? "charged" : "success"}
                    d={column(x, width, firstTop, y(0), paired || !second)}
                  />
                )}
                {second > 0 && (
                  <path
                    data-outcome={paired ? "subscription" : "failure"}
                    d={column(paired ? x + width + gap : x, width, secondTop, paired ? y(0) : firstTop)}
                  />
                )}
                {paired && second > 0 && y(0) - secondTop > 2 && width > 2 && (
                  <path
                    class="chart-edge"
                    fill-rule="evenodd"
                    d={`${column(x + width + gap, width, secondTop, y(0))}${column(x + width + gap + 1, width - 2, secondTop + 1, y(0))}`}
                  />
                )}
                {label && (
                  <text class="chart-label" x={label.x} y={H - 6} text-anchor="middle">
                    {label.text}
                  </text>
                )}
              </g>
            );
          })}
        </svg>
        {active && tapped === undefined && (
          <div
            class="chart-tooltip"
            role="tooltip"
            data-left={centre > W / 2 ? "" : undefined}
            style={{ "--chart-cursor": `${(centre / W) * 100}%`, "--chart-offset": `${barW / 2 + 12}px` }}
          >
            <Tip bar={active} unit={unit} metric={metric} noPrice={noPrice} />
          </div>
        )}
      </div>
      <div class="usage-chart-foot">
        <p class="chart-legend">
          {metric === "spend" ? (
            <>
              <span>
                <i class="chart-swatch" data-outcome="charged" aria-hidden="true" />
                {t("charged")}
              </span>
              <span>
                <i class="chart-swatch" data-outcome="subscription" aria-hidden="true" />
                {t("subscription")}
              </span>
            </>
          ) : metric === "tokens" ? (
            <span>
              <i class="chart-swatch" data-outcome="success" aria-hidden="true" />
              {t("tokensLegend")}
            </span>
          ) : (
            <>
              <span>
                <i class="chart-swatch" data-outcome="success" aria-hidden="true" />
                {t("succeeded")}
              </span>
              <span>
                <i class="chart-swatch" data-outcome="failure" aria-hidden="true" />
                {t("failed")}
              </span>
            </>
          )}
        </p>
        <Button variant="ghost" size="small" icon="list" onClick={() => setNumbers(!numbers)}>
          {numbers ? t("hideNumbers") : t("showNumbers")}
        </Button>
      </div>
      {numbers && (
        <TableFrame>
          <table class="table" data-part="usage-numbers">
            <thead>
              <tr>
                <th scope="col">{unit === "hour" ? t("hour") : t("day")}</th>
                <th scope="col" class="num">
                  {t("requests")}
                </th>
                <th scope="col" class="num">
                  {t("failed")}
                </th>
                <th scope="col" class="num">
                  {t("tokens")}
                </th>
                <th scope="col" class="num">
                  {t("charged")}
                </th>
                <th scope="col" class="num">
                  {t("subscription")}
                </th>
              </tr>
            </thead>
            <tbody>
              {bars.map((b) => (
                <tr key={b.start.getTime()}>
                  <th scope="row">
                    {hrefOf(b) ? <a href={hrefOf(b)}>{barName(b, unit)}</a> : barName(b, unit)}
                  </th>
                  <td class="num">{b.requests.toLocaleString()}</td>
                  <td class="num">{b.failed.toLocaleString()}</td>
                  <td class="num">{b.tokens.toLocaleString()}</td>
                  <td class="num">{noPrice ? (b.requests > 0 ? t("noPrice") : "—") : exactMoney(b.cost)}</td>
                  <td class="num usage-covered-col">
                    {noPrice ? (b.requests > 0 ? t("noPrice") : "—") : exactMoney(b.subscription)}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </TableFrame>
      )}
    </div>
  );
}
