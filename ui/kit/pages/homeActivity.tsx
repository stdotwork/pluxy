import type { ComponentChildren } from "preact";
import type { ClientKey } from "../api";
import type { SetupClient } from "../api/setup";
import type { UsageSummary } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { Icon } from "../icons";
import { tryAgainWord } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { formatTime } from "../time";
import { Button } from "../ui";
import { localDays } from "./activity";
import { byTool, DAYS, failureGroups, type Read, type Share, successPercent, toolLine } from "./home.helpers";

const t = strings("home.activity", {
  title: "Last 7 days",
  usage: "Usage",
  requests: "Requests",
  wentThrough: "Went through",
  tokens: "Tokens",
  byTool: "By tool",
  noKey: "Extensions",
  others: { one: "1 other", other: "{n} others" },
  failed: "Failed",
  noFailures: "None",
  recordOff: "pluxy is not keeping a record of requests.",
  recordOn: "Turn it on",
  noRequests: "No requests yet.",
  connectIt: "Connect it",
  connectTool: "Connect a tool",
  loading: "Loading…",
  readFailed: "Could not read the last 7 days.",
  shareFailed: "{n} failed",
  perDay: "Requests per day",
  day: "{day}: {n} requests",
  dayFailed: "{day}: {n} requests, {failed} failed",
  allFailed: "All failed requests",
});

const SHARES_SHOWN = 4;
const FAILURES_SHOWN = 4;

const compact = (n: number) =>
  n >= 10_000
    ? n.toLocaleString(undefined, { notation: "compact", maximumFractionDigits: 1 })
    : n.toLocaleString();

function Shares(props: { shares: Share[] }) {
  const top = props.shares.slice(0, SHARES_SHOWN);
  const rest = props.shares.slice(SHARES_SHOWN);
  const restRequests = rest.reduce((n, s) => n + s.requests, 0);
  const rows =
    rest.length > 0
      ? [
          ...top,
          {
            id: "others",
            name: t("others", { count: rest.length, n: rest.length }),
            requests: restRequests,
            failed: 0,
            href: "#/usage",
          },
        ]
      : top;
  return (
    <ol class="ha-list">
      {rows.map((s) => (
        <li key={s.id}>
          <a class="ha-row" href={s.href}>
            <span class="ha-row-name">{s.name}</span>
            {s.failed > 0 && <span class="ha-row-failed">{t("shareFailed", { n: compact(s.failed) })}</span>}
            <span class="ha-row-count">{compact(s.requests)}</span>
          </a>
        </li>
      ))}
    </ol>
  );
}

