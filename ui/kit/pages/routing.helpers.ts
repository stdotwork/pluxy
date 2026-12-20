import type { Account, ChainStep, ServedModel } from "../api";
import { accountName, providerName } from "../parts/account";
import { isQuotaOnly } from "../parts/quotaOnly";
import { strings } from "../strings";

const t = strings("routing.words", {
  first: "First",
  backup: "Backup {count}",
  noRequests: "Takes no requests",
  groupOAuth: "Subscriptions",
  groupKey: "API keys",
  groupOther: "Another kind of account",
  standsInOAuth: "Never stands in for a subscription",
  standsInKey: "Never stands in for an API key",
  standsInOther: "Never stands in for the first group",
  priority: "Priority {priority}",
  noName: "Enter the model a tool asks for.",
  noStep: "Add at least one step.",
  noModel: "Each step needs a model.",
  repeats: "Step {n} repeats step {m}.",
  exists: "There is already a fallback for {model}. Edit it instead.",
  only: "only {accounts}",
  kindOAuth: "subscriptions",
  kindOAuthTitle: "Subscriptions",
  kindKey: "API keys",
});

export interface Tier {
  priority: number;
  accounts: Account[];
}

export function groupTiers(accounts: Account[]): Tier[] {
  const groups = new Map<number, Account[]>();
  for (const account of accounts) {
    const priority = account.priority ?? 0;
    const members = groups.get(priority) ?? [];
    members.push(account);
    groups.set(priority, members);
  }
  return [...groups]
    .sort(([a], [b]) => b - a)
    .map(([priority, members]) => ({ priority, accounts: members }));
}

export const tierName = (index: number) => (index === 0 ? t("first") : t("backup", { count: index }));

const routed = (a: Account, weighted: boolean) => !isQuotaOnly(a) && (!weighted || (a.weight ?? 1) > 0);

const groupWord = (kind?: string) =>
  t(kind === "oauth" ? "groupOAuth" : kind === "api_key" ? "groupKey" : "groupOther");

export function tierNames(tiers: Tier[], kind: string | null | undefined, weighted = false): string[] {
  let n = 0;
  return tiers.map((tier) => {
    const taking = tier.accounts.filter((a) => routed(a, weighted));
    if (kind === null || taking.length === 0) return t("noRequests");
    if (taking.some((a) => a.kind === kind)) return tierName(n++);
    return groupWord(taking[0]?.kind);
  });
}

export const standsInWord = (kind?: string) =>
  t(kind === "oauth" ? "standsInOAuth" : kind === "api_key" ? "standsInKey" : "standsInOther");

const kindRank = (kind?: string) => (!kind ? 0 : kind === "api_key" ? 1 : 2);

export function servingKind(accounts: Account[], weighted = false): string | null | undefined {
  const list = accounts.filter((a) => routed(a, weighted));
  if (list.length === 0) return null;
  const top = Math.max(...list.map((a) => a.priority ?? 0));
  const first = list.filter((a) => (a.priority ?? 0) === top);
  return first.reduce<Account | undefined>(
    (best, a) => (best && kindRank(best.kind) >= kindRank(a.kind) ? best : a),
    undefined,
  )?.kind;
}

export const priorityWord = (priority: number) => t("priority", { priority });

export function movePriority(tiers: Tier[], priority: number, direction: "up" | "down"): number {
  const index = tiers.findIndex((tier) => tier.priority === priority);
  return tiers[index + (direction === "up" ? -1 : 1)]?.priority ?? priority + (direction === "up" ? 1 : -1);
}

export function canMove(tiers: Tier[], priority: number, direction: "up" | "down"): boolean {
  const index = tiers.findIndex((tier) => tier.priority === priority);
  const tier = tiers[index];
  if (!tier) return false;
  const edge = direction === "up" ? index === 0 : index === tiers.length - 1;
  return !(edge && tier.accounts.length === 1);
}

export const servingProviders = (accounts: Account[]): string[] => [
  ...new Set(accounts.filter((a) => !isQuotaOnly(a)).flatMap((a) => (a.extension ? [a.extension] : []))),
];

