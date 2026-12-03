import type { PageDef } from "../shell";
import { strings } from "../strings";
import { PageHead } from "../ui";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { SettingGroup } from "./settingGroup";
import { type Field, FieldRows } from "./settingRows";

const t = strings("updates.checks", {
  title: "Updates",
  tip: "Daily checks for extension updates and model prices",
  extensions: "Extensions",
  updateCheck: "Check for updates every day",
  updateCheckAbout:
    "Once a day pluxy asks where each extension came from whether there is a newer version, or one that was withdrawn. It installs nothing by itself unless the next switch is on.",
  autoUpdate: "Install verified updates by themselves",
  autoUpdateAbout:
    "Installs a newer version of a verified extension after the daily check. Others still wait for you on the Extensions page.",
  checkOff: "Turn on Check for updates every day first.",
  models: "Models",
  catalogueRefresh: "Keep model prices and limits up to date",
  catalogueRefreshAbout:
    "Once a day pluxy reads models.dev for each model's price and limits, used for spend on Usage. Off: it uses the copy that came with this version.",
});

const extensionFields = (checkOn: boolean): Field[] => [
  {
    key: "packages.update_check",
    kind: "switch",
    name: t("updateCheck"),
    about: t("updateCheckAbout"),
    file: { json: "packages.update_check", yaml: "packages.update_check" },
  },
  {
    key: "packages.auto_update",
    kind: "switch",
    name: t("autoUpdate"),
    about: t("autoUpdateAbout"),
    file: { json: "packages.auto_update", yaml: "packages.auto_update" },
    disabled: checkOn ? undefined : t("checkOff"),
  },
];

const modelFields = (): Field[] => [
  {
    key: "models.catalogue_refresh",
    kind: "switch",
    name: t("catalogueRefresh"),
    about: t("catalogueRefreshAbout"),
    file: { json: "models.catalogue_refresh" },
    jsonOnly: true,
  },
];

export function UpdatesPage() {
  const core = useCoreSettings();
  return (
    <>
      <PageHead title={t("title")} />
      <CoreSettingsFrame state={core} search>
        {(settings) => {
          const rows = {
            settings,
            format: core.format,
            disabled: core.disabled,
            change: core.change,
            reload: core.reload,
          };
          return (
            <>
              <SettingGroup title={t("extensions")}>
                <FieldRows {...rows} fields={extensionFields(settings.packages.update_check === true)} />
              </SettingGroup>
              <SettingGroup title={t("models")}>
                <FieldRows {...rows} fields={modelFields()} />
              </SettingGroup>
            </>
          );
        }}
      </CoreSettingsFrame>
    </>
  );
}

export const updatesPage = (): PageDef => ({
  id: "updates",
  dest: "settings",
  kind: "topic",
  title: t("title"),
  tip: t("tip"),
  render: () => <UpdatesPage />,
});
