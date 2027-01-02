import type { ComponentChildren } from "preact";
import { useSuggestionsShown } from "../extensions/slot";
import { useCoreLabel } from "../hosted";
import { SettingRow, useSavedTick } from "../parts";
import { usePrivacyOn } from "../privacy";
import { usePageRefresh } from "../refresh";
import { strings } from "../strings";
import { ConfirmButton, PageHead, Switch, useKit } from "../ui";
import { SettingGroup, SettingsColumn } from "./settingGroup";
import { StartWithComputerRow } from "./startWithComputer";
import { pageTitle } from "./titles";

const t = strings("general", {
  thisPluxy: "This pluxy",
  thisApp: "This app",
  thisBrowser: "This browser",
  hideNames: "Hide names",
  hideNamesAbout:
    "Hides e-mail addresses and the names of accounts and computers, for sharing your screen. A name can still show in a computer's address, a command to copy, a field you edit and older lines of pluxy's log.",
  suggest: "Suggest extensions",
  suggestAbout: "Shows a greyed card on a page when an extension could add something to it.",
  signOut: "Sign out",
  signOutAbout: "This browser forgets the management key. You need the key to sign in again.",
});

export interface GeneralOptions {
  signOut?: boolean;
  startRow?: (() => ComponentChildren) | null;
  appRows?: () => ComponentChildren;
}

export function GeneralPage(props: { options?: GeneralOptions }) {
  const { host, privacy } = useKit();
  const hidden = usePrivacyOn(privacy);
  const saved = useSavedTick();
  const suggestSaved = useSavedTick();
  const [suggest, setSuggest] = useSuggestionsShown();
  const signOut = props.options?.signOut !== false && host.features.has("signOut");
  const startRow = props.options?.startRow;
  usePageRefresh({ offered: startRow === undefined });
  const coreLabel = useCoreLabel();
  return (
    <>
      <PageHead title={pageTitle("general")} />
      <SettingsColumn>
        {startRow === undefined ? (
          <StartWithComputerRow
            wrap={(row) => <SettingGroup title={coreLabel(t("thisPluxy"))}>{row}</SettingGroup>}
          />
        ) : (
          startRow && <SettingGroup title={t("thisPluxy")}>{startRow()}</SettingGroup>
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
