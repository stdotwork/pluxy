import { useState } from "preact/hooks";
import { problem } from "../api";
import { Button } from "../base";
import { useCoreLabel } from "../hosted";
import { desktopAlerts, showDesktopAlert } from "../notifications";
import { SettingRow, useSavedTick } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Notice, PageHead, Switch, useKit, useLoad } from "../ui";
import { SettingGroup, SettingsColumn } from "./settingGroup";
import { pageTitle } from "./titles";

const t = strings("alerts", {
  delivery: "Where to tell me",
  phone: "Phone or webhook",
  setup:
    "Paste an HTTPS webhook or a private ntfy topic URL. pluxy sends plain text without names, even when the panel is closed.",
  saved: "Address saved. Leave blank to keep it.",
  addressSaved: "Address saved.",
  address: "Alert address",
  remove: "Disconnect",
  test: "Send test",
  save: "Save address",
  sent: "The receiver accepted the test alert.",
  desktop: "Desktop notifications",
  desktopHint: "Show alerts while this panel is open, even in a background tab.",
  denied: "Allow notifications for this site in your browser settings.",
  sample: "This is a test alert from pluxy.",
  rules: "When to tell me",
  rulesHint:
    "Only new problems trigger alerts. You can also check them in your coding tool with the pluxy status tool.",
  low: "Quota running low",
  lowHint: "Warn at this percentage left and again when the limit runs out.",
  back: "Quota available again",
  backHint: "When a limit that ran out has room again.",
  login: "Sign-in ended",
  loginHint: "An account needs you to sign in again.",
  outage: "Provider failing",
  outageHint: "Several accounts at the same provider stop answering.",
  spend: "Unusual spending",
  spendHint: "Estimated API cost in US dollars over the last hour.",
  requests: "Busy coding tool",
  requestsHint: "Requests from one client key in five minutes.",
  offline: "Computer offline",
  offlineHint: "When it has been offline for five minutes.",
  threshold: "Threshold for {name}",
  readError: "Could not read alert settings.",
  retry: "Try again",
});
interface Rules {
  low: number;
  back: boolean;
  login: boolean;
  outage: boolean;
  spend: number;
  requests: number;
  offline: string[] | null;
}
interface Settings {
  revision: number;
  connected: boolean;
  failure: string;
  rules: Rules;
}

function DesktopAlerts() {
  const { host } = useKit();
  const [on, setOn] = useState(
    () =>
      host.prefs.get(desktopAlerts) === "yes" &&
      typeof Notification !== "undefined" &&
      Notification.permission === "granted",
  );
  const [error, setError] = useState<string>();
  if (typeof Notification === "undefined" || !host.features.has("signOut")) return null;
  const change = async (value: boolean) => {
    setError(undefined);
    try {
      if (value && (await Notification.requestPermission()) !== "granted") {
        setError(t("denied"));
        return;
      }
      if (value) showDesktopAlert(t("sample"), "test");
      host.prefs.set(desktopAlerts, value ? "yes" : null);
      setOn(value);
    } catch {
      setError(t("denied"));
    }
  };
  return (
    <SettingRow name={t("desktop")} description={t("desktopHint")} error={error}>
      {on && (
        <Button size="small" variant="ghost" onClick={() => change(true)}>
          {t("test")}
        </Button>
      )}
      <Switch label={t("desktop")} checked={on} onChange={change} />
    </SettingRow>
  );
}

