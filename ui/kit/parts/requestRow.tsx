import type { ComponentChildren } from "preact";
import { useState } from "preact/hooks";
import type { ClientKey } from "../api/config";
import type { Package } from "../api/packages";
import type { UsageEvent } from "../api/usageEvents";
import { TraceId } from "../base";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { failureWord } from "../states";
import { strings } from "../strings";
import { formatTime, fullTime, parseTime } from "../time";
import { Facts } from "../ui";
import { accountHref, providerName, requestSource } from "./account";
import { ProviderMark } from "./providerMark";

const t = strings("parts.requestRow", {
  succeeded: "Succeeded",
  account: "Account",
  provider: "Provider",
  modelUsed: "Model used",
  key: "Key",
  madeBy: "Made by",
  madeByPackage: "{name}, an extension",
  path: "Path",
  tokens: "Tokens",
  trace: "Trace",
  tokenCounts: "in {input}, out {output}, cached {cached}",
  attempts: "Attempts",
  underMs: "<1 ms",
  ms: "{count} ms",
  seconds: "{count} s",
  minutes: "{minutes}m {seconds}s",
  first: "1st",
  second: "2nd",
  third: "3rd",
  nth: "{count}th",
  backup: "A backup answered, on the {nth} try",
});

function ordinal(n: number): string {
  if (n === 1) return t("first");
  if (n === 2) return t("second");
  if (n === 3) return t("third");
  return t("nth", { count: n });
}

const n = (v: number | undefined) => (v ?? 0).toLocaleString();

export function timeTaken(ms: number): string {
  if (Math.round(ms) < 1) return t("underMs");
  if (ms < 1000) return t("ms", { count: Math.round(ms) });
  if (ms < 60_000) return t("seconds", { count: (ms / 1000).toFixed(1) });
  return t("minutes", { minutes: Math.floor(ms / 60_000), seconds: Math.round((ms % 60_000) / 1000) });
}

export function ResultMark(props: { failed: boolean; label?: string; size?: number }) {
  const size = props.size ?? 16;
  return (
    <svg
      class="result-mark"
      data-part="result-mark"
      data-outcome={props.failed ? "failed" : "ok"}
      viewBox="0 0 16 16"
      width={size}
      height={size}
      role={props.label ? "img" : undefined}
      aria-label={props.label}
      aria-hidden={props.label ? undefined : "true"}
      focusable="false"
    >
      <circle cx="8" cy="8" r="7" />
      <path d={props.failed ? "M5.6 5.6l4.8 4.8M10.4 5.6l-4.8 4.8" : "M4.9 8.3l2.1 2.1 4.1-4.5"} />
    </svg>
  );
}

export function RequestResult(props: { event: UsageEvent }) {
  if (!props.event.failed) {
    return (
      <span class="request-result" data-result="ok">
        <Icon name="check" label={t("succeeded")} />
      </span>
    );
  }
  return (
    <span class="request-result" data-result="failed">
      <Icon name="needsYou" />
      <span>{failureWord(props.event)}</span>
    </span>
  );
}

export const requestHref = (id?: string) =>
  id ? `#/requests?trace=${encodeURIComponent(id)}` : "#/requests";

