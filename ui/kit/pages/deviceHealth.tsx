import type { Device, DeviceStatus } from "../api/devices";
import { Button } from "../base";
import { accountHref, accountStatus, ProviderMark } from "../parts";
import { usePrivacy } from "../privacy";
import { strings } from "../strings";
import { Time } from "../ui";
import { canTest, useTests } from "./accountTest";
import { faultsOf } from "./computers";
import { Section } from "./detailPane";
import type { LentRow } from "./devices.helpers";
import { ToolMark } from "./toolMark";

const t = strings("deviceHealth", {
  title: "Last report",
  here: "Open account at home",
  test: "Test from home",
  cost: "A test checks the account from home. It can use quota or cost money.",
  there: "Managed on {name}",
  result: "From home · {result}",
  accounts: { one: "1 account", other: "{count} accounts" },
  extensions: { one: "1 extension", other: "{count} extensions" },
  connected: "Connected",
  reconnect: "Reconnect in Tools there",
  stopped: "Off",
  healthy: "Serving",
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

export function DeviceHealth({
  device,
  status: s,
  rows,
  failed,
  reload,
}: {
  device: Device;
  status: DeviceStatus;
  rows: readonly LentRow[];
  failed: boolean;
  reload: () => void;
}) {
  const tests = useTests(reload);
  const accounts = new Map(rows.filter((r) => r.lent).map((r) => [r.id, r.account]));
  const now = Date.now();
  const reports = s.accounts.map((a) => {
    const home = a.source === "home" ? accounts.get(a.id) : undefined;
    const own =
      home &&
      home.source === "login" &&
      home.extension === a.extension &&
      (!device.limited_to || device.limited_to.includes(a.id))
        ? home
        : undefined;
    const status = own && accountStatus(own, { now });
    const action = status?.fix;
    const fix = action?.kind === "link" && action.primary ? action : undefined;
    const test =
      own &&
      !a.disabled &&
      status &&
      (failed || (a.state !== "ok" && a.state !== "ready")) &&
      canTest(own, status)
        ? own
        : undefined;
    return { a, own, fix, test, result: tests.results.get(a.id) };
  });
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
          {reports.some((r) => r.test) && <p class="dpane-quiet">{t("cost")}</p>}
          <ul class="dpane-list">
            {reports.map(({ a, own, fix, test, result }) => (
              <li key={a.id} class="device-report-row">
                {a.extension && <ProviderMark extension={a.extension} size="small" />}
                <span class="dpane-main">
                  {own ? (
                    <a href={accountHref(own.id)} title={t("here")}>
                      {privacy.id(a.label || a.name || a.id)}
                    </a>
                  ) : (
                    privacy.id(a.label || a.name || a.id)
                  )}
                  {a.source !== "home" && (
                    <span class="device-why">{t("there", { name: privacy.id(device.name) })}</span>
                  )}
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
                {fix && (
                  <div class="device-check">
                    <a href={fix.href}>{fix.label}</a>
                  </div>
                )}
                {own && (test || result) && (
                  <div class="device-check">
                    {test && (
                      <Button
                        size="small"
                        busy={result?.phase === "running"}
                        onClick={() => void tests.run([test])}
                      >
                        {t("test")}
                      </Button>
                    )}
                    {result && result.phase !== "running" && (
                      <span
                        role="status"
                        class={result.phase === "failed" ? "device-failed" : "devices-muted"}
                      >
                        {t("result", {
                          result: privacy.text(result.text, [own.id, own.label ?? "", own.name ?? ""]),
                        })}
                      </span>
                    )}
                  </div>
                )}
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
