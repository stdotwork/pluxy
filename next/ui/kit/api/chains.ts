import { type Host, withEtag } from "../host";
import { one } from "./path";

export interface ChainStep {
  model: string;
  provider?: string;
  kind?: string;
  accounts?: string[];
}

export interface Chain {
  name: string;
  steps: ChainStep[];
}

export const chainsApi = (host: Host) => ({
  chains: () => withEtag(host.call<{ chains: Chain[]; home?: string }>("GET", "/chains")),
  saveChain: (name: string, steps: ChainStep[], ifMatch?: string) =>
    host.call<Chain>("PUT", `/chains/${one(name)}`, { steps }, { ifMatch }),
  deleteChain: (name: string, ifMatch?: string) =>
    host.call<void>("DELETE", `/chains/${one(name)}`, undefined, { ifMatch }),
});
