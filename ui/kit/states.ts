import type { UsageEvent, UsageLeftOut } from "./api/usageEvents";
import { strings } from "./strings";

const t = strings("states", {
  serving: "Serving",
  coolingDown: "Cooling down",
  limitUsedUp: "Limit used up",
  needsSignIn: "Needs sign-in",
  onHold: "On hold",
  waitingForHome: "Waiting for your home",
  closedByProvider: "Closed by provider",
  cannotBeRead: "Cannot be read",
  providerStopped: "Provider stopped",
  turnedOff: "Turned off",
  turnedOn: "Turned on",
  starting: "Starting",
  running: "Running",
  idle: "Idle",
  crashed: "Crashed",
  quarantined: "Stopped after crashes",
  draining: "Finishing requests",
  stopped: "Stopped",
  failed: "Failed",
  connected: "Connected",
  notConnected: "Not connected",
  needsUpdate: "Points at another address",
  cannotChange: "pluxy can't change its settings",
  notInstalled: "Not installed",
  notChecked: "pluxy can't see how it's set up",
  checking: "Checking…",
});

export type StateTone = "ok" | "warn" | "danger" | "muted";

export type StateOf = "account" | "extension" | "tool";

type Key = Parameters<typeof t>[0];
type Table = Record<string, [text: Key, tone: StateTone]>;

const EXTENSION: Table = {
  starting: ["starting", "warn"],
  active: ["running", "ok"],
  idle: ["idle", "muted"],
  crashed: ["crashed", "danger"],
  quarantined: ["quarantined", "danger"],
  draining: ["draining", "warn"],
  stopped: ["stopped", "muted"],
  failed: ["failed", "danger"],
  disabled: ["turnedOff", "muted"],
  enabled: ["turnedOn", "ok"],
};

const ACCOUNT: Table = {
  active: ["serving", "ok"],
  ok: ["serving", "ok"],
  reauth_required: ["needsSignIn", "danger"],
  on_hold: ["onHold", "danger"],
  needs_login: ["needsSignIn", "danger"],
  waiting_for_home: ["waitingForHome", "warn"],
  cooling: ["coolingDown", "warn"],
  exhausted: ["limitUsedUp", "warn"],
  banned: ["closedByProvider", "danger"],
  broken: ["cannotBeRead", "danger"],
  no_provider: ["providerStopped", "danger"],
  disabled: ["turnedOff", "muted"],
  enabled: ["turnedOn", "ok"],
};

const TOOL: Table = {
  configured: ["connected", "ok"],
  "not-configured": ["notConnected", "muted"],
  "needs-update": ["needsUpdate", "warn"],
  refused: ["cannotChange", "danger"],
  not_installed: ["notInstalled", "muted"],
  unchecked: ["notChecked", "muted"],
  checking: ["checking", "muted"],
};

const TABLES: Record<StateOf, Table> = { account: ACCOUNT, extension: EXTENSION, tool: TOOL };

const known = (state: string, of: StateOf) => {
  const table = TABLES[of];
  return Object.hasOwn(table, state) ? table[state] : undefined;
};

export function stateText(state: string, of: StateOf = "extension"): string {
  const entry = known(state, of);
  if (entry) return t(entry[0]);
  const words = state.replaceAll("_", " ").trim();
  return words.charAt(0).toUpperCase() + words.slice(1);
}

export function stateTone(state: string, of: StateOf = "extension"): StateTone {
  return known(state, of)?.[1] ?? "muted";
}

const f = strings("failures", {
  not_found: "Model not served",
  quota: "Limit used up",
  rate_limit: "Rate limited",
  auth: "Sign-in refused",
  keyRefused: "Key refused",
  refused: "Account refused",
  needsSignIn: "Needs sign-in",
  account_closed: "Account closed",
  upstream: "Provider error",
  overloaded: "Overloaded",
  unavailable: "Provider unavailable",
  paused: "Provider paused",
  extension_timeout: "Timed out",
  cancelled: "Cancelled",
  invalid_request: "Request refused",
  unsupported: "Not supported",
  providerStopped: "Provider stopped",
  internal: "pluxy error",
  status: "Failed {status}",
  failed: "Failed",
});

type FailureKey = Parameters<typeof f>[0];

export type FailureGroup =
  | "not_found"
  | "quota"
  | "rate_limit"
  | "auth"
  | "refused"
  | "account_closed"
  | "upstream"
  | "unavailable"
  | "paused"
  | "extension_timeout"
  | "cancelled"
  | "invalid_request"
  | "unsupported"
  | "providerStopped"
  | "internal";

const FAILURES: Readonly<Record<string, FailureGroup>> = {
  not_found: "not_found",
  quota: "quota",
  rate_limit: "rate_limit",
  auth: "auth",
  permission: "refused",
  account_closed: "account_closed",
  upstream: "upstream",
  unavailable: "unavailable",
  provider_paused: "paused",
  extension_timeout: "extension_timeout",
  cancelled: "cancelled",
  invalid_request: "invalid_request",
  unsupported: "unsupported",
  extension_crashed: "providerStopped",
  extension_protocol: "providerStopped",
  extension_unavailable: "providerStopped",
  internal: "internal",
};

const OVERLOADED = 529;

export type FailureReason = Exclude<FailureKey, "status" | "failed">;

type FailureFrom = Pick<UsageEvent, "error_code" | "status" | "account" | "tried" | "left_out">;

const NEVER_IN_LINE: readonly string[] = ["other_pool", "disabled"];

function allNeedSignIn(leftOut: readonly UsageLeftOut[] = []): boolean {
  const inLine = leftOut.filter((l) => !NEVER_IN_LINE.includes(l.state));
  return inLine.length > 0 && inLine.every((l) => l.state === "needs_login");
}

export function failureReason(code: string | undefined, status?: number): FailureReason | undefined;
export function failureReason(event: FailureFrom): FailureReason | undefined;
export function failureReason(
  from: string | undefined | FailureFrom,
  status?: number,
): FailureReason | undefined {
  if (from !== undefined && typeof from === "object") {
    const tried = !!from.account || (from.tried?.length ?? 0) > 0;
    const code = from.error_code;
    if (!tried && !from.left_out?.length && (code === "auth" || code === "permission")) return "keyRefused";
    if (!tried && code === "unavailable" && allNeedSignIn(from.left_out)) return "needsSignIn";
    return failureReason(code, from.status);
  }
  const key = failureGroupOf(from);
  if (key === "upstream" && status === OVERLOADED) return "overloaded";
  return key;
}

export function failureWord(code: string | undefined, status?: number): string;
export function failureWord(event: FailureFrom): string;
export function failureWord(from: string | undefined | FailureFrom, status?: number): string {
  const reason = typeof from === "object" ? failureReason(from) : failureReason(from, status);
  if (reason) return f(reason);
  const code = typeof from === "object" ? from.status : status;
  return code ? f("status", { status: code }) : f("failed");
}

export const failureGroupOf = (code: string | undefined): FailureGroup | undefined =>
  code !== undefined && Object.hasOwn(FAILURES, code) ? FAILURES[code] : undefined;

export const failureGroupWord = (group: FailureGroup): string => f(group);

export function failureGroupCodes(group: FailureGroup): string[] {
  return Object.entries(FAILURES)
    .filter(([, g]) => g === group)
    .map(([code]) => code);
}

export function isFailureGroup(value: string): value is FailureGroup {
  return Object.values(FAILURES).some((g) => g === value);
}

export const FAILURE_GROUPS: readonly FailureGroup[] = [...new Set(Object.values(FAILURES))];
