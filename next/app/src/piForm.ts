import { hasSpaceOrControl, length } from "./textRules";

export const PACKAGE = "pluxy/pi-setup";
export const CLIENT = "Pi";

export const validModel = (m: string) => m.length > 0 && !hasSpaceOrControl(m) && length(m) <= 240;

function versionOf(v: string): number[] | undefined {
  const m = /^(\d+)\.(\d+)\.(\d+)(?:-pluxy\.(\d+))?$/.exec(v);
  return m ? [m[1], m[2], m[3], m[4] ?? "0"].map(Number) : undefined;
}

export function pluginNewer(installed: string | null, bundled: string): boolean {
  if (installed === null) return true;
  const a = versionOf(installed);
  const b = versionOf(bundled);
  if (!a || !b) return installed !== bundled;
  for (let i = 0; i < a.length; i++) {
    if ((b[i] as number) !== (a[i] as number)) return (b[i] as number) > (a[i] as number);
  }
  return false;
}

export type Where = "default" | "folder" | "links";

export const FILES = ["cliproxyapi.json", "settings.json", "cliproxyapi-models.json"] as const;

export function selectionFor(where: Where, folder: string): Record<string, unknown> {
  const f = folder.trim();
  if (where === "folder") return { folder: f };
  if (where === "links")
    return { targets: FILES.map((n) => ({ file: f ? `${f.replace(/\/+$/, "")}/${n}` : "" })) };
  return {};
}
