import type { Host } from "../host";
import { one } from "./path";

export interface ChainStep {
  model: string;
  provider?: string;
  accounts?: string[];
}

export interface Chain {
  name: string;
  steps: ChainStep[];
}

export const chainsApi = (host: Host) => ({
  chains: () => host.call<{ chains: Chain[] }>("GET", "/chains"),
  saveChain: (name: string, steps: ChainStep[]) => host.call<Chain>("PUT", `/chains/${one(name)}`, { steps }),
  deleteChain: (name: string) => host.call<void>("DELETE", `/chains/${one(name)}`),
});
