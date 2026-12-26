import type { LocalDetail, NetworkStatus } from "../api/network";

export function addressesAt(listen: string, status?: NetworkStatus): string[] {
  const local = status?.methods.find((m) => m.id === "local");
  const at = (local?.detail as LocalDetail | undefined)?.listen;
  return at === listen ? (local?.addresses ?? []).map((a) => a.url) : [];
}
