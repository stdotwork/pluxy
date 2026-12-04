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

export const themesApi = (host: Host) => ({
  storedThemes: () => host.call<StoredThemes>("GET", "/themes"),
  themeFile: (id: string) => host.call<unknown>("GET", `/themes/${seg(id)}`),
  storeTheme: (id: string, file: unknown) => host.call<StoredTheme>("PUT", `/themes/${seg(id)}`, file),
  removeStoredTheme: (id: string) => host.call<void>("DELETE", `/themes/${seg(id)}`),
  selectTheme: (id: string) => host.call<{ id: string }>("PUT", "/theme", { id }),
});
