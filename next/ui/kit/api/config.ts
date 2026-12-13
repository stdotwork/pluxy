import { type Host, withEtag } from "../host";
import { one } from "./path";

export interface ClientKey {
  id: string;
  masked: string;
  label?: string;
}

export interface ConfigDocument {
  format: "json" | "yaml";
  hash: string;
  content: string;
}
export interface ConfigValidation {
  valid: boolean;
  notices?: string[];
  error?: string;
}
export interface ConfigHistoryEntry {
  id: number;
  at: string;
  by: string;
  why: string;
  hash: string;
  sections?: string[];
  current: boolean;
}
export interface ConfigHistoryVersion extends ConfigHistoryEntry {
  format: "json" | "yaml";
  content: string;
  now: string;
}
export const configApi = (host: Host) => ({
  configHistory: () => host.call<{ entries: ConfigHistoryEntry[] }>("GET", "/config/history"),
  configRevision: (id: number) => host.call<ConfigHistoryVersion>("GET", `/config/history/${id}`),
  restoreConfig: (id: number) =>
    host.call<{ restored: number; changed: boolean }>("POST", `/config/history/${id}/restore`),
  config: () => host.call<ConfigDocument>("GET", "/config"),
  validateConfig: (content: string) => host.call<ConfigValidation>("POST", "/config/validate", { content }),
  saveConfig: (content: string, base_hash: string) =>
    host.call<ConfigDocument>("PUT", "/config", { content, base_hash }),
  clientKeys: () => withEtag(host.call<{ keys: ClientKey[] }>("GET", "/client-keys")),
  addClientKey: (label?: string) =>
    host.call<{ key: ClientKey; value: string }>("POST", "/client-keys", label ? { label } : undefined),
  renameClientKey: (id: string, label: string, ifMatch?: string) =>
    host.call<ClientKey>("PATCH", `/client-keys/${one(id)}`, { label: label.trim() || null }, { ifMatch }),
  deleteClientKey: (id: string, ifMatch?: string) =>
    host.call<void>("DELETE", `/client-keys/${one(id)}`, undefined, { ifMatch }),
  revealClientKey: (id: string) =>
    host.call<{ key: ClientKey; value: string }>("POST", `/client-keys/${one(id)}/reveal`),
  rotateManagementKey: () => host.call<{ value?: string }>("POST", "/management-key/rotate"),
});
