import type { CoreSettings } from "../api/settings";
import { strings } from "../strings";
import { PageHead, useKit } from "../ui";
import { accessWarning, type Reach } from "./configAccess.rules";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { Fold } from "./fold";
import { ListenNotices, useListenChange } from "./listenNotices";
import { useNetwork } from "./remoteAccess";
import { settingField } from "./settingFields";
import { SettingGroup } from "./settingGroup";
import { FieldRows, useWarningDialog } from "./settingRows";
import { pageTitle } from "./titles";

const t = strings("network", {
  address: "Where pluxy answers",
  https: "HTTPS certificate",
  httpsAbout: "Encrypts what tools and browsers send to pluxy.",
  proxies: "Proxies and web apps",
  proxiesAbout: "Only for a network or a web app that needs them.",
  httpsHttpOnly:
    "This app reaches the pluxy it runs over http://, so HTTPS can be turned on only for a pluxy you connect to.",
  httpsNeedsFiles: "Set the certificate file and the key file first.",
  httpsFilesLocked:
    "Turn off Use HTTPS to change these files. pluxy checks the certificate and key together.",
});

function httpsFields(settings: CoreSettings, httpOnly: boolean) {
  const tls = settings.tls_after_restart ?? settings.tls;
  const locked = tls?.enable ? t("httpsFilesLocked") : undefined;
  const cannot = tls?.enable
    ? undefined
    : httpOnly
      ? t("httpsHttpOnly")
      : tls?.cert && tls.key
        ? undefined
        : t("httpsNeedsFiles");
  return [
    settingField("tls.enable", { disabled: cannot }),
    settingField("tls.cert", { disabled: locked }),
    settingField("tls.key", { disabled: locked }),
  ];
}

const usesHttps = (settings: CoreSettings): boolean => {
  const tls = settings.tls_after_restart ?? settings.tls;
  return !!(tls?.enable || tls?.cert || tls?.key);
};

const usesProxies = (s: CoreSettings): boolean =>
  !!(s.proxy_url || s.trusted_proxies?.length || s.cors?.allowed_origins?.length);

export function NetworkPage() {
  const { host } = useKit();
  const network = useNetwork();
  const { core, listenChanged } = useListenChange(useCoreSettings(), network.reload);
  const { ask, dialog } = useWarningDialog();
  return (
    <>
      <PageHead title={pageTitle("network")} />
      <CoreSettingsFrame state={core}>
        {(settings) => {
          const reach: Reach = {
            fromThisComputer: settings.from_this_computer !== false,
            reachedAt: host.address,
            followsCore: host.features.has("followsCoreAddress"),
          };
          const rows = {
            settings,
            format: core.format,
            disabled: core.disabled,
            change: core.change,
            reload: core.reload,
            warning: (key: string, value: unknown) => accessWarning(key, value, reach),
            ask,
          };
          return (
            <>
              <ListenNotices
                settings={settings}
                network={network.data}
                listenChanged={listenChanged}
                address="settings/network"
                reload={core.reload}
              />
              <SettingGroup title={t("address")}>
                <FieldRows {...rows} fields={[settingField("listen")]} />
              </SettingGroup>
              <Fold
                part="network-https"
                title={t("https")}
                about={t("httpsAbout")}
                open={usesHttps(settings)}
              >
                <SettingGroup>
                  <FieldRows {...rows} fields={httpsFields(settings, host.features.has("httpOnly"))} />
                </SettingGroup>
              </Fold>
              <Fold
                part="network-proxies"
                title={t("proxies")}
                about={t("proxiesAbout")}
                open={usesProxies(settings)}
              >
                <SettingGroup>
                  <FieldRows
                    {...rows}
                    fields={[
                      settingField("proxy_url"),
                      settingField("trusted_proxies"),
                      settingField("cors.allowed_origins"),
                    ]}
                  />
                </SettingGroup>
              </Fold>
              {dialog}
            </>
          );
        }}
      </CoreSettingsFrame>
    </>
  );
}
