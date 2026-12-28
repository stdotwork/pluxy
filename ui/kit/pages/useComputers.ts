import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "preact/hooks";
import {
  COMPUTERS_RUNNING,
  type ComputersRunning,
  type ComputersTraffic,
  DEVICE_ASKED,
  DEVICES_CHANGED,
  type Device,
  type DevicesReply,
  type HomeComputers,
  LINK_CHANGED,
  type LinkStatus,
} from "../api/devices";
import type { RunningRequest } from "../api/requests";
import type { EventSignal } from "../events";
import type { Reply } from "../host";
import { type Privacy, usePrivacy } from "../privacy";
import { useCoreEvents, useKit, useLoad, usePoll } from "../ui";
import { withRunning } from "./computers";

const POLL_MS = 5_000;
const REFRESH_MS = 60_000;
const TRAFFIC_MS = 30_000;
const TRAFFIC_POLL_MS = 3_000;
const COUNT_AFTER_MS = 1_500;
const SIBLINGS_MS = 3_000;

const DEVICE_EVENTS = [DEVICE_ASKED, DEVICES_CHANGED, LINK_CHANGED, "request.finished"];

export interface DevicesView {
  devices: DevicesReply;
  link: LinkStatus;
}

export const linkSession = (link: LinkStatus) =>
  link.state === "linked" ? `${link.home?.core_id}:${link.linked_at}` : undefined;

function usePendingUsage(view: DevicesView | undefined, loading: boolean) {
  const { api, unauthorized } = useKit();
  const [sample, setSample] = useState<{ view: DevicesView; count?: number }>();
  const changed = useRef(false);
  const wake = useRef<() => void>(undefined);
  useEffect(() => {
    if (loading) return;
    if (view?.link.state !== "linked" || view.link.usage_pending === undefined) {
      changed.current = false;
      return;
    }
    let live = true;
    let reading = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let delay = COUNT_AFTER_MS;
    let follow = view.link.connection === "online" && view.link.usage_pending > 0;
    const schedule = () => {
      if (reading || document.hidden || (!changed.current && !follow)) return;
      if (changed.current && delay > COUNT_AFTER_MS) {
        clearTimeout(timer);
        timer = undefined;
        delay = COUNT_AFTER_MS;
      }
      timer ??= setTimeout(read, delay);
    };
    const read = async () => {
      timer = undefined;
      if (document.hidden) return;
      reading = true;
      changed.current = false;
      const r = await api.linkStatus();
      if (!live) return;
      reading = false;
      if (r.status === 401) return unauthorized();
      const link = r.status === 200 ? r.body : undefined;
      const count = link && linkSession(link) === linkSession(view.link) ? link.usage_pending : undefined;
      setSample({ view, count });
      delay *= 2;
      follow =
        delay < REFRESH_MS && (!link || (link.connection === "online" && count !== undefined && count > 0));
      schedule();
    };
    wake.current = schedule;
    document.addEventListener("visibilitychange", schedule);
    schedule();
    return () => {
      live = false;
      wake.current = undefined;
      changed.current = false;
      clearTimeout(timer);
      document.removeEventListener("visibilitychange", schedule);
    };
  }, [view, loading, api, unauthorized]);
  const finished = () => {
    if (!loading && view?.link.usage_pending === undefined) return;
    changed.current = true;
    wake.current?.();
  };
  return { count: sample && sample.view === view ? sample.count : view?.link.usage_pending, finished };
}

export function deviceUsageArrived(signal: EventSignal): boolean {
  if (signal.kind !== "event" || signal.event.type !== DEVICES_CHANGED) return false;
  const { data } = signal.event;
  return typeof data === "object" && data !== null && "usage" in data && data.usage === true;
}

export function useDevices() {
  const { api } = useKit();
  const state = useLoad("devices", async (): Promise<Reply<DevicesView>> => {
    const [devices, link] = await Promise.all([api.devices(), api.linkStatus()]);
    if (!devices.body || devices.status >= 300) return { ...devices, body: undefined };
    if (!link.body || link.status >= 300) return { ...link, body: undefined };
    return { status: 200, body: { devices: devices.body, link: link.body } };
  });
  const data = state.data;
  const pending = usePendingUsage(state.phase === "ready" ? data : undefined, state.loading);
  const followed = useCoreEvents(DEVICE_EVENTS, (signal) => {
    if (signal.kind === "event" && signal.event.type === "request.finished") pending.finished();
    else if (!deviceUsageArrived(signal)) state.reload();
  });
  usePoll(state.reload, followed ? REFRESH_MS : POLL_MS, !state.loading);
  if (!data || pending.count === data.link.usage_pending) return state;
  return { ...state, data: { ...data, link: { ...data.link, usage_pending: pending.count } } };
}

const isRunning = (data: unknown): data is ComputersRunning =>
  typeof data === "object" &&
  data !== null &&
  "computer" in data &&
  typeof data.computer === "string" &&
  "running" in data &&
  Array.isArray(data.running);

