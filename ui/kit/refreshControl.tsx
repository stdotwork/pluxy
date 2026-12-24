import { useEffect, useState } from "preact/hooks";
import { Button } from "./base";
import type { RefreshHub } from "./refresh";
import { strings } from "./strings";
import { fullTime, relativeTime } from "./time";

const t = strings("refresh", {
  refresh: "Refresh",
  tip: "Refresh (R)",
  tipAt: "Refresh (R), last updated {time}",
  updated: "Updated {when}",
  done: "Page refreshed",
  failed: "Could not refresh everything",
});

export const STAMP_AFTER_MS = 2 * 60_000;
const STAMP_LOOK_MS = 15_000;

function Stamp(props: { at: number; short: boolean }) {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), STAMP_LOOK_MS);
    return () => clearInterval(timer);
  }, [props.at]);
  if (now - props.at < STAMP_AFTER_MS) return null;
  const at = new Date(props.at);
  const when = relativeTime(at, now);
  return (
    <time class="refresh-time" data-part="refreshed-at" dateTime={at.toISOString()} title={fullTime(at)}>
      {props.short ? when : t("updated", { when })}
    </time>
  );
}

export function RefreshControl(props: { hub: RefreshHub; short: boolean }) {
  const { hub } = props;
  const [state, setState] = useState(hub.state);
  useEffect(() => {
    const read = () => setState(hub.state());
    read();
    return hub.subscribe(read);
  }, [hub]);
  if (!state.offered) return null;
  const { at, phase } = state;
  return (
    <span class="page-refresh" data-part="page-refresh" data-phase={phase}>
      {at !== undefined && phase !== "done" && <Stamp at={at} short={props.short} />}
      <span class="refresh-action">
        <Button
          size="small"
          variant="ghost"
          icon={phase === "done" ? "check" : phase === "failed" ? "alert" : "refresh"}
          title={at === undefined ? t("tip") : t("tipAt", { time: fullTime(new Date(at)) })}
          keys="R"
          busy={phase === "running"}
          disabled={state.disabled}
          onClick={() => void hub.refresh()}
        >
          {t("refresh")}
        </Button>
      </span>
      <span class="sr-only" role="status">
        {phase === "done" ? t("done") : phase === "failed" ? t("failed") : ""}
      </span>
    </span>
  );
}
