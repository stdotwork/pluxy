import { useEffect, useState } from "preact/hooks";
import type { PageDef } from "../shell";
import { strings } from "../strings";
import { PageHead } from "../ui";
import { useAddressQuery } from "./activity";
import { CoreSettingsFrame, useCoreSettings } from "./coreSettings";
import { settingField, settingName } from "./settingFields";
import { MoreSettings, SettingGroup } from "./settingGroup";
import { FieldRows } from "./settingRows";

const t = strings("logging", {
  title: "History & logs",
  history: "History",
  logs: "Logs",
  recordOff: "Turn on Keep a record of requests first.",
});

const SHOW = "show";
const PULSE_MS = 1300;

export const requestLogSetting = `#/settings/logging?${SHOW}=logs.request_log`;

function ShowSetting(props: { name: string; n: number }) {
  useEffect(() => {
    const row = [...document.querySelectorAll<HTMLElement>('[data-part="setting-row"]')].find(
      (r) => r.querySelector(".setting-name")?.textContent === props.name,
    );
    if (!row) return;
    row.closest("details")?.setAttribute("open", "");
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
      <CoreSettingsFrame state={core}>
        {(settings) => {
          const rows = {
            settings,
            format: core.format,
            disabled: core.disabled,
            change: core.change,
            reload: core.reload,
          };
          const off = settings.usage.enabled === true ? undefined : t("recordOff");
          return (
            <>
              <SettingGroup title={t("history")}>
                <FieldRows
                  {...rows}
                  fields={[settingField("usage.enabled"), settingField("usage.keep_days", { disabled: off })]}
                />
                <MoreSettings>
                  <FieldRows
                    {...rows}
                    fields={[
                      settingField("usage.max_events", { disabled: off }),
                      settingField("usage.max_age_ms", { disabled: off }),
                    ]}
                  />
                </MoreSettings>
              </SettingGroup>
              <SettingGroup title={t("logs")}>
                <FieldRows {...rows} fields={[settingField("logs.to_file")]} />
                <MoreSettings>
                  <FieldRows
                    {...rows}
                    fields={[
                      settingField("logs.request_log"),
                      settingField("logs.error_logs_max_files"),
                      settingField("logs.max_total_size_mb"),
                    ]}
                  />
                </MoreSettings>
              </SettingGroup>
              {shown.key && <ShowSetting name={settingName(shown.key)} n={shown.n} />}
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
