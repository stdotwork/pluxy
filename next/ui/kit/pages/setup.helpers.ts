import type {
  Account,
  Api,
  Gate,
  Installed,
  Package,
  Setup,
  SetupApplyResult,
  SetupClient,
  SetupConsent,
  SetupImport,
  SetupPick,
} from "../api";
import type { Attempt } from "../extensions/consent";
import type { Reply } from "../host";
import { accountCondition, isQuotaOnly } from "../parts";

export type Choices = Record<string, boolean>;

export type Results = Record<
  string,
  { status: "done" | "error" | "unverified"; error?: string; gate?: Gate }
>;

export const MAIN_KINDS: readonly { id: string; title: string; phrase?: string; account?: string }[] = [
  { id: "pluxy/claude", title: "Claude" },
  { id: "pluxy/codex", title: "ChatGPT (Codex)" },
  { id: "pluxy/gemini", title: "Gemini" },
  {
    id: "pluxy/openai-compatible",
    title: "Another service with an API key",
    phrase: "another service",
    account: "account for another service",
  },
];

export function kindTitle(pick: Pick<SetupPick, "id" | "title">): string {
  return MAIN_KINDS.find((kind) => kind.id === pick.id)?.title ?? (pick.title || pick.id);
}

export function kindPhrase(pick: Pick<SetupPick, "id" | "title">): string {
  return MAIN_KINDS.find((kind) => kind.id === pick.id)?.phrase ?? kindTitle(pick);
}

export function kindAccount(pick: Pick<SetupPick, "id" | "title">): string {
  return MAIN_KINDS.find((kind) => kind.id === pick.id)?.account ?? `${kindTitle(pick)} account`;
}

export function providerPicks(setup: Setup): SetupPick[] {
  return setup.picks.filter((pick) => pick.kind === "provider");
}

export function kindGroups(setup: Setup): { found: SetupPick[]; main: SetupPick[]; more: SetupPick[] } {
  const picks = providerPicks(setup);
  const found = picks.filter((pick) => pick.suggested);
  const shown = new Set(found.map((pick) => pick.id));
  const main = MAIN_KINDS.flatMap((kind) =>
    picks.filter((pick) => pick.id === kind.id && !shown.has(pick.id)),
  );
  for (const pick of main) shown.add(pick.id);
  return { found, main, more: picks.filter((pick) => !shown.has(pick.id)) };
}

export function orderedKinds(setup: Setup): SetupPick[] {
  const { found, main, more } = kindGroups(setup);
  return [...found, ...main, ...more];
}

export function isInstalled(pick: SetupPick, results: Results): boolean {
  return pick.installed || results[pick.id]?.status === "done";
}

export function isTicked(pick: SetupPick, choices: Choices, results: Results): boolean {
  return !isInstalled(pick, results) && (choices[pick.id] ?? pick.suggested);
}

export function withResults(results: Results, reply: SetupApplyResult[]): Results {
  const next = { ...results };
  for (const r of reply) next[r.id] = { status: r.status, error: r.error, gate: r.gate };
  return next;
}

export async function start(
  api: Pick<Api, "applySetup">,
  ids: string[],
  results: Results,
  consents: SetupConsent[] = [],
): Promise<{ reply: Reply<{ results: SetupApplyResult[] }>; results: Results }> {
  const reply = await api.applySetup(ids, { consents });
  return { reply, results: reply.body ? withResults(results, reply.body.results) : results };
}

export function settleApply(
  reply: Reply<{ results: SetupApplyResult[] }>,
  id: string,
): Installed<Package | undefined> {
  const result = reply.body?.results.find((r) => r.id === id);
  if (!result) return { kind: "failed", reply };
  if (result.status === "done") return { kind: "done", package: result.package };
  if (result.status === "unverified" && result.gate) return { kind: "gate", gate: result.gate };
  return {
    kind: "failed",
    reply: { status: 422, error: { code: result.status, message: result.error ?? "" } },
  };
}

