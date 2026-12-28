import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { DEVICES_CHANGED, problem, type UsageSummary } from "../api";
import { useNewestRead, useRefreshSource } from "../refresh";
import { strings } from "../strings";
import { useCoreEvents, useKit, usePoll } from "../ui";
import { bucketStarts, weekOffsets } from "./activity";
import {
  comparable,
  midnight,
  queriesOf,
  readKey,
  spanOf,
  type UsageSpan,
  type UsageView,
} from "./usageView";

export const USAGE_AFTER_MS = 10_000;

export interface UsageRead {
  key: string;
  view: UsageView;
  span: UsageSpan;
  now: UsageSummary;
  before?: UsageSummary;
}

const t = strings("usage.days", {
  starts: "This core groups whole hours. Days can start at {times} local time.",
  edges:
    "Days start at local midnight. Older cores and hourly totals can include requests from the previous or next day.",
  approximate: "Some dates are approximate. Only hourly totals remain for requests near midnight.",
});

export function dayNotice({ now, before, span }: UsageRead) {
  const compared = comparable(now, before, span);
  if (now.day_basis === "approximate" || (compared && before?.day_basis === "approximate"))
    return t("approximate");
  if (now.day_basis === "local") return;
  const end = midnight(span.since, span.unit === "hour" ? 1 : span.starts.length);
  const offsets = weekOffsets((compared ? span.before : span).since.getTime(), end.getTime());
  if (offsets.some((offset) => offset % 60))
    return span.unit === "hour" ? t("edges") : t("starts", { times: bucketStarts(0, offsets) });
}

interface State {
  read?: UsageRead;
  at?: number;
  failed?: { key: string; error: string };
}

export interface UsageLoaded extends State {
  loading: boolean;
  reload: () => void;
}

// The Requests chart only needs the current period. Usage also loads devices and a comparison.
export function useUsage(view: UsageView, reloadDevices?: () => void): UsageLoaded {
  const { api, unauthorized } = useKit();
  const [state, setState] = useState<State>({});
  const [loading, setLoading] = useState(true);
  const viewRef = useRef(view);
  viewRef.current = view;
  const compared = useRef<{ query: string; body: UsageSummary }>(undefined);
  const newest = useNewestRead();
  const read = async (isNewest: () => boolean): Promise<boolean> => {
    const asked = viewRef.current;
    const key = readKey(asked);
    const span = spanOf(asked);
    const queries = queriesOf(asked, span);
    setLoading(true);
    const had = compared.current?.query === queries.before ? compared.current.body : undefined;
    const [now, before] = await Promise.all([
      api.usage(queries.now),
      !reloadDevices ? undefined : had ? { status: 200, body: had } : api.usage(queries.before),
    ]);
    if (!isNewest()) return false;
    setLoading(false);
    if (now.status === 401 || before?.status === 401) {
      unauthorized();
      return false;
    }
    const error = problem(now);
    const { body } = now;
    if (error !== undefined || !body) {
      setState((s) => ({ ...s, failed: { key, error: error ?? "" } }));
      return false;
    }
    const then = before && problem(before) === undefined ? before.body : undefined;
    if (then) compared.current = { query: queries.before, body: then };
    setState({ read: { key, view: asked, span, now: body, before: then }, at: Date.now() });
    return true;
  };
  const due = useRef<ReturnType<typeof setTimeout>>(undefined);
  const changed = useRef(false);
  const load = useCallback(async (): Promise<boolean> => {
    if (changed.current) {
      changed.current = false;
      reloadDevices?.();
      compared.current = undefined;
      clearTimeout(due.current);
      due.current = undefined;
    }
    const ok = await newest.start(read);
    answered(ok);
    return ok;
  }, [api, unauthorized, newest, reloadDevices]);
  const answered = useRefreshSource("usage", load);
  const key = readKey(view);
  useEffect(() => {
    void load();
    return newest.drop;
  }, [key]);
  usePoll(load, 60_000);
  useEffect(() => {
    const shown = () => {
      if (changed.current && document.visibilityState === "visible") void load();
    };
    if (reloadDevices) document.addEventListener("visibilitychange", shown);
    return () => {
      document.removeEventListener("visibilitychange", shown);
      clearTimeout(due.current);
    };
  }, [load, reloadDevices]);
  useCoreEvents(reloadDevices ? ["request.finished", DEVICES_CHANGED] : ["request.finished"], (signal) => {
    if (signal.kind === "resync" || signal.event.type === DEVICES_CHANGED) {
      if (!reloadDevices) return;
      changed.current = true;
    }
    if (due.current !== undefined || document.visibilityState !== "visible") return;
    due.current = setTimeout(() => {
      due.current = undefined;
      if (!changed.current || document.visibilityState === "visible") void load();
    }, USAGE_AFTER_MS);
  });
  const reload = useCallback(() => {
    compared.current = undefined;
    void load();
  }, [load]);
  return { ...state, loading, reload };
}
