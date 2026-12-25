import type { ComponentChildren } from "preact";
import type { UsageEvent } from "../api/usageEvents";
import { accountHref, ProviderMark, providerName, timeTaken } from "../parts";
import { failureWord } from "../states";
import { strings } from "../strings";

const t = strings("requests.timeline", {
  title: "What happened",
  succeeded: "Succeeded",
  first: "First word after {time}",
  waiting: "Waiting",
  replying: "Replying",
  before: "{time} before the first account",
  between: "{result}, after {time}",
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
  const list: Attempt[] = tried.map((x) => ({
    account: x.account,
    provider: x.provider,
    model: x.model,
    result: x.result,
    ...(x.took_ms ? { start: x.start_ms ?? 0, took: x.took_ms } : {}),
  }));
  if (list.length === 0 && e.account && !e.failed)
    list.push({
      account: e.account,
      provider: e.provider ?? "",
      model: e.upstream_model,
      result: "ok",
    });
  const [only] = list;
  if (list.length === 1 && only && only.took === undefined && e.latency_ms > 0)
    Object.assign(only, { start: 0, took: e.latency_ms });
  const last = list[list.length - 1];
  if (last && e.ttft_ms !== undefined && last.start !== undefined && e.ttft_ms >= last.start)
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
        <i data-phase="waiting" title={t("waiting")} style={{ width: share(waited, took) }} />
        {first !== undefined && <i data-phase="replying" title={t("replying")} />}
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
  if (attempts.length === 0) return null;
  const timed = attempts.every((x) => x.took !== undefined);
  const total = Math.max(1, e.latency_ms, ...attempts.map((x) => (x.start ?? 0) + (x.took ?? 0)));
  const lead = attempts[0]?.start ?? 0;
  return (
    <section class="request-attempts" data-part="request-timeline" data-timed={timed ? "" : undefined}>
      <h3>{t("title")}</h3>
      {timed && lead >= 50 && <p>{t("before", { time: timeTaken(lead) })}</p>}
      <ol>
        {attempts.map((x, i) => {
          const ok = x.result === "ok";
          const word = ok ? t("succeeded") : failureWord(x.result, e.status);
          return (
            <li key={i} data-result={ok ? "ok" : "failed"}>
              <span class="attempt-row">
                <ProviderMark extension={x.provider} size="small" />
                <span class="attempt-who">
                  <a href={accountHref(props.idOf(x.account))}>{name(x.account)}</a>
                  <span class="request-attempt-provider">
                    {providerName(x.provider)}
                    {x.model && (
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
              {timed && <Track of={x} total={total} />}
              {x.first !== undefined && (
                <span class="attempt-note">{t("first", { time: timeTaken(x.first) })}</span>
              )}
              {ok && props.why && <p class="attempt-why">{props.why}</p>}
            </li>
          );
        })}
      </ol>
      {timed ? (
        <p class="attempt-duration" aria-hidden="true">
          <span>0</span>
          <span>{timeTaken(total)}</span>
        </p>
      ) : (
        <p>{t("untimed")}</p>
      )}
    </section>
  );
}
