import type { Device, DeviceStatus } from "../api/devices";
import { Button } from "../base";
import { accountHref, accountStatus, ProviderMark } from "../parts";
import { usePrivacy } from "../privacy";
import { stateText } from "../states";
import { strings } from "../strings";
import { Notice, Time } from "../ui";
import { reportedAccount } from "./accountSharing";
import { canTest, useTests } from "./accountTest";
import { type Computer, reportFaults, reportTiming } from "./computers";
import { Section } from "./detailPane";
import { homeAccountId, type LentRow, selectsAccount } from "./devices.helpers";
import { ToolMark } from "./toolMark";

const t = strings("deviceHealth", {
  title: "Last report",
  previous: "Before reconnect",
  waiting: "Waiting for a report on the latest home routing settings.",
  earlier: "A routing change was applied. This report can’t confirm the latest settings.",
  wasApplying: "This computer was applying home routing when it last reported.",
  unreported: "No result reported for the latest home routing settings.",
  applying: "Applying home routing…",
  applied: "Home routing applied",
  incompatible: "Check pluxy versions on {name} and your home.",
  failed: "Check the config file on {name}.",
  rejected: "Check the logs on {name}.",
  offline: "Before disconnect",
  unknown: "Report timing unknown",
  here: "Open account at home",
  checkHome: "Check Accounts at home",
  test: "Test from home",
  cost: "A test checks the account from home. It can use quota or cost money.",
  there: "Managed on {name}",
  atHome: "Managed at home",
  signIn: "On {name}, open Accounts. Sign in again or update this account’s API key.",
  key: "Update the key in pluxy’s settings file on {name}.",
  result: "From home · {result}",
  accounts: { one: "1 account", other: "{count} accounts" },
  extensions: { one: "1 extension", other: "{count} extensions" },
  configured: "Configured",
  reconnect: "Reconnect in Tools on {name}",
  wasDisconnected: "Needed reconnecting",
  extra: "{count} more were left out of this report.",
  empty: "No accounts or extensions reported.",
});

export function DeviceHealth({
  device,
  name,
  status: s,
  routing,
  rows,
  failed,
  reload,
}: {
  device: Device;
  name: string;
  status: DeviceStatus;
  routing?: Computer["routing"];
  rows: readonly LentRow[];
  failed: boolean;
  reload: () => void;
}) {
  const tests = useTests(reload);
  const accounts = new Map(rows.filter((r) => r.lent).map((r) => [r.id, r.account]));
  const now = Date.now();
  const timing = reportTiming(device);
  const privacy = usePrivacy();
  const reports = s.accounts.map((a) => {
    const id = homeAccountId(a);
    const home = id && accounts.get(id);
    const own =
      home && home.source === "login" && home.extension === a.extension && selectsAccount(device, home.id)
        ? home
        : undefined;
    const status = own && accountStatus(own, { now });
    const action = status?.fix;
    const signIn =
      timing === "current" && !a.disabled && (a.state === "needs_login" || a.state === "reauth_required");
    const fix =
      action?.kind === "link" && action.primary
        ? action
        : signIn && a.source === "home" && !own
          ? { href: "#/accounts", label: t("checkHome") }
          : undefined;
    const test =
      own &&
      !a.disabled &&
      status &&
      (failed || (a.state !== "ok" && a.state !== "ready")) &&
      canTest(own, status)
        ? own
        : undefined;
    const help =
      signIn && (a.source === "login" || a.source === "config")
        ? t(a.source === "config" ? "key" : "signIn", { name })
        : undefined;
    return { a, own, fix, test, help, result: own && tests.results.get(own.id) };
  });
  const more = (s.more_accounts ?? 0) + (s.more_packages ?? 0);
  const faults = reportFaults(device);
  const expand = faults.accounts + faults.extensions > 0;
  return (
    <Section title={t("title")} end={<Time value={s.reported_at} />}>
      {timing !== "current" && <p class="dpane-quiet">{t(timing)}</p>}
      {routing?.issue && (
        <Notice tone="warn">
          <strong>{routing.issue}.</strong> {t(routing.state, { name })}
        </Notice>
      )}
      {routing && !routing.issue && (
        <p class="dpane-quiet" role="status">
          {t(routing.state)}
        </p>
      )}
      {s.tools?.length ? (
        <ul class="dpane-list">
          {s.tools.map((tool) => (
            <li key={tool.id}>
              <ToolMark id={tool.id} name={tool.name} />
              <span class="dpane-main">{privacy.id(tool.name)}</span>
              <span class={tool.state === "configured" ? "dpane-end" : "device-failed"}>
                {tool.state === "configured"
                  ? t("configured")
                  : timing === "previous" || timing === "offline"
                    ? t("wasDisconnected")
                    : t("reconnect", { name })}
              </span>
            </li>
          ))}
        </ul>
      ) : null}
      {s.accounts.length + s.packages.length > 0 ? (
        <details class="device-health" key={device.id + String(expand)} open={expand}>
          <summary>
            {t("accounts", { count: s.accounts.length })} · {t("extensions", { count: s.packages.length })}
          </summary>
          {reports.some((r) => r.test) && <p class="dpane-quiet">{t("cost")}</p>}
          <ul class="dpane-list">
            {reports.map(({ a, own, fix, test, help, result }) => (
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
                  {own && fix && <span class="device-why">{t("atHome")}</span>}
                  {a.source !== "home" && !help && <span class="device-why">{t("there", { name })}</span>}
                  {!a.disabled && a.reason && a.state !== "ok" && !privacy.on && (
                    <span class="device-why">{a.reason}</span>
                  )}
                </span>
                <span
                  class={
                    a.disabled || a.state === "ok" || a.state === "ready" ? "dpane-end" : "device-failed"
                  }
                >
                  {reportedAccount(a, timing === "current" ? own : undefined).text}
                </span>
                {help && <div class="device-check">{help}</div>}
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
                <span class={pkg.error ? "device-failed" : "dpane-end"}>{stateText(pkg.state)}</span>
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