export function installAttempt(
  api: Pick<Api, "applySetup">,
  id: string,
  gate: Gate,
  after: (reply: Reply<{ results: SetupApplyResult[] }>) => void,
): Attempt<Package | undefined> {
  return {
    mode: "install",
    name: gate.title,
    cannotBind: !gate.sha256,
    run: async (consent) => {
      const consents: SetupConsent[] = consent?.sha256
        ? [{ id, ...(consent.version ? { version: consent.version } : {}), expect_sha256: consent.sha256 }]
        : [];
      const reply = await api.applySetup([id], { consents });
      after(reply);
      return settleApply(reply, id);
    },
  };
}

export function scanState(setup: Setup): "first" | "again" | "never" | "done" {
  if (setup.scanning) return setup.scanned_at ? "again" : "first";
  return setup.scanned_at ? "done" : "never";
}

const failedStates = new Set(["failed", "crashed", "quarantined"]);

const packageRuns = (p: Package) => p.enabled && !failedStates.has(p.state);

export type PickStatus =
  | { state: "offered" }
  | { state: "install-failed"; error?: string }
  | { state: "running" }
  | { state: "stopped"; why: "disabled" }
  | { state: "stopped"; why: "start" | "failed"; error?: string };

export interface PickWithStatus {
  pick: SetupPick;
  status: PickStatus;
}

export function pickStatus(pick: SetupPick, results: Results, pkg?: Package): PickStatus {
  const result = results[pick.id];
  const startError = result?.status === "error" ? result.error : undefined;
  if (!isInstalled(pick, results)) {
    return result?.status === "error" ? { state: "install-failed", error: startError } : { state: "offered" };
  }
  if (!pkg) {
    return result?.status === "error"
      ? { state: "stopped", why: "start", error: startError }
      : { state: "running" };
  }
  if (failedStates.has(pkg.state)) return { state: "stopped", why: "failed", error: startError ?? pkg.error };
  if (!pkg.enabled) return { state: "stopped", why: "disabled" };
  return { state: "running" };
}

export function pickStatuses(setup: Setup, results: Results, packages: Package[] = []): PickWithStatus[] {
  return providerPicks(setup).map((pick) => ({
    pick,
    status: pickStatus(
      pick,
      results,
      packages.find((p) => p.id === pick.id),
    ),
  }));
}

export function runningKinds(
  setup: Setup,
  results: Results,
  packages: Package[] = [],
): { id: string; title?: string; phrase?: string; account?: string }[] {
  const picked = new Set(setup.picks.map((pick) => pick.id));
  const statuses = new Map(pickStatuses(setup, results, packages).map((s) => [s.pick.id, s.status]));
  return [
    ...orderedKinds(setup)
      .filter((pick) => statuses.get(pick.id)?.state === "running")
      .map((pick) => ({
        id: pick.id,
        title: kindTitle(pick),
        phrase: kindPhrase(pick),
        account: kindAccount(pick),
      })),
    ...packages.filter((p) => !picked.has(p.id) && packageRuns(p)).map((p) => ({ id: p.id })),
  ];
}

export function hasProvider(setup: Setup, results: Results, packages: Package[] = []): boolean {
  return runningKinds(setup, results, packages).length > 0;
}

export function connectedTools(setup: Setup | undefined, extra: SetupClient[] = []): SetupClient[] {
  return [...(setup?.found.clients ?? []), ...extra].filter(
    (client) => client.installed && client.state === "configured",
  );
}

