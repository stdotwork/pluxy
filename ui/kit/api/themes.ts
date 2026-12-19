import type { Host } from "../host";
import { seg } from "./path";

export interface StoredTheme {
  id: string;
  name: string;
  bytes: number;
  source?: "stored" | "package";
  package?: string;
}

export interface StoredThemes {
  current: string;
  themes: StoredTheme[];
}

export interface CoreAppearance {
  theme: string;
  mode: string;
  plans: string;
  density: string;
  layout: Record<string, string>;
  saved: boolean;
}

export interface AppearancePatch {
  mode?: string;
  plans?: string;
  density?: string;
  layout?: Record<string, string | null>;
}

export const themesApi = (host: Host) => ({
  storedThemes: () => host.call<StoredThemes>("GET", "/themes"),
  themeFile: (id: string) => host.call<unknown>("GET", `/themes/${seg(id)}`),
  storeTheme: (id: string, file: unknown) => host.call<StoredTheme>("PUT", `/themes/${seg(id)}`, file),
  removeStoredTheme: (id: string) => host.call<void>("DELETE", `/themes/${seg(id)}`),
  selectTheme: (id: string) => host.call<{ id: string }>("PUT", "/theme", { id }),
  appearance: () => host.call<CoreAppearance>("GET", "/appearance"),
  setAppearance: (patch: AppearancePatch) => host.call<CoreAppearance>("PATCH", "/appearance", patch),
});
