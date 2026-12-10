import type { ConfigDocument } from "../api/config";
import type { CoreSettings, RoutingStrategies, SettingsChange } from "../api/settings";
import { strings } from "../strings";

const t = strings("routing.rules", {
  strategy: "How a group shares requests",
  roundRobin: "Take turns",
  roundRobinAbout: "Each account in the group takes the next request in turn.",
  weighted: "Split by weight",
  weightedAbout: "Accounts take requests in proportion to their weight.",
  fillFirst: "Fill one first",
  fillFirstAbout: "Uses the first account until it is busy or out, then the next.",
  leastActive: "Least busy first",
  leastActiveAbout: "Sends each request to the account with the fewest requests running.",
  soonestReset: "Soonest reset first",
  soonestResetAbout: "Spends the limit that resets soonest first, so less of it goes unused.",
  fromPackage: "{about} Added by {package}; when it cannot answer in time, pluxy picks the account itself.",
  strategyMissing:
    "The extension that adds this strategy is not installed or is turned off, so pluxy uses {fallback} until it is back.",
  affinity: "Keep a conversation on one account",
  affinityAbout:
    "Keeps a coding tool's conversation on the account it started on, so the AI service's cache keeps working.",
  ttl: "Release a quiet conversation after",
  ttlAbout: "How long after its last request a conversation keeps its account, such as 1h or 30m.",
  rounds: "Extra rounds when every account fails",
  roundsAbout: "Empty: pluxy decides.",
  roundsPlaceholder: "Automatic",
  perRound: "Accounts to try per round",
  perRoundAbout: "0 tries every account.",
  longestWait: "Longest wait for a free account (seconds)",
  longestWaitAbout: "0 never waits; the request fails at once.",
  rest: "Rest an account after it fails",
  restAbout: "Off: a failed account is tried again at once.",
  providerError: "Rest after an AI service error (seconds)",
  providerErrorAbout: "0 uses pluxy's own wait, from 1 second up to a minute; -1 never rests.",
  limitResets: "Show tools when a limit resets",
  limitResetsAbout:
    'When every account is out until a reset, tools such as Codex show the AI service\'s "limit reached" message with its reset time.',
  pauseAfter: "Pause an AI service after this many failures in a row",
  pauseAfterAbout:
    "Counts failures in a row at one AI service, on every account that reaches it the same way. pluxy then stops sending it requests for a minute, longer if it keeps failing (up to 5 minutes), and lets one request through first. 0 never pauses.",
  providerAttempts: "Tries at one AI service per round",
  providerAttemptsAbout:
    "Failures at one AI service (an overload, a timeout, no answer) before a request moves on to its fallback, or fails. An account's own refusal, such as a used-up limit, does not count. 0: no limit.",
  keepalive: "Keep a waiting answer open (seconds)",
  keepaliveAbout:
    "For a tool that does not stream, pluxy sends a blank line this often while the AI service works, so the tool does not give up. 0 sends nothing until the answer.",
  headerTimeout: "Wait for an AI service to start answering (seconds)",
  headerTimeoutAbout:
    "Default for every account before pluxy tries another. Until you change it, requests that do not stream have no start limit. 0 turns the limit off.",
  idleTimeout: "Longest pause while an answer is coming in (seconds)",
  idleTimeoutAbout:
    "Default for every account. Ends a stalled answer, or tries another account if nothing has arrived yet. 0 turns the limit off.",
  totalTimeout: "Longest total time for an answer (seconds)",
  totalTimeoutAbout: "Default for every account from start to finish. 0 turns the limit off.",
  notNumber: "Enter a number.",
  notWhole: "Enter a whole number.",
  tooSmall: "Enter {min} or more.",
  tooBig: "Enter {max} or less.",
  tooFine: "Enter 0, or {least} or more.",
});

export type RuleKind = "strategy" | "switch" | "text" | "number";

export interface RuleDef {
  key: string;
  kind: RuleKind;
  file: Partial<Record<ConfigDocument["format"], string>>;
  min?: number;
  max?: number;
  whole?: boolean;
  nullable?: boolean;
  jsonOnly?: boolean;
  perShown?: number;
  defaultValue?: number;
}

