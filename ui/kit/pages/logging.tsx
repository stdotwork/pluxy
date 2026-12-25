import { useEffect, useState } from "preact/hooks";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { PageHead } from "../ui";
import { useAddressQuery } from "./activity";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { SettingGroup } from "./settingGroup";
import { type Field, FieldRows, LinkRow } from "./settingRows";

const t = strings("logging", {
  title: "Logs & history",
  pluxyLog: "pluxy's log",
  logToFile: "Write pluxy's log to a file",
  logToFileAbout: "Needed to read the log under Log.",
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
    "While it is on, the Failed requests tab under Log lists none: open a request's log from its trace ID.",
  kept: "Failed requests to keep",
  keptAbout: "How many failed requests keep their full log. 0 keeps all.",
  history: "History",
  usage: "Keep a record of requests",
  usageAbout: "Home, Usage and Requests are built from this record. Off: they stop counting new requests.",
  keepDays: "Keep history for (days)",
  keepDaysAbout: "Older days are deleted. 0 keeps everything.",
  usageOff: "Turn on Keep a record of requests first.",
  maxEvents: "Recent requests kept in memory",
  maxEventsAbout: "Requests and Activity list up to this many of the newest requests, up to 200000.",
  maxAge: "Keep recent requests for (hours)",
  maxAgeAbout:
    "Requests older than this leave Requests and Activity, up to 720 hours (30 days). Daily totals stay for the days above.",
});

const SHOW = "show";
const PULSE_MS = 1300;

export const requestLogSetting = `#/settings/logging?${SHOW}=logs.request_log`;

const pluxyLogFields = (): Field[] => [
  {
    key: "logs.to_file",
    kind: "switch",
    name: t("logToFile"),
    about: t("logToFileAbout"),
  },
  {
    key: "logs.max_total_size_mb",
    kind: "number",
    name: t("size"),
    about: t("sizeAbout"),
  },
];

const requestFields = (): Field[] => [
  {
    key: "logs.request_log",
    kind: "switch",
    name: t("requestLog"),
    about: t("requestLogAbout"),
    note: t("requestLogNote"),
  },
  {
    key: "logs.error_logs_max_files",
    kind: "number",
    name: t("kept"),
    about: t("keptAbout"),
  },
];

const historyFields = (usageOn: boolean): Field[] => [
  {
    key: "usage.enabled",
    kind: "switch",
    name: t("usage"),
    about: t("usageAbout"),
  },
  {
    key: "usage.keep_days",
    kind: "number",
    name: t("keepDays"),
    about: t("keepDaysAbout"),
    disabled: usageOn ? undefined : t("usageOff"),
  },
  {
    key: "usage.max_events",
    kind: "number",
    name: t("maxEvents"),
    about: t("maxEventsAbout"),
    min: 1,
    disabled: usageOn ? undefined : t("usageOff"),
  },
  {
    key: "usage.max_age_ms",
    kind: "number",
    name: t("maxAge"),
    about: t("maxAgeAbout"),
    perShown: 3_600_000,
    disabled: usageOn ? undefined : t("usageOff"),
  },
];

function ShowSetting(props: { name: string; n: number }) {
  useEffect(() => {
    const row = [...document.querySelectorAll<HTMLElement>('[data-part="setting-row"]')].find(
      (r) => r.querySelector(".setting-name")?.textContent === props.name,
    );
    if (!row) return;
    row.scrollIntoView?.({ block: "center" });
    row
      .querySelector<HTMLElement>(".setting-control :is(input, select, textarea, button)")
      ?.focus({ preventScroll: true });
    row.dataset.pulse = "";
    const timer = setTimeout(() => delete row.dataset.pulse, PULSE_MS);
    return () => {
      clearTimeout(timer);
      delete row.dataset.pulse;
    };
  }, [props.name, props.n]);
  return null;
}

function useShownSetting(): { key: string; n: number } {
  const [query, setQuery] = useAddressQuery("settings/logging");
  const asked = query.get(SHOW) ?? "";
  const [shown, setShown] = useState({ key: "", n: 0 });
  useEffect(() => {
    if (!asked) return;
    setShown((old) => ({ key: asked, n: old.n + 1 }));
    setQuery("");
  }, [asked, setQuery]);
  return shown;
}

export function LoggingPage() {
  const core = useCoreSettings();
  const shown = useShownSetting();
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
          const usageOn = settings.usage.enabled === true;
          const field = [...historyFields(usageOn), ...pluxyLogFields(), ...requestFields()].find(
            (f) => f.key === shown.key,
          );
          return (
            <>
              <SettingGroup title={t("history")}>
                <FieldRows {...rows} fields={historyFields(usageOn)} />
              </SettingGroup>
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
              {field && <ShowSetting name={field.name} n={shown.n} />}
            </>
          );
        }}
      </CoreSettingsFrame>
    </>
  );
}

export const loggingPage = (): PageDef => ({
  id: "logging",
  title: t("title"),
  render: () => <LoggingPage />,
});
