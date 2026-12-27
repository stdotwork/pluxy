import { expect, test } from "bun:test";
import type { Account } from "../kit/api/accounts";
import { staysFor, type Toast, Toasts } from "../kit/base/toasts";
import type { Reply } from "../kit/host";
import { offerUndo, readNow, turnedBy, UNDO_TURN_MS } from "../kit/pages/accountsUndo";

const account = (id: string, disabled = false): Account => ({
  id,
  disabled,
  source: "login",
  state: "active",
  refreshable: false,
});

function core(accounts: Account[], refuses: Record<string, number> = {}) {
  const sent: string[] = [];
  const world = { accounts, refuses, sent, reads: 200 };
  return {
    world,
    api: {
      accounts: async (): Promise<Reply<{ accounts: Account[] }>> =>
        world.reads === 200
          ? { status: 200, body: { accounts: world.accounts.map((a) => ({ ...a })) } }
          : { status: world.reads, error: { code: "down", message: "core is down" } },
      setDisabled: async (id: string, disabled: boolean): Promise<Reply<{ account: Account }>> => {
        sent.push(`${id} ${disabled ? "off" : "on"}`);
        const status = world.refuses[id];
        if (status) return { status, error: { code: "no", message: `refused ${id}` } };
        const found = world.accounts.find((a) => a.id === id);
        if (!found) return { status: 404, error: { code: "not_found", message: "gone" } };
        found.disabled = disabled;
        return { status: 200, body: { account: found } };
      },
    },
  };
}

async function turnedOff(ids: string[], accounts: Account[]) {
  const { api, world } = core(accounts);
  const before = await readNow(api);
  for (const id of ids) await api.setDisabled(id, true);
  world.sent.length = 0;
  const toasts = new Toasts({ set: () => 0, clear: () => {}, now: () => 0 });
  let signedOut = 0;
  let done = 0;
  let undoing: Promise<void> | undefined;
  offerUndo(turnedBy(before, { off: true, accounts: accounts.filter((a) => ids.includes(a.id)) }), {
    api,
    toasts,
    unauthorized: () => signedOut++,
    nameOf: (a) => `the ${a.id} account`,
    failure: (why, a) => (a ? `${a.id}: ${why}` : why),
    running: (work) => {
      undoing = work;
    },
    onDone: () => done++,
  });
  const undo = async () => {
    const toast = toasts.list.find((t) => t.kind === "undo");
    if (!toast) throw new Error("no Undo");
    toasts.undo(toast.id);
    await undoing;
  };
  return { toasts, world, undo, signedOut: () => signedOut, done: () => done };
}

const said = (toasts: readonly Toast[]) => toasts.map((t) => [t.kind, t.title, t.body]);
const off = (accounts: Account[]) => accounts.filter((a) => a.disabled).map((a) => a.id);

test("Undo turns on only what the action turned off, and stays longer than other notices", async () => {
  const s = await turnedOff(["a", "b", "was-off"], [account("a"), account("b"), account("was-off", true)]);
  expect(said(s.toasts.list)).toEqual([["undo", "Turned off 2 accounts", undefined]]);
  expect(s.toasts.list.map(staysFor)).toEqual([UNDO_TURN_MS]);
  await s.undo();
  expect(s.world.sent).toEqual(["a on", "b on"]);
  expect(off(s.world.accounts)).toEqual(["was-off"]);
  expect(said(s.toasts.list)).toEqual([["note", "Turned 2 accounts back on", undefined]]);
  expect(s.done()).toBe(1);
});

test("one account is named in what was done", async () => {
  const s = await turnedOff(["a"], [account("a"), account("b")]);
  expect(said(s.toasts.list)).toEqual([["undo", "Turned off the a account", undefined]]);
});

test("nothing changed, no Undo", async () => {
  const s = await turnedOff(["was-off"], [account("was-off", true)]);
  expect(s.toasts.list).toEqual([]);
});

test("an account turned on again or removed since is left alone, and Undo says so", async () => {
  const s = await turnedOff(["a", "b", "c"], [account("a"), account("b"), account("c")]);
  const [a] = s.world.accounts;
  if (a) a.disabled = false;
  s.world.accounts = s.world.accounts.filter((x) => x.id !== "b");
  await s.undo();
  expect(s.world.sent).toEqual(["c on"]);
  expect(said(s.toasts.list)).toEqual([
    ["note", "Turned 1 account back on", "Skipped 2 accounts that changed or whose pauses ended."],
  ]);
});

test("when every account changed since, Undo changes nothing and says so", async () => {
  const s = await turnedOff(["a"], [account("a")]);
  s.world.accounts = [];
  await s.undo();
  expect(s.world.sent).toEqual([]);
  expect(said(s.toasts.list)).toEqual([
    ["note", "Nothing left to undo", "Skipped 1 account that changed or whose pause ended."],
  ]);
});

test("an Undo that fails for some accounts is offered again for those alone", async () => {
  const s = await turnedOff(["a", "b"], [account("a"), account("b")]);
  s.world.refuses = { b: 409 };
  await s.undo();
  expect(said(s.toasts.list)).toEqual([["undo", "Could not turn 1 account back on", "b: refused b"]]);
  expect(s.toasts.list.map(staysFor)).toEqual([undefined]);
  s.world.refuses = {};
  s.world.sent.length = 0;
  await s.undo();
  expect(s.world.sent).toEqual(["b on"]);
  expect(off(s.world.accounts)).toEqual([]);
});

test("an Undo that cannot read the accounts changes nothing and is offered again", async () => {
  const s = await turnedOff(["a", "b"], [account("a"), account("b")]);
  s.world.reads = 502;
  await s.undo();
  expect(s.world.sent).toEqual([]);
  expect(said(s.toasts.list)).toEqual([["undo", "Could not turn 2 accounts back on", "core is down"]]);
  s.world.reads = 401;
  await s.undo();
  expect(s.signedOut()).toBe(1);
});

test("without a read of the accounts before the action, there is no Undo to get wrong", () => {
  const turned = turnedBy({ kind: "failed", error: "down" }, { off: true, accounts: [account("a")] });
  expect(turned.accounts).toEqual([]);
});

test("Undo leaves a more recent pause in place", async () => {
  const a = account("a");
  const s = await turnedOff(["a"], [a]);
  a.disabled_until = new Date(Date.now() + 60_000).toISOString();
  await s.undo();
  expect(s.world.sent).toEqual([]);
  expect(off(s.world.accounts)).toEqual(["a"]);
});