function EditAlerts({ initial }: { initial: Settings }) {
  const { host, api, unauthorized } = useKit();
  const coreLabel = useCoreLabel();
  const devices = useLoad("devices", api.devices);
  const p = usePrivacy();
  const [saved, setSaved] = useState(initial);
  const [url, setURL] = useState("");
  const [testing, setTesting] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();
  const [sent, setSent] = useState(false);
  const tick = useSavedTick();
  const rules = saved.rules;
  const save = async (patch: Partial<Rules>, destination?: string) => {
    if (saving) return;
    setError(undefined);
    setSaving(true);
    const response = await host.call<Settings>("PUT", "/alerts", {
      revision: saved.revision,
      rules: { ...rules, ...patch },
      url: destination,
    });
    setSaving(false);
    if (response.status === 401) return unauthorized();
    if (!response.body || problem(response)) {
      setError(problem(response) ?? t("readError"));
      return;
    }
    setSaved(response.body);
    if (destination !== undefined) {
      setURL("");
      setSent(false);
      tick.flash();
    }
  };
  const test = async () => {
    setError(undefined);
    setTesting(true);
    setSent(false);
    const response = await host.call("POST", "/alerts/test", { url: url.trim() || undefined });
    setTesting(false);
    if (response.status === 401) return unauthorized();
    const why = problem(response);
    setError(why);
    setSent(!why);
  };
  const threshold = (key: "low" | "spend" | "requests", hint: string, usual: number, max: number) => {
    const value = rules[key];
    const name = t(key);
    return (
      <SettingRow name={name} description={hint}>
        {value > 0 && (
          <input
            class="config-number"
            type="number"
            data-slot="input"
            aria-label={t("threshold", { name })}
            value={value}
            min={key === "spend" ? 0.01 : 1}
            step={key === "spend" ? 0.01 : 1}
            max={max}
            onChange={(e) => {
              const el = e.currentTarget;
              if (!el.value || !el.reportValidity()) {
                el.value = String(value);
                return;
              }
              void save({ [key]: el.valueAsNumber });
            }}
          />
        )}
        <Switch label={name} checked={value > 0} onChange={(on) => void save({ [key]: on ? usual : 0 })} />
      </SettingRow>
    );
  };
  return (
    <SettingsColumn class="alert-settings">
      <SettingGroup title={t("delivery")}>
        <DesktopAlerts />
        <div class="setting-piece alert-hook">
          <label class="field">
            <span class="label">{coreLabel(t("phone"))}</span>
            <small class="hint">{t("setup")}</small>
            <input
              type="password"
              autoComplete="off"
              spellcheck={false}
              aria-label={coreLabel(t("address"))}
              data-slot="input"
              value={url}
              disabled={saving || testing}
              placeholder={saved.connected ? t("saved") : "https://…"}
              onInput={(e) => {
                setURL(e.currentTarget.value);
                tick.clear();
                setSent(false);
                setError(undefined);
              }}
            />
          </label>
          <div class="actions">
            <Button
              size="small"
              disabled={testing || saving || (!url.trim() && !saved.connected)}
              onClick={test}
            >
              {t("test")}
            </Button>
            {saved.connected && !url.trim() ? (
              <Button size="small" disabled={saving || testing} variant="ghost" onClick={() => save({}, "")}>
                {t("remove")}
              </Button>
            ) : (
              <Button
                size="small"
                disabled={!url.trim() || saving || testing}
                variant="primary"
                onClick={() => save({}, url.trim())}
              >
                {t("save")}
              </Button>
            )}
          </div>
          {sent && <Notice tone="ok">{t("sent")}</Notice>}
          {tick.saved && saved.connected && <Notice tone="ok">{t("addressSaved")}</Notice>}
          {saved.failure && !sent && <Notice tone="warn">{saved.failure}</Notice>}
        </div>
      </SettingGroup>
      {error && <Notice tone="danger">{error}</Notice>}
      <fieldset class="alert-rules" disabled={saving}>
        <SettingGroup title={coreLabel(t("rules"))}>
          <p class="setting-piece setting-group-about">{t("rulesHint")}</p>
          {threshold("low", t("lowHint"), 10, 99)}
          {(["back", "login", "outage"] as const).map((key) => (
            <SettingRow key={key} name={t(key)} description={t(`${key}Hint`)}>
              <Switch label={t(key)} checked={rules[key]} onChange={(on) => void save({ [key]: on })} />
            </SettingRow>
          ))}
          {(devices.data?.devices.length ?? 0) > 0 && (
            <SettingRow name={t("offline")} description={t("offlineHint")}>
              <fieldset class="alert-computers" aria-label={t("offline")}>
                {devices.data?.devices.map((d) => {
                  const offline = rules.offline ?? [];
                  return (
                    <div key={d.id}>
                      <Switch
                        label={p.id(d.name)}
                        checked={offline.includes(d.id)}
                        onChange={(on) =>
                          void save({
                            offline: on ? [...offline, d.id] : offline.filter((id) => id !== d.id),
                          })
                        }
                      />
                    </div>
                  );
                })}
              </fieldset>
            </SettingRow>
          )}
          {threshold("spend", t("spendHint"), 10, 1000000)}
          {threshold("requests", t("requestsHint"), 100, 200000)}
        </SettingGroup>
      </fieldset>
    </SettingsColumn>
  );
}

export function AlertsPage() {
  const { host } = useKit();
  const read = useLoad("alerts", () => host.call<Settings>("GET", "/alerts"));
  return (
    <>
      <PageHead title={pageTitle("alerts")} />
      {read.data ? (
        <EditAlerts initial={read.data} key={read.data.revision} />
      ) : read.phase === "failed" ? (
        <Notice tone="danger">
          {t("readError")} <Button onClick={read.reload}>{t("retry")}</Button>
        </Notice>
      ) : null}
    </>
  );
}
