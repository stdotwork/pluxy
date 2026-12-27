import type { ComponentChildren } from "preact";
import type { ClientKey, Package, RunningRequest } from "../api";
import type { UsageEvent } from "../api/usageEvents";
import { ProviderMark, providerName, requestHref, requestSource } from "../parts";
import { usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { clockText, parseTime } from "../time";
import { SLOW_MS } from "./activity";
import { runsOf } from "./requestRuns";
import { FOLLOW_POLL_MS } from "./requestsLive";
import { runningFor, SourceMark, useSeconds } from "./requestsRunning";

const t = strings("requestLines", {
  count: "{n} requests",
  times: "×{n}",
  running: "Running",
  on: "On {computer}",
  elsewhere: "On another computer",
  waitingOn: "Waiting on {provider}",
  waitingTry: "Waiting on {provider}, try {n}",
  choosing: "Choosing an account",
  replying: "{account} is replying",
  silent: "Nothing from {provider} for {time}",
  quiet: "{account} went quiet {time} ago",
});

const ROWS = 5;

export interface RequestNames {
  account: (id: string, stored?: string) => string;
  keys?: ClientKey[];
  packages?: Package[];
  here?: string;
}

function Row(props: {
  event: Pick<
    UsageEvent,
    | "key_id"
    | "label"
    | "package"
    | "model"
    | "provider"
    | "account"
    | "account_name"
    | "device"
    | "device_name"
  >;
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
  const machine = e.device_name || (!e.device && names.here);
  const computer = machine && p.id(machine);
  const account = !props.ofAccount && e.account ? names.account(e.account, e.account_name) : undefined;
  return (
    <li>
      <a
        class="hr-row"
        href={props.href}
        data-part={props.ofAccount ? "request-row" : "home-request"}
        data-running={props.running === undefined ? undefined : ""}
      >
        <span class="hr-tool" title={(!props.ofAccount && computer) || undefined}>
          {!props.ofAccount && !source && computer && <span class="hr-name">{t("on", { computer })}</span>}
          {source && (
            <>
              <SourceMark event={e} keys={names.keys} name={source.name} kind={source.kind} />
              <span class="hr-name">
                {source.name}
                {computer && <span class="on-computer"> {computer}</span>}
              </span>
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

const QUIET_MS = 2 * FOLLOW_POLL_MS;

export interface RunningState {
  words: string;
  slow: boolean;
  time?: string;
}

export function runningState(r: RunningRequest, account: RequestNames["account"], now: number): RunningState {
  const started = parseTime(r.started_at)?.getTime();
  const heard = parseTime(r.progress_at)?.getTime() ?? started;
  const time = started === undefined ? undefined : runningFor(started, now);
  if (r.device)
    return { words: r.computer ? t("on", { computer: r.computer }) : t("elsewhere"), slow: false, time };
  const quiet = heard !== undefined && now - heard >= QUIET_MS ? runningFor(heard, now) : undefined;
  const words = (): string => {
    if (!r.provider) return t("choosing");
    if (r.replying) {
      const name = r.account ? account(r.account, r.account_name) : providerName(r.provider);
      return quiet ? t("quiet", { account: name, time: quiet }) : t("replying", { account: name });
    }
    const provider = providerName(r.provider);
    if (quiet && r.progress_at) return t("silent", { provider, time: quiet });
    const n = r.attempts ?? 1;
    return n > 1 ? t("waitingTry", { provider, n }) : t("waitingOn", { provider });
  };
  const waitsLong = !r.replying && started !== undefined && now - started >= SLOW_MS;
  return { words: words(), slow: quiet !== undefined || waitsLong, time };
}

function RunningRow(props: { request: RunningRequest; names: RequestNames; ofAccount?: boolean }) {
  const { request: r, names } = props;
  const now = useSeconds();
  const state = runningState(r, names.account, now);
  return (
    <Row
      event={{ ...r, model: r.model ?? "" }}
      names={names}
      ofAccount={props.ofAccount}
      href="#/requests"
      running={state.words}
      time={
        <>
          <span class="hr-dot" role="img" aria-label={t("running")} data-slow={state.slow ? "" : undefined} />
          {state.time}
        </>
      }
    />
  );
}

export function RequestLines(props: {
  running: RunningRequest[];
  events: UsageEvent[];
  names: RequestNames;
  now: number;
  rows?: number;
  ofAccount?: boolean;
}) {
  const rows = props.rows ?? ROWS;
  const running = [...props.running]
    .sort((a, b) => Number(!!a.replying) - Number(!!b.replying) || a.started_at.localeCompare(b.started_at))
    .slice(0, rows);
  const runs = runsOf(props.events).slice(0, rows - running.length);
  return (
    <ol class="hr-list" data-of-account={props.ofAccount ? "" : undefined}>
      {running.map((r) => (
        <RunningRow key={r.id} request={r} names={props.names} ofAccount={props.ofAccount} />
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
