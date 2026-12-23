import type { ComponentChildren } from "preact";
import type { ActiveRequest, ClientKey, Package } from "../api";
import type { SetupClient } from "../api/setup";
import type { UsageSummary } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { Icon } from "../icons";
import { ProviderMark, requestSource, tryAgainWord } from "../parts";
import { usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { clockText, parseTime } from "../time";
import { Button } from "../ui";
import { failureGroups, type Read, toolToConnect } from "./home.helpers";
import { type Run, runsOf } from "./requestRuns";
import { runningFor, SourceMark, useSeconds } from "./requestsRunning";

const t = strings("home.requests", {
  title: "Requests",
  all: "All requests",
  failed: "Failed in the last 7 days",
  allFailed: "All {n}",
  allFailedLabel: "All {n} failed requests",
  count: "{n} requests",
  times: "×{n}",
  running: "Running",
  recordOff: "pluxy is not keeping a record of requests.",
  recordOn: "Turn it on",
  none: "No requests yet.",
  noneKept: "No recent requests are kept.",
  connect: "Connect {tool}",
  connectTool: "Connect a tool",
  loading: "Loading…",
  readFailed: "Could not read the requests.",
});

const ROWS = 5;
const FAILURES_SHOWN = 5;

interface Names {
  account: (id: string, stored?: string) => string;
  keys?: ClientKey[];
  packages?: Package[];
}

function Head(props: { title: string; href: string; link: string; label?: string }) {
  return (
    <header class="home-section-head">
      <h2 class="home-section-title">{props.title}</h2>
      <a class="home-section-link" href={props.href} aria-label={props.label}>
        {props.link}
        <Icon name="chevron" size={12} />
      </a>
    </header>
  );
}

function Row(props: {
  event: Pick<UsageEvent, "key_id" | "label" | "package" | "model" | "provider" | "account" | "account_name">;
  names: Names;
  href: string;
  count?: number;
  failed?: string;
  running?: boolean;
  time: ComponentChildren;
}) {
  const p = usePrivacy();
  const { event: e, names } = props;
  const source = requestSource({ event: e, keys: names.keys, packages: names.packages, mask: p.id });
  const account = e.account ? names.account(e.account, e.account_name) : undefined;
  return (
    <li>
      <a
        class="hr-row"
        href={props.href}
        data-part="home-request"
        data-running={props.running ? "" : undefined}
      >
        <span class="hr-tool">
          {source && (
            <>
              <SourceMark event={e} keys={names.keys} name={source.name} kind={source.kind} />
              <span class="hr-name">{source.name}</span>
            </>
          )}
        </span>
        <span class="hr-model">
          {p.text(e.model)}
          {props.count !== undefined && props.count > 1 && (
            <span class="hr-count" title={t("count", { n: props.count.toLocaleString() })}>
              {" "}
              {t("times", { n: props.count.toLocaleString() })}
            </span>
          )}
        </span>
        <span class="hr-account" data-failed={props.failed ? "" : undefined}>
          {props.failed ? (
            props.failed
          ) : account ? (
            <>
              <ProviderMark extension={e.provider} size="small" />
              <span class="hr-name">{account}</span>
            </>
          ) : null}
        </span>
        <span class="hr-time">{props.time}</span>
      </a>
    </li>
  );
}

function RunningTime(props: { startedAt: string }) {
  const now = useSeconds();
  const started = parseTime(props.startedAt);
  return (
    <>
      <span class="hr-dot" role="img" aria-label={t("running")} />
      {started && runningFor(started.getTime(), now)}
    </>
  );
}

const hrefOf = (run: Run) =>
  run.newest.id ? `#/requests?trace=${encodeURIComponent(run.newest.id)}` : "#/requests";

function Latest(props: { running: ActiveRequest[]; events: UsageEvent[]; names: Names; now: number }) {
  const running = [...props.running].sort((a, b) => b.started_at.localeCompare(a.started_at)).slice(0, ROWS);
  const runs = runsOf(props.events).slice(0, ROWS - running.length);
  return (
    <ol class="home-card">
      {running.map((r) => (
        <Row
          key={r.id}
          event={{ ...r, model: r.model ?? "" }}
          names={props.names}
          href="#/requests"
          running
          time={<RunningTime startedAt={r.started_at} />}
        />
      ))}
      {runs.map((run) => {
        const at = parseTime(run.newest.timestamp);
        return (
          <Row
            key={run.key}
            event={run.newest}
            names={props.names}
            href={hrefOf(run)}
            count={run.events.length}
            failed={run.newest.failed ? failureWord(run.newest) : undefined}
            time={at && clockText(at, props.now)}
          />
        );
      })}
    </ol>
  );
}

function Failed(props: { events: UsageEvent[]; total: number }) {
  const p = usePrivacy();
  const groups = failureGroups(props.events).slice(0, FAILURES_SHOWN);
  const n = props.total.toLocaleString();
  return (
    <section class="home-failed" data-part="home-failed" aria-label={t("failed")}>
      <Head
        title={t("failed")}
        href="#/requests?failed=1"
        link={t("allFailed", { n })}
        label={t("allFailedLabel", { n })}
      />
      {groups.length > 0 && (
        <ol class="home-card">
          {groups.map((f) => (
            <li key={`${f.word}${f.model}`}>
              <a class="hr-row" data-kind="failure" href={f.href}>
                <span class="hr-name">{f.word}</span>
                <span class="hr-model">{p.text(f.model)}</span>
                <span class="hr-time">{f.count.toLocaleString()}</span>
              </a>
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

interface RequestsProps {
  week: Read<UsageSummary>;
  latest: Read<UsageEvent[]>;
  failed: Read<UsageEvent[]>;
  running: ActiveRequest[];
  names: Names;
  clients?: SetupClient[];
  onRetry: () => unknown;
  now: number;
}

function Quiet(props: { children: ComponentChildren; alert?: boolean }) {
  return (
    <p class="home-card home-quiet" role={props.alert ? "alert" : undefined}>
      {props.children}
    </p>
  );
}

function LatestOrWhy(props: RequestsProps) {
  const week = props.week.data;
  const events = props.latest.data;
  if (week && !week.enabled)
    return (
      <Quiet>
        {t("recordOff")} <a href="#/settings/logging">{t("recordOn")}</a>
      </Quiet>
    );
  if (props.running.length > 0 || (events && events.length > 0))
    return <Latest running={props.running} events={events ?? []} names={props.names} now={props.now} />;
  if (!events)
    return props.latest.phase === "failed" ? (
      <Quiet alert>
        {t("readFailed")} <Button onClick={props.onRetry}>{tryAgainWord()}</Button>
      </Quiet>
    ) : (
      <Quiet>{t("loading")}</Quiet>
    );
  if (week && week.total_requests > 0) return <Quiet>{t("noneKept")}</Quiet>;
  const tool = props.clients && toolToConnect(props.clients);
  return (
    <Quiet>
      {t("none")}{" "}
      {tool && <a href="#/tools">{tool.name ? t("connect", { tool: tool.name }) : t("connectTool")}</a>}
    </Quiet>
  );
}

export function HomeRequests(props: RequestsProps) {
  const week = props.week.data;
  const reasons = props.week.phase === "ready" && props.failed.phase !== "loading" ? props.failed.data : [];
  return (
    <div class="home-pair">
      <section class="home-latest" data-part="home-requests" aria-label={t("title")}>
        <Head title={t("title")} href="#/requests" link={t("all")} />
        <LatestOrWhy {...props} />
      </section>
      {week?.enabled && week.failure_count > 0 && (
        <Failed events={reasons ?? []} total={week.failure_count} />
      )}
    </div>
  );
}
