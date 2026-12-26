import type { Host } from "../host";

export interface Revision {
  revision: number;
  hash?: string;
  at: string;
  error?: string;
}

export interface ExtensionStatus {
  id: string;
  version: string;
  generation: number;
  state: string;
  pid?: number;
  restarts: number;
  crashes_in_a_row: number;
  last_error?: string;
  retry_at?: string;
  active_requests: number;
  current: boolean;
  memory_bytes?: number;
}

export interface Status {
  safe_mode: boolean;
  desired: Revision;
  active: Revision;
  extensions: ExtensionStatus[];
  version: string;
  commit: string;
  built: string;
  management_api?: number;
  listen?: string;
  listen_after_restart?: string;
  can_restart?: boolean;
  starts_with_computer?: boolean;
  service_command?: string;
  trouble?: string[];
  can_start_with_computer?: boolean;
  memory_bytes?: number;
}

export interface RestartReply {
  restarting: boolean;
  listen?: string;
}

export const statusApi = (host: Host) => ({
  status: () => host.call<Status>("GET", "/status"),
  restartCore: () => host.call<RestartReply>("POST", "/restart"),
  startWithComputer: (on: boolean) => host.call<{ on: boolean }>("PUT", "/start-with-computer", { on }),
});
