import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type Api, runningExtensions } from "./api";
import { DEVICE_ASKED, DEVICES_CHANGED, deviceUsageArrived } from "./api/devices";
import type { EventHub } from "./events";
import { thingsNeeding } from "./parts/problems";
import { accountStatus } from "./parts/status";
import { usePoll } from "./ui";

const POLL_MS = 60_000;
const EVENTS = ["account.changed", "core.started", "package.changed", "config.changed"] as const;

export function useNeedsYou(api: Api, events: EventHub, active: boolean): number | undefined {
  const [count, setCount] = useState<number>();
  const asked = useRef(0);
  const read = useCallback(async () => {
    const n = ++asked.current;
    const [accounts, status, packages] = await Promise.all([api.accounts(), api.status(), api.packages()]);
    if (n !== asked.current) return;
    const list = accounts.status === 200 ? accounts.body?.accounts : undefined;
    if (!list) return setCount(undefined);
    const statusFailed = status.status !== 200 || status.body === undefined;
    const running = statusFailed ? undefined : runningExtensions(status.body);
    setCount(
      thingsNeeding(
        list.map((account) => ({
          account,
          status: accountStatus(account, {
            now: Date.now(),
            running,
            safeMode: !statusFailed && status.body?.safe_mode,
            unchecked: statusFailed,
            packages: packages.status === 200 ? packages.body?.packages : undefined,
          }),
        })),
      ),
    );
  }, [api]);
  const [following, setFollowing] = useState(false);
  useEffect(() => {
    if (!active) {
      asked.current++;
      setCount(undefined);
      return;
    }
    void read();
    return events.subscribe(EVENTS, () => void read(), setFollowing);
  }, [active, events, read]);
  usePoll(read, POLL_MS, active && !following);
  return count;
}

export function useDeviceSummary(api: Api, events: EventHub, active: boolean) {
  const [change, setChange] = useState(0);
  const [hasDevices, setHasDevices] = useState(false);
  const retry = useRef(false);
  const [count, setCount] = useState(0);
  const [following, setFollowing] = useState(false);
  const asked = useRef(0);
  const read = useCallback(async () => {
    const n = ++asked.current;
    const r = await api.devices();
    if (n !== asked.current) return;
    retry.current = !r.body;
    if (r.body) {
      setCount(r.body.requests?.length ?? 0);
      setHasDevices(!!r.body.devices?.length);
    }
  }, [api]);
  useEffect(() => {
    if (!active) {
      asked.current++;
      setHasDevices(false);
      return setCount(0);
    }
    void read();
  }, [active, change, read]);
  useEffect(() => {
    if (!active) return;
    return events.subscribe(
      [DEVICE_ASKED, DEVICES_CHANGED],
      (signal) => {
        if (retry.current || !deviceUsageArrived(signal)) setChange(++asked.current);
      },
      setFollowing,
    );
  }, [active, events]);
  usePoll(read, POLL_MS, active && !following);
  return { asking: count, hasDevices };
}
