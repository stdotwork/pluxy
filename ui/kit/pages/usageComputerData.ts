import { useEffect, useState } from "preact/hooks";
import { type Device, LINK_CHANGED, type LinkStatus, type UsageGroup, type UsageSummary } from "../api";
import { useTurnedSource } from "../refresh";
import { parseTime } from "../time";
import { useCoreEvents, useKit } from "../ui";

export function remainderOf(u: UsageSummary, groups: readonly UsageGroup[]): UsageGroup | undefined {
  const sum = (pick: (g: UsageGroup) => number | undefined) => groups.reduce((n, g) => n + (pick(g) ?? 0), 0);
  const requests = u.total_requests - sum((g) => g.total_requests);
  if (requests <= 0) return undefined;
  const failed = Math.max(0, u.failure_count - sum((g) => g.failure_count));
  const tokens = Math.max(0, (u.tokens?.total_tokens ?? 0) - sum((g) => g.tokens?.total_tokens));
  const cents = (v: number) => Math.max(0, Math.round(v * 1e9) / 1e9);
  return {
    name: "",
    total_requests: requests,
    success_count: requests - failed,
    failure_count: failed,
    success_rate: (requests - failed) / requests,
    tokens: {
      input_tokens: 0,
      output_tokens: 0,
      reasoning_tokens: 0,
      cached_tokens: 0,
      cache_creation_tokens: 0,
      total_tokens: tokens,
    },
    cost_usd: cents((u.cost_usd ?? 0) - sum((g) => g.cost_usd)),
    subscription_cost_usd: cents((u.subscription_cost_usd ?? 0) - sum((g) => g.subscription_cost_usd)),
    unpriced_subscription_requests: Math.max(
      0,
      (u.unpriced_subscription_requests ?? 0) - sum((g) => g.unpriced_subscription_requests),
    ),
    unpriced_requests: Math.max(0, (u.unpriced_requests ?? 0) - sum((g) => g.unpriced_requests)),
  };
}

export function useLocalComputer(needed: boolean) {
  return useLocalLink(needed)?.core_id;
}

export function useLocalLink(needed: boolean) {
  const { api, unauthorized } = useKit();
  const [link, setLink] = useState<Pick<LinkStatus, "core_id" | "name"> & { homeAt?: number }>();
  const { turn, next, settle } = useTurnedSource("devices");
  useCoreEvents([LINK_CHANGED], next, false);
  useEffect(() => {
    if (!needed) return settle(turn, true);
    let live = true;
    void api.linkStatus().then((r) => {
      if (!live) return;
      if (r.status === 401) return unauthorized();
      const local = r.status === 200 ? r.body : undefined;
      if (local?.core_id)
        setLink({
          core_id: local.core_id,
          name: local.name,
          homeAt: local.state === "none" ? turn : undefined,
        });
      else setLink((last) => last && { core_id: last.core_id, name: "" });
      settle(turn, !!local?.core_id);
    });
    return () => {
      live = false;
    };
  }, [api, unauthorized, needed, turn, settle]);
  return link && { ...link, homeId: needed && link.homeAt === turn ? link.core_id : undefined };
}

export function offlineBefore(devices: readonly Device[], device?: string, end = Date.now()) {
  return devices.flatMap((d) => {
    if (d.online !== false || (device && d.id !== device)) return [];
    const seen = parseTime(d.last_seen);
    return seen && seen.getTime() < end ? [{ id: d.id, seen }] : [];
  });
}
