import type { ClientKey } from "../api/config";
import type { UsageSummary } from "../api/usage";
import { useMedia } from "../appFrame";
import { Spark, StackedBars } from "../charts";
import { Icon } from "../icons";
import { keyName, tryAgainWord } from "../parts";
import { money } from "../parts/cost";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { formatTime, hourRange } from "../time";
import { Button } from "../ui";
import { type Filters, requestsHref, shortCount } from "./activity";
import type { Read } from "./home.helpers";
import { daysAt, type Measure, surgeOf, type Trend, trendOf } from "./homeToday";
import { yesterdayCosts } from "./usageView";

const t = strings("home.today", {
  title: "Today",
  from: "Today from {time}",
  starts: "Hourly totals start at {time}.",
  sinceMidnight: "See requests since midnight",
  costs: "Tokens and costs",
  usage: "Usage",
  yesterdaySpend: "Yesterday’s costs",
  requests: "Requests",
  tokens: "Tokens",
  perUse: "Paid per use",
  inPlan: "Covered by plans",
  failed: "Failed",
  about: "≈ {amount}",
  perUseHelp: "Estimated charges for API accounts and paid extra usage.",
  inPlanHelp: "What your subscriptions covered, estimated at API prices. You do not pay this.",
  more: "+{percent}% vs yesterday",
  less: "−{percent}% vs yesterday",
  same: "Same as yesterday",
  times: "{times} times yesterday",
  quiet: "None by now yesterday",
  chart: "Requests by hour",
  hour: "Hour",
  answered: "Answered",
  yesterday: "Yesterday",
  compared: "Compared with the estimate for this time yesterday.",
  unpriced: { one: "1 request has no known price.", other: "{count} requests have no known price." },
  notKnown: "Not known",
  share: "{percent}% of requests",
  noFailed: "No failures reported",
  trend: "{name} by the hour, today against yesterday",
  recordOff: "pluxy is not keeping a record of requests.",
  recordOn: "Turn it on",
  unread: "Could not read today's usage.",
  surge: "{tool} sent {count} requests today, {times} times as many as by now yesterday.",
  aTool: "A coding tool",
  see: "See them",
});

const priceValue = ({ sum }: Trend, missing?: number) =>
  sum > 0
    ? t("about", { amount: money(sum) })
    : missing === undefined || missing > 0
      ? t("notKnown")
      : money(0);

function againstYesterday({ sum, byNow }: Trend): string | undefined {
  if (sum === 0 && byNow === 0) return undefined;
  if (byNow === 0) return t("quiet");
  const change = (sum - byNow) / byNow;
  const percent = Math.round(Math.abs(change) * 100);
  if (percent < 1) return t("same");
  if (change >= 2) return t("times", { times: Number((sum / byNow).toFixed(sum / byNow < 10 ? 1 : 0)) });
  return t(change > 0 ? "more" : "less", { percent });
}

interface FigureProps {
  measure: Measure;
  name: string;
  value: string;
  note?: string;
  help?: string;
  href: string;
  trend?: Trend;
}

function Figure(props: FigureProps) {
  return (
    <a
      class="ht-figure"
      href={props.href}
      data-part="home-figure"
      data-measure={props.measure}
      title={props.help ?? (props.measure !== "failed" && props.note ? t("compared") : undefined)}
    >
      <span class="ht-name">{props.name}</span>
      <strong class="ht-value">{props.value}</strong>
      {props.trend && (props.trend.sum > 0 || props.trend.beforeSum > 0) && (
        <Spark
          values={props.trend.today}
          before={props.trend.before}
          label={t("trend", { name: props.name })}
          height={24}
        />
      )}
      {props.note && <span class="ht-note">{props.note}</span>}
    </a>
  );
}

function Hours({ requests, failed, now }: { requests: Trend; failed: Trend; now: number }) {
  const { today } = daysAt(now);
  const columns = requests.today.map((total, i) => {
    const start = today + i * 3_600_000;
    const bad = failed.today[i] ?? 0;
    const since = new Date(start).toISOString();
    return {
      key: since,
      name: hourRange(start),
      tick: formatTime(start, new Date(start).getMinutes() ? "clock" : "hour"),
      values: [total - bad, bad],
      before: requests.beforeSum > 0 ? requests.before[i] : undefined,
      href: total ? requestsHref({ since, until: new Date(start + 3_600_000).toISOString() }) : undefined,
    };
  });
  return (
    <StackedBars
      label={t("chart")}
      step={t("hour")}
      beforeName={t("yesterday")}
      series={[
        { id: "answered", name: t("answered"), colour: "var(--px-color-accent)" },
        { id: "failed", name: t("failed"), colour: "var(--px-color-chart-failure)" },
      ]}
      columns={columns}
      format={(n) => n.toLocaleString()}
      height={110}
    />
  );
}

