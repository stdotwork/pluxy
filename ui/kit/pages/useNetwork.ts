import type { NetworkStatus } from "../api/network";
import { type Loaded, useKit, useLoad, usePoll } from "../ui";

const POLL_MS = 5000;

export function useNetwork(): Loaded<NetworkStatus> {
  const { api } = useKit();
  const load = useLoad("network", api.network);
  usePoll(load.reload, POLL_MS, !load.loading);
  return load;
}
