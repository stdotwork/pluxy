import type { PageDef } from "../../ui/kit/shell";
import type { DeviceCatalog, DevicePackage, DeviceRegistry, DeviceTrust } from "./device";

export type AgentPage = PageDef & { package: string };

export const LAUNCHER = "pluxy/execution";

export type State = "offered" | "installed" | "enabled";

export interface Item {
  id: string;
  state: State;
  trust?: DeviceTrust;
  registry?: string;
  version?: string;
}

export function items(
  ids: string[],
  catalog?: DeviceCatalog,
  offers?: Pick<DeviceRegistry, "name" | "packages">[],
): Item[] {
  const out: Item[] = [];
  for (const id of ids) {
    const p: DevicePackage | undefined = catalog?.packages.find((x) => x.id === id);
    if (p) {
      const ready = p.enabled && (p.tier !== "native" || p.authorized);
      out.push({ id, state: ready ? "enabled" : "installed", ...(p.trust ? { trust: p.trust } : {}) });
      continue;
    }
    for (const r of offers ?? []) {
      const o = r.packages.find((x) => x.id === id && !x.refused && x.versions.length > 0);
      if (o) {
        out.push({
          id,
          state: "offered",
          ...(o.trust ? { trust: o.trust } : {}),
          registry: r.name,
          version: o.versions[0],
        });
        break;
      }
    }
  }
  return out;
}
