import type { Status } from "./api/status";
import { strings } from "./strings";

export const MANAGEMENT_API: { oldest: number; newest: number } = { oldest: 2, newest: 2 };

export type Surface = "page" | "app";

export interface Mismatch {
  older: "pluxy" | "client";
  coreApi?: number;
  coreVersion?: string;
}

export function mismatchOf(
  status: Pick<Status, "management_api" | "version"> | undefined,
): Mismatch | undefined {
  if (!status || (status.management_api === undefined && !status.version)) return undefined;
  const api = status.management_api;
  const facts = {
    ...(api === undefined ? {} : { coreApi: api }),
    ...(status.version ? { coreVersion: status.version } : {}),
  };
  if (api === undefined || api < MANAGEMENT_API.oldest) return { older: "pluxy", ...facts };
  if (api > MANAGEMENT_API.newest) return { older: "client", ...facts };
  return undefined;
}

const t = strings("compat", {
  pluxyOlderApp: "pluxy is older than this app.",
  pluxyOlderPage: "pluxy is older than this page.",
  pluxyOlderAbout: "Features that need a newer pluxy are hidden or turned off until it is updated.",
  clientOlderApp: "This app is older than pluxy.",
  clientOlderAppAbout: "Newer features of pluxy may be missing or not work here until you update the app.",
  clientOlderPage: "pluxy was updated after this page opened.",
  clientOlderPageAbout: "Reload the page to get the one that matches.",
  needsNewerPluxy: "Needs a newer pluxy. Update pluxy to turn this on.",
  reload: "Reload page",
});

export function mismatchTitle(m: Mismatch, surface: Surface): string {
  if (m.older === "pluxy") return surface === "app" ? t("pluxyOlderApp") : t("pluxyOlderPage");
  return surface === "app" ? t("clientOlderApp") : t("clientOlderPage");
}

export function mismatchAbout(m: Mismatch, surface: Surface): string {
  if (m.older === "pluxy") return t("pluxyOlderAbout");
  return surface === "app" ? t("clientOlderAppAbout") : t("clientOlderPageAbout");
}

export const needsNewerPluxy = (): string => t("needsNewerPluxy");
export const reloadLabel = (): string => t("reload");
