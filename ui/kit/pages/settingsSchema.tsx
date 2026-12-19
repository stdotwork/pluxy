import { createContext } from "preact";
import { useContext } from "preact/hooks";
import type { ConfigDocument } from "../api/config";
import type { SettingInfo } from "../api/settings";
import { configText } from "./configStrings";

export const SettingsSchemaContext = createContext<readonly SettingInfo[] | undefined>(undefined);

export function useSettingInfo(key: string): SettingInfo | undefined {
  return useContext(SettingsSchemaContext)?.find((s) => s.name === key);
}

export function configKeyOf(
  key: string,
  info: SettingInfo | undefined,
  format: ConfigDocument["format"] | undefined,
): string | undefined {
  if (format === "json") return key;
  if (format === "yaml") return info?.yaml;
  return undefined;
}

export function lockedBecause(
  info: SettingInfo | undefined,
  format: ConfigDocument["format"] | undefined,
): string | undefined {
  if (info?.home) return configText("managedOnHome", { home: info.home });
  return onlyInJSON(info, format) ? configText("jsonOnly") : undefined;
}

export function onlyInJSON(
  info: SettingInfo | undefined,
  format: ConfigDocument["format"] | undefined,
): boolean {
  return format === "yaml" && info !== undefined && !info.yaml;
}
