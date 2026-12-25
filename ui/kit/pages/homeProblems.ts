import type { Account } from "../api/accounts";
import type { UsageEvent } from "../api/usageEvents";
import { backWhen, providerName } from "../parts/account";
import { type AccountStatus, accountStatus, type StatusContext, type StatusFix } from "../parts/status";
import { failureWord } from "../states";
import { strings } from "../strings";
import { type FailingTool, failingTools, type Provider } from "./home.helpers";

const t = strings("home.problems", {
  notRunning: "{provider} is not running",
  lacks: {
    one: "This computer does not have {provider} yet",
    other: "This computer lacks {count} of its home's providers",
  },
  lacksWhy: "pluxy adds what it can by itself. Until then, requests for them fail here.",
  notRunningWhy: "{count} accounts cannot serve until it does.",
  many: "{count} {provider} accounts",
  signedOut: "{provider} ended these sign-ins. Sign in to each one again.",
  keysRefused: "{provider} does not accept these API keys. Enter new ones.",
  closed: "{provider} no longer serves these accounts.",
  unreadable: "pluxy can't read these saved sign-ins. Remove them and add them again.",
  seeAccounts: "See the accounts",
  out: "{provider} is out",
  outBack: "Every account used up its limit. The first is back {when}.",
  outNoTime: "None of its accounts can serve right now.",
});

export interface AccountsProblem {
  key: string;
  extension?: string;
  accounts: Account[];
  status: AccountStatus;
  title?: string;
  why?: string;
  fix?: StatusFix;
}

export interface OutProblem {
  extension: string;
  title: string;
  why: string;
}

const seeThem = (): StatusFix => ({
  kind: "link",
  label: t("seeAccounts"),
  href: "#/accounts?show=needs",
  primary: false,
});

function manyWhy(kind: AccountStatus["kind"], provider: string): string {
  switch (kind) {
    case "key_refused":
      return t("keysRefused", { provider });
    case "closed":
      return t("closed", { provider });
    case "unreadable":
      return t("unreadable");
    default:
      return t("signedOut", { provider });
  }
}

export function accountProblems(needs: readonly Account[], context: StatusContext): AccountsProblem[] {
  const groups = new Map<string, AccountsProblem>();
  for (const a of needs) {
    const status = accountStatus(a, context);
    const cause = status.kind === "closed" ? `${status.kind} ${status.word}` : status.kind;
    const key = status.kind === "provider_missing" ? status.kind : `${a.extension ?? ""} ${cause}`;
    const had = groups.get(key);
    if (had) had.accounts.push(a);
    else groups.set(key, { key, extension: a.extension, accounts: [a], status, fix: status.fix });
  }
  return [...groups.values()].map((group) => {
    const count = group.accounts.length;
    const provider = providerName(group.extension);
    if (group.status.kind === "provider_missing") {
      const providers = new Set(group.accounts.map((a) => a.extension)).size;
      return {
        ...group,
        title: t("lacks", { count: providers, provider }),
        why: t("lacksWhy"),
      };
    }
    if (count === 1) return group;
    if (group.status.kind === "service_stopped")
      return {
        ...group,
        title: t("notRunning", { provider }),
        why: t("notRunningWhy", { count }),
      };
    return {
      ...group,
      title: t("many", { count, provider }),
      why: manyWhy(group.status.kind, provider),
      fix: seeThem(),
    };
  });
}

export function outProblems(providers: readonly Provider[], now: number): OutProblem[] {
  return providers
    .filter(
      (p) =>
        p.out &&
        p.pools.some((pool) => pool.members.some((m) => m.condition.group === "waiting" && !m.unchecked)),
    )
    .map((p) => ({
      extension: p.extension,
      title: t("out", { provider: p.name }),
      why:
        p.back !== undefined && p.back > now ? t("outBack", { when: backWhen(p.back, now) }) : t("outNoTime"),
    }));
}

export interface ToolsProblem {
  key: string;
  tools: FailingTool[];
}

export function toolProblems(
  newestFirst: readonly UsageEvent[],
  known: ReadonlySet<string>,
  now: number,
): ToolsProblem[] {
  const groups = new Map<string, ToolsProblem>();
  for (const tool of failingTools(newestFirst, now)) {
    if ([tool.cause.provider, tool.newest.provider].some((p) => p !== undefined && known.has(p))) continue;
    const key = `${failureWord(tool.cause)} ${tool.newest.model}`;
    const had = groups.get(key);
    if (had) had.tools.push(tool);
    else groups.set(key, { key, tools: [tool] });
  }
  return [...groups.values()];
}
