import { reply } from "./host";

export interface DevicePage {
  id: string;
  title: string;
  short: string;
  url: string;
}

export interface DeviceImport {
  package: string;
  contract: number[];
  operations: string[];
  required: boolean;
}

export interface DeviceExports {
  contract: number;
  operations: string[];
}

export interface DeviceRelease {
  version: string;
  sha256: string;
  size: number;
  installed_at: number;
  manifest_version: number;
  app_version: number;
  host_versions: number[];
  ui_version?: number;
  pages: DevicePage[];
  resources: string[];
  declared: DeviceResource[];
  signer: DeviceSigner | null;
  settings: boolean;
  tier: "web" | "native";
  operations: [string, string, string][];
  imports: DeviceImport[];
  exports: DeviceExports | null;
}

export interface DeviceResource {
  id: string;
  kind: "file" | "subtree";
  operations: string[];
}

export interface DeviceSigner {
  publisher: string;
  key_id: string;
  public_key: string;
  source: string;
  approved: boolean;
  access: boolean;
}

export interface AccessGrant {
  id: string;
  package: string;
  resource: string;
  kind: "file" | "subtree";
  operations: string[];
  selected: string;
  target: string;
  sha256: string;
  session_only: boolean;
  changed: boolean;
  granted_at: number;
}

export interface AccessList {
  signers: { publisher: string; source: string; key_id: string; public_key: string }[];
  grants: AccessGrant[];
  warning?: string | null;
}

export type DeviceTrust = "verified" | "bundled" | "unverified";

export interface DevicePackage {
  id: string;
  enabled: boolean;
  trust: DeviceTrust;
  tier: "web" | "native";
  authorized: boolean;
  imports_allowed: boolean;
  source: { kind: "local" | "registry"; name: string; index?: string };
  active: DeviceRelease;
  last_good?: DeviceRelease;
}

export interface DeviceCatalog {
  safe_mode: boolean;
  packages: DevicePackage[];
  warning?: string;
}

export interface DeviceOffer {
  id: string;
  versions: string[];
  bundled_sha256?: string;
  trust: DeviceTrust;
  refused?: string;
}

export interface DeviceRegistry {
  name: string;
  url: string;
  error?: string;
  packages: DeviceOffer[];
}

export function newest<T>(apply: (value: T) => void): (reply: Promise<T>) => void {
  let n = 0;
  return (reply) => {
    const mine = ++n;
    reply.then((v) => {
      if (mine === n) apply(v);
    });
  };
}

export const device = {
  list: () => reply<DeviceCatalog>("device_list"),
  registries: () => reply<DeviceRegistry[]>("device_registries"),
  install: (registry: string, id: string, version?: string) =>
    reply<DeviceCatalog>("device_install", { registry, id, version: version ?? null }),
  installFile: () => reply<DeviceCatalog>("device_install_file"),
  setEnabled: (id: string, enabled: boolean) => reply<DeviceCatalog>("device_enable", { id, enabled }),
  remove: (id: string) => reply<DeviceCatalog>("device_remove", { id }),
  rollback: (id: string) => reply<DeviceCatalog>("device_rollback", { id }),
  setImports: (id: string, allowed: boolean) => reply<DeviceCatalog>("device_imports", { id, allowed }),
};

export const access = {
  list: () => reply<AccessList>("access_list"),
  approveSigner: (id: string) => reply<{ outcome: "approved" | "cancelled" }>("access_signer", { id }),
  grant: (id: string, resource: string) =>
    reply<{ outcome: "granted" | "cancelled"; grant?: AccessGrant }>("access_grant", { id, resource }),
  revoke: (grant: string) => reply<{ finished: number }>("access_revoke", { grant }),
};