export interface ProviderOrder {
  extension: string;
  name: string;
  kind: string | null | undefined;
  tiers: Tier[];
}

export function orderOf(
  accounts: Account[],
  weighted = false,
): { sections: ProviderOrder[]; single: string[] } {
  const by = new Map<string, Account[]>();
  for (const a of accounts) {
    if (!a.extension) continue;
    const list = by.get(a.extension) ?? [];
    list.push(a);
    by.set(a.extension, list);
  }
  const named = [...by].map(([extension, list]) => ({ extension, name: providerName(extension), list }));
  named.sort((a, b) => a.name.localeCompare(b.name) || a.extension.localeCompare(b.extension));
  return {
    sections: named
      .filter((p) => p.list.length > 1)
      .map((p) => ({
        extension: p.extension,
        name: p.name,
        kind: servingKind(p.list, weighted),
        tiers: groupTiers(p.list),
      })),
    single: named.filter((p) => p.list.length === 1 && !p.list.some(isQuotaOnly)).map((p) => p.name),
  };
}

const tiersOf = (accounts: Account[], a: Account) =>
  groupTiers(accounts.filter((x) => x.extension === a.extension));

export function moveOf(accounts: Account[], id: string, direction: "up" | "down"): number | undefined {
  const a = accounts.find((x) => x.id === id);
  if (!a || a.source === "config") return undefined;
  const tiers = tiersOf(accounts, a);
  const priority = a.priority ?? 0;
  return canMove(tiers, priority, direction) ? movePriority(tiers, priority, direction) : undefined;
}

export type DropTarget = { group: number } | { edge: "first" | "last" };

export function dropOf(accounts: Account[], id: string, target: DropTarget): number | undefined {
  const a = accounts.find((x) => x.id === id);
  if (!a || a.source === "config") return undefined;
  const tiers = tiersOf(accounts, a);
  const priority = a.priority ?? 0;
  if ("group" in target) {
    return target.group !== priority && tiers.some((tier) => tier.priority === target.group)
      ? target.group
      : undefined;
  }
  const first = target.edge === "first";
  const at = first ? tiers[0] : tiers[tiers.length - 1];
  if (!at || (at.priority === priority && at.accounts.length === 1)) return undefined;
  return first ? at.priority + 1 : at.priority - 1;
}

export const MAX_STEPS = 8;

export interface StepDraft {
  id: number;
  model: string;
  provider: string;
  kind: string;
  accounts: string[];
}

export interface FallbackDraft {
  name: string;
  existing: boolean;
  steps: StepDraft[];
  next: number;
}

const blank = (id: number): StepDraft => ({ id, model: "", provider: "", kind: "", accounts: [] });

export const newDraft = (): FallbackDraft => ({
  name: "",
  existing: false,
  steps: [blank(0), blank(1)],
  next: 2,
});

export function draftOf(name: string, steps: ChainStep[]): FallbackDraft {
  return {
    name,
    existing: true,
    steps: steps.map((s, id) => ({
      id,
      model: s.model,
      provider: s.provider ?? "",
      kind: s.kind ?? "",
      accounts: [...(s.accounts ?? [])],
    })),
    next: steps.length,
  };
}

export function withName(d: FallbackDraft, name: string): FallbackDraft {
  const [first, ...rest] = d.steps;
  const follows = !d.existing && first !== undefined && first.model === d.name;
  return { ...d, name, steps: first && follows ? [{ ...first, model: name }, ...rest] : d.steps };
}

export const canAddStep = (d: FallbackDraft) => d.steps.length < MAX_STEPS;

export const addStep = (d: FallbackDraft): FallbackDraft =>
  canAddStep(d) ? { ...d, steps: [...d.steps, blank(d.next)], next: d.next + 1 } : d;

export const changeStep = (d: FallbackDraft, id: number, change: Partial<StepDraft>): FallbackDraft => ({
  ...d,
  steps: d.steps.map((s) => (s.id === id ? { ...s, ...change } : s)),
});

