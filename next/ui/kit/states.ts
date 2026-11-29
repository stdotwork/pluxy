import type { UsageEvent } from "./api/usageEvents";
import { strings } from "./strings";

const t = strings("states", {
  serving: "Serving",
  coolingDown: "Cooling down",
  limitUsedUp: "Limit used up",
  needsSignIn: "Needs sign-in",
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
  notConnected: "Installed · not connected",
  needsUpdate: "Settings need update",
  cannotChange: "Cannot change settings",
  notInstalled: "Not installed",
  notChecked: "Not checked",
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
  needs_login: ["needsSignIn", "danger"],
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
  account_closed: "Account closed",
  upstream: "Provider error",
  overloaded: "Overloaded",
  unavailable: "Provider unreachable",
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

const FAILURES: Record<string, FailureKey> = {
  not_found: "not_found",
  quota: "quota",
  rate_limit: "rate_limit",
  auth: "auth",
  permission: "auth",
  account_closed: "account_closed",
  upstream: "upstream",
  unavailable: "unavailable",
  extension_timeout: "extension_timeout",
  cancelled: "cancelled",
  invalid_request: "invalid_request",
  unsupported: "unsupported",
  extension_crashed: "providerStopped",
  extension_protocol: "providerStopped",
  extension_unavailable: "providerStopped",
  internal: "internal",
};

/** HTTP 529: the provider said it is overloaded (Anthropic's status for it). */
const OVERLOADED = 529;

export function failureWord(code: string | undefined, status?: number): string;
export function failureWord(event: Pick<UsageEvent, "error_code" | "status" | "account" | "tried">): string;
export function failureWord(
  from: string | undefined | Pick<UsageEvent, "error_code" | "status" | "account" | "tried">,
  status?: number,
): string {
  if (from !== undefined && typeof from === "object") {
    const tried = !!from.account || (from.tried?.length ?? 0) > 0;
    const code = from.error_code;
    if (!tried && (code === "auth" || code === "permission")) return f("keyRefused");
    return failureWord(code, from.status);
  }
  const key = from && Object.hasOwn(FAILURES, from) ? FAILURES[from] : undefined;
  if (key === "upstream" && status === OVERLOADED) return f("overloaded");
  if (key) return f(key);
  return status ? f("status", { status }) : f("failed");
}
