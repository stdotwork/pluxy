import { useState } from "preact/hooks";
import type { Account } from "../api";
import { DEVICES_CHANGED, type Device, LINK_CHANGED } from "../api/devices";
import { Icon } from "../icons";
import { usePrivacy } from "../privacy";
import { stateText, stateTone } from "../states";
import { strings } from "../strings";
import { useCoreEvents, useKit, useLoad } from "../ui";
import { devicesHash, HOME, shownNames } from "./computers";
import { homeName, recipientSummary, selectsAccount } from "./devices.helpers";
import { ruleOf } from "./whoMayUse.helpers";

const t = strings("accountComputers", {
  title: "Linked computers",
  last: {
    one: "1 computer has no other account from home.",
    other: "{count} computers have no other account from home.",
  },
  delay: "Offline computers may keep access until they reconnect or it expires.",
  all: "All accounts",
  chosen: "Selected",
  none: "No accounts",
  excluded: "Not selected",
  group: "{name} group",
  online: "Online",
  offline: "Offline",
  connecting: "Connecting…",
  report: "Last report · {state}",
  missing: "No report for this account",
  provider: "Provider unavailable",
  adding: "Adding provider",
  old: "Update pluxy to share this account",
  config: "Accounts in the settings file stay on this computer.",
  off: "Sharing is paused while this account is turned off.",
  unavailable: "Your home isn’t sharing this account.",
  reason: "Sharing unavailable · {why}",
  unknown: "Your home hasn’t reported whether it can share this account.",
  failed: "Could not check account sharing.",
  retry: "Try again",
  more: "Show all {count} computers",
  managed: "Managed on your home {home}.",
  connected: "Managed on your home {home} · {state}",
  home: "Managed on your home.",
  there: "Sign in again, edit or remove it there. You can turn it off or on here.",
});

export function LastShared({ accounts, all }: { accounts: readonly Account[]; all?: readonly Account[] }) {
  const { api } = useKit();
  const read = useLoad("devices", api.devices);
  useCoreEvents([DEVICES_CHANGED, "account.changed"], read.reload);
  const data = read.phase === "ready" ? read.data : undefined;
  if (!data?.accounts || !data.devices) return null;
  const ids = new Set(accounts.map((a) => a.id));
  const rules = new Map(all?.map((a) => [a.id, ruleOf(a).kind]));
  const affected = data.devices.filter((d) => {
    let shared = data.accounts.filter((a) => a.lent && selectsAccount(d, a.id));
    if (d.held_back?.accounts) {
      if (shared.some((a) => !rules.has(a.id))) return false;
      shared = shared.filter((a) => rules.get(a.id) === "every");
    }
    return shared.length && shared.every((a) => ids.has(a.id));
  });
  return affected.length ? (
    <div role="status" class="last-shared">
      {t("last", { count: affected.length })} {affected.some((d) => d.online === false) && t("delay")}
    </div>
  ) : null;
}

export function ManagedOnHome({ compact = false }: { compact?: boolean }) {
  const { api } = useKit();
  const link = useLoad("link", api.linkStatus);
  useCoreEvents([LINK_CHANGED], link.reload);
  const data = link.phase === "ready" && link.data?.state === "linked" ? link.data : undefined;
  const home = usePrivacy().id(homeName(data?.home));
  return (
    <p class="muted account-managed" data-part="account-managed">
      <a href={devicesHash({ pick: HOME })}>
        {home && data?.connection
          ? t("connected", { home, state: t(data.connection) })
          : home
            ? t("managed", { home })
            : t("home")}
        <Icon name="chevron" size={13} />
      </a>
      {!compact && <span>{t("there")}</span>}
    </p>
  );
}

function report(d: Device, a: Account) {
  const line = (text: string, warn = false) => (
    <span class={warn ? "device-failed" : "dpane-quiet"}>{text}</span>
  );
  const last = (state: string, warn: boolean) => line(t("report", { state }), warn);
  if (d.held_back?.accounts && ruleOf(a).kind !== "every") return line(t("old"), true);
  const provider = d.providers?.find((p) => p.id === a.extension);
  if (provider || (a.extension && d.missing_providers?.includes(a.extension))) {
    const adding = provider?.state === "queued" || provider?.state === "installing";
    return last(t(adding ? "adding" : "provider"), !adding);
  }
  const found = d.status?.accounts.find(
    (r) => r.source === "home" && r.id === a.id && r.extension === a.extension,
  );
  if (!found) return line(t("missing"));
  const state = found.disabled ? "disabled" : found.state;
  const tone = stateTone(state, "account");
  return last(stateText(state, "account"), state === "disabled" || tone === "warn" || tone === "danger");
}

export function AccountComputers({ account: a, compact = false }: { account: Account; compact?: boolean }) {
  const { api } = useKit();
  const p = usePrivacy();
  const [all, setAll] = useState(false);
  const read = useLoad("devices", api.devices);
  useCoreEvents([DEVICES_CHANGED], read.reload);
  if (read.phase === "failed")
    return (
      <p class="dpane-quiet" role="status">
        {t("failed")}{" "}
        <button type="button" class="link" onClick={read.reload}>
          {t("retry")}
        </button>
      </p>
    );
  const devices = read.data?.devices;
  if (!devices?.length) return null;
  if (a.source === "config") return <p class="dpane-quiet">{t("config")}</p>;
  const loan = read.data?.accounts?.find((r) => r.id === a.id);
  const reason = !p.on && loan?.why;
  const names = shownNames(devices, p);
  const rows = all ? devices : devices.slice(0, 4);
  const Heading = compact ? "h3" : "h2";
  return (
    <section class={compact ? "dpane-section" : "account-section"} aria-label={t("title")}>
      <header class="account-section-head">
        <Heading>{t("title")}</Heading>
        <span class="dpane-total">{recipientSummary(devices, a.id)}</span>
      </header>
      {(a.disabled || !loan?.lent) && (
        <p class="dpane-quiet">
          {a.disabled
            ? t("off")
            : reason
              ? t("reason", { why: reason })
              : t(loan ? "unavailable" : "unknown")}
        </p>
      )}
      <ul class={compact ? "account-computers" : "account-computers account-card"}>
        {rows.map((d) => {
          const included = selectsAccount(d, a.id);
          const choice = !d.limited_to
            ? "all"
            : included
              ? "chosen"
              : d.limited_to.length
                ? "excluded"
                : "none";
          return (
            <li key={d.id}>
              <a href={devicesHash({ pick: d.id })}>
                <Icon name="computer" size={16} />
                <span>
                  {names.get(d.id)}
                  <span class="dpane-quiet dnet-is" data-state={d.online ? "online" : "offline"}>
                    <i class="dnet-state" aria-hidden="true" />
                    {t(d.online ? "online" : "offline")}
                    {d.group && ` · ${t("group", { name: p.id(d.group) })}`}
                  </span>
                </span>
                <span class="account-selection" data-selected={included || undefined}>
                  {t(choice)}
                  {included && loan?.lent && !a.disabled && report(d, a)}
                </span>
                <Icon name="chevron" size={14} />
              </a>
            </li>
          );
        })}
      </ul>
      {rows.length < devices.length && (
        <button type="button" class="link" onClick={() => setAll(true)}>
          {t("more", { count: devices.length })}
        </button>
      )}
    </section>
  );
}
