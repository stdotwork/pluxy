import type { Account } from "../api/accounts";
import type { Device, LentAccount } from "../api/devices";
import { stateText, stateTone } from "../states";
import { strings } from "../strings";
import { reportTiming } from "./computers";
import { selectsAccount } from "./devices.helpers";
import { ruleOf } from "./whoMayUse.helpers";

const t = strings("accountSharing", {
  all: "All accounts",
  chosen: "Selected",
  none: "No accounts",
  excluded: "Not selected",
  before: "Before reconnect",
  disconnected: "Before disconnect",
  undated: "Report timing unknown",
  partial: "Partial report",
  noReport: "No report yet",
  notShared: "Not shared",
  shared: "Shared",
  paused: "Paused",
  unconfirmed: "Unknown",
  update: "Not shared · Update pluxy",
  missing: "No report for this account",
  provider: "Provider unavailable",
  adding: "Adding provider",
  off: "Sharing is paused while this account is turned off.",
  unavailable: "Your home isn’t sharing this account.",
  reason: "Sharing unavailable · {why}",
  unknown: "Your home hasn’t reported whether it can share this account.",
});

export function sharingNote(a: Account, loan: LentAccount | undefined, privateMode: boolean) {
  if (a.disabled) return t("off");
  if (!loan) return t("unknown");
  if (loan.lent) return;
  return loan.why && !privateMode ? t("reason", { why: loan.why }) : t("unavailable");
}

function accountReport(d: Device, a: Account) {
  const provider = d.providers?.find((p) => p.id === a.extension);
  const missing = provider || (a.extension && d.missing_providers?.includes(a.extension));
  const found =
    a.extension &&
    d.status?.accounts.find((r) => r.source === "home" && r.id === a.id && r.extension === a.extension);
  const at = missing ? d.missing_reported_at : d.status?.reported_at;
  const timing = reportTiming(d, missing ? "providers" : "status");
  const partial = !missing && !!d.status?.more_accounts;
  const when = {
    offline: t("disconnected"),
    previous: t("before"),
    unknown: t("undated"),
    current: undefined,
  }[timing];
  if (missing) {
    const adding = provider?.state === "queued" || provider?.state === "installing";
    return { text: t(adding ? "adding" : "provider"), at, when, warn: !adding, ready: false };
  }
  if (!found)
    return {
      text: t(!d.status ? "noReport" : partial ? "partial" : "missing"),
      at,
      when: d.status && when,
      warn: false,
      ready: false,
    };
  const state = found.disabled ? "disabled" : found.state;
  const tone = stateTone(state, "account");
  return {
    text: stateText(state, "account"),
    at,
    when: [when, partial && t("partial")].filter(Boolean).join(" · "),
    warn: state === "disabled" || tone === "warn" || tone === "danger",
    ready: !when && !partial && ["ok", "ready", "active"].includes(state),
  };
}

function offer(d: Device, a: Account, loan: LentAccount | undefined, selected: boolean) {
  if (!selected) return "notShared";
  if (a.disabled) return "paused";
  if (!loan) return "unconfirmed";
  if (!loan.lent) return "notShared";
  if (d.held_back?.accounts && ruleOf(a).kind !== "every") return "update";
  return "shared";
}

export function sharingFor(d: Device, a: Account, loan: LentAccount | undefined) {
  const selected = selectsAccount(d, a.id);
  const choice = !d.limited_to ? "all" : selected ? "chosen" : d.limited_to.length ? "excluded" : "none";
  const home = offer(d, a, loan, selected);
  return {
    selected,
    choice: t(choice),
    home: t(home),
    shared: home === "shared",
    held: home === "update",
    report: accountReport(d, a),
  };
}
