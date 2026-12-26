import { useEffect, useRef, useState } from "preact/hooks";
import type { ConfigDocument } from "../api/config";
import type { NetworkMethod, NetworkStatus } from "../api/network";
import type { CoreSettings } from "../api/settings";
import { isLoopbackHost } from "../loopback";
import { SettingRow, useSetting } from "../parts";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { PageHead, Switch, useKit } from "../ui";
import { accessWarning, parseListen, type Reach, type Warning } from "./configAccess.rules";
import { ManagementKey, useReplaceKey } from "./configKeys";
import { type ChangeSetting, CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { ListenNotices, useListenChange } from "./listenNotices";
import { BrowserSessions, usePanelSessions } from "./panelSessions";
import { ReachGuide } from "./reachGuide";
import { type AccessOptions, LocalReach, OtherMethods, useNetwork } from "./remoteAccess";
import { settingField } from "./settingFields";
import { SettingGroup } from "./settingGroup";
import { FieldRows, listenNote, RestartCoreButton, useWarningDialog } from "./settingRows";

const t = strings("access", {
  title: "Access",
  others: "Other computers",
  signIn: "Signing in",
  openToOthers: "Open to other computers",
  openToOthersAbout:
    "Tools on other computers in your network can use pluxy, each with its own key from Tools. Off: only this computer can.",
});

function OpenToOtherComputersRow(props: {
  settings: CoreSettings;
  disabled?: string;
  change: ChangeSetting;
  reach: Reach;
  reload: () => void;
  ask: (warning: Warning) => Promise<boolean>;
}) {
  const saved = props.settings.listen_after_restart ?? props.settings.listen ?? "";
  const parsed = parseListen(saved);
  const open = parsed ? !isLoopbackHost(parsed.host) : false;
  const port = parsed?.port ?? 7589;
  const s = useSetting(open, (on: boolean) =>
    props.change("listen", `${on ? "0.0.0.0" : "127.0.0.1"}:${port}`),
  );
  const [, redraw] = useState(0);
  const toggle = async (on: boolean) => {
    const next = `${on ? "0.0.0.0" : "127.0.0.1"}:${port}`;
    const warning = accessWarning("listen", next, props.reach);
    if (warning && !(await props.ask(warning))) return redraw((n) => n + 1);
    void s.set(on);
  };
  return (
    <SettingRow
      name={t("openToOthers")}
      description={t("openToOthersAbout")}
      note={listenNote(props.settings)}
      noteAction={
        props.settings.listen_after_restart ? (
          <RestartCoreButton reload={props.reload} canRestart={props.settings.can_restart} />
        ) : undefined
      }
      saving={s.saving}
      saved={s.saved}
      error={s.error}
      disabled={props.disabled}
    >
      <Switch label={t("openToOthers")} checked={s.value} onChange={(on) => void toggle(on)} />
    </SettingRow>
  );
}

const managementKeyFile: Record<ConfigDocument["format"], string> = {
  json: "management_key",
  yaml: "management.secret-key",
};

export function AccessPage(props: { options?: AccessOptions }) {
  const { host } = useKit();
  const network = useNetwork();
  const browsers = usePanelSessions();
  const [answered, setAnswered] = useState<{ over?: NetworkStatus; status: NetworkStatus }>();
  const status = answered && answered.over === network.data ? answered.status : network.data;
  const local = status?.methods.find((m) => m.id === "local");
  const changed = (m?: NetworkMethod) => {
    if (m)
      setAnswered({
        over: network.data,
        status: { methods: (status?.methods ?? []).map((x) => (x.id === m.id ? m : x)) },
      });
    network.reload();
  };
  const { core, listenChanged } = useListenChange(useCoreSettings(), network.reload);
  const { ask, dialog } = useWarningDialog();
  const keys = useReplaceKey({ replaced: core.refreshFile, refused: core.refused });
  const left = useRef(keys.left);
  left.current = keys.left;
  useEffect(() => () => left.current(), []);
  return (
    <>
      <PageHead title={t("title")} />
      <CoreSettingsFrame state={core} class="access-settings">
        {(settings) => {
          const reach: Reach = {
            fromThisComputer: settings.from_this_computer !== false,
            reachedAt: host.address,
            followsCore: host.features.has("followsCoreAddress"),
          };
          return (
            <>
              <ReachGuide
                settings={settings}
                sessions={browsers.data?.sessions}
                network={network.phase === "failed" ? undefined : status}
                core={core}
                changed={changed}
              />
              <ListenNotices
                settings={settings}
                network={status}
                listenChanged={listenChanged}
                address="settings/access"
                reload={core.reload}
              />
              <SettingGroup title={t("others")}>
                <OpenToOtherComputersRow
                  settings={settings}
                  disabled={core.disabled}
                  change={core.change}
                  reload={core.reload}
                  reach={reach}
                  ask={ask}
                />
                {local && <LocalReach method={local} />}
                <FieldRows
                  fields={[settingField("management_allow_remote")]}
                  settings={settings}
                  format={core.format}
                  disabled={core.disabled}
                  change={core.change}
                  reload={core.reload}
                  warning={(key, value) => accessWarning(key, value, reach)}
                  ask={ask}
                />
              </SettingGroup>
              <OtherMethods load={network} status={status} changed={changed} options={props.options} />
              <BrowserSessions load={browsers} />
              <SettingGroup title={t("signIn")}>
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

export const accessPage = (options?: AccessOptions): PageDef => ({
  id: "access",
  title: t("title"),
  render: () => <AccessPage options={options} />,
});