export const removeStep = (d: FallbackDraft, id: number): FallbackDraft => ({
  ...d,
  steps: d.steps.filter((s) => s.id !== id),
});

export function moveStep(d: FallbackDraft, id: number, direction: "up" | "down"): FallbackDraft {
  const from = d.steps.findIndex((s) => s.id === id);
  const to = from + (direction === "up" ? -1 : 1);
  if (from < 0 || to < 0 || to >= d.steps.length) return d;
  const steps = [...d.steps];
  const [moved] = steps.splice(from, 1);
  if (moved) steps.splice(to, 0, moved);
  return { ...d, steps };
}

export const providerOfModel = (model: string, served?: ServedModel[]) =>
  served?.find((m) => m.id === model)?.extension;

export function stepsOf(d: FallbackDraft): ChainStep[] {
  return d.steps.map((s) => ({
    model: s.model.trim(),
    ...(s.provider ? { provider: s.provider } : {}),
    ...(s.kind ? { kind: s.kind } : {}),
    ...(s.accounts.length ? { accounts: s.accounts } : {}),
  }));
}

const sameStep = (a: StepDraft, b: StepDraft) =>
  a.model.trim() === b.model.trim() &&
  a.provider === b.provider &&
  a.kind === b.kind &&
  a.accounts.length === b.accounts.length &&
  a.accounts.every((id) => b.accounts.includes(id));

export function draftProblem(d: FallbackDraft, names: readonly string[]): string | undefined {
  const name = d.name.trim();
  if (!name) return t("noName");
  if (!d.existing && names.includes(name)) return t("exists", { model: name });
  if (d.steps.length === 0) return t("noStep");
  if (d.steps.some((s) => !s.model.trim())) return t("noModel");
  for (let i = 1; i < d.steps.length; i++) {
    const at = d.steps[i] as StepDraft;
    const earlier = d.steps.findIndex((s, j) => j < i && sameStep(s, at));
    if (earlier >= 0) return t("repeats", { n: i + 1, m: earlier + 1 });
  }
  return undefined;
}

export const skipsItself = (d: FallbackDraft) =>
  d.name.trim() !== "" && !d.steps.some((s) => s.model.trim() === d.name.trim());

export const stepKindWord = (kind?: string): string | undefined =>
  kind === "oauth" ? t("kindOAuth") : kind === "api_key" ? t("kindKey") : kind || undefined;

export const kindOption = (kind: string): string =>
  kind === "oauth" ? t("kindOAuthTitle") : kind === "api_key" ? t("kindKey") : kind;

const KIND_ORDER = ["oauth", "api_key"];

export function kindsOf(accounts: Account[], extension: string, saved = ""): string[] {
  const kinds = new Set<string>();
  for (const a of accounts) {
    if (a.kind && !isQuotaOnly(a) && (!extension || a.extension === extension)) kinds.add(a.kind);
  }
  if (saved) kinds.add(saved);
  const rank = (k: string) => (KIND_ORDER.includes(k) ? KIND_ORDER.indexOf(k) : KIND_ORDER.length);
  return [...kinds].sort((a, b) => rank(a) - rank(b) || a.localeCompare(b));
}

export function stepParts(
  step: ChainStep,
  accountNames: (id: string) => string,
): { model: string; detail?: string } {
  const parts = [step.provider ? providerName(step.provider) : "", stepKindWord(step.kind) ?? ""];
  if (step.accounts?.length)
    parts.push(t("only", { accounts: step.accounts.map((id) => accountNames(id)).join(", ") }));
  const detail = parts.filter(Boolean).join(", ");
  return detail ? { model: step.model, detail } : { model: step.model };
}

export const accountsOf = (
  accounts: Account[],
  extension: string,
  chosen: readonly string[] = [],
  kind = "",
) =>
  accounts
    .filter(
      (a) =>
        a.extension === extension &&
        (!kind || a.kind === kind || chosen.includes(a.id)) &&
        (!isQuotaOnly(a) || chosen.includes(a.id)),
    )
    .sort((a, b) => accountName(a).localeCompare(accountName(b)) || a.id.localeCompare(b.id));
