import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import { type Api, runningExtensions } from "./api";
import type { EventHub } from "./events";
import { groupAccounts } from "./pages/home.helpers";
import { usePoll } from "./ui";

const POLL_MS = 60_000;
const EVENTS = ["account.changed", "core.started", "package.changed", "config.changed"] as const;

export function useNeedsYou(api: Api, events: EventHub, active: boolean): number | undefined {
  const [count, setCount] = useState<number>();
  const asked = useRef(0);
  const read = useCallback(async () => {
    const n = ++asked.current;
    const [accounts, status] = await Promise.all([api.accounts(), api.status()]);
    if (n !== asked.current) return;
    const list = accounts.status === 200 ? accounts.body?.accounts : undefined;
    if (!list) return setCount(undefined);
    const statusFailed = status.status !== 200 || status.body === undefined;
    const running = statusFailed ? undefined : runningExtensions(status.body);
    setCount(groupAccounts(list, running, Date.now(), statusFailed).counts.needs);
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
