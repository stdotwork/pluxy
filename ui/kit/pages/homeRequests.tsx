import type { ComponentChildren } from "preact";
import type { ActiveRequest } from "../api";
import type { SetupClient } from "../api/setup";
import type { UsageSummary } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { Icon } from "../icons";
import { tryAgainWord } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Button } from "../ui";
import { failureGroups, type Read, toolToConnect } from "./home.helpers";
import { RequestLines, type RequestNames } from "./requestLines";

const t = strings("home.requests", {
  title: "Requests",
  all: "All requests",
  failed: "Failed in the last 7 days",
  allFailed: "All {n}",
  allFailedLabel: "All {n} failed requests",
  recordOff: "pluxy is not keeping a record of requests.",
  recordOn: "Turn it on",
  none: "No requests yet.",
  noneKept: "No recent requests are kept.",
  connect: "Connect {tool}",
  connectTool: "Connect a tool",
  loading: "Loading…",
  readFailed: "Could not read the requests.",
});

const FAILURES_SHOWN = 5;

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
        <ol class="hr-list">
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
  names: RequestNames;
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
    return <RequestLines running={props.running} events={events ?? []} names={props.names} now={props.now} />;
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
