import type { Account } from "../api/accounts";
import type { AccountStatus, SharedCause } from "./status";

export interface ProblemLine {
  account: Account;
  name: string;
  status: AccountStatus;
}

export interface Problem {
  key: string;
  cause: SharedCause;
  lines: ProblemLine[];
  extensions: string[];
}

const PER_PROVIDER: ReadonlySet<SharedCause> = new Set(["stopped", "paused"]);

const ORDER: readonly SharedCause[] = [
  "safe_mode",
  "missing",
  "off",
  "stopped",
  "off_at_home",
  "home_away",
  "paused",
  "installing",
];

export function causeKey(a: Pick<Account, "extension">, status: AccountStatus): string | undefined {
  const cause = status.shared;
  if (!cause) return undefined;
  return PER_PROVIDER.has(cause) ? `${cause}:${a.extension ?? ""}` : cause;
}

export function sharedProblems(lines: readonly ProblemLine[]): Problem[] {
  const found = new Map<string, Problem>();
  for (const line of lines) {
    const cause = line.status.shared;
    const key = causeKey(line.account, line.status);
    if (!cause || key === undefined) continue;
    const problem = found.get(key) ?? { key, cause, lines: [], extensions: [] };
    problem.lines.push(line);
    const extension = line.account.extension;
    if (extension && !problem.extensions.includes(extension)) problem.extensions.push(extension);
    found.set(key, problem);
  }
  return [...found.values()]
    .filter((p) => p.lines.length > 1)
    .sort((x, y) => ORDER.indexOf(x.cause) - ORDER.indexOf(y.cause));
}

export const groupedIds = (problems: readonly Problem[]): ReadonlySet<string> =>
  new Set(problems.flatMap((p) => p.lines.map((l) => l.account.id)));

export function thingsNeeding(lines: readonly Pick<ProblemLine, "account" | "status">[]): number {
  const keys = new Set<string>();
  let single = 0;
  for (const { account, status } of lines) {
    if (status.group !== "needs") continue;
    const key = causeKey(account, status);
    if (key === undefined) single++;
    else keys.add(key);
  }
  return single + keys.size;
}
