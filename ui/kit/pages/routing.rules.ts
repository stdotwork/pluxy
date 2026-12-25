import type { CoreSettings, RoutingStrategies, SettingsChange } from "../api/settings";
import { strings } from "../strings";

const t = strings("routing.rules", {
  soonestReset: "Use the one with most to spare",
  soonestResetAbout:
    "Good for getting the most out of your subscriptions: it compares what each account has left with the time until it resets, and passes over one about to hit its 5-hour limit.",
  fillFirst: "Use one, then the next",
  fillFirstAbout:
    "Good when you have a favourite: it serves until it runs out, then the next in your order takes over.",
  roundRobin: "Spread evenly",
  roundRobinAbout: "Good for a lot of work at once: accounts take turns, so they run down together.",
  weighted: "Spread by weight",
  weightedAbout: "You say how big each account's share is. Good when one plan is much larger than another.",
  leastActive: "Use the least busy",
  leastActiveAbout: "Sends each request to the account with the fewest requests running.",
  fromPackage: "{about} Added by {package}; when it cannot answer in time, pluxy picks the account itself.",
  strategyMissing:
    "The extension that adds this strategy is not installed or is turned off, so pluxy uses {fallback} until it is back.",
  affinity: "Keep a conversation on one account",
  affinityAbout:
    "A coding tool's conversation stays on the account it started on, so the AI service's cache keeps working and it uses less quota.",
  ttl: "Release a quiet conversation after (minutes)",
  ttlAbout: "How long after its last request a conversation keeps its account.",
  rounds: "Extra rounds when every account fails",
  roundsAbout: "Empty: pluxy decides.",
  roundsPlaceholder: "Automatic",
  perRound: "Accounts to try per round",
  perRoundAbout: "0 tries every account.",
  attempts: "Most tries per request",
  attemptsAbout: "Every try at an AI service counts, the first too. 0: no fixed limit.",
  longestWait: "Longest wait for a free account (seconds)",
  longestWaitAbout: "0 never waits; the request fails at once.",
  rest: "Rest an account after it fails",
  restAbout: "Off: a failed account is tried again at once.",
  providerError: "Rest after an AI service error (seconds)",
  providerErrorAbout: "0 uses pluxy's own wait, from 1 second up to a minute; -1 never rests.",
  limitResets: "Show tools when a limit resets",
  quotaRefresh: "Read each account's limits again after (minutes)",
  quotaRefreshAbout:
    "How old an account's usage reading may get before pluxy asks the AI service again, so Home and the choice of account stay current. 0 never reads it.",
  explain: "Say in replies how pluxy routed them",
  explainAbout:
    "Adds the X-Pluxy-* headers (the account, provider and tries) and pluxy's part of error replies. Off, replies look as the AI service sent them.",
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
    "For a tool that does not stream, pluxy sends a blank line this often while the AI service works, so the tool does not give up. While another account could still take over from the one trying, it sends nothing, so the tool gets the real error when the last account fails within this interval. 0 sends nothing until the answer.",
  headerTimeout: "Wait for an AI service to start answering (seconds)",
  headerTimeoutAbout:
    "Default for every account before pluxy tries another. Until you change it, a request that does not stream waits this long only while another account could still take over, so the last one can take as long as its answer needs. 0 turns the limit off.",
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

export type RuleKind = "switch" | "text" | "number";

export interface RuleDef {
  key: string;
  kind: RuleKind;
  min?: number;
  max?: number;
  whole?: boolean;
  nullable?: boolean;
  perShown?: number;
  defaultValue?: number;
}

const MONTH_SECONDS = 2_592_000;

export const RULES: readonly RuleDef[] = [
  { key: "routing.session_affinity.enabled", kind: "switch" },
  { key: "routing.session_affinity.ttl_ms", kind: "number", min: 1, max: 43_200, perShown: 60_000 },
  { key: "routing.request_retry", kind: "number", min: 0, max: 1000, whole: true, nullable: true },
  { key: "routing.max_accounts", kind: "number", min: 0, whole: true },
  { key: "routing.max_attempts", kind: "number", min: 0, whole: true },
  { key: "routing.max_wait_ms", kind: "number", min: 0, max: MONTH_SECONDS, perShown: 1000 },
  { key: "routing.disable_cooling", kind: "switch" },
  { key: "routing.transient_error_cooldown_ms", kind: "number", min: -1, max: MONTH_SECONDS, perShown: 1000 },
  { key: "routing.quota_response_mode", kind: "switch" },
  { key: "routing.pause_provider_after", kind: "number", min: 0, whole: true },
  { key: "routing.max_provider_attempts", kind: "number", min: 0, whole: true },
  { key: "routing.quota_refresh_ms", kind: "number", min: 0, max: 43_200, perShown: 60_000 },
  { key: "routing.explain", kind: "switch" },
  { key: "routing.nonstream_keepalive_ms", kind: "number", min: 0, max: MONTH_SECONDS, perShown: 1000 },
  {
    key: "routing.timeouts.header_ms",
    kind: "number",
    min: 0,
    max: MONTH_SECONDS,
    perShown: 1000,
    defaultValue: 60_000,
  },
  {
    key: "routing.timeouts.idle_ms",
    kind: "number",
    min: 0,
    max: MONTH_SECONDS,
    perShown: 1000,
    defaultValue: 300_000,
  },
  {
    key: "routing.timeouts.total_ms",
    kind: "number",
    min: 0,
    max: MONTH_SECONDS,
    perShown: 1000,
    defaultValue: 600_000,
  },
];

const BY_KEY = new Map<string, RuleDef>(RULES.map((def) => [def.key, def]));

export function ruleDef(key: string): RuleDef {
  const def = BY_KEY.get(key);
  if (!def) throw new Error(`unknown routing rule: ${key}`);
  return def;
}

export interface RuleWords {
  name: string;
  about: string;
  placeholder?: string;
}

const WORDS: Record<string, () => RuleWords> = {
  "routing.session_affinity.enabled": () => ({ name: t("affinity"), about: t("affinityAbout") }),
  "routing.session_affinity.ttl_ms": () => ({ name: t("ttl"), about: t("ttlAbout") }),
  "routing.request_retry": () => ({
    name: t("rounds"),
    about: t("roundsAbout"),
    placeholder: t("roundsPlaceholder"),
  }),
  "routing.max_accounts": () => ({ name: t("perRound"), about: t("perRoundAbout") }),
  "routing.max_attempts": () => ({ name: t("attempts"), about: t("attemptsAbout") }),
  "routing.max_wait_ms": () => ({ name: t("longestWait"), about: t("longestWaitAbout") }),
  "routing.disable_cooling": () => ({ name: t("rest"), about: t("restAbout") }),
  "routing.transient_error_cooldown_ms": () => ({
    name: t("providerError"),
    about: t("providerErrorAbout"),
  }),
  "routing.quota_response_mode": () => ({ name: t("limitResets"), about: t("limitResetsAbout") }),
  "routing.quota_refresh_ms": () => ({ name: t("quotaRefresh"), about: t("quotaRefreshAbout") }),
  "routing.explain": () => ({ name: t("explain"), about: t("explainAbout") }),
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
  { value: "soonest-reset", label: t("soonestReset"), about: t("soonestResetAbout") },
  { value: "fill-first", label: t("fillFirst"), about: t("fillFirstAbout") },
  { value: "round-robin", label: t("roundRobin"), about: t("roundRobinAbout") },
  { value: "weighted", label: t("weighted"), about: t("weightedAbout") },
  { value: "least-active", label: t("leastActive"), about: t("leastActiveAbout") },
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
  if (key === "routing.disable_cooling") return value !== true;
  if (key === "routing.quota_response_mode") return value === "usage-limit";
  return value === true;
}

export function switchValue(key: string, on: boolean): boolean | string {
  if (key === "routing.disable_cooling") return !on;
  if (key === "routing.quota_response_mode") return on ? "usage-limit" : "retryable";
  return on;
}

export const numberText = (value: unknown, perShown = 1) =>
  typeof value !== "number" ? "" : value < 0 ? String(value) : String(value / perShown);

export const fromShown = (shown: number | null, perShown = 1) =>
  shown === null ? null : shown < 0 ? shown : Math.round(shown * perShown);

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
