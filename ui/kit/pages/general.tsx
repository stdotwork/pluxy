import type { ComponentChildren } from "preact";
import { useSuggestionsShown } from "../extensions/slot";
import { SettingRow, useSavedTick } from "../parts";
import { usePrivacyOn } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { ConfirmButton, PageHead, Switch, useKit } from "../ui";
import { CopyButton } from "./copyButton";
import { SettingGroup, SettingsColumn } from "./settingGroup";
import { LinkRow } from "./settingRows";

const t = strings("general", {
  title: "General",
  thisPluxy: "This pluxy",
  thisApp: "This app",
  thisBrowser: "This browser",
  hideNames: "Hide names",
  hideNamesAbout:
    "Hides e-mail addresses and the names of accounts and computers, for sharing your screen. A name can still show in a computer's address, a command to copy, a field you edit and older lines of pluxy's log.",
  suggest: "Suggest extensions",
  suggestAbout: "Shows a greyed card on a page when an extension could add something to it.",
  start: "Start with the computer",
  startAbout:
    "So your tools find pluxy after a restart. Run this once in a terminal on the computer pluxy runs on.",
  startApp: "Turn on Keep pluxy running when the app is closed, under Where pluxy runs.",
  openConnection: "Open Where pluxy runs",
  copyCommand: "Copy {command}",
  signOut: "Sign out",
  signOutAbout: "This browser forgets the management key. You need the key to sign in again.",
});

export interface GeneralOptions {
  signOut?: boolean;
  startWithComputer?: "command" | "app" | "hidden";
  appRows?: () => ComponentChildren;
}

const SERVICE_INSTALL = "pluxy service install";

function StartWithComputer(props: { how: "command" | "app" }) {
  return props.how === "app" ? (
    <LinkRow
      name={t("start")}
      about={t("startApp")}
      label={t("openConnection")}
      href="#/settings/connection"
    />
  ) : (
    <SettingRow name={t("start")} description={t("startAbout")}>
      <span class="general-command">
        <code class="mono">{SERVICE_INSTALL}</code>
        <CopyButton value={SERVICE_INSTALL} name={t("copyCommand", { command: SERVICE_INSTALL })} />
      </span>
    </SettingRow>
  );
}

export function GeneralPage(props: { options?: GeneralOptions }) {
  const { host, privacy } = useKit();
  const hidden = usePrivacyOn(privacy);
  const saved = useSavedTick();
  const suggestSaved = useSavedTick();
  const [suggest, setSuggest] = useSuggestionsShown();
  const signOut = props.options?.signOut !== false && host.features.has("signOut");
  const start = props.options?.startWithComputer ?? "command";
  return (
    <>
      <PageHead title={t("title")} />
      <SettingsColumn>
        {start !== "hidden" && (
          <SettingGroup title={t("thisPluxy")}>
            <StartWithComputer how={start} />
          </SettingGroup>
        )}
        <SettingGroup title={props.options?.appRows ? t("thisApp") : t("thisBrowser")}>
          {props.options?.appRows?.()}
          <SettingRow name={t("hideNames")} description={t("hideNamesAbout")} saved={saved.saved}>
            <Switch
              label={t("hideNames")}
              checked={hidden}
              onChange={(on) => {
                privacy.set(on);
                saved.flash();
              }}
            />
          </SettingRow>
          <SettingRow name={t("suggest")} description={t("suggestAbout")} saved={suggestSaved.saved}>
            <Switch
              label={t("suggest")}
              checked={suggest}
              onChange={(on) => {
                setSuggest(on);
                suggestSaved.flash();
              }}
            />
          </SettingRow>
          {signOut && (
            <SettingRow name={t("signOut")} description={t("signOutAbout")}>
              <ConfirmButton variant="quiet" onConfirm={() => host.signOut()}>
                {t("signOut")}
              </ConfirmButton>
            </SettingRow>
          )}
        </SettingGroup>
      </SettingsColumn>
    </>
  );
}

export const generalPage = (options?: GeneralOptions): PageDef => ({
  id: "settings",
  title: t("title"),
  render: () => <GeneralPage options={options} />,
});
