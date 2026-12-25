import type { ComponentChildren } from "preact";
import type { ActiveRequest, ClientKey, Package } from "../api";
import type { UsageEvent } from "../api/usageEvents";
import { ProviderMark, requestHref, requestSource } from "../parts";
import { usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { clockText, parseTime } from "../time";
import { runsOf } from "./requestRuns";
import { runningFor, SourceMark, useSeconds } from "./requestsRunning";

const t = strings("requestLines", {
  count: "{n} requests",
  times: "×{n}",
  running: "Running",
});

const ROWS = 5;

export interface RequestNames {
  account: (id: string, stored?: string) => string;
  keys?: ClientKey[];
  packages?: Package[];
}

function Row(props: {
  event: Pick<UsageEvent, "key_id" | "label" | "package" | "model" | "provider" | "account" | "account_name">;
  names: RequestNames;
  href: string;
  count?: number;
  failed?: string;
  running?: boolean;
  ofAccount?: boolean;
  time: ComponentChildren;
}) {
  const p = usePrivacy();
  const { event: e, names } = props;
  const source = requestSource({ event: e, keys: names.keys, packages: names.packages, mask: p.id });
  const account = !props.ofAccount && e.account ? names.account(e.account, e.account_name) : undefined;
  return (
    <li>
      <a
        class="hr-row"
        href={props.href}
        data-part={props.ofAccount ? "request-row" : "home-request"}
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

export function RequestLines(props: {
  running: ActiveRequest[];
  events: UsageEvent[];
  names: RequestNames;
  now: number;
  rows?: number;
  ofAccount?: boolean;
}) {
  const rows = props.rows ?? ROWS;
  const running = [...props.running].sort((a, b) => b.started_at.localeCompare(a.started_at)).slice(0, rows);
  const runs = runsOf(props.events).slice(0, rows - running.length);
  return (
    <ol class="hr-list" data-of-account={props.ofAccount ? "" : undefined}>
      {running.map((r) => (
        <Row
          key={r.id}
          event={{ ...r, model: r.model ?? "" }}
          names={props.names}
          ofAccount={props.ofAccount}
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
            ofAccount={props.ofAccount}
            href={requestHref(run.newest.id)}
            count={run.events.length}
            failed={run.newest.failed ? failureWord(run.newest) : undefined}
            time={at && clockText(at, props.now)}
          />
        );
      })}
    </ol>
  );
}
