import type {
  Account,
  Api,
  Gate,
  Installed,
  Package,
  ServedModel,
  Setup,
  SetupApplyResult,
  SetupClient,
  SetupConsent,
  SetupImport,
  SetupPick,
} from "../api";
import type { Attempt } from "../extensions/consent";
import type { Reply } from "../host";
import { accountCondition, isQuotaOnly, keptAside, providerAccount, providerTitle } from "../parts";
import { servingKind } from "./routing.helpers";

const MAIN_IDS = [
  "pluxy/claude",
  "pluxy/codex",
  "pluxy/antigravity",
  "pluxy/xai",
  "pluxy/gemini",
  "pluxy/openai-compatible",
] as const;

export const MAIN_KINDS: readonly { id: string; title: string; account: string }[] = MAIN_IDS.map((id) => ({
  id,
  title: providerTitle(id),
  account: providerAccount(id),
}));

export const kindTitle = (pick: Pick<SetupPick, "id" | "title">): string =>
  providerTitle(pick.id, pick.title);

export const kindAccount = (pick: Pick<SetupPick, "id" | "title">): string =>
  providerAccount(pick.id, pick.title);

export function providerPicks(setup: Setup): SetupPick[] {
  return setup.picks.filter((pick) => pick.kind === "provider");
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

const failedStates = new Set(["failed", "crashed", "quarantined"]);

const packageRuns = (p: Package) => p.enabled && !failedStates.has(p.state);

export interface AccountKind {
  id: string;
  title?: string;
  account?: string;
  pick?: SetupPick;
  runs: boolean;
}

export function accountKinds(
  setup: Setup,
  packages: Package[] = [],
  accounts: Account[] = [],
  running?: ReadonlySet<string>,
): { main: AccountKind[]; more: AccountKind[] } {
  const { main, more } = installOrder(setup);
  const kind = (pick: SetupPick): AccountKind => {
    const pkg = packages.find((p) => p.id === pick.id);
    return {
      id: pick.id,
      title: kindTitle(pick),
      account: kindAccount(pick),
      pick,
      runs: pick.installed && (!pkg || packageRuns(pkg)),
    };
  };
  const offered = new Set(setup.picks.map((pick) => pick.id));
  const others = packages
    .filter((p) => !offered.has(p.id) && packageRuns(p) && p.kinds?.includes("provider") !== false)
    .map((p) => ({ id: p.id, runs: true }));
  const listed = new Set([...offered, ...others.map((other) => other.id)]);
  const owners = new Set(accounts.flatMap((a) => (a.extension ? [a.extension] : [])));
  const unlisted = [...owners]
    .filter((id) => !listed.has(id))
    .map((id) => ({ id, runs: running?.has(id) === true }));
  return { main: [...main.map(kind), ...others, ...unlisted], more: more.map(kind) };
}

export function connectedTools(setup: Setup | undefined, extra: SetupClient[] = []): SetupClient[] {
  return [...(setup?.found.clients ?? []), ...extra]
    .filter((client) => client.installed && client.state === "configured")
    .filter((client, i, all) => all.findIndex((c) => c.id === client.id) === i);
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
  if (isQuotaOnly(account)) return false;
  const group = accountCondition(account, running).group;
  return group === "serving" || group === "waiting";
}

export const usedAccounts = (models?: readonly ServedModel[]): ReadonlySet<string> | undefined =>
  models && new Set(models.flatMap((model) => model.accounts ?? []));

export function servingKindNow(
  provider: Account[],
  running?: ReadonlySet<string>,
  used?: ReadonlySet<string>,
): string | null | undefined {
  const first = servingKind(provider);
  const live = provider.filter((a) => canServe(a, running));
  if (live.some((a) => !keptAside(a, first))) return first;
  return live.find((a) => used?.has(a.id) ?? true)?.kind ?? first;
}

export function workingAccounts(
  accounts: Account[],
  running?: ReadonlySet<string>,
  used?: ReadonlySet<string>,
): Account[] {
  return accounts.filter((a) => {
    if (!canServe(a, running)) return false;
    const provider = accounts.filter((x) => x.extension === a.extension);
    return !keptAside(a, servingKindNow(provider, running, used));
  });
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

const STEPS = ["switch", "accounts", "tools", "done"] as const;

export type StepId = (typeof STEPS)[number];

export const isStep = (value: unknown): value is StepId => STEPS.some((step) => step === value);

export type SkippableStep = Exclude<StepId, "done">;

export interface SetupFacts {
  setup: Setup;
  accounts: Account[];
  running?: ReadonlySet<string>;
  used?: ReadonlySet<string>;
  tools: SetupClient[];
}

export function cpaFound(setup: Setup): SetupImport | undefined {
  const found = setup.found.imports;
  return found.find((i) => i.switched) ?? found.find((i) => i.running) ?? found[0];
}

export function stepsFor(setup: Setup): StepId[] {
  return [...(cpaFound(setup) ? (["switch"] as const) : []), "accounts", "tools", "done"];
}

export function isSkippable(step: StepId): step is SkippableStep {
  return step !== "done";
}

export function stepDone(step: StepId, facts: SetupFacts): boolean {
  switch (step) {
    case "switch": {
      const cpa = cpaFound(facts.setup);
      return !!cpa && (cpa.switched !== undefined || cpa.last_import !== undefined);
    }
    case "accounts":
      return workingAccounts(facts.accounts, facts.running, facts.used).length > 0;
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
  const left = stepsFor(facts.setup).filter(
    (step) =>
      isSkippable(step) &&
      !stepDone(step, facts) &&
      !(facts.setup.first_run && stepSkipped(step, facts.setup)),
  );
  return left[0] ?? "done";
}

const INSTALL_ORDER = MAIN_KINDS.map((kind) => kind.id);

export function installOrder(setup: Setup): { main: SetupPick[]; more: SetupPick[] } {
  const providers = providerPicks(setup);
  const ranked = INSTALL_ORDER.flatMap((id) => providers.filter((p) => p.id === id));
  const found = providers.filter((p) => (p.installed || p.suggested) && !ranked.includes(p));
  const main = [...ranked, ...found];
  return { main, more: providers.filter((p) => !main.includes(p)) };
}
