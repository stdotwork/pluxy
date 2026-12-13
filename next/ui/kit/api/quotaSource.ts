import type { Host } from "../host";
import type { ClientKey } from "./config";
import { one } from "./path";

export interface QuotaSourceTool {
  id: string;
  name: string;
  installed: boolean;
  connected: boolean;
  settings?: string;
  key?: ClientKey;
  problem?: string;
}

export interface QuotaSource {
  url: string;
  tools: QuotaSourceTool[];
}

export interface QuotaSourceConnection {
  tool: QuotaSourceTool;
  change: string;
  key_made?: boolean;
  key_removed?: boolean;
}

export const quotaSourceApi = (host: Host) => ({
  quotaSource: () => host.call<QuotaSource>("GET", "/setup/quota-source"),
  connectQuotaSource: (tool: string) =>
    host.call<QuotaSourceConnection>("POST", `/setup/quota-source/${one(tool)}/connect`),
  disconnectQuotaSource: (tool: string) =>
    host.call<QuotaSourceConnection>("POST", `/setup/quota-source/${one(tool)}/disconnect`),
  quotaKeys: () => host.call<{ keys: ClientKey[] }>("GET", "/quota-keys"),
  addQuotaKey: (label?: string) =>
    host.call<{ key: ClientKey; value: string }>("POST", "/quota-keys", label ? { label } : undefined),
  deleteQuotaKey: (id: string) => host.call<void>("DELETE", `/quota-keys/${one(id)}`),
  revealQuotaKey: (id: string) =>
    host.call<{ key: ClientKey; value: string }>("POST", `/quota-keys/${one(id)}/reveal`),
});
