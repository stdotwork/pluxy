import type { Host, Reply } from "../host";
import { seg } from "./path";

export type SourceKind = "registry" | "url" | "github" | "git" | "folder" | "file";

export interface Source {
  kind: SourceKind | string;
  id?: string;
  registry?: string;
  url?: string;
  repo?: string;
  tag?: string;
  ref?: string;
  path?: string;
  commit?: string;
}

export interface Previous {
  version: string;
  source?: Source;
  registry?: string;
  tier?: string;
  signer?: string;
  revoked?: string;
  installed_at?: string;
}

export interface RolledBack {
  from: string;
  reason: string;
  at: string;
}

export interface Package {
  id: string;
  title?: string;
  summary?: string;
  version: string;
  source?: Source;
  registry: string;
  url: string;
  sha256: string;
  enabled: boolean;
  installed_at: string;
  state: string;
  error?: string;
  kinds?: string[];
  contributions?: Record<string, number>;
  permissions?: string[];
  settings?: boolean;
  reads_prompt?: boolean;
  trial?: boolean;
  tier?: string;
  signer?: string;
  revoked?: string;
  pinned?: boolean;
  previous?: Previous | null;
  rolled_back?: RolledBack;
  update?: string;
  home?: string;
}

export function quotaReaders(packages: readonly Pick<Package, "id" | "kinds">[]): ReadonlySet<string> {
  return new Set(packages.filter((p) => p.kinds?.includes("quota_reader")).map((p) => p.id));
}

export interface RegistryRelease {
  version: string;
  protocol: number[];
  platforms: string[];
  requires_core?: string;
  revoked?: string;
  runs_here?: boolean;
  why_not?: string;
}

export interface RegistryPackage {
  id: string;
  title?: string;
  summary?: string;
  kind?: string;
  kinds?: string[];
  tier?: string;
  signer?: string;
  suggest?: string[];
  slots?: string[];
  permissions?: string[];
  reads_prompt?: boolean;
  categories?: string[];
  releases: RegistryRelease[];
}

export interface Registry {
  name: string;
  url?: string;
  signer?: string;
  official?: boolean;
  key_id?: string;
  bundled?: boolean;
  packages?: RegistryPackage[];
  error?: string;
}

export interface Gate {
  id?: string;
  version?: string;
  source: Source;
  title?: string;
  summary?: string;
  kinds?: string[];
  permissions?: string[];
  reads_prompt?: boolean;
  sha256?: string;
  size?: number;
  tier: string;
  key_id?: string;
  signed_by?: string;
  notice: string;
}

export interface UpdatesReply {
  checked_at: string | null;
  updates: { id: string; installed: string; version: string; tier: string; signer?: string }[];
  errors: string[];
}

export interface InstallOptions {
  version?: string;
  trial?: boolean;
  replace?: boolean;
  consent?: { sha256?: string; version?: string };
}

export type Installed<P = Package> =
  | { kind: "done"; package: P; notice?: string }
  | { kind: "gate"; gate: Gate }
  | { kind: "failed"; reply: Reply<unknown> };

const isGate = (v: unknown): v is Gate =>
  typeof v === "object" &&
  v !== null &&
  "tier" in v &&
  typeof v.tier === "string" &&
  "source" in v &&
  typeof v.source === "object" &&
  v.source !== null;

export function gateOf(r: Reply<unknown>): Gate | undefined {
  if (r.status !== 409 || r.error?.code !== "unverified") return undefined;
  const d = r.details;
  const gate = typeof d === "object" && d !== null && "gate" in d ? d.gate : undefined;
  return isGate(gate) ? gate : undefined;
}

export function settle(r: Reply<{ package: Package; notice?: string }>): Installed {
  const gate = gateOf(r);
  if (gate) return { kind: "gate", gate };
  if (r.status >= 200 && r.status < 300 && r.body?.package)
    return { kind: "done", package: r.body.package, ...(r.body.notice ? { notice: r.body.notice } : {}) };
  return { kind: "failed", reply: r };
}

export function installBody(source: Source, o: InstallOptions = {}) {
  return {
    source,
    enable: true,
    ...((o.version ?? o.consent?.version) ? { version: o.version ?? o.consent?.version } : {}),
    ...(o.trial ? { trial: true } : {}),
    ...(o.replace ? { replace: true } : {}),
    ...(o.consent
      ? { allow_unverified: true, ...(o.consent.sha256 ? { expect_sha256: o.consent.sha256 } : {}) }
      : {}),
  };
}

export function uploadQuery(o: InstallOptions & { id?: string } = {}): string {
  const q = new URLSearchParams({ enable: "true" });
  if (o.id) q.set("id", o.id);
  const version = o.version ?? o.consent?.version;
  if (version) q.set("version", version);
  if (o.trial) q.set("trial", "true");
  if (o.replace) q.set("replace", "true");
  if (o.consent) q.set("allow_unverified", "true");
  if (o.consent?.sha256) q.set("expect_sha256", o.consent.sha256);
  return `?${q.toString()}`;
}

export const packagesApi = (host: Host) => ({
  packages: () => host.call<{ packages: Package[] }>("GET", "/packages"),
  registries: () => host.call<{ registries: Registry[] }>("GET", "/registries"),
  installFrom: async (source: Source, o: InstallOptions = {}) =>
    settle(
      await host.call<{ package: Package; notice?: string }>("POST", "/packages", installBody(source, o)),
    ),
  canUpload: () => host.upload !== undefined,
  uploadPackage: async (file: Blob, o: InstallOptions = {}): Promise<Installed> => {
    if (!host.upload) return { kind: "failed", reply: { status: 0 } };
    return settle(
      await host.upload<{ package: Package; notice?: string }>(`/packages/upload${uploadQuery(o)}`, file),
    );
  },
  setEnabled: (id: string, enabled: boolean) =>
    host.call<{ package: Package; notice?: string }>(
      "POST",
      `/packages/${seg(id)}/${enabled ? "enable" : "disable"}`,
    ),
  keepPackage: (id: string) => host.call<{ package: Package }>("POST", `/packages/${seg(id)}/keep`),
  removePackage: (id: string) => host.call<void>("DELETE", `/packages/${seg(id)}`),
  updates: () => host.call<UpdatesReply>("GET", "/packages/updates"),
  checkUpdates: () => host.call<UpdatesReply>("POST", "/packages/updates/check"),
  updatePackage: async (id: string, consent?: { sha256?: string }) =>
    settle(
      await host.call<{ package: Package; notice?: string }>(
        "POST",
        `/packages/${seg(id)}/update`,
        consent
          ? { allow_unverified: true, ...(consent.sha256 ? { expect_sha256: consent.sha256 } : {}) }
          : undefined,
      ),
    ),
  rollbackPackage: (id: string) =>
    host.call<{ package: Package; notice?: string }>("POST", `/packages/${seg(id)}/rollback`),
  pinPackage: (id: string) => host.call<{ package: Package }>("POST", `/packages/${seg(id)}/pin`),
  unpinPackage: (id: string) => host.call<{ package: Package }>("POST", `/packages/${seg(id)}/unpin`),
});
