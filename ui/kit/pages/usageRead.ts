import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { DEVICES_CHANGED, deviceUsageArrived, problem, type UsageSummary } from "../api";
import type { CoreEvent } from "../events";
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
export const DEVICE_USAGE_MS = 500;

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
  following: boolean;
  loading: boolean;
  reload: () => void;
}

type Source = { reloadDevices: () => void } | { matches: (event: CoreEvent) => boolean };

export function useUsage(view: UsageView, source: Source): UsageLoaded {
  const reloadDevices = "reloadDevices" in source ? source.reloadDevices : undefined;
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
    const queries = queriesOf(asked, span, !!reloadDevices);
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
  const [pending, setPending] = useState(false);
  const changed = useRef(false);
  const load = useCallback(async (): Promise<boolean> => {
    setPending(false);
    if (changed.current) {
      changed.current = false;
      compared.current = undefined;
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
  const following = useCoreEvents(["request.finished", DEVICES_CHANGED], (signal) => {
    if (signal.kind === "resync") {
      reloadDevices?.();
      changed.current = true;
    } else if (signal.event.type === DEVICES_CHANGED) {
      if (!deviceUsageArrived(signal)) return reloadDevices?.();
      changed.current = true;
    } else if ("matches" in source && !source.matches(signal.event)) return;
    setPending(true);
  });
  // Coalesce bursts, including deliveries from linked computers. A slow read
  // finishes before the next starts, even if traffic never stops.
  useEffect(() => {
    if (!pending || loading) return;
    const shown = () => {
      if (document.visibilityState === "visible") void load();
    };
    const timer = setTimeout(shown, reloadDevices ? USAGE_AFTER_MS : DEVICE_USAGE_MS);
    document.addEventListener("visibilitychange", shown);
    return () => {
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", shown);
    };
  }, [pending, loading, load, reloadDevices]);
  const reload = useCallback(() => {
    compared.current = undefined;
    void load();
  }, [load]);
  return { ...state, following, loading, reload };
}
