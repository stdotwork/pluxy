import type {
  Account,
  Api,
  Package,
  Setup,
  SetupApplyResult,
  SetupClient,
  SetupPick,
  SetupSignIn,
} from "../api";
import type { Reply } from "../host";
import { accountCondition, isQuotaOnly } from "../parts";

export type Choices = Record<string, boolean>;

export type Results = Record<string, { status: "done" | "error"; error?: string }>;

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

export function kindGroups(
  setup: Setup,
  needed: ReadonlySet<string> = new Set(),
): { found: SetupPick[]; main: SetupPick[]; more: SetupPick[] } {
  const picks = providerPicks(setup);
  const found = picks.filter((pick) => pick.suggested || needed.has(pick.id));
  const shown = new Set(found.map((pick) => pick.id));
  const main = MAIN_KINDS.flatMap((kind) =>
    picks.filter((pick) => pick.id === kind.id && !shown.has(pick.id)),
  );
  for (const pick of main) shown.add(pick.id);
  return { found, main, more: picks.filter((pick) => !shown.has(pick.id)) };
}

export function orderedKinds(setup: Setup, needed?: ReadonlySet<string>): SetupPick[] {
  const { found, main, more } = kindGroups(setup, needed);
  return [...found, ...main, ...more];
}

export function isInstalled(pick: SetupPick, results: Results): boolean {
  return pick.installed || results[pick.id]?.status === "done";
}

export function isTicked(pick: SetupPick, choices: Choices, results: Results): boolean {
  return !isInstalled(pick, results) && (choices[pick.id] ?? pick.suggested);
}

export function toInstall(setup: Setup, choices: Choices, results: Results): string[] {
  return providerPicks(setup)
    .filter((pick) => isTicked(pick, choices, results))
    .map((pick) => pick.id);
}

export function withResults(results: Results, reply: SetupApplyResult[]): Results {
  const next = { ...results };
  for (const r of reply) next[r.id] = { status: r.status, error: r.error };
  return next;
}

export async function start(
  api: Pick<Api, "applySetup">,
  ids: string[],
  results: Results,
): Promise<{ reply: Reply<{ results: SetupApplyResult[] }>; results: Results }> {
  const reply = await api.applySetup(ids);
  return { reply, results: reply.body ? withResults(results, reply.body.results) : results };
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
  needed?: ReadonlySet<string>,
): { id: string; title?: string; phrase?: string; account?: string }[] {
  const picked = new Set(setup.picks.map((pick) => pick.id));
  const statuses = new Map(pickStatuses(setup, results, packages).map((s) => [s.pick.id, s.status]));
  return [
    ...orderedKinds(setup, needed)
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

export function signInsToName(setup: Setup, running: { id: string }[]): SetupSignIn[] {
  const ids = new Set(running.map((kind) => kind.id));
  return setup.found.sign_ins.filter((signIn) => ids.has(signIn.provider));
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
