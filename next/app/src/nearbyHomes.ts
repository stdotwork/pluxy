import type { NearbyHome } from "../../ui/kit/host";
import type { TailscaleDiscovery } from "./host";

export function nearbyHomes(found: TailscaleDiscovery): NearbyHome[] {
  if (found.state !== "running") return [];
  return found.machines
    .flatMap((m) => {
      const way = m.ways[0];
      return way ? [{ name: m.name, address: way.url }] : [];
    })
    .sort((a, b) => a.name.localeCompare(b.name));
}
