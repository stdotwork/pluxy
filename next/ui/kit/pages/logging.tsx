import type { PageDef } from "../shell";
import { strings } from "../strings";
import { PageHead } from "../ui";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { SettingGroup } from "./settingGroup";
import { type Field, FieldRows, LinkRow } from "./settingRows";

const t = strings("logging", {
  title: "Logs & history",
  tip: "pluxy's log, request logs and history",
  pluxyLog: "pluxy's log",
  logToFile: "Write pluxy's log to a file",
  logToFileAbout: "Needed to read pluxy's log on the Logs page.",
  size: "Largest log size (MB)",
  sizeAbout: "Older log files are deleted past this size. 0 means no limit.",
  readLog: "Read the log",
  readLogAbout: "pluxy's own log, newest first.",
  openLog: "Open the log",
  requests: "Requests",
  requestLog: "Log every request",
  requestLogAbout:
    "Keeps a full log of every request, not only failed ones. Turn it on only while looking into a problem: the logs grow fast.",
  requestLogNote:
    "While it is on, the Failed requests tab on Logs lists none: open a request's log from its trace ID.",
  kept: "Failed requests to keep",
  keptAbout: "How many failed requests keep their full log. 0 keeps all.",
  history: "History",
  usage: "Keep a record of requests",
  usageAbout: "Home, Usage and Requests are built from this record. Off: they stop counting new requests.",
  keepDays: "Keep history for (days)",
  keepDaysAbout: "Older days are deleted. 0 keeps everything.",
  usageOff: "Turn on Keep a record of requests first.",
});

const pluxyLogFields = (): Field[] => [
  {
    key: "observability.logs.logging-to-file",
    kind: "switch",
    name: t("logToFile"),
    about: t("logToFileAbout"),
    file: { json: "logs.to_file", yaml: "observability.logs.logging-to-file" },
  },
  {
    key: "observability.logs.logs-max-total-size-mb",
    kind: "number",
    name: t("size"),
    about: t("sizeAbout"),
    file: { json: "logs.max_total_size_mb", yaml: "observability.logs.logs-max-total-size-mb" },
  },
];

const requestFields = (): Field[] => [
  {
    key: "observability.logs.request-log",
    kind: "switch",
    name: t("requestLog"),
    about: t("requestLogAbout"),
    file: { json: "logs.request_log", yaml: "observability.logs.request-log" },
    note: t("requestLogNote"),
  },
  {
    key: "observability.logs.error-logs-max-files",
    kind: "number",
    name: t("kept"),
    about: t("keptAbout"),
    file: { json: "logs.error_logs_max_files", yaml: "observability.logs.error-logs-max-files" },
  },
];

const historyFields = (usageOn: boolean): Field[] => [
  {
    key: "observability.usage.usage-statistics-enabled",
    kind: "switch",
    name: t("usage"),
    about: t("usageAbout"),
    file: { json: "usage.enabled", yaml: "observability.usage.usage-statistics-enabled" },
  },
  {
    key: "observability.usage.keep_days",
    kind: "number",
    name: t("keepDays"),
    about: t("keepDaysAbout"),
    file: { json: "usage.keep_days" },
    jsonOnly: true,
    disabled: usageOn ? undefined : t("usageOff"),
  },
];

export function LoggingPage() {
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
          };
          return (
            <>
              <SettingGroup title={t("pluxyLog")}>
                <FieldRows {...rows} fields={pluxyLogFields()} />
                <LinkRow
                  name={t("readLog")}
                  about={t("readLogAbout")}
                  label={t("openLog")}
                  href="#/settings/logging/log"
                />
              </SettingGroup>
              <SettingGroup title={t("requests")}>
                <FieldRows {...rows} fields={requestFields()} />
              </SettingGroup>
              <SettingGroup title={t("history")}>
                <FieldRows
                  {...rows}
                  fields={historyFields(settings.observability.usage["usage-statistics-enabled"] === true)}
                />
              </SettingGroup>
            </>
          );
        }}
      </CoreSettingsFrame>
    </>
  );
}

export const loggingPage = (): PageDef => ({
  id: "logging",
  dest: "settings",
  kind: "topic",
  title: t("title"),
  tip: t("tip"),
  render: () => <LoggingPage />,
});
