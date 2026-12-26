import { OTHER_COLOUR, type Series, StackedBars } from "../charts";
import { strings } from "../strings";
import { dateText, daysFrom, formatTime, hourRange } from "../time";
import { dayValue, type Filters, NO_WINDOW, type Within } from "./activity";
import { useUsage } from "./usageRead";
import { placed, type UsageSpan, type UsageView } from "./usageView";

const t = strings("requests.chart", {
  label: "Requests over time",
  hour: "Hour",
  day: "Day",
  today: "Today",
  answered: "Answered",
  failed: "Failed",
});

const HEIGHT = 112;
const FEWEST_DAYS = 7;

export function firstShown(total: readonly number[], filters: Pick<Filters, "within" | "since">): number {
  if (filters.within || filters.since) return 0;
  const first = total.findIndex((n) => n > 0);
  return Math.max(0, Math.min(first, total.length - FEWEST_DAYS));
}

const RANGE: Record<Within, UsageView["range"]> = { today: "day", "7d": "7d", "30d": "30d" };

export function chartView(f: Filters, account: string, now = new Date()): UsageView {
  const picks = { provider: f.provider, account, model: f.model, key: f.key, device: f.device };
  const same = { by: "key", measure: "requests", picks } as const;
  if (f.within) return { range: RANGE[f.within], ...same };
  if (f.since) {
    const since = new Date(f.since);
    const until = f.until ? new Date(f.until) : now;
    if (dayValue(since) === dayValue(new Date(until.getTime() - 1)))
      return { range: "day", day: dayValue(since) === dayValue(now) ? undefined : dayValue(since), ...same };
    const back = daysFrom(now.getTime(), since.getTime());
    return { range: back <= 6 ? "7d" : back <= 29 ? "30d" : "90d", ...same };
  }
  return { range: "30d", ...same };
}

export function columnWindow(span: UsageSpan, i: number): Pick<Filters, "since" | "until"> {
  const start = span.starts[i] ?? span.since;
  const next = new Date(start);
  if (span.unit === "hour") next.setTime(start.getTime() + 3_600_000);
  else next.setDate(start.getDate() + 1);
  return { since: start.toISOString(), until: next.toISOString() };
}

export function RequestsChart(props: {
  filters: Filters;
  account: string;
  hrefOf: (filters: Filters) => string;
}) {
  const { filters } = props;
  const usage = useUsage(chartView(filters, props.account));
  const { read } = usage;
  if (!read) return <div class="req-chart" style={{ minHeight: `${HEIGHT + 36}px` }} aria-hidden="true" />;
  const { span, now: u } = read;
  const failed = placed(u.series, span.starts, "failed");
  const total = placed(u.series, span.starts, "requests");
  if (total.every((n) => n === 0)) return null;
  const now = Date.now();
  const series: Series[] = [
    ...(filters.failed ? [] : [{ id: "answered", name: t("answered"), colour: OTHER_COLOUR }]),
    { id: "failed", name: t("failed"), colour: "var(--px-color-danger)" },
  ];
  const columns = span.starts.map((at, i) => {
    const bad = failed[i] ?? 0;
    const window = columnWindow(span, i);
    const picked = filters.since === window.since && filters.until === window.until;
    const today = daysFrom(at.getTime(), now) === 0;
    const hours = span.unit === "hour";
    return {
      key: String(at.getTime()),
      name: hours ? hourRange(at) : today ? t("today") : formatTime(at, "day"),
      tick: hours
        ? formatTime(at, "hour")
        : today
          ? t("today")
          : read.view.range === "7d"
            ? formatTime(at, "weekday")
            : dateText(at, now),
      values: filters.failed ? [bad] : [(total[i] ?? 0) - bad, bad],
      picked,
      href:
        (total[i] ?? 0) > 0
          ? props.hrefOf({ ...filters, ...NO_WINDOW, ...(picked ? dayOf(span) : window) })
          : undefined,
    };
  });
  const shown = columns.slice(firstShown(total, filters));
  return (
    <section class="req-chart" data-part="requests-chart" aria-label={t("label")}>
      <StackedBars
        label={t("label")}
        step={span.unit === "hour" ? t("hour") : t("day")}
        series={series}
        columns={shown}
        format={(n) => n.toLocaleString()}
        height={HEIGHT}
      />
    </section>
  );
}

function dayOf(span: UsageSpan): Partial<Filters> {
  const [first] = span.starts;
  if (span.unit !== "hour" || !first) return {};
  if (dayValue(first) === dayValue(new Date())) return { within: "today" };
  const next = new Date(first);
  next.setDate(first.getDate() + 1);
  return { since: first.toISOString(), until: next.toISOString() };
}
