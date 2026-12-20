import type { ComponentChildren } from "preact";
import { useCallback, useContext, useEffect, useState } from "preact/hooks";
import { type CoreUpdate, problem } from "../api";
import { BrandMark } from "../brand";
import type { Reply } from "../host";
import { matchesSearch, SettingsSearchContext } from "../parts";
import type { PageDef } from "../shell";
import { rich, strings } from "../strings";
import { when } from "../time";
import { Badge, Button, Notice, PageHead, useKit } from "../ui";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { SettingGroup } from "./settingGroup";
import { type Field, FieldRows } from "./settingRows";

const t = strings("updates.checks", {
  title: "Updates",
  pluxy: "pluxy",
  running: "This pluxy",
  runningAbout:
    "New versions come from pluxy's releases and are checked against pluxy's release key before they are installed. Your config, sign-ins and extensions stay as they are.",
  upToDate: "Up to date",
  available: "{version} is out",
  notChecked: "Not checked yet",
  checkFailed: "Could not check",
  checked: "Checked {when}",
  checkNow: "Check now",
  update: "Update to {version}",
  rollback: "Go back to {version}",
  installing: "Downloading and checking pluxy {version}…",
  restarting:
    "pluxy {version} is in place. pluxy restarts into it once the requests it serves have finished; this page follows it.",
  installed: "pluxy {version} is in place. Stop pluxy and start it again to run it.",
  installedBadge: "{version} is installed",
  installedNotRunning: "pluxy {installed} is installed, but pluxy {version} still runs. {how}",
  runAfterStop: "Stop pluxy and start it again to run {installed} (a restart keeps {version} running).",
  runAfterServiceRestart: "Restart pluxy's background service to run {installed}: pluxy service restart.",
  failed: "The {action} did not finish: {error}",
  updated: "Updated from {from} to {to} {when}.",
  rolledBack: "Went back from {from} to {to} {when}.",
  undone: "pluxy went back from {from} to {to} by itself {when}: {reason}.",
  coreCheck: "Check for new pluxy versions every day",
  coreCheckAbout:
    "Once a day pluxy asks GitHub which release is the newest, and shows it here. It installs nothing until you press Update.",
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
  },
  {
    key: "packages.auto_update",
    kind: "switch",
    name: t("autoUpdate"),
    about: t("autoUpdateAbout"),
    disabled: checkOn ? undefined : t("checkOff"),
  },
];

const coreFields = (): Field[] => [
  {
    key: "update.check",
    kind: "switch",
    name: t("coreCheck"),
    about: t("coreCheckAbout"),
  },
];

