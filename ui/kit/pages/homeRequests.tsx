import type { ComponentChildren } from "preact";
import type { RunningRequest } from "../api";
import type { SetupClient } from "../api/setup";
import type { UsageSummary } from "../api/usage";
import type { UsageEvent } from "../api/usageEvents";
import { Icon } from "../icons";
import { tryAgainWord } from "../parts";
import { strings } from "../strings";
import { Button } from "../ui";
import { type Read, toolToConnect } from "./home.helpers";
import { RequestLines, type RequestNames } from "./requestLines";

const t = strings("home.requests", {
  title: "Latest requests",
  all: "All requests",
  none: "No requests yet.",
  noneKept: "No recent requests are kept.",
  connect: "Connect {tool}",
  connectTool: "Connect a tool",
  loading: "Loading…",
  readFailed: "Could not read the requests.",
});

const ROWS = 8;

interface RequestsProps {
  usage: Read<UsageSummary>;
  latest: Read<UsageEvent[]>;
  running: RunningRequest[];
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
  const events = props.latest.data;
  if (props.running.length > 0 || (events && events.length > 0))
    return (
      <RequestLines
        running={props.running}
        events={events ?? []}
        names={props.names}
        now={props.now}
        rows={ROWS}
      />
    );
  if (!events)
    return props.latest.phase === "failed" ? (
      <Quiet alert>
        {t("readFailed")} <Button onClick={props.onRetry}>{tryAgainWord()}</Button>
      </Quiet>
    ) : (
      <Quiet>{t("loading")}</Quiet>
    );
  if (props.usage.data && props.usage.data.total_requests > 0) return <Quiet>{t("noneKept")}</Quiet>;
  const tool = props.clients && toolToConnect(props.clients);
  return (
    <Quiet>
      {t("none")}{" "}
      {tool && <a href="#/tools">{tool.name ? t("connect", { tool: tool.name }) : t("connectTool")}</a>}
    </Quiet>
  );
}

export function HomeRequests(props: RequestsProps) {
  if (props.usage.data && !props.usage.data.enabled && props.running.length === 0) return null;
  return (
    <section class="home-latest" data-part="home-requests" aria-label={t("title")}>
      <header class="home-section-head">
        <h2 class="home-section-title">{t("title")}</h2>
        <a class="home-section-link" href="#/requests">
          {t("all")}
          <Icon name="chevron" size={12} />
        </a>
      </header>
      <LatestOrWhy {...props} />
    </section>
  );
}
