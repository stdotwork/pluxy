import type { ComponentChildren } from "preact";
import type { Account, ClientKey } from "../api";
import type { SetupClient } from "../api/setup";
import type { UsageSummary } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { Icon } from "../icons";
import { ProviderMark, tryAgainWord, useNaming } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { formatTime } from "../time";
import { Button } from "../ui";
import {
  byAccount,
  byTool,
  dailyCounts,
  failureGroups,
  type Read,
  type Share,
  successPercent,
  toolLine,
} from "./home.helpers";

const t = strings("home.activity", {
  title: "Last 7 days",
  usage: "Usage",
  requests: { one: "request", other: "requests" },
  wentThrough: "went through",
  tokens: "tokens",
  byTool: "Requests by tool",
  byAccount: "Requests by account",
  noKey: "Not from a tool (extensions)",
  noAccount: "No account took them",
  shareFailed: "{n} failed",
  others: { one: "1 other", other: "{n} others" },
  failed: "Why requests failed",
  noFailures: "No request failed.",
  noDetails: {
    one: "1 failed in 7 days. pluxy no longer keeps its details.",
    other: "{n} failed in 7 days. pluxy no longer keeps their details.",
  },
  fromKept: {
    one: "{total} failed in 7 days. pluxy keeps the details of the last one, above.",
    other: "{total} failed in 7 days. pluxy keeps the details of the last {n}, above.",
  },
  allFailed: { one: "The 1 failed request", other: "All {n} failed requests" },
  keptFailed: { one: "The last one", other: "The last {n}" },
  fromRead: "{total} failed in 7 days. The reasons above are from the latest {n}.",
  unnamedTools: "pluxy tells your tools apart when each one is connected from Tools, with a key of its own.",
  tools: "Tools",
  recordOff: "pluxy is not keeping a record of requests, so there is nothing to show here.",
  recordOn: "Turn it on in Settings",
  noRequests: "No requests in the last 7 days.",
  connectIt: "Connect it",
  connectTool: "Connect a tool",
  loading: "Loading usage…",
  readFailed: "Could not read the last 7 days.",
  loadingDetails: "Loading request details…",
  detailsFailed: "{n} failed in 7 days. Could not read request details.",
  earlierDetails: "Showing earlier request details.",
  shareLine: "{n} requests, {failed} failed",
  shareLineOk: "{n} requests",
  timesModel: "{word} · {model}",
  perDay: "Requests per day",
  day: "{day}: {n} requests",
  dayFailed: "{day}: {n} requests, {failed} failed",
});

const SHARES_SHOWN = 4;
const FAILURES_SHOWN = 3;

const compact = (n: number) =>
  n >= 100_000
    ? n.toLocaleString(undefined, { notation: "compact", maximumFractionDigits: 1 })
    : n.toLocaleString();

function Shares(props: { shares: Share[]; marks?: boolean; othersHref: string }) {
  const top = props.shares.slice(0, SHARES_SHOWN);
  const rest = props.shares.slice(SHARES_SHOWN);
  const restRequests = rest.reduce((n, s) => n + s.requests, 0);
  const most = Math.max(1, ...top.map((s) => s.requests), restRequests);
  return (
    <ol class="ha-shares">
      {top.map((s) => (
        <li key={s.id} class="ha-share">
          <a
            class="ha-share-row"
            href={s.href}
            title={
              s.failed > 0
                ? t("shareLine", { n: s.requests.toLocaleString(), failed: s.failed.toLocaleString() })
                : t("shareLineOk", { n: s.requests.toLocaleString() })
            }
          >
            {props.marks && <ProviderMark extension={s.extension} size="small" />}
            <span class="ha-share-name">{s.name}</span>
            {s.failed > 0 && (
              <span class="ha-share-failed">{t("shareFailed", { n: compact(s.failed) })}</span>
            )}
            <span class="ha-share-count num">{compact(s.requests)}</span>
          </a>
          <span class="ha-share-track" aria-hidden="true">
            <span class="ha-share-fill" style={{ width: `${(s.requests / most) * 100}%` }} />
          </span>
        </li>
      ))}
      {rest.length > 0 && (
        <li class="ha-share" data-others="">
          <a class="ha-share-row" href={props.othersHref}>
            <span class="ha-share-name">
              {t("others", { count: rest.length, n: rest.length.toLocaleString() })}
            </span>
            <span class="ha-share-count num">{compact(restRequests)}</span>
          </a>
          <span class="ha-share-track" aria-hidden="true">
            <span class="ha-share-fill" style={{ width: `${(restRequests / most) * 100}%` }} />
          </span>
        </li>
      )}
    </ol>
  );
}