export function joinNames(names: string[]): string {
  if (names.length <= 1) return names[0] ?? "";
  return `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
}

export function canTest(account: Account, running?: ReadonlySet<string>): boolean {
  if (isQuotaOnly(account)) return false;
  const kind = accountCondition(account, running).kind;
  return kind !== "off" && kind !== "no_provider";
}

export function canServe(account: Account, running?: ReadonlySet<string>): boolean {
  const group = accountCondition(account, running).group;
  return group === "serving" || group === "waiting";
}

export function defaultTestAccount(
  accounts: Account[],
  running?: ReadonlySet<string>,
  added?: string,
): Account | undefined {
  const usable = accounts.filter((a) => canTest(a, running));
  return (
    usable.find((a) => a.id === added) ??
    usable.find((a) => accountCondition(a, running).kind === "serving") ??
    usable[0]
  );
}

export function onComputer(text: string, remote: boolean): string {
  return remote ? text.replace(/\bthis computer\b/g, "the computer pluxy runs on") : text;
}

export function onThisMachine(address?: string): boolean {
  if (!address) return true;
  try {
    const host = new URL(address).hostname.replace(/^\[|\]$/g, "");
    return host === "localhost" || host === "::1" || /^127\./.test(host);
  } catch {
    return true;
  }
}

export type StepId = "found" | "switch" | "install" | "accounts" | "tools" | "done";

export type SkippableStep = Exclude<StepId, "found" | "done">;

export interface SetupFacts {
  setup: Setup;
  accounts: Account[];
  running?: ReadonlySet<string>;
  results: Results;
  packages?: Package[];
  tools: SetupClient[];
}

export function cpaFound(setup: Setup): SetupImport | undefined {
  const found = setup.found.imports;
  return found.find((i) => i.switched) ?? found.find((i) => i.running) ?? found[0];
}

export function stepsFor(setup: Setup): StepId[] {
  const steps: StepId[] = ["found"];
  if (cpaFound(setup)) steps.push("switch");
  steps.push("install", "accounts", "tools", "done");
  return steps;
}

export function isSkippable(step: StepId): step is SkippableStep {
  return step !== "found" && step !== "done";
}

export function stepDone(step: StepId, facts: SetupFacts): boolean {
  switch (step) {
    case "found":
      return facts.setup.scanned_at !== undefined;
    case "switch": {
      const cpa = cpaFound(facts.setup);
      return !!cpa && (cpa.switched !== undefined || cpa.last_import !== undefined);
    }
    case "install":
      return hasProvider(facts.setup, facts.results, facts.packages);
    case "accounts":
      return facts.accounts.some((a) => canServe(a, facts.running));
    case "tools":
      return facts.tools.length > 0;
    case "done":
      return !facts.setup.first_run;
    default: {
      const never: never = step;
      return never;
    }
  }
}

export function stepSkipped(step: StepId, setup: Setup): boolean {
  return isSkippable(step) && (setup.skipped ?? []).includes(step);
}

export function resumeStep(facts: SetupFacts): StepId {
  const steps = stepsFor(facts.setup).filter((s) => s !== "found" && s !== "done");
  const touched = steps.some((s) => stepDone(s, facts) || stepSkipped(s, facts.setup));
  if (!touched) return "found";
  if (!facts.setup.first_run) return steps.find((s) => !stepDone(s, facts)) ?? "found";
  return steps.find((s) => !stepDone(s, facts) && !stepSkipped(s, facts.setup)) ?? "done";
}

const INSTALL_ORDER = [
  "pluxy/claude",
  "pluxy/codex",
  "pluxy/gemini",
  "pluxy/openai-compatible",
  "pluxy/xai",
  "pluxy/antigravity",
];

export function installOrder(setup: Setup): { main: SetupPick[]; more: SetupPick[]; extras: SetupPick[] } {
  const offered = setup.picks.filter((p) => p.kind !== "client");
  const providers = offered.filter((p) => p.kind === "provider");
  const rank = (p: SetupPick) => {
    const at = INSTALL_ORDER.indexOf(p.id);
    return at < 0 ? INSTALL_ORDER.length : at;
  };
  const found = providers.filter((p) => p.installed || p.suggested).sort((a, b) => rank(a) - rank(b));
  const ranked = INSTALL_ORDER.flatMap((id) => providers.filter((p) => p.id === id && !found.includes(p)));
  const main = [...found, ...ranked];
  return {
    main,
    more: providers.filter((p) => !main.includes(p)),
    extras: offered.filter((p) => p.kind !== "provider"),
  };
}