export function RequestRow(props: {
  event: UsageEvent;
  name?: (account: string, stored?: string) => string;
  keys?: ClientKey[];
  packages?: Package[];
  note?: string;
  story?: ComponentChildren;
  trace?: "link" | "text";
  compact?: boolean;
  open?: boolean;
  onToggle?: (open: boolean) => void;
}) {
  const p = usePrivacy();
  const [ownOpen, setOwnOpen] = useState(false);
  const e = props.event;
  const name = props.name ?? ((id: string, stored?: string) => p.id(stored?.trim() || id));
  const account = e.account ? name(e.account, e.account_name) : undefined;
  const model = p.text(e.model);
  const when = parseTime(e.timestamp);
  const full = when ? fullTime(when) : e.timestamp;
  if (props.compact) {
    const tries = e.tried?.length ?? 0;
    return (
      <a
        class="request-row"
        data-part="request-row"
        data-compact=""
        data-failed={e.failed ? "" : undefined}
        href={requestHref(e.id)}
      >
        <ResultMark failed={e.failed} label={e.failed ? undefined : t("succeeded")} size={14} />
        <time class="request-time" dateTime={e.timestamp} title={full}>
          {when ? formatTime(when, "clock") : e.timestamp}
        </time>
        <span class="request-model" title={model}>
          <ProviderMark extension={e.provider} size="small" />
          <span class="request-model-name">{model}</span>
        </span>
        <span class="request-account" title={account}>
          {account}
        </span>
        <span class="request-result" data-result={e.failed ? "failed" : "ok"}>
          {e.failed ? (
            <span class="request-chip" data-tone="danger">
              {failureWord(e)}
            </span>
          ) : tries > 1 ? (
            <span class="request-chip" title={t("backup", { nth: ordinal(tries) })}>
              {ordinal(tries)}
            </span>
          ) : null}
        </span>
      </a>
    );
  }
  const open = props.open ?? ownOpen;
  const toggle = () => {
    setOwnOpen(!open);
    props.onToggle?.(!open);
  };
  const source = requestSource({ event: e, keys: props.keys, packages: props.packages, mask: p.id });
  const key = source?.name;
  const tokens = e.tokens ?? {};
  const tried = e.tried ?? [];
  return (
    <div
      class="request-row"
      data-part="request-row"
      data-open={open ? "" : undefined}
      data-failed={e.failed ? "" : undefined}
    >
      <button type="button" class="request-line" aria-expanded={open} onClick={toggle}>
        <time class="request-time" dateTime={e.timestamp} title={full}>
          {when ? formatTime(when, "clockSeconds") : e.timestamp}
        </time>
        <span class="request-model" title={model}>
          {model}
        </span>
        <span class="request-account" title={account}>
          {account}
          {props.note && <span class="request-note"> {props.note}</span>}
        </span>
        <span class="request-key" title={key}>
          {key}
        </span>
        <span class="request-tokens">{tokens.total_tokens === undefined ? "" : n(tokens.total_tokens)}</span>
        <span class="request-taken">{timeTaken(e.latency_ms)}</span>
        <RequestResult event={e} />
        <span class="request-chevron">
          <Icon name="chevron" />
        </span>
      </button>
      {open && (
        <div class="request-detail">
          {props.story && <div class="request-story">{props.story}</div>}
          {tried.length > 1 && (
            <div class="request-attempts">
              <h3>{t("attempts")}</h3>
              <ol>
                {tried.map((x, i) => (
                  <li key={i}>
                    <a href={accountHref(x.account)}>{name(x.account)}</a>{" "}
                    <span class="request-attempt-provider">{providerName(x.provider)}</span>{" "}
                    {x.model && (
                      <>
                        <span class="request-attempt-model mono">{p.text(x.model)}</span>{" "}
                      </>
                    )}
                    <span class="request-attempt-result" data-result={x.result === "ok" ? "ok" : "failed"}>
                      {x.result === "ok" ? t("succeeded") : failureWord(x.result)}
                    </span>
                  </li>
                ))}
              </ol>
            </div>
          )}
          <Facts
            rows={[
              [t("account"), e.account && <a href={accountHref(e.account)}>{account}</a>],
              [t("provider"), e.provider && providerName(e.provider)],
              [
                t("modelUsed"),
                e.served_model && e.served_model !== e.model ? (
                  <span class="mono">{p.text(e.served_model)}</span>
                ) : undefined,
              ],
              [t("key"), source?.kind === "key" ? source.name : undefined],
              [
                t("madeBy"),
                source?.kind === "package" ? t("madeByPackage", { name: source.name }) : undefined,
              ],
              [t("path"), e.endpoint && <span class="mono">{e.endpoint}</span>],
              [
                t("tokens"),
                tokens.input_tokens === undefined && tokens.output_tokens === undefined
                  ? undefined
                  : t("tokenCounts", {
                      input: n(tokens.input_tokens),
                      output: n(tokens.output_tokens),
                      cached: n(tokens.cached_tokens),
                    }),
              ],
              [
                t("trace"),
                e.id && (
                  <TraceId
                    id={e.id}
                    href={
                      props.trace === "text"
                        ? undefined
                        : `#/settings/logging/log/${encodeURIComponent(e.id)}`
                    }
                  />
                ),
              ],
            ]}
          />
        </div>
      )}
    </div>
  );
}
