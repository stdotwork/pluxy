import type { Account, ClientKey, SetupClient } from "../api";

export type UseRule =
  { kind: "every" } | { kind: "only"; names: string[] } | { kind: "not"; names: string[] };

export interface Caller {
  name: string;
  label: string;
  keys: string[];
  isTool: boolean;
}

export const ruleOf = (a: Pick<Account, "only_for" | "not_for">): UseRule =>
  a.only_for?.length
    ? { kind: "only", names: a.only_for }
    : a.not_for?.length
      ? { kind: "not", names: a.not_for }
      : { kind: "every" };

export const isGone = (a: Pick<Account, "gone_keys">): boolean => (a.gone_keys?.length ?? 0) > 0;

export function livingRule(a: Pick<Account, "only_for" | "not_for" | "gone_keys">): UseRule {
  const rule = ruleOf(a);
  if (rule.kind !== "not") return rule;
  const names = rule.names.filter((n) => !a.gone_keys?.includes(n));
  return names.length > 0 ? { kind: "not", names } : { kind: "every" };
}

export const changeOf = (rule: UseRule): { only_for: string[] | null; not_for: string[] | null } => ({
  only_for: rule.kind === "only" ? rule.names : null,
  not_for: rule.kind === "not" ? rule.names : null,
});

export function callersOf(
  keys: readonly ClientKey[],
  tools: readonly Pick<SetupClient, "id" | "name" | "installed">[] = [],
  rule: UseRule = { kind: "every" },
): Caller[] {
  const named = new Map(tools.map((c) => [c.id, c.name]));
  const callers = new Map<string, Caller>();
  for (const key of keys) {
    const label = key.label?.trim();
    const names = key.tools?.length ? key.tools : [key.id];
    for (const name of names) {
      const found = callers.get(name);
      if (found) found.keys.push(key.id);
      else
        callers.set(name, {
          name,
          label: named.get(name) ?? label ?? key.masked,
          keys: [key.id],
          isTool: name !== key.id,
        });
    }
  }
  for (const { id, name, installed } of tools)
    if (!callers.has(id) && (installed || (rule.kind !== "every" && rule.names.includes(id))))
      callers.set(id, { name: id, label: name, keys: [], isTool: true });
  return [...callers.values()].sort(
    (a, b) => Number(b.isTool) - Number(a.isTool) || a.label.localeCompare(b.label),
  );
}

export const callerOfKey = (callers: readonly Caller[], key: string): Caller | undefined =>
  callers.find((c) => c.keys.includes(key));

const meant = (caller: Caller, name: string) => name === caller.name || caller.keys.includes(name);

export function mayUse(rule: UseRule, caller: Caller): boolean {
  if (rule.kind === "every") return true;
  const named = rule.names.some((n) => meant(caller, n));
  return rule.kind === "only" ? named : !named;
}

export function letIn(rule: UseRule, caller: Caller): UseRule {
  if (mayUse(rule, caller)) return rule;
  if (rule.kind === "only") return { kind: "only", names: [...rule.names, caller.name] };
  return without(rule, caller);
}

function without(rule: UseRule, caller: Caller): UseRule {
  if (rule.kind === "every") return rule;
  const names = rule.names.filter((n) => !meant(caller, n));
  return names.length > 0 ? { kind: rule.kind, names } : { kind: "every" };
}

export function keepOut(rule: UseRule, caller: Caller): UseRule {
  if (!mayUse(rule, caller)) return rule;
  if (rule.kind === "only" && !isOnly(rule, caller)) return without(rule, caller);
  return { kind: "not", names: [...(rule.kind === "not" ? rule.names : []), caller.name] };
}

export const isOnly = (rule: UseRule, caller: Caller): boolean =>
  rule.kind === "only" && rule.names.every((n) => meant(caller, n));

export const canRule = (a: Account): boolean => a.source !== "home" && !a.edit_in_file && !a.quota_only;
