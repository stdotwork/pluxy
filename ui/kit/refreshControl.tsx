import { useEffect, useId, useState } from "preact/hooks";
import { Button } from "./base";
import { usePrivacy } from "./privacy";
import { type RefreshHub, type RefreshState, useHubState } from "./refresh";
import { failedWords } from "./refreshNotice";
import { strings } from "./strings";
import { fullTime, relativeTime } from "./time";

const t = strings("refresh", {
  refresh: "Refresh",
  tip: "Refresh (R)",
  tipAt: "Refresh (R), last updated {time}",
  updated: "Updated {when}",
  live: "Live",
  offline: "Offline",
  offlineWhy: "pluxy isn’t answering. The information here may be out of date.",
  liveWhy: "This page follows pluxy and changes by itself. Last read {time}.",
  liveBare: "This page follows pluxy and changes by itself.",
  paused: "Paused",
  notLive: "This page does not change by itself. Refresh to read it again.",
  stale: "Last updated {when}",
  staleWhy: "The last refresh failed, so this may be out of date.",
  done: "Page refreshed",
});

const STAMP_LOOK_MS = 15_000;

function Stamp(props: { at: number; short: boolean; failed: boolean }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), STAMP_LOOK_MS);
    return () => clearInterval(timer);
  }, [props.at]);
  const at = new Date(props.at);
  const when = relativeTime(at, now);
  return (
    <time
      class="refresh-time"
      data-part="refreshed-at"
      dateTime={at.toISOString()}
      title={`${fullTime(at)}. ${t(props.failed ? "staleWhy" : "notLive")}`}
    >
      {props.short ? when : t(props.failed ? "stale" : "updated", { when })}
    </time>
  );
}

function Freshness(props: { state: Extract<RefreshState, { offered: true }>; short: boolean }) {
  const { at, live, paused, phase } = props.state;
  const failed = phase === "failed" || props.state.stale === true;
  if (paused !== undefined || (live && !failed)) {
    const title =
      paused ?? (at === undefined ? t("liveBare") : t("liveWhy", { time: fullTime(new Date(at)) }));
    return (
      <span
        class="refresh-state"
        data-part="refresh-state"
        data-state={paused === undefined ? "live" : "paused"}
        title={title}
      >
        {t(paused === undefined ? "live" : "paused")}
      </span>
    );
  }
  return at === undefined ? null : <Stamp at={at} short={props.short} failed={failed} />;
}

export function RefreshControl(props: { hub: RefreshHub; short: boolean; offline?: boolean }) {
  const { hub } = props;
  const p = usePrivacy();
  const state = useHubState(hub);
  const description = useId();
  if (!state.offered) return null;
  const { at, phase } = state;
  const freshness = props.offline ? (
    <span role="status" class="refresh-state" data-state="paused" title={t("offlineWhy")}>
      {t("offline")}
    </span>
  ) : (
    <Freshness state={state} short={props.short} />
  );
  return (
    <span class="page-refresh" data-part="page-refresh" data-phase={phase}>
      {!props.short && <span id={description}>{freshness}</span>}
      <span class="refresh-action">
        <Button
          size="small"
          variant="secondary"
          icon={phase === "done" ? "check" : phase === "failed" ? "alert" : "refresh"}
          title={at === undefined ? t("tip") : t("tipAt", { time: fullTime(new Date(at)) })}
          keys="R"
          label={t("refresh")}
          describedBy={description}
          busy={phase === "running"}
          disabled={state.disabled}
          onClick={() => void hub.refresh()}
        >
          {t("refresh")}
          {props.short && <span id={description}>{freshness}</span>}
        </Button>
      </span>
      <span class="sr-only" role="status">
        {phase === "done" ? t("done") : phase === "failed" ? failedWords(state.unread, p) : ""}
      </span>
    </span>
  );
}