export const RULES: readonly RuleDef[] = [
  {
    key: "routing.strategy",
    kind: "strategy",
    file: { json: "routing.strategy", yaml: "routing.strategy" },
  },
  {
    key: "routing.session-affinity",
    kind: "switch",
    file: { json: "routing.session_affinity.enabled", yaml: "routing.session-affinity" },
  },
  {
    key: "routing.session-affinity-ttl",
    kind: "text",
    file: { json: "routing.session_affinity.ttl_ms", yaml: "routing.session-affinity-ttl" },
  },
  {
    key: "routing.retry.request-retry",
    kind: "number",
    file: { json: "routing.request_retry", yaml: "routing.retry.request-retry" },
    min: 0,
    whole: true,
    nullable: true,
  },
  {
    key: "routing.retry.max-retry-credentials",
    kind: "number",
    file: { json: "routing.max_accounts", yaml: "routing.retry.max-retry-credentials" },
    min: 0,
    whole: true,
  },
  {
    key: "routing.retry.max-retry-interval",
    kind: "number",
    file: { json: "routing.max_wait_ms", yaml: "routing.retry.max-retry-interval" },
    min: 0,
  },
  {
    key: "routing.cooldown.disable-cooling",
    kind: "switch",
    file: { json: "routing.disable_cooling", yaml: "routing.cooldown.disable-cooling" },
  },
  {
    key: "routing.cooldown.transient-error-cooldown-seconds",
    kind: "number",
    file: {
      json: "routing.transient_error_cooldown_ms",
      yaml: "routing.cooldown.transient-error-cooldown-seconds",
    },
    min: -1,
  },
  {
    key: "routing.cooldown.quota-response-mode",
    kind: "switch",
    file: { json: "routing.quota_response_mode", yaml: "routing.cooldown.quota-response-mode" },
  },
  {
    key: "routing.pause_provider_after",
    kind: "number",
    file: { json: "routing.pause_provider_after" },
    min: 0,
    whole: true,
    jsonOnly: true,
  },
  {
    key: "routing.max_provider_attempts",
    kind: "number",
    file: { json: "routing.max_provider_attempts" },
    min: 0,
    whole: true,
    jsonOnly: true,
  },
  {
    key: "routing.nonstream_keepalive_ms",
    kind: "number",
    file: { json: "routing.nonstream_keepalive_ms" },
    min: 0,
    max: 2_592_000,
    jsonOnly: true,
    perShown: 1000,
  },
  {
    key: "routing.timeouts.header_ms",
    kind: "number",
    file: { json: "routing.timeouts.header_ms" },
    min: 0,
    max: 2_592_000,
    jsonOnly: true,
    perShown: 1000,
    defaultValue: 60_000,
  },
  {
    key: "routing.timeouts.idle_ms",
    kind: "number",
    file: { json: "routing.timeouts.idle_ms" },
    min: 0,
    max: 2_592_000,
    jsonOnly: true,
    perShown: 1000,
    defaultValue: 300_000,
  },
  {
    key: "routing.timeouts.total_ms",
    kind: "number",
    file: { json: "routing.timeouts.total_ms" },
    min: 0,
    max: 2_592_000,
    jsonOnly: true,
    perShown: 1000,
    defaultValue: 600_000,
  },
];

export interface RuleWords {
  name: string;
  about: string;
  placeholder?: string;
}

const WORDS: Record<string, () => RuleWords> = {
  "routing.strategy": () => ({ name: t("strategy"), about: "" }),
  "routing.session-affinity": () => ({ name: t("affinity"), about: t("affinityAbout") }),
  "routing.session-affinity-ttl": () => ({ name: t("ttl"), about: t("ttlAbout") }),
  "routing.retry.request-retry": () => ({
    name: t("rounds"),
    about: t("roundsAbout"),
    placeholder: t("roundsPlaceholder"),
  }),
  "routing.retry.max-retry-credentials": () => ({ name: t("perRound"), about: t("perRoundAbout") }),
  "routing.retry.max-retry-interval": () => ({ name: t("longestWait"), about: t("longestWaitAbout") }),
  "routing.cooldown.disable-cooling": () => ({ name: t("rest"), about: t("restAbout") }),
  "routing.cooldown.transient-error-cooldown-seconds": () => ({
    name: t("providerError"),
    about: t("providerErrorAbout"),
  }),
  "routing.cooldown.quota-response-mode": () => ({ name: t("limitResets"), about: t("limitResetsAbout") }),
  "routing.pause_provider_after": () => ({ name: t("pauseAfter"), about: t("pauseAfterAbout") }),
  "routing.max_provider_attempts": () => ({ name: t("providerAttempts"), about: t("providerAttemptsAbout") }),
  "routing.nonstream_keepalive_ms": () => ({ name: t("keepalive"), about: t("keepaliveAbout") }),
  "routing.timeouts.header_ms": () => ({ name: t("headerTimeout"), about: t("headerTimeoutAbout") }),
  "routing.timeouts.idle_ms": () => ({ name: t("idleTimeout"), about: t("idleTimeoutAbout") }),
  "routing.timeouts.total_ms": () => ({ name: t("totalTimeout"), about: t("totalTimeoutAbout") }),
};

