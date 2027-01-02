import { type Host, type Reply, withEtag } from "../host";
import { one } from "./path";

export interface ClientKey {
  id: string;
  masked: string;
  label?: string;
  source?: "home";
  tools?: string[];
  ends_at?: string;
  ended_at?: string;
  ended?: boolean;
  accounts?: string[];
}

export interface KeyLimits {
  ends_at?: string | null;
  accounts?: string[] | null;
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
export type HistorySubject =
  { kind: "config" } | { kind: "account"; account: string } | { kind: "appearance" };
export type ConfigHistoryEntry = HistorySubject & {
  id: number;
  at: string;
  by: string;
  why: string;
  hash: string;
  sections?: string[];
  current: boolean;
};
export type ConfigHistoryVersion = ConfigHistoryEntry & {
  format: "json" | "yaml";
  content: string;
  now: string;
  now_hash?: string;
  gone?: boolean;
};
type Sent<T> = Omit<T, "kind" | "account"> & { kind?: string; account?: string };

const subjectOf = (sent: { kind?: string; account?: string }): HistorySubject => {
  if (sent.kind === "account" && sent.account) return { kind: "account", account: sent.account };
  if (sent.kind === "appearance") return { kind: "appearance" };
  return { kind: "config" };
};

const entryOf = ({ kind, account, ...rest }: Sent<ConfigHistoryEntry>): ConfigHistoryEntry => ({
  ...rest,
  ...subjectOf({ kind, account }),
});

const versionOf = ({ kind, account, ...rest }: Sent<ConfigHistoryVersion>): ConfigHistoryVersion => ({
  ...rest,
  ...subjectOf({ kind, account }),
});

export interface HistoryRestored {
  restored: number;
  changed: boolean;
  notes?: string[];
}
export const configApi = (host: Host) => ({
  configHistory: async (): Promise<Reply<{ entries: ConfigHistoryEntry[] }>> => {
    const r = await host.call<{ entries: Sent<ConfigHistoryEntry>[] }>("GET", "/config/history");
    return { ...r, body: r.body && { entries: r.body.entries.map(entryOf) } };
  },
  configRevision: async (id: number): Promise<Reply<ConfigHistoryVersion>> => {
    const r = await host.call<Sent<ConfigHistoryVersion>>("GET", `/config/history/${id}`);
    return { ...r, body: r.body && versionOf(r.body) };
  },
  restoreConfig: (id: number, ifMatch?: string) =>
    host.call<HistoryRestored>("POST", `/config/history/${id}/restore`, undefined, { ifMatch }),
  config: () => host.call<ConfigDocument>("GET", "/config"),
  validateConfig: (content: string) => host.call<ConfigValidation>("POST", "/config/validate", { content }),
  saveConfig: (content: string, base_hash: string) =>
    host.call<ConfigDocument>("PUT", "/config", { content, base_hash }),
  clientKeys: () => withEtag(host.call<{ keys: ClientKey[] }>("GET", "/client-keys")),
  addClientKey: (label?: string, limits?: KeyLimits) =>
    host.call<{ key: ClientKey; value: string }>(
      "POST",
      "/client-keys",
      label || limits ? { ...(label && { label }), ...limits } : undefined,
    ),
  limitClientKey: (id: string, limits: KeyLimits, ifMatch?: string) =>
    host.call<ClientKey>("PATCH", `/client-keys/${one(id)}`, limits, { ifMatch }),
  renameClientKey: (id: string, label: string, ifMatch?: string) =>
    host.call<ClientKey>("PATCH", `/client-keys/${one(id)}`, { label: label.trim() || null }, { ifMatch }),
  deleteClientKey: (id: string, ifMatch?: string) =>
    host.call<void>("DELETE", `/client-keys/${one(id)}`, undefined, { ifMatch }),
  revealClientKey: (id: string) =>
    host.call<{ key: ClientKey; value: string }>("POST", `/client-keys/${one(id)}/reveal`),
  rotateManagementKey: () => host.call<{ value?: string }>("POST", "/management-key/rotate"),
});
