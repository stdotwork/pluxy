import { useRef } from "preact/hooks";
import type { Account, Chain, Package, Status } from "../api";
import type { UsageSummary } from "../api/usage";
import type { UsageEventsReply } from "../api/usageEvents";
import { useCoreEvents, useKit } from "../ui";
import { usageQuery } from "./accountPanel.helpers";
import { ACCOUNTS_POLL_MS } from "./accounts";
import { useRound } from "./round";

export type AccountRound = {
  accounts: { accounts: Account[] };
  status: Status;
  week: UsageSummary;
  latest: UsageEventsReply;
  chains: { chains: Chain[] };
  packages: { packages: Package[] };
};

const LATEST_READ = 30;
const SNAPSHOT_MS = 60_000;
const SETUP_EVENTS = ["package.changed", "config.changed", "link.changed", "core.started"];

export function useAccountRound(id: string) {
  const { api } = useKit();
  const filter = { since: "7d", account: id, model: "", provider: "", key_id: "", failed: "" };
  const unchanged = useRef(new Set<keyof AccountRound>());
  const following = useCoreEvents(SETUP_EVENTS, () => unchanged.current.clear());
  return useRound<AccountRound>(
    {
      accounts: api.accounts,
      status: api.status,
      week: () => api.usage(usageQuery({ account: id })),
      latest: () => api.usageEventsBefore(filter, 0, LATEST_READ),
      chains: api.chains,
      packages: api.packages,
    },
    ACCOUNTS_POLL_MS,
    true,
    (key, previous) => {
      if (key === "accounts" || key === "week" || key === "latest") return true;
      const same = unchanged.current.has(key);
      unchanged.current.add(key);
      return (
        !same || !following || previous.phase === "failed" || Date.now() - (previous.at ?? 0) >= SNAPSHOT_MS
      );
    },
  );
}