export function useTrafficRead() {
  const { api } = useKit();
  const [changes, setChanges] = useState<ReadonlyMap<string, { at: number; change: ComputersRunning }>>(
    new Map(),
  );
  const state = useLoad("computersTraffic", async () => {
    const startedAt = Date.now();
    const r = await api.computersTraffic();
    return { ...r, body: r.body && { startedAt, traffic: r.body } };
  });
  const counting = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  useEffect(() => () => clearTimeout(counting.current), []);
  const countSoon = () => {
    counting.current ??= setTimeout(() => {
      counting.current = undefined;
      state.reload();
    }, COUNT_AFTER_MS);
  };
  const followed = useCoreEvents([COMPUTERS_RUNNING], (signal) => {
    if (signal.kind === "resync") return state.reload();
    const change = signal.event.data;
    if (!isRunning(change)) return;
    setChanges((all) => new Map(all).set(change.computer, { at: Date.now(), change }));
    countSoon();
  });
  usePoll(state.reload, followed ? TRAFFIC_MS : TRAFFIC_POLL_MS, !state.loading);
  const reloadConnections = useCallback(
    (joined: string[]) => {
      setChanges((all) => {
        const current = new Map(all);
        for (const id of joined) current.delete(id);
        return current;
      });
      state.reload();
    },
    [state.reload],
  );
  const snapshot = state.data;
  const traffic =
    snapshot &&
    [...changes.values()]
      .filter((c) => c.at >= snapshot.startedAt)
      .reduce((traffic, c) => withRunning(traffic, c.change), snapshot.traffic);
  return {
    traffic,
    staleAt: state.phase === "failed" ? state.at : undefined,
    loading: state.loading,
    countSoon,
    snapshot,
    reloadConnections,
  };
}

function useConnectedTraffic(devices: readonly Device[] | undefined) {
  const { traffic, staleAt, snapshot, reloadConnections, countSoon, loading } = useTrafficRead();
  const previous = useRef<Map<string, string | undefined>>(undefined);
  const [waiting, setWaiting] = useState<Set<string>>();
  const online = new Map(devices?.filter((d) => d.online).map((d) => [d.id, d.since]));
  useLayoutEffect(() => {
    setWaiting(undefined);
  }, [snapshot]);
  useLayoutEffect(() => {
    if (!devices) return;
    const before = previous.current;
    previous.current = online;
    if (!before) return;
    const joined = [...online.keys()].filter((id) => !before.has(id) || before.get(id) !== online.get(id));
    if (!joined.length) return;
    setWaiting((ids) => new Set([...(ids ?? []), ...joined]));
    reloadConnections(joined);
  }, [devices, reloadConnections]);
  if (!traffic?.computers?.length) return { traffic, countSoon, loading };
  const current = {
    ...traffic,
    computers: traffic.computers.map((c) => {
      if (!c.computer || !c.running.length) return c;
      if (staleAt === undefined && online.has(c.computer) && !waiting?.has(c.computer)) return c;
      return { ...c, running: [] };
    }),
  };
  return { traffic: current, countSoon, loading };
}

export function useTraffic(devices: readonly Device[] | undefined): ComputersTraffic | undefined {
  const { traffic, countSoon, loading } = useConnectedTraffic(devices);
  const queued = useRef(false);
  useCoreEvents([DEVICES_CHANGED], (signal) => {
    if (!deviceUsageArrived(signal)) return;
    if (loading) queued.current = true;
    else countSoon();
  });
  useEffect(() => {
    if (loading || !queued.current) return;
    queued.current = false;
    countSoon();
  }, [loading]);
  return traffic;
}

export function useRunningElsewhere(devices: readonly Device[] | undefined): RunningRequest[] {
  return runningElsewhere(useConnectedTraffic(devices).traffic, usePrivacy());
}

export function runningElsewhere(traffic: ComputersTraffic | undefined, p: Privacy): RunningRequest[] {
  return (traffic?.computers ?? [])
    .filter((c) => c.computer !== "")
    .flatMap((c) => c.running.map((r) => ({ ...r, device: c.computer, computer: c.name && p.id(c.name) })));
}

export function useSiblings(
  session: string | undefined,
  connection: LinkStatus["connection"],
): HomeComputers | undefined {
  const { api } = useKit();
  const state = useLoad("homeComputers", async () => {
    if (!session) return { status: 200, body: undefined };
    const r = await api.homeComputers();
    return { ...r, body: r.body && { ...r.body, session } };
  });
  useEffect(() => {
    if (session) state.reload();
  }, [session, connection]);
  usePoll(state.reload, SIBLINGS_MS, !!session && connection === "online" && !state.loading);
  if (!session) return undefined;
  const current = state.data?.session === session ? state.data : undefined;
  return state.phase === "failed" ? { since: "", hours: 0, computers: [], ...current, why: "away" } : current;
}