const modelFields = (): Field[] => [
  {
    key: "models.catalogue_refresh",
    kind: "switch",
    name: t("catalogueRefresh"),
    about: t("catalogueRefreshAbout"),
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
              <PluxyVersion>
                <FieldRows {...rows} fields={coreFields()} />
              </PluxyVersion>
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

const UNDER_WAY = ["installing", "restarting"];

function PluxyVersion(props: { children: ComponentChildren }) {
  const { api, unauthorized } = useKit();
  const search = useContext(SettingsSearchContext);
  const [view, setView] = useState<CoreUpdate>();
  const [error, setError] = useState<string>();
  const take = useCallback(
    (r: Reply<CoreUpdate>, quiet = false) => {
      if (r.status === 401) return unauthorized();
      const e = problem(r);
      if (e !== undefined) {
        if (!quiet) setError(e);
        return;
      }
      setError(undefined);
      setView(r.body);
    },
    [unauthorized],
  );
  const underWay = !!view?.task && UNDER_WAY.includes(view.task.state);
  useEffect(() => {
    api.coreUpdate().then((r) => take(r));
  }, [api, take]);
  useEffect(() => {
    if (!underWay) return;
    const timer = setInterval(() => api.coreUpdate().then((r) => take(r, true)), 1000);
    return () => clearInterval(timer);
  }, [api, take, underWay]);
  if (!view) {
    return error ? <Notice tone="danger">{error}</Notice> : null;
  }
  const status = view.check_error ? (
    <Badge tone="danger">{t("checkFailed")}</Badge>
  ) : !view.latest ? (
    <Badge tone="muted">{t("notChecked")}</Badge>
  ) : view.newer ? (
    <Badge tone="update">{t("available", { version: view.latest })}</Badge>
  ) : view.installed ? (
    <Badge tone="update">{t("installedBadge", { version: view.installed })}</Badge>
  ) : (
    <Badge tone="ok">{t("upToDate")}</Badge>
  );
  const task = view.task;
  const can = view.install.updatable && !underWay;
  const actions = (
    <>
      <Button disabled={underWay} onClick={() => api.checkCoreUpdate().then((r) => take(r))}>
        {t("checkNow")}
      </Button>
      {can && view.previous && (
        <Button onClick={() => api.rollbackCore().then((r) => take(r))}>
          {t("rollback", { version: view.previous })}
        </Button>
      )}
      {can && view.newer && view.latest && (
        <Button variant="primary" onClick={() => api.updateCore().then((r) => take(r))}>
          {t("update", { version: view.latest })}
        </Button>
      )}
    </>
  );
  const last = view.last;
  const lastNotice =
    !task && last ? (
      <Notice tone={last.reason ? "warn" : "muted"}>
        {rich(
          t(last.reason ? "undone" : last.action === "rollback" ? "rolledBack" : "updated", {
            from: last.from,
            to: last.to,
            reason: last.reason ?? "",
            when: "{when}",
          }),
          { when: when(last.at) },
        )}
      </Notice>
    ) : null;
  const notices = [
    view.check_error ? <Notice tone="warn">{view.check_error}</Notice> : null,
    error ? <Notice tone="danger">{error}</Notice> : null,
    task?.state === "installing" ? (
      <Notice tone="info">{t("installing", { version: task.to ?? "" })}</Notice>
    ) : null,
    task?.state === "restarting" ? (
      <Notice tone="info">{t("restarting", { version: task.to ?? "" })}</Notice>
    ) : null,
    view.installed ? (
      <Notice tone="info">
        {t("installedNotRunning", {
          installed: view.installed,
          version: view.version,
          how: t(view.restart === "service" ? "runAfterServiceRestart" : "runAfterStop", {
            installed: view.installed,
            version: view.version,
          }),
        })}
      </Notice>
    ) : task?.state === "installed" ? (
      <Notice tone="ok">{t("installed", { version: task.to ?? "" })}</Notice>
    ) : null,
    task?.state === "failed" ? (
      <Notice tone="danger">{t("failed", { action: task.action, error: task.error ?? "" })}</Notice>
    ) : null,
    lastNotice,
  ].filter((n) => n !== null);
  const why = !view.install.updatable && view.install.why ? sentence(view.install.why) : undefined;
  const shown = !search || matchesSearch(search, t("running"), t("runningAbout"), view.version);
  return (
    <SettingGroup title={t("pluxy")}>
      {shown && (
        <div class="setting-row setting-piece update-hero" data-part="setting-row">
          <span class="update-mark" aria-hidden="true">
            <BrandMark />
          </span>
          <div class="update-what">
            <div class="update-line">
              <span class="setting-name">{t("running")}</span>
              <span class="update-version">{view.version}</span>
              {status}
            </div>
            <p class="update-about">{t("runningAbout")}</p>
            {(why || view.checked_at) && (
              <p class="update-meta">
                {view.checked_at && (
                  <span>{rich(t("checked", { when: "{when}" }), { when: when(view.checked_at) })}</span>
                )}
                {why && <span>{why}</span>}
              </p>
            )}
          </div>
          <div class="update-actions">{actions}</div>
        </div>
      )}
      {notices.length > 0 && <div class="setting-piece update-notices">{notices}</div>}
      {props.children}
    </SettingGroup>
  );
}

function sentence(text: string): string {
  const trimmed = text.trim();
  const first = trimmed.charAt(0).toUpperCase() + trimmed.slice(1);
  return /[.!?]$/.test(first) ? first : `${first}.`;
}

export const updatesPage = (): PageDef => ({
  id: "updates",
  title: t("title"),
  render: () => <UpdatesPage />,
});