export function HomeFigures(props: {
  usage: Read<UsageSummary>;
  today?: UsageSummary;
  keys?: ClientKey[];
  subscriptions: boolean;
  perUse: boolean;
  onRetry: () => unknown;
  now: number;
}) {
  const p = usePrivacy();
  const phone = useMedia("(max-width: 760px)");
  const { usage, now } = props;
  const summary = usage.data;
  if (!summary)
    return usage.phase === "failed" ? (
      <p class="home-card home-quiet" role="alert">
        {t("unread")} <Button onClick={props.onRetry}>{tryAgainWord()}</Button>
      </p>
    ) : (
      <div class="ht-strip" data-loading="" aria-hidden="true" />
    );
  if (!summary.enabled)
    return (
      <p class="home-card home-quiet" data-part="home-today">
        {t("recordOff")} <a href="#/settings/logging">{t("recordOn")}</a>
      </p>
    );
  const start = new Date(daysAt(now).today);
  const time = formatTime(start, "clock");
  if (now < start.getTime())
    return (
      <p class="home-card home-quiet" data-part="home-today">
        {t("starts", { time })} <a href={requestsHref({ within: "today" })}>{t("sinceMidnight")}</a>
      </p>
    );
  const shifted = start.getMinutes() !== 0;
  const title = shifted ? t("from", { time }) : t("title");
  const range: Partial<Filters> = shifted ? { since: start.toISOString() } : { within: "today" };
  const of = (measure: Measure) => trendOf(summary.series, measure, now);
  const requests = of("requests");
  const tokens = of("tokens");
  const perUse = of("perUse");
  const inPlan = of("inPlan");
  const failed = of("failed");
  const unpricedPlan = props.today?.unpriced_subscription_requests ?? 0;
  const unpricedKeys = (props.today?.unpriced_requests ?? 0) - unpricedPlan;
  const change = (trend: Trend) => (requests.beforeSum > 0 ? againstYesterday(trend) : undefined);
  const priceNote = (trend: Trend, missing: number) =>
    !props.today ? undefined : missing > 0 ? t("unpriced", { count: missing }) : change(trend);
  const surge = surgeOf(summary.split ?? [], now);
  const surging = surge && (keyName(surge.key, props.keys, surge.label, p.id) ?? t("aTool"));
  const costs = (
    <div class="ht-costs">
      <Figure
        measure="tokens"
        name={t("tokens")}
        value={shortCount(tokens.sum)}
        note={change(tokens)}
        href="#/usage?range=day&show=tokens"
        trend={tokens}
      />
      {(props.perUse || perUse.sum > 0) && (
        <Figure
          measure="perUse"
          name={t("perUse")}
          value={priceValue(perUse, props.today && unpricedKeys)}
          note={priceNote(perUse, unpricedKeys)}
          help={t("perUseHelp")}
          href="#/usage?range=day&show=perUse"
          trend={perUse}
        />
      )}
      {(props.subscriptions || inPlan.sum > 0) && (
        <Figure
          measure="inPlan"
          name={t("inPlan")}
          value={priceValue(inPlan, props.today && unpricedPlan)}
          note={priceNote(inPlan, unpricedPlan)}
          help={t("inPlanHelp")}
          href="#/usage?range=day&show=inPlan"
          trend={inPlan}
        />
      )}
    </div>
  );
  return (
    <section class="home-today" data-part="home-today" aria-label={title}>
      <header class="home-section-head">
        <h2 class="home-section-title">{title}</h2>
        <span class="home-section-links">
          {perUse.beforeSum > 0 && (
            <a class="home-section-link" href={yesterdayCosts(new Date(now))}>
              {t("yesterdaySpend")}
            </a>
          )}
          <a class="home-section-link" href="#/usage">
            {t("usage")}
            <Icon name="chevron" size={12} />
          </a>
        </span>
      </header>
      {surge && (
        <p class="ht-surge" data-part="home-surge">
          <Icon name="usage" size={14} />
          <span>
            {t("surge", { tool: surging ?? "", count: surge.requests.toLocaleString(), times: surge.times })}{" "}
            <a href={requestsHref({ ...range, key: surge.key })}>{t("see")}</a>
          </span>
        </p>
      )}
      <div class="ht-strip">
        <div class="ht-totals">
          <Figure
            measure="requests"
            name={t("requests")}
            value={requests.sum.toLocaleString()}
            note={change(requests)}
            href={requestsHref(range)}
          />
          <Figure
            measure="failed"
            name={t("failed")}
            value={failed.sum.toLocaleString()}
            note={
              requests.sum === 0
                ? undefined
                : failed.sum === 0
                  ? t("noFailed")
                  : t("share", {
                      percent: ((failed.sum / requests.sum) * 100).toFixed(
                        failed.sum / requests.sum < 0.1 ? 1 : 0,
                      ),
                    })
            }
            href={requestsHref({ ...range, failed: true })}
          />
        </div>
        {(requests.sum > 0 || requests.beforeSum > 0) && (
          <Hours requests={requests} failed={failed} now={now} />
        )}
        {phone ? (
          <details class="ht-more">
            <summary>
              {t("costs")}
              <Icon name="chevron" size={12} />
            </summary>
            {costs}
          </details>
        ) : (
          costs
        )}
      </div>
    </section>
  );
}
