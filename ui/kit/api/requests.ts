import type { Host } from "../host";

export interface ActiveRequest {
  id: string;
  started_at: string;
  endpoint?: string;
  format?: string;
  stream?: boolean;
  model?: string;
  key_id?: string;
  client_ip?: string;
  account?: string;
  account_name?: string;
  provider?: string;
  upstream_model?: string;
  attempts?: number;
  progress_at?: string;
  replying?: boolean;
}

export interface RunningRequest extends ActiveRequest {
  device?: string;
  computer?: string;
  label?: string;
}

export interface ActiveRequestsReply {
  requests: ActiveRequest[];
}

export const requestsApi = (host: Host) => ({
  cancelRequest: (trace: string) =>
    host.call<{ request: ActiveRequest }>("POST", `/requests/${encodeURIComponent(trace)}/cancel`),
  requestsNow: (signal?: AbortSignal) =>
    host.call<ActiveRequestsReply>("GET", "/requests", undefined, signal && { signal }),
});
