import type { Host } from "../host";

export interface CoreInstall {
  updatable: boolean;
  kind?: "installer" | "folder";
  dir?: string;
  program?: string;
  reason?: string;
  why?: string;
}

export interface CoreUpdateTask {
  action: "update" | "rollback";
  from: string;
  to?: string;
  state: "installing" | "restarting" | "installed" | "failed";
  error?: string;
  started_at: string;
}

export interface CoreUpdateDone {
  action: "update" | "rollback";
  from: string;
  to: string;
  at: string;
  reason?: string;
}

export interface CoreUpdate {
  version: string;
  install: CoreInstall;
  check: boolean;
  latest?: string;
  newer: boolean;
  checked_at?: string;
  check_error?: string;
  previous?: string;
  installed?: string;
  restart: "in_place" | "service" | "manual";
  task?: CoreUpdateTask;
  last?: CoreUpdateDone;
}

export const updateApi = (host: Host) => ({
  coreUpdate: () => host.call<CoreUpdate>("GET", "/update"),
  checkCoreUpdate: () => host.call<CoreUpdate>("POST", "/update/check"),
  updateCore: () => host.call<CoreUpdate>("POST", "/update"),
  rollbackCore: () => host.call<CoreUpdate>("POST", "/update/rollback"),
});
