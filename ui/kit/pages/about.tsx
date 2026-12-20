import type { ComponentChildren } from "preact";
import type { Status } from "../api/status";
import { BrandLockup } from "../brand";
import { MANAGEMENT_API, mismatchOf } from "../compat";
import type { Reply } from "../host";
import { Icon } from "../icons";
import { Phases, RefreshButton, SettingRow } from "../parts";
import { usePrivacy } from "../privacy";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { Facts, Notice, PageHead, useKit, useLoad, when } from "../ui";
import { CopyButton } from "./copyButton";
import { SettingGroup, SettingsColumn } from "./settingGroup";
import { LinkRow } from "./settingRows";

const t = strings("about", {
  title: "About",
  safeMode:
    "pluxy was started in safe mode, so no extension runs and every request fails. Start pluxy again normally to leave it.",
  version: "Version",
  pluxy: "pluxy",
  thisApp: "This app",
  managementApi: "Management API",
  apiDiffers: "pluxy speaks {core}; this app speaks {app}.",
  built: "Built",
  address: "Address",
  settingsFile: "Settings file",
  inUse: "pluxy has read it as it is saved now.",
  notInUse:
    "pluxy is not using the latest version of its settings file: {error}. It keeps working with the version before.",
  unknown: "Unknown",
  loadingAbout: "Loading version…",
  aboutFailed: "Could not read pluxy's version",
  aboutFailedHelp: "Check that pluxy is still running, then try again.",
  copyUrl: "Copy {url}",
  startWithComputer: "Start with the computer",
  startWithComputerAbout:
    "pluxy starts again after this computer restarts only when it runs as a service. On the computer pluxy runs on, run this once:",
  startWithComputerApp: "Turn on Keep pluxy running when the app is closed, under Where pluxy runs.",
  openConnection: "Open Where pluxy runs",
  copyCommand: "Copy {command}",
});

const SERVICE_INSTALL = "pluxy service install";

export interface AboutOptions {
  startWithComputer?: "command" | "app" | "hidden";
  appVersion?: () => Promise<string | undefined>;
}

const apiRange = () =>
  MANAGEMENT_API.oldest === MANAGEMENT_API.newest
    ? String(MANAGEMENT_API.newest)
    : `${MANAGEMENT_API.oldest} to ${MANAGEMENT_API.newest}`;

const appRows = (app: string | undefined, core: Status): [string, ComponentChildren][] =>
  app
    ? [
        [t("thisApp"), <span class="mono">{app}</span>],
        ...(mismatchOf(core)
          ? ([
              [
                t("managementApi"),
                t("apiDiffers", { core: core.management_api ?? t("unknown"), app: apiRange() }),
              ],
            ] as [string, ComponentChildren][])
          : []),
      ]
    : [];

const appVersionLoad =
  (read: AboutOptions["appVersion"]) => async (): Promise<Reply<{ version: string | undefined }>> => ({
    status: 200,
    body: { version: await read?.().catch(() => undefined) },
  });

export function AboutPage(props: { options?: AboutOptions }) {
  const { api, host } = useKit();
  const privacy = usePrivacy();
  const status = useLoad(api.status);
  const s = status.data;
  const app = useLoad(appVersionLoad(props.options?.appVersion)).data?.version;
  const startRow = props.options?.startWithComputer ?? "command";
  return (
    <>
      <PageHead
        title={t("title")}
        actions={<RefreshButton disabled={status.loading} onClick={status.reload} />}
      />
      <SettingsColumn search>
        <div class="about-brand">
          <BrandLockup label="pluxy" />
        </div>
        {s?.safe_mode && <Notice tone="warn">{t("safeMode")}</Notice>}
        <SettingGroup>
          <Phases
            load={status}
            loading={t("loadingAbout")}
            failed={{ title: t("aboutFailed"), help: t("aboutFailedHelp") }}
            isEmpty={() => false}
            empty={null}
          >
            {(d) => (
              <div class="about-facts">
                <Facts
                  rows={[
                    [
                      props.options?.appVersion ? t("pluxy") : t("version"),
                      <>
                        <span class="mono">{d.version}</span>
                        {d.commit && d.commit !== "unknown" && (
                          <>
                            {" "}
                            <span class="mono muted">{d.commit.slice(0, 12)}</span>
                          </>
                        )}
                      </>,
                    ],
                    ...appRows(app, d),
                    [t("built"), when(d.built, "exact") ?? t("unknown")],
                    [
                      t("address"),
                      host.address && (
                        <span class="about-address">
                          <span class="mono">{host.address}</span>
                          <CopyButton value={host.address} name={t("copyUrl", { url: host.address })} />
                        </span>
                      ),
                    ],
                    [
                      t("settingsFile"),
                      <span class="about-state" data-tone={d.desired.error ? "warn" : "ok"}>
                        <Icon name={d.desired.error ? "alert" : "checkCircle"} size={14} />
                        <span>
                          {d.desired.error
                            ? privacy.text(t("notInUse", { error: d.desired.error }))
                            : t("inUse")}
                        </span>
                      </span>,
                    ],
                  ]}
                />
              </div>
            )}
          </Phases>
        </SettingGroup>
        {startRow !== "hidden" && (
          <SettingGroup>
            {startRow === "app" ? (
              <LinkRow
                name={t("startWithComputer")}
                about={t("startWithComputerApp")}
                label={t("openConnection")}
                href="#/settings/connection"
              />
            ) : (
              <SettingRow name={t("startWithComputer")} description={t("startWithComputerAbout")}>
                <span class="about-command">
                  <code class="mono">{SERVICE_INSTALL}</code>
                  <CopyButton value={SERVICE_INSTALL} name={t("copyCommand", { command: SERVICE_INSTALL })} />
                </span>
              </SettingRow>
            )}
          </SettingGroup>
        )}
      </SettingsColumn>
    </>
  );
}

export const aboutPage = (options?: AboutOptions): PageDef => ({
  id: "about",
  title: t("title"),
  render: () => <AboutPage options={options} />,
});
