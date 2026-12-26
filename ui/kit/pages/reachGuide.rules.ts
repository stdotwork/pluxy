import type { LocalDetail, NetworkMethod, TailscaleDetail } from "../api/network";
import type { CoreSettings } from "../api/settings";
import { isLoopbackHost } from "../loopback";
import { parseListen } from "./configAccess.rules";

export type Destination = "phone" | "computer";
export type Path = "local" | "tailscale";

export function reachStep(
  path: Path,
  destination: Destination,
  settings: Pick<CoreSettings, "listen" | "listen_after_restart" | "management_allow_remote">,
  method?: NetworkMethod,
) {
  if (!method || method.id !== path) return { kind: "checking" } as const;
  let addresses: string[];
  if (path === "local") {
    if (settings.listen_after_restart) return { kind: "restart" } as const;
    const listen = parseListen(settings.listen);
    if (!listen?.port || (method.detail as LocalDetail | undefined)?.listen !== settings.listen)
      return { kind: "checking" } as const;
    if (isLoopbackHost(listen.host)) return { kind: "open", listen: `0.0.0.0:${listen.port}` } as const;
    addresses = (method.addresses ?? []).filter((a) => a.kind === "home").map((a) => a.url);
  } else {
    if (method.state !== "running" || !method.share || method.share.state === "trouble")
      return { kind: "blocked" } as const;
    if (method.share.state === "off") {
      if ((method.detail as TailscaleDetail | undefined)?.magic_dns === false)
        return { kind: "blocked" } as const;
      return { kind: "share" } as const;
    }
    addresses = method.share.url ? [method.share.url] : [];
  }
  const origins = addresses.flatMap((address) => {
    if (!URL.canParse(address)) return [];
    const url = new URL(address);
    if (
      !["http:", "https:"].includes(url.protocol) ||
      url.username ||
      url.password ||
      url.pathname !== "/" ||
      url.search ||
      url.hash ||
      isLoopbackHost(url.hostname)
    )
      return [];
    return [url.origin];
  });
  if (!origins.length) return { kind: "blocked" } as const;
  if (destination === "phone" && !settings.management_allow_remote)
    return { kind: "manage", origins } as const;
  return { kind: "ready", origins } as const;
}