export function DayBars(props: { week: UsageSummary; now: number }) {
  const days = dailyCounts(props.week.series, props.now);
  const most = Math.max(1, ...days.map((d) => d.requests));
  return (
    <ol class="ha-days" aria-label={t("perDay")}>
      {days.map((d) => {
        const name = formatTime(d.day, "weekday");
        const label =
          d.failed > 0
            ? t("dayFailed", { day: name, n: d.requests.toLocaleString(), failed: d.failed.toLocaleString() })
            : t("day", { day: name, n: d.requests.toLocaleString() });
        return (
          <li key={d.day} class="ha-day" title={label}>
            <span class="sr-only">{label}</span>
            <span class="ha-day-bar" aria-hidden="true" style={{ "--ha-h": `${(d.requests / most) * 100}%` }}>
              {d.failed > 0 && (
                <span
                  class="ha-day-failed"
                  style={{ height: `${(d.failed / Math.max(1, d.requests)) * 100}%` }}
                />
              )}
            </span>
            <span class="ha-day-name" aria-hidden="true">
              {name.charAt(0)}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

function Column(props: { title: string; children: ComponentChildren }) {
  return (
    <section class="ha-col" aria-label={props.title}>
      <h3 class="ha-col-title">{props.title}</h3>
      {props.children}
    </section>
  );
}

function NoReasons(props: { total: number; failed: Read<UsageEvent[]>; onRetry: () => unknown }) {
  const p = usePrivacy();
  const { total, failed } = props;
  if (total === 0)
    return (
      <p class="ha-quiet">
        <Icon name="check" size={14} /> {t("noFailures")}
      </p>
    );
  if (failed.phase === "loading")
    return (
      <p class="ha-quiet" aria-busy="true">
        {t("loadingDetails")}
      </p>
    );
  if (failed.phase === "failed")
    return (
      <p class="ha-quiet" role="alert" title={p.text(failed.error)}>
        {t("detailsFailed", { n: total.toLocaleString() })}{" "}
        {!failed.data && <Button onClick={props.onRetry}>{tryAgainWord()}</Button>}
      </p>
    );
  return <p class="ha-quiet">{t("noDetails", { count: total, n: total.toLocaleString() })}</p>;
}

export function Activity(props: {
  week: Read<UsageSummary>;
  failed: Read<UsageEvent[]>;
  failedRead: number;
  accounts: Account[];
  keys?: ClientKey[];
  clients?: SetupClient[];
  onRetry: () => unknown;
  now: number;
}) {
  const p = usePrivacy();
  const naming = useNaming(props.accounts);
  const week = props.week.data;
  const head = (
    <header class="ha-head">
      <h2 class="ha-title">{t("title")}</h2>
      <a class="ha-link" href="#/usage">
        {t("usage")}
        <Icon name="chevron" size={12} />
      </a>
    </header>
  );
  if (!week) {
    return (
      <section class="ha" data-part="home-activity" aria-label={t("title")}>
        {head}
        {props.week.phase === "failed" ? (
          <p class="ha-quiet" role="alert" title={p.text(props.week.error)}>
            {t("readFailed")} <Button onClick={props.onRetry}>{tryAgainWord()}</Button>
          </p>
        ) : (
          <p class="ha-quiet" aria-busy="true">
            {t("loading")}
          </p>
        )}
      </section>
    );
  }
  if (!week.enabled) {
    return (
      <section class="ha" data-part="home-activity" aria-label={t("title")}>
        {head}
        <p class="ha-quiet">
          {t("recordOff")} <a href="#/settings/logging">{t("recordOn")}</a>
        </p>
      </section>
    );
  }
  if (week.total_requests === 0) {
    const line = props.clients ? toolLine(props.clients) : undefined;
    return (
      <section class="ha" data-part="home-activity" aria-label={t("title")}>
        {head}
        <p class="ha-quiet">
          {t("noRequests")}{" "}
          {line && (
            <>
              {line.text}{" "}
              {line.link && (
                <a href="#/tools">{line.link === "connect" ? t("connectIt") : t("connectTool")}</a>
              )}
            </>
          )}
        </p>
      </section>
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
  const accounts = byAccount(week.accounts, props.accounts).map((s) => ({
    ...s,
    name: naming.byId(s.id, s.name),
  }));
  const accountRest = week.total_requests - week.accounts.reduce((n, g) => n + g.total_requests, 0);
  const accountRestFailed = Math.max(
    0,
    week.failure_count - week.accounts.reduce((n, g) => n + g.failure_count, 0),
  );
  const accountShares =
    accountRest > 0
      ? [
          ...accounts,
          {
            id: "",
            name: t("noAccount"),
            requests: accountRest,
            failed: accountRestFailed,
            href: "#/requests?failed=1",
          },
        ]
      : accounts;
  const current = props.week.phase === "ready" && props.failed.phase === "ready";
  const kept =
    week.failure_count > 0 && props.week.phase === "ready" && props.failed.phase !== "loading"
      ? (props.failed.data ?? [])
      : [];
  const failures = failureGroups(kept).slice(0, FAILURES_SHOWN);
  const partial = kept.length > 0 && kept.length < week.failure_count;
  const capped = partial && kept.length >= props.failedRead;
  const tokens = week.tokens?.total_tokens;
  return (
    <section class="ha" data-part="home-activity" aria-label={t("title")}>
      {head}
      <div class="ha-summary">
        <dl class="ha-kpis">
          <div>
            <dd class="num">{compact(week.total_requests)}</dd>
            <dt>{t("requests", { count: week.total_requests })}</dt>
          </div>
          <div>
            <dd class="num">{successPercent(week.success_count, week.total_requests) ?? "—"}</dd>
            <dt>{t("wentThrough")}</dt>
          </div>
          {tokens !== undefined && tokens > 0 && (
            <div>
              <dd class="num">{compact(tokens)}</dd>
              <dt>{t("tokens")}</dt>
            </div>
          )}
        </dl>
        <DayBars week={week} now={props.now} />
      </div>
      <div class="ha-cols">
        <Column title={t("byTool")}>
          {tools.named ? (
            <Shares shares={toolShares} othersHref="#/usage" />
          ) : (
            <p class="ha-quiet">
              {t("unnamedTools")} <a href="#/tools">{t("tools")}</a>
            </p>
          )}
        </Column>
        <Column title={t("byAccount")}>
          <Shares shares={accountShares} marks othersHref="#/accounts" />
        </Column>
        <Column title={t("failed")}>
          {props.week.phase === "loading" ? (
            <p class="ha-quiet" aria-busy="true">
              {t("loading")}
            </p>
          ) : props.week.phase === "failed" ? (
            <p class="ha-quiet">{t("readFailed")}</p>
          ) : failures.length === 0 ? (
            <NoReasons total={week.failure_count} failed={props.failed} onRetry={props.onRetry} />
          ) : (
            <ol class="ha-failures">
              {failures.map((f) => (
                <li key={`${f.word}${f.model}`}>
                  <a class="ha-failure" href={f.href}>
                    <span class="ha-failure-count num">{f.count.toLocaleString()}×</span>
                    <span class="ha-failure-text">
                      <span class="ha-failure-word">{f.word}</span>
                      {f.model && <span class="ha-failure-model">{f.model}</span>}
                    </span>
                  </a>
                </li>
              ))}
            </ol>
          )}
          {kept.length > 0 && props.failed.phase === "failed" && (
            <p class="ha-quiet">{t("earlierDetails")}</p>
          )}
          {partial && current && (
            <p class="ha-quiet">
              {t(capped ? "fromRead" : "fromKept", {
                count: kept.length,
                n: kept.length.toLocaleString(),
                total: week.failure_count.toLocaleString(),
              })}
            </p>
          )}
          {kept.length > 0 && current && (
            <a class="ha-link" href="#/requests?failed=1">
              {partial && !capped
                ? t("keptFailed", { count: kept.length, n: kept.length.toLocaleString() })
                : t("allFailed", { count: week.failure_count, n: week.failure_count.toLocaleString() })}
              <Icon name="chevron" size={12} />
            </a>
          )}
        </Column>
      </div>
    </section>
  );
}
