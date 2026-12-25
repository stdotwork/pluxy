import type { ComponentChildren } from "preact";
import { useSuggestionsShown } from "../extensions/slot";
import { SettingRow, useSavedTick } from "../parts";
import { usePrivacyOn } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { ConfirmButton, PageHead, Switch, useKit } from "../ui";
import { SettingGroup, SettingsColumn } from "./settingGroup";

const t = strings("general", {
  title: "General",
  thisApp: "This app",
  thisBrowser: "This browser",
  hideNames: "Hide names",
  hideNamesAbout:
    "Hides e-mail addresses and the names of accounts and computers, for sharing your screen. A name can still show in a computer's address, a command to copy, a field you edit and older lines of pluxy's log.",
  suggest: "Suggest extensions",
  suggestAbout:
    "Shows greyed cards on pages for extensions that could add to them, each with an Install button.",
  signOut: "Sign out",
  signOutAbout: "This browser forgets the management key. You need it to sign in again.",
});

export interface GeneralOptions {
  signOut?: boolean;
  appRows?: () => ComponentChildren;
}

export function GeneralPage(props: { options?: GeneralOptions }) {
  const { host, privacy } = useKit();
  const hidden = usePrivacyOn(privacy);
  const saved = useSavedTick();
  const suggestSaved = useSavedTick();
  const [suggest, setSuggest] = useSuggestionsShown();
  const signOut = props.options?.signOut !== false && host.features.has("signOut");
  return (
    <>
      <PageHead title={t("title")} />
      <SettingsColumn search>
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
