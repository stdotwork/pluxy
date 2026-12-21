import { useEffect, useRef } from "preact/hooks";
import type { ConfigDocument } from "../api/config";
import { StateChip } from "../base";
import { SettingRow } from "../parts";
import { usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { PageHead, useKit, useLoad } from "../ui";
import { accessWarning } from "./configAccess.rules";
import { ManagementKey, useReplaceKey } from "./configKeys";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { SettingGroup } from "./settingGroup";
import { type Field, LinkRow, SwitchRow, useWarningDialog } from "./settingRows";

const t = strings("access", {
  title: "Keys & access",
  codingTools: "Coding tools",
  clientKeys: "Keys for coding tools",
  clientKeysAboutCount: {
    one: "{count} key. Each coding tool you connect gets its own key; they are made and removed in Tools.",
    other: "{count} keys. Each coding tool you connect gets its own key; they are made and removed in Tools.",
  },
  clientKeysAbout: "Each coding tool you connect gets its own key; they are made and removed in Tools.",
  openTools: "Open Tools",
  fromHome: "From your home",
  homeKey: "A key of your home: it works here too. Change or remove it on your home.",
  managing: "Managing pluxy",
  remote: "Let other computers manage pluxy",
  remoteAbout:
    "When on, you can use the management key to manage pluxy from any computer that can reach it. When off, only the computer pluxy runs on can. Takes effect at once.",
});

const remoteField = (): Field => ({
  key: "management_allow_remote",
  kind: "switch",
  name: t("remote"),
  about: t("remoteAbout"),
});

const managementKeyFile: Record<ConfigDocument["format"], string> = {
  json: "management_key",
  yaml: "management.secret-key",
};

export function AccessPage() {
  const { api, host } = useKit();
  const core = useCoreSettings();
  const clientKeys = useLoad(api.clientKeys);
  const { ask, dialog } = useWarningDialog();
  const keys = useReplaceKey({ replaced: core.refreshFile, refused: core.refused });
  const left = useRef(keys.left);
  left.current = keys.left;
  useEffect(() => () => left.current(), []);
  const p = usePrivacy();
  const homeKeys = clientKeys.data?.keys.filter((k) => k.source === "home") ?? [];
  const keyCount = clientKeys.data && clientKeys.data.keys.length - homeKeys.length;
  const clientKeysAbout =
    keyCount !== undefined ? t("clientKeysAboutCount", { count: keyCount }) : t("clientKeysAbout");

  return (
    <>
      <PageHead title={t("title")} />
      <CoreSettingsFrame state={core} search>
        {(settings) => {
          const reach = {
            fromThisComputer: settings.from_this_computer !== false,
            reachedAt: host.address,
          };
          const warning = (key: string, value: unknown) => accessWarning(key, value, reach);
          return (
            <>
              <SettingGroup title={t("codingTools")}>
                <LinkRow
                  name={t("clientKeys")}
                  about={clientKeysAbout}
                  label={t("openTools")}
                  href="#/tools"
                />
                {homeKeys.map((k) => (
                  <SettingRow
                    key={k.id}
                    name={k.label?.trim() ? p.id(k.label.trim()) : k.masked}
                    description={t("homeKey")}
                    note={k.label?.trim() ? k.masked : undefined}
                  >
                    <StateChip tone="info">{t("fromHome")}</StateChip>
                  </SettingRow>
                ))}
              </SettingGroup>
              <SettingGroup title={t("managing")}>
                <SwitchRow
                  field={remoteField()}
                  settings={settings}
                  format={core.format}
                  disabled={core.disabled}
                  change={core.change}
                  warning={warning}
                  ask={ask}
                />
                <ManagementKey
                  state={keys}
                  configKey={core.format && managementKeyFile[core.format]}
                  disabled={core.disabled}
                />
              </SettingGroup>
              {dialog}
            </>
          );
        }}
      </CoreSettingsFrame>
    </>
  );
}

export const accessPage = (): PageDef => ({
  id: "access",
  title: t("title"),
  render: () => <AccessPage />,
});