export const ruleWords = (key: string): RuleWords => (WORDS[key] ?? (() => ({ name: key, about: "" })))();

export type Strategy = CoreSettings["routing"]["strategy"];

export interface StrategyOption {
  value: Strategy;
  label: string;
  about: string;
}

export function withPackageStrategies(
  builtIn: StrategyOption[],
  listed: RoutingStrategies | undefined,
  selected: string,
): StrategyOption[] {
  const out = [...builtIn];
  for (const s of listed?.strategies ?? []) {
    if (s.built_in || out.some((o) => o.value === s.id)) continue;
    out.push({
      value: s.id,
      label: s.title,
      about: t("fromPackage", { about: s.summary, package: s.package ?? "" }),
    });
  }
  if (selected !== "" && !out.some((o) => o.value === selected)) {
    out.push({
      value: selected,
      label: selected,
      about: t("strategyMissing", { fallback: listed?.in_use ?? "" }),
    });
  }
  return out;
}

export const strategies = (): StrategyOption[] => [
  { value: "round-robin", label: t("roundRobin"), about: t("roundRobinAbout") },
  { value: "weighted", label: t("weighted"), about: t("weightedAbout") },
  { value: "fill-first", label: t("fillFirst"), about: t("fillFirstAbout") },
  { value: "least-active", label: t("leastActive"), about: t("leastActiveAbout") },
  { value: "soonest-reset", label: t("soonestReset"), about: t("soonestResetAbout") },
];

export const settingAt = (settings: CoreSettings, key: string): unknown =>
  key.split(".").reduce<unknown>((v, k) => (v as Record<string, unknown> | undefined)?.[k], settings);

export function nest(key: string, value: unknown): SettingsChange {
  const path = key.split(".");
  const last = path.pop() as string;
  const out: Record<string, unknown> = {};
  let at = out;
  for (const k of path) {
    const inner: Record<string, unknown> = {};
    at[k] = inner;
    at = inner;
  }
  at[last] = value;
  return out as SettingsChange;
}

export function switchOn(key: string, value: unknown): boolean {
  if (key === "routing.cooldown.disable-cooling") return value !== true;
  if (key === "routing.cooldown.quota-response-mode") return value === "usage-limit";
  return value === true;
}

export function switchValue(key: string, on: boolean): boolean | string {
  if (key === "routing.cooldown.disable-cooling") return !on;
  if (key === "routing.cooldown.quota-response-mode") return on ? "usage-limit" : "retryable";
  return on;
}

export const numberText = (value: unknown, perShown = 1) =>
  typeof value === "number" ? String(value / perShown) : "";

export const fromShown = (shown: number | null, perShown = 1) =>
  shown === null ? null : Math.round(shown * perShown);

export function parseNumber(
  def: Pick<RuleDef, "min" | "max" | "whole" | "nullable" | "perShown">,
  text: string,
): { value: number | null } | { error: string } {
  const s = text.trim();
  if (s === "") return def.nullable ? { value: null } : { error: t("notNumber") };
  const n = Number(s);
  if (!Number.isFinite(n)) return { error: t("notNumber") };
  if (def.whole && !Number.isInteger(n)) return { error: t("notWhole") };
  if (def.min !== undefined && n < def.min) return { error: t("tooSmall", { min: def.min }) };
  if (def.max !== undefined && n > def.max) return { error: t("tooBig", { max: def.max }) };
  if (def.perShown && n > 0 && n * def.perShown < 1)
    return { error: t("tooFine", { least: 1 / def.perShown }) };
  return { value: n };
}
