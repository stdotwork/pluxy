import { useState } from "preact/hooks";
import { problem, type RunningRequest } from "../api";
import { Button } from "../base";
import { ProviderMark, requestSource } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { useKit } from "../ui";
import { type RequestNames, runningState } from "./requestLines";
import { SourceMark, useSeconds } from "./requestsRunning";

const t = strings("requests.now", {
  title: "Running now",
  none: "Nothing is running",
  cancel: "Cancel",
  cancelName: "Cancel the request for {model}",
  failed: "Could not cancel it: {reason}",
  more: { one: "Show 1 more", other: "Show {count} more" },
  fewer: "Show fewer",
});

const FIRST = 5;

function NowRow(props: { request: RunningRequest; names: RequestNames; now: number; reload: () => unknown }) {
  const { request: r, names } = props;
  const { api, unauthorized } = useKit();
  const p = usePrivacy();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const state = runningState(r, names.account, props.now);
  const event = { ...r, model: r.model ?? "" };
  const source = requestSource({ event, keys: names.keys, packages: names.packages, mask: p.id });
  const cancel = async () => {
    setBusy(true);
    setError(undefined);
    const reply = await api.cancelRequest(r.id);
    if (reply.status === 401) return unauthorized();
    const why = reply.status === 404 ? undefined : problem(reply);
    if (why !== undefined) {
      setBusy(false);
      return setError(why);
    }
    await props.reload();
    setBusy(false);
  };
  return (
    <li class="now-row" data-part="request-running" data-slow={state.slow ? "" : undefined}>
      <span class="now-dot" aria-hidden="true" />
      <span class="now-what">
        {source && (
          <span class="now-tool">
            <SourceMark event={event} keys={names.keys} name={source.name} kind={source.kind} />
            <span>{source.name}</span>
          </span>
        )}
        <span class="now-model">{p.text(event.model)}</span>
      </span>
      <span class="now-state">
        {r.provider && <ProviderMark extension={r.provider} size="small" />}
        <span>{state.words}</span>
      </span>
      <span class="now-time">{state.time}</span>
      {!r.device && (
        <Button
          size="small"
          variant="ghost"
          busy={busy}
          disabled={busy}
          label={t("cancelName", { model: p.text(event.model) })}
          onClick={cancel}
        >
          {t("cancel")}
        </Button>
      )}
      {error && (
        <p class="now-error" role="alert">
          {t("failed", { reason: p.text(error) })}
        </p>
      )}
    </li>
  );
}

function NowRows(props: { requests: RunningRequest[]; names: RequestNames; reload: () => unknown }) {
  const now = useSeconds();
  const [all, setAll] = useState(false);
  const sorted = [...props.requests].sort((a, b) => a.started_at.localeCompare(b.started_at));
  const left = sorted.length - FIRST;
  return (
    <>
      <ul>
        {(all ? sorted : sorted.slice(0, FIRST)).map((r) => (
          <NowRow key={r.id} request={r} names={props.names} now={now} reload={props.reload} />
        ))}
      </ul>
      {left > 0 && (
        <div class="now-more">
          <Button size="small" variant="ghost" onClick={() => setAll(!all)}>
            {all ? t("fewer") : t("more", { count: left })}
          </Button>
        </div>
      )}
    </>
  );
}

export function RunningNow(props: {
  requests: RunningRequest[];
  names: RequestNames;
  reload: () => unknown;
}) {
  const count = props.requests.length;
  return (
    <section class="now-card" aria-labelledby="requests-now" data-part="requests-now">
      <header>
        <h2 id="requests-now">{t("title")}</h2>
        {count > 0 ? <span class="now-count">{count.toLocaleString()}</span> : <p>{t("none")}</p>}
      </header>
      {count > 0 && <NowRows {...props} />}
    </section>
  );
}
