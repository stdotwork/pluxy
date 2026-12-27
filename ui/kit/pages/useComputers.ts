import { useEffect, useRef, useState } from "preact/hooks";
import {
  COMPUTERS_RUNNING,
  type ComputersRunning,
  type ComputersTraffic,
  DEVICE_ASKED,
  DEVICES_CHANGED,
  type DevicesReply,
  type HomeComputers,
  LINK_CHANGED,
  type LinkStatus,
} from "../api/devices";
import type { RunningRequest } from "../api/requests";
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

const DEVICE_EVENTS = [DEVICE_ASKED, DEVICES_CHANGED, LINK_CHANGED];

export interface DevicesView {
  devices: DevicesReply;
  link: LinkStatus;
}

export function useDevices() {
  const { api } = useKit();
  const state = useLoad("devices", async (): Promise<Reply<DevicesView>> => {
    const [devices, link] = await Promise.all([api.devices(), api.linkStatus()]);
    if (!devices.body || devices.status >= 300) return { ...devices, body: undefined };
    if (!link.body || link.status >= 300) return { ...link, body: undefined };
    return { status: 200, body: { devices: devices.body, link: link.body } };
  });
  const followed = useCoreEvents(DEVICE_EVENTS, () => state.reload());
  usePoll(state.reload, followed ? REFRESH_MS : POLL_MS, !state.loading);
  return state;
}

const isRunning = (data: unknown): data is ComputersRunning =>
  typeof data === "object" &&
  data !== null &&
  "computer" in data &&
  typeof data.computer === "string" &&
  "running" in data &&
  Array.isArray(data.running);

export function useTraffic(): ComputersTraffic | undefined {
  return useTrafficRead().traffic;
}

export function useTrafficRead() {
  const { api } = useKit();
  const [changes, setChanges] = useState<ReadonlyMap<string, { at: number; change: ComputersRunning }>>(
    new Map(),
  );
  const countedAt = useRef(0);
  const state = useLoad("computersTraffic", async () => {
    const at = Date.now();
    const r = await api.computersTraffic();
    countedAt.current = at;
    return r;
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
  const traffic =
    state.data &&
    [...changes.values()]
      .filter((c) => c.at >= countedAt.current)
      .reduce((traffic, c) => withRunning(traffic, c.change), state.data);
  return { traffic, staleAt: state.phase === "failed" ? state.at : undefined, countSoon };
}

export function useRunningElsewhere(): RunningRequest[] {
  return runningElsewhere(useTraffic(), usePrivacy());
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
