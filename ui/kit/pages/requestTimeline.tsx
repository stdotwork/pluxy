import type { ComponentChildren } from "preact";
import type { UsageEvent } from "../api/usageEvents";
import { accountHref, ProviderMark, providerName, timeTaken } from "../parts";
import { failureWord } from "../states";
import { strings } from "../strings";

const t = strings("requests.timeline", {
  title: "Account attempts",
  total: "Request time",
  succeeded: "Succeeded",
  first: "First word after {time}",
  replied: "Replied for {time}",
  before: "{time} before the first account",
  between: "{result} · {time}",
  untimed: "pluxy did not time each account for this request.",
});

export interface Attempt {
  account: string;
  provider: string;
  model?: string;
  result: string;
  start?: number;
  took?: number;
  first?: number;
}

export function attemptsOf(e: UsageEvent): Attempt[] {
  const tried = e.tried ?? [];
  // Core rounds an attempt up to 1 ms even when the whole request took less.
  const list: Attempt[] = tried.map((x) => ({
    account: x.account,
    provider: x.provider,
    model: x.model,
    result: x.result,
    ...(e.latency_ms > 0 && x.took_ms && x.took_ms > 0 ? { start: x.start_ms ?? 0, took: x.took_ms } : {}),
  }));
  if (!list.length && e.account && !e.failed && (e.attempts ?? 1) === 1 && e.latency_ms > 0)
    list.push({
      account: e.account,
      provider: e.provider ?? "",
      model: e.upstream_model,
      result: "ok",
      start: 0,
      took: e.latency_ms,
    });
  const last = list[list.length - 1];
  if (
    last &&
    e.ttft_ms !== undefined &&
    last.start !== undefined &&
    last.took !== undefined &&
    e.ttft_ms >= last.start &&
    e.ttft_ms < last.start + last.took
  )
    last.first = e.ttft_ms;
  return list;
}

const share = (part: number, whole: number) =>
  `${(Math.min(1, Math.max(0, part / whole)) * 100).toFixed(2)}%`;

function Track({ of, total }: { of: Attempt; total: number }) {
  const { start = 0, took = 0, first } = of;
  const waited = first === undefined ? took : first - start;
  return (
    <span class="attempt-track" aria-hidden="true">
      <span
        class="attempt-bar"
        data-result={of.result === "ok" ? "ok" : "failed"}
        style={{ left: share(start, total), width: share(took, total) }}
      >
        <i data-phase="waiting" style={{ width: share(waited, took) }} />
        {first !== undefined && <i data-phase="replying" />}
      </span>
    </span>
  );
}

export function RequestTimeline(props: {
  event: UsageEvent;
  name: (account: string) => string;
  idOf: (account: string) => string;
  shownModel: (model: string) => string;
  why?: ComponentChildren;
}) {
  const { event: e, name } = props;
  const attempts = attemptsOf(e);
  if (!attempts.length) return props.why ? <p class="request-next">{props.why}</p> : null;
  const timed = attempts.every((x) => x.took !== undefined);
  const total = Math.max(1, e.latency_ms, ...attempts.map((x) => (x.start ?? 0) + (x.took ?? 0)));
  const otherModel = attempts.some((x) => x.model && x.model !== e.model);
  const lead = attempts[0]?.start ?? 0;
  return (
    <section class="request-attempts" data-part="request-timeline" data-timed={timed ? "" : undefined}>
      <h3>{t(e.tried?.length ? "title" : "total")}</h3>
      {props.why && <p class="attempt-why">{props.why}</p>}
      {timed && lead >= 50 && <p>{t("before", { time: timeTaken(lead) })}</p>}
      {timed && attempts.length > 1 && total > 1 && (
        <div class="attempt-scale" aria-hidden="true">
          <span>0</span>
          <span>{timeTaken(total / 2)}</span>
          <span>{timeTaken(total)}</span>
        </div>
      )}
      <ol>
        {attempts.map((x, i) => {
          const ok = x.result === "ok";
          const word = ok ? t("succeeded") : failureWord(x.result, e.status);
          return (
            <li key={i} data-result={ok ? "ok" : "failed"}>
              {e.tried?.length ? (
                <span class="attempt-row">
                  <ProviderMark extension={x.provider} size="small" />
                  <span class="attempt-who">
                    <a href={accountHref(props.idOf(x.account))}>{name(x.account)}</a>
                    <span class="request-attempt-provider">
                      {providerName(x.provider)}
                      {otherModel && x.model && (
                        <>
                          {" · "}
                          <span class="request-attempt-model mono">{props.shownModel(x.model)}</span>
                        </>
                      )}
                    </span>
                  </span>
                  <span class="request-attempt-result" data-result={ok ? "ok" : "failed"}>
                    {x.took === undefined ? word : t("between", { result: word, time: timeTaken(x.took) })}
                  </span>
                </span>
              ) : null}
              {timed && <Track of={x} total={total} />}
              {timed && x.first !== undefined && (
                <span class="attempt-notes">
                  <span data-phase="waiting">{t("first", { time: timeTaken(x.first) })}</span>
                  <span>{t("replied", { time: timeTaken((x.start ?? 0) + (x.took ?? 0) - x.first) })}</span>
                </span>
              )}
            </li>
          );
        })}
      </ol>
      {!timed && e.latency_ms > 0 && <p>{t("untimed")}</p>}
    </section>
  );
}
