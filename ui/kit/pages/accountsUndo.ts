import { type Account, type api, problem } from "../api";
import type { Toasts } from "../base/toasts";
import { answerWithin } from "../host";
import { backWhen } from "../parts/account";
import { strings } from "../strings";
import { READ_MS } from "./home.helpers";

const t = strings("accounts.undo", {
  turnedOff: { one: "Turned off {count} account", other: "Turned off {count} accounts" },
  turnedOn: { one: "Turned on {count} account", other: "Turned on {count} accounts" },
  turnedOffOne: "Turned off {name}",
  turnedOnOne: "Turned on {name}",
  backOn: { one: "Turned {count} account back on", other: "Turned {count} accounts back on" },
  backOff: { one: "Turned {count} account back off", other: "Turned {count} accounts back off" },
  notBackOn: {
    one: "Could not turn {count} account back on",
    other: "Could not turn {count} accounts back on",
  },
  notBackOff: {
    one: "Could not turn {count} account back off",
    other: "Could not turn {count} accounts back off",
  },
  backItself: "On again by itself {when}.",
  nothing: "Nothing left to undo",
  changedSince: {
    one: "Skipped {count} account that changed or whose pause ended.",
    other: "Skipped {count} accounts that changed or whose pauses ended.",
  },
  readLate: "pluxy did not answer in time.",
});

export const UNDO_TURN_MS = 20_000;
export const UNDO_ABOUT = "accounts";

type Api = Pick<ReturnType<typeof api>, "accounts" | "setDisabled">;

export type Snapshot =
  { kind: "read"; accounts: Account[] } | { kind: "unauthorized" } | { kind: "failed"; error: string };

const words = (error: unknown) => (error instanceof Error ? error.message : String(error));

export async function readNow(from: Api): Promise<Snapshot> {
  try {
    const reply = await answerWithin(from.accounts(), READ_MS, t("readLate"));
    if (reply.status === 401) return { kind: "unauthorized" };
    const error = problem(reply);
    if (error !== undefined) return { kind: "failed", error };
    return { kind: "read", accounts: reply.body?.accounts ?? [] };
  } catch (error) {
    return { kind: "failed", error: words(error) };
  }
}

export interface Turned {
  off: boolean;
  accounts: readonly Account[];
  until?: Date;
  revisions?: ReadonlyMap<string, string | undefined>;
}

export function turnedBy(before: Snapshot, done: Turned): Turned {
  const revisions = new Map(done.accounts.map((a) => [a.id, a.pause_revision]));
  const accounts =
    before.kind === "read"
      ? before.accounts.filter((a) => revisions.has(a.id) && !!a.disabled !== done.off)
      : [];
  return { ...done, accounts, revisions };
}

export type PutBack =
  | { kind: "unauthorized" }
  | { kind: "done"; back: number; since: number; left: Turned; error?: { account?: Account; why: string } };

export async function putBack(from: Api, turned: Turned): Promise<PutBack> {
  const now = await readNow(from);
  if (now.kind === "unauthorized") return now;
  if (now.kind === "failed")
    return { kind: "done", back: 0, since: 0, left: turned, error: { why: now.error } };
  const still = new Set(
    now.accounts
      .filter(
        (a) =>
          a.pause_revision === turned.revisions?.get(a.id) &&
          !!a.disabled === turned.off &&
          (a.disabled_until ? Date.parse(a.disabled_until) : undefined) === turned.until?.getTime(),
      )
      .map((a) => a.id),
  );
  const failed: Account[] = [];
  let since = 0;
  let back = 0;
  let error: { account: Account; why: string } | undefined;
  for (const account of turned.accounts) {
    const until = turned.off ? undefined : account.disabled_until;
    if (!still.has(account.id) || (until !== undefined && !(Date.parse(until) > Date.now()))) {
      since++;
      continue;
    }
    let why: string | undefined;
    try {
      const revision = turned.revisions?.get(account.id);
      const reply = await from.setDisabled(account.id, !turned.off, until, revision);
      if (reply.status === 401) return { kind: "unauthorized" };
      if (revision && reply.status === 409) {
        const fresh = await readNow(from);
        if (fresh.kind === "unauthorized") return fresh;
        if (
          fresh.kind === "read" &&
          fresh.accounts.find((a) => a.id === account.id)?.pause_revision !== revision
        ) {
          since++;
          continue;
        }
      }
      if (reply.status === 404) {
        since++;
        continue;
      }
      why = problem(reply);
    } catch (thrown) {
      why = words(thrown);
    }
    if (why === undefined) back++;
    else {
      failed.push(account);
      error ??= { account, why };
    }
  }
  return { kind: "done", back, since, left: { ...turned, accounts: failed }, error };
}

export interface UndoDeps {
  api: Api;
  toasts: Toasts;
  unauthorized: () => void;
  failure: (why: string, account?: Account) => string;
  nameOf: (account: Account) => string;
  running: (undoing: Promise<void>) => void;
  onDone: () => void;
}

export function offerUndo(turned: Turned, deps: UndoDeps, again?: { why: string }): void {
  const count = turned.accounts.length;
  if (count === 0) return;
  const [first] = turned.accounts;
  deps.toasts.show({
    kind: "undo",
    about: UNDO_ABOUT,
    stays: again ? "until dismissed" : UNDO_TURN_MS,
    title: again
      ? t(turned.off ? "notBackOn" : "notBackOff", { count })
      : count === 1 && first
        ? t(turned.off ? "turnedOffOne" : "turnedOnOne", { name: deps.nameOf(first) })
        : t(turned.off ? "turnedOff" : "turnedOn", { count }),
    body: again?.why ?? (turned.until && t("backItself", { when: backWhen(turned.until.getTime()) })),
    undo: () => deps.running(undo(turned, deps)),
  });
}

async function undo(turned: Turned, deps: UndoDeps): Promise<void> {
  const result = await putBack(deps.api, turned);
  if (result.kind === "unauthorized") return deps.unauthorized();
  const { back, since, left, error } = result;
  if (error) offerUndo(left, deps, { why: deps.failure(error.why, error.account) });
  else {
    deps.toasts.show({
      kind: "note",
      tone: back > 0 ? "good" : "info",
      title: back > 0 ? t(turned.off ? "backOn" : "backOff", { count: back }) : t("nothing"),
      body: since > 0 ? t("changedSince", { count: since }) : undefined,
    });
  }
  deps.onDone();
}
