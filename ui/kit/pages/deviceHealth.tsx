import type { Device, DeviceStatus } from "../api/devices";
import { ProviderMark } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Time } from "../ui";
import { faultsOf } from "./computers";
import { Section } from "./detailPane";
import { ToolMark } from "./tools";

const t = strings("deviceHealth", {
  title: "Last report",
  accounts: { one: "1 account", other: "{count} accounts" },
  extensions: { one: "1 extension", other: "{count} extensions" },
  connected: "Connected",
  reconnect: "Reconnect in Tools there",
  stopped: "Off",
  healthy: "Ready",
  cooling: "Cooling down",
  exhausted: "Limit reached",
  needs_login: "Sign in again",
  banned: "Blocked",
  broken: "Not working",
  waiting_for_home: "Waiting for home",
  no_provider: "Missing provider",
  unknown: "Unknown",
  extra: "{count} more were left out of this report.",
  empty: "No accounts or extensions reported.",
});

function accountState(state: string) {
  switch (state) {
    case "ok":
    case "ready":
      return t("healthy");
    case "disabled":
      return t("stopped");
    case "cooling":
    case "exhausted":
    case "needs_login":
    case "banned":
    case "broken":
    case "waiting_for_home":
    case "no_provider":
      return t(state);
    default:
      return t("unknown");
  }
}

export function DeviceHealth({ device, status: s }: { device: Device; status: DeviceStatus }) {
  const privacy = usePrivacy();
  const more = (s.more_accounts ?? 0) + (s.more_packages ?? 0);
  const faults = faultsOf(device);
  return (
    <Section title={t("title")} end={<Time value={s.reported_at} />}>
      {s.tools?.length ? (
        <ul class="dpane-list">
          {s.tools.map((tool) => (
            <li key={tool.id}>
              <ToolMark id={tool.id} name={tool.name} />
              <span class="dpane-main">{privacy.id(tool.name)}</span>
              <span class={tool.state === "configured" ? "dpane-end" : "device-failed"}>
                {t(tool.state === "configured" ? "connected" : "reconnect")}
              </span>
            </li>
          ))}
        </ul>
      ) : null}
      {s.accounts.length + s.packages.length > 0 ? (
        <details class="device-health" key={device.id + String(faults > 0)} open={faults > 0}>
          <summary>
            {t("accounts", { count: s.accounts.length })} · {t("extensions", { count: s.packages.length })}
          </summary>
          <ul class="dpane-list">
            {s.accounts.map((a) => (
              <li key={a.id}>
                {a.extension && <ProviderMark extension={a.extension} size="small" />}
                <span class="dpane-main">
                  {privacy.id(a.label || a.name || a.id)}
                  {!a.disabled && a.reason && a.state !== "ok" && !privacy.on && (
                    <span class="device-why">{a.reason}</span>
                  )}
                </span>
                <span
                  class={
                    a.disabled || a.state === "ok" || a.state === "ready" ? "dpane-end" : "device-failed"
                  }
                >
                  {a.disabled ? t("stopped") : accountState(a.state)}
                </span>
              </li>
            ))}
            {s.packages.map((pkg) => (
              <li key={pkg.id}>
                <span class="dpane-main">
                  {privacy.id(pkg.id)} {privacy.text(pkg.version)}
                  {pkg.error && !privacy.on && <span class="device-why">{pkg.error}</span>}
                </span>
                <span class={pkg.error ? "device-failed" : "dpane-end"}>{privacy.text(pkg.state)}</span>
              </li>
            ))}
          </ul>
        </details>
      ) : (
        <p class="dpane-quiet">{t("empty")}</p>
      )}
      {more > 0 && <span class="devices-muted">{t("extra", { count: more })}</span>}
    </Section>
  );
}
