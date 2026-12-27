import { seg } from "../api/path";
import type { Purpose } from "./catalog";

export interface ExtensionsAddress {
  show: "all" | "installed" | "available";
  query: string;
  slot?: string;
  purpose?: Purpose;
  pick?: string;
}

export const extensionHref = (id: string) => `#/extensions/${seg(id)}`;

export function extensionsHash(a: ExtensionsAddress): string {
  const q = new URLSearchParams();
  if (a.show !== "all") q.set("show", a.show);
  if (a.query) q.set("q", a.query);
  if (a.slot) q.set("slot", a.slot);
  if (a.purpose) q.set("for", a.purpose);
  const s = q.toString();
  return `${a.pick ? extensionHref(a.pick) : "#/extensions"}${s ? `?${s}` : ""}`;
}
