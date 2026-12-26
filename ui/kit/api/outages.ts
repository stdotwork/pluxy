import type { Host } from "../host";
import { seg } from "./path";

export interface StandIn {
  model: string;
  provider: string;
  costs_per_use?: boolean;
}

export interface Outage {
  provider: string;
  since: string;
  last_failed: string;
  next_try: string;
  accounts: string[];
  failed_requests: number;
  status?: number;
  code?: string;
  unreached?: boolean;
  others_work: boolean;
  stand_in?: string;
  stand_ins?: StandIn[];
}

export const outagesApi = (host: Host) => ({
  outages: () => host.call<{ outages: Outage[] }>("GET", "/outages"),
  standIn: (provider: string, model: string) =>
    host.call<void>("PUT", `/outages/${seg(provider)}/stand-in`, { model }),
  endStandIn: (provider: string) => host.call<void>("DELETE", `/outages/${seg(provider)}/stand-in`),
});