export function DayBars(props: { week: UsageSummary; now: number }) {
  const days = localDays(props.week.series, DAYS, new Date(props.now));
  const most = Math.max(1, ...days.map((d) => d.requests));
  return (
    <ol class="ha-days" aria-label={t("perDay")}>
      {days.map((d) => {
        const name = formatTime(d.start, "day");
        const label =
          d.failed > 0
            ? t("dayFailed", { day: name, n: d.requests.toLocaleString(), failed: d.failed.toLocaleString() })
            : t("day", { day: name, n: d.requests.toLocaleString() });
        return (
          <li key={d.start.getTime()} class="ha-day" title={label}>
            <span class="sr-only">{label}</span>
            <span class="ha-day-bar" aria-hidden="true" style={{ "--ha-h": `${(d.requests / most) * 100}%` }}>
              {d.failed > 0 && (
                <span
                  class="ha-day-failed"
                  style={{ height: `${(d.failed / Math.max(1, d.requests)) * 100}%` }}
                />
              )}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

function Head() {
  return (
    <header class="home-section-head">
      <h2 class="home-section-title">{t("title")}</h2>
      <a class="home-section-link" href="#/usage">
        {t("usage")}
        <Icon name="chevron" size={12} />
      </a>
    </header>
  );
}

function Quiet(props: { children: ComponentChildren; alert?: boolean }) {
  return (
    <section class="ha" data-part="home-activity" aria-label={t("title")}>
      <Head />
      <div class="ha-card">
        <p class="ha-quiet" role={props.alert ? "alert" : undefined}>
          {props.children}
        </p>
      </div>
    </section>
  );
}

export function Activity(props: {
  week: Read<UsageSummary>;
  failed: Read<UsageEvent[]>;
  keys?: ClientKey[];
  clients?: SetupClient[];
  onRetry: () => unknown;
  now: number;
}) {
  const p = usePrivacy();
  const week = props.week.data;
  if (!week)
    return props.week.phase === "failed" ? (
      <Quiet alert>
        {t("readFailed")} <Button onClick={props.onRetry}>{tryAgainWord()}</Button>
      </Quiet>
    ) : (
      <Quiet>{t("loading")}</Quiet>
    );
  if (!week.enabled)
    return (
      <Quiet>
        {t("recordOff")} <a href="#/settings/logging">{t("recordOn")}</a>
      </Quiet>
    );
  if (week.total_requests === 0) {
    const line = props.clients ? toolLine(props.clients) : undefined;
    return (
      <Quiet>
        {t("noRequests")}{" "}
        {line?.link && <a href="#/tools">{line.link === "connect" ? t("connectIt") : t("connectTool")}</a>}
      </Quiet>
    );
  }
  const tools = byTool(week.keys, props.keys, (l) => p.text(l) ?? l);
  const keyRest = week.total_requests - week.keys.reduce((n, g) => n + g.total_requests, 0);
  const keyRestFailed = Math.max(0, week.failure_count - week.keys.reduce((n, g) => n + g.failure_count, 0));
  const toolShares =
    keyRest > 0
      ? [
          ...tools.shares,
          { id: "", name: t("noKey"), requests: keyRest, failed: keyRestFailed, href: "#/usage" },
        ]
      : tools.shares;
  const kept =
    week.failure_count > 0 && props.week.phase === "ready" && props.failed.phase !== "loading"
      ? (props.failed.data ?? [])
      : [];
  const failures = failureGroups(kept).slice(0, FAILURES_SHOWN);
  const tokens = week.tokens?.total_tokens;
  return (
    <section class="ha" data-part="home-activity" aria-label={t("title")}>
      <Head />
      <div class="ha-card">
        <div class="ha-top">
          <dl class="ha-figures">
            <div>
              <dt>{t("requests")}</dt>
              <dd>{compact(week.total_requests)}</dd>
            </div>
            <div>
              <dt>{t("wentThrough")}</dt>
              <dd>{successPercent(week.success_count, week.total_requests) ?? "—"}</dd>
            </div>
            {tokens !== undefined && tokens > 0 && (
              <div>
                <dt>{t("tokens")}</dt>
                <dd>{compact(tokens)}</dd>
              </div>
            )}
          </dl>
          <DayBars week={week} now={props.week.at ?? props.now} />
        </div>
        <div class="ha-cols">
          <section class="ha-col" aria-label={t("byTool")}>
            <h3 class="ha-col-title">{t("byTool")}</h3>
            <Shares shares={toolShares} />
          </section>
          <section class="ha-col" aria-label={t("failed")}>
            <h3 class="ha-col-title">{t("failed")}</h3>
            {week.failure_count === 0 ? (
              <p class="ha-quiet">{t("noFailures")}</p>
            ) : (
              <ol class="ha-list">
                {failures.map((f) => (
                  <li key={`${f.word}${f.model}`}>
                    <a class="ha-row" href={f.href}>
                      <span class="ha-row-name">
                        {f.word}
                        {f.model && <span class="ha-row-model"> · {f.model}</span>}
                      </span>
                      <span class="ha-row-count">{f.count.toLocaleString()}</span>
                    </a>
                  </li>
                ))}
                <li>
                  <a class="ha-row" data-all="" href="#/requests?failed=1">
                    <span class="ha-row-name">{t("allFailed")}</span>
                    <span class="ha-row-count">{compact(week.failure_count)}</span>
                  </a>
                </li>
              </ol>
            )}
          </section>
        </div>
      </div>
    </section>
  );
}
