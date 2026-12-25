import type { ComponentChildren } from "preact";
import type { ActiveRequest, ClientKey, Package } from "../api";
import type { UsageEvent } from "../api/usageEvents";
import { ProviderMark, providerName, requestHref, requestSource } from "../parts";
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
  waitingOn: "Waiting on {provider}",
  waitingTry: "Waiting on {provider}, try {n}",
  choosing: "Choosing an account",
  answering: "{account} is answering",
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
  running?: string;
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
        data-running={props.running === undefined ? undefined : ""}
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
          ) : props.running !== undefined ? (
            <>
              {e.provider && <ProviderMark extension={e.provider} size="small" />}
              <span class="hr-name">{props.running}</span>
            </>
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

const SLOW_MS = 30_000;

function RunningTime(props: { startedAt: string; waiting: boolean }) {
  const now = useSeconds();
  const started = parseTime(props.startedAt);
  const slow = props.waiting && !!started && now - started.getTime() >= SLOW_MS;
  return (
    <>
      <span class="hr-dot" role="img" aria-label={t("running")} data-slow={slow ? "" : undefined} />
      {started && runningFor(started.getTime(), now)}
    </>
  );
}

function waitWords(r: ActiveRequest, account: RequestNames["account"]): string {
  if (!r.provider) return t("choosing");
  if (r.first_output_at)
    return t("answering", {
      account: r.account ? account(r.account, r.account_name) : providerName(r.provider),
    });
  const provider = providerName(r.provider);
  const n = r.attempts ?? 1;
  return n > 1 ? t("waitingTry", { provider, n }) : t("waitingOn", { provider });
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
  const running = [...props.running]
    .sort(
      (a, b) =>
        Number(!!a.first_output_at) - Number(!!b.first_output_at) || a.started_at.localeCompare(b.started_at),
    )
    .slice(0, rows);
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
          running={waitWords(r, props.names.account)}
          time={<RunningTime startedAt={r.started_at} waiting={!r.first_output_at} />}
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
