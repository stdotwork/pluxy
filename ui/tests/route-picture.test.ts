import { expect, test } from "bun:test";
import type { Account, RouteLeftOut, RoutePlan, RouteStep } from "../kit/api";
import { groupDrop, groupStep, handOrder, pictureOf, putFirst } from "../kit/pages/routePicture.helpers";

const account = (id: string, priority = 0, more: Partial<Account> = {}): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/claude",
  kind: "oauth",
  priority,
  ...more,
});
const step = (id: string, priority = 0, more: Partial<RouteStep> = {}): RouteStep => ({
  id,
  account: id,
  provider: "pluxy/claude",
  model: "m",
  priority,
  pick: "soonest-reset",
  ...more,
});
const left = (id: string, reason: string, more: Partial<RouteLeftOut> = {}): RouteLeftOut => ({
  id,
  account: id,
  provider: "pluxy/claude",
  state: "ok",
  reason,
  ...more,
});
const plan = (more: Partial<RoutePlan>): RoutePlan => ({
  model: "m",
  strategy: "soonest-reset",
  affinity: true,
  order: [],
  left_out: [],
  ...more,
});
const placed = (pool: Account[], changes: readonly { id: string; priority: number }[] | undefined) =>
  [...pool]
    .map((a) => ({ id: a.id, priority: changes?.find((c) => c.id === a.id)?.priority ?? a.priority ?? 0 }))
    .sort((a, b) => b.priority - a.priority)
    .map((a) => a.id);

test("a resting account keeps its place in its group, after the ones that can take work", () => {
  const accounts = [account("a", 1), account("b", 1), account("c"), account("k", 0, { kind: "api_key" })];
  const picture = pictureOf(
    plan({
      order: [step("b", 1), step("c")],
      left_out: [left("a", "cooling"), left("k", "other_pool"), left("x", "not_offered")],
    }),
    accounts,
  );
  expect(picture.blocks[0]?.groups.map((g) => [g.priority, g.rows.map((r) => r.id)])).toEqual([
    [1, ["b", "a"]],
    [0, ["c"]],
  ]);
  expect(picture.pool.map((a) => a.id)).toEqual(["b", "a", "c"]);
  expect(picture.aside.map((l) => l.id)).toEqual(["k"]);
  expect(picture.movable).toBe(true);
});

test("a resting API key is kept aside while subscriptions serve", () => {
  const accounts = [account("a"), account("k", 0, { kind: "api_key" })];
  const picture = pictureOf(plan({ order: [step("a")], left_out: [left("k", "needs_login")] }), accounts);
  expect(picture.pool.map((a) => a.id)).toEqual(["a"]);
  expect(picture.aside.map((l) => l.id)).toEqual(["k"]);
});

test("the order cannot be moved while one account or conversation is asked about, or core left it", () => {
  const accounts = [account("a", 1), account("b")];
  const order = [step("a", 1), step("b")];
  expect(pictureOf(plan({ order }), accounts).movable).toBe(true);
  expect(pictureOf(plan({ order, session: "s" }), accounts).movable).toBe(false);
  expect(pictureOf(plan({ order, account: "a" }), accounts).movable).toBe(false);
  expect(pictureOf(plan({ order: [...order].reverse() }), accounts).movable).toBe(false);
});

test("an account put anywhere by hand lands there and the others keep their order", () => {
  const pools = [
    ["a", "b", "c", "d"].map((id) => account(id)),
    [account("a", 5), account("b", 5), account("c", 2), account("d", 2)],
    [account("a", 9), account("b", 6), account("c", 3), account("d", 0)],
  ];
  for (const pool of pools)
    for (let from = 0; from < pool.length; from++)
      for (let to = 0; to < pool.length; to++) {
        const id = pool[from]?.id as string;
        const changes = handOrder(pool, id, to);
        if (from === to) {
          expect(changes).toBeUndefined();
          continue;
        }
        const wanted = pool.map((a) => a.id).filter((x) => x !== id);
        wanted.splice(to, 0, id);
        expect(placed(pool, changes)).toEqual(wanted);
      }
});

test("where there is room, moving one account changes only that one", () => {
  const pool = [account("a", 9), account("b", 6), account("c", 3)];
  expect(handOrder(pool, "c", 1)).toEqual([{ id: "c", priority: 7 }]);
  expect(handOrder(pool, "a", 2)).toEqual([{ id: "a", priority: 2 }]);
});

test("an account from the settings file is never renumbered, and a move that would need it is refused", () => {
  const fixed = account("f", 5, { source: "config" });
  const pool = [account("a", 5), fixed, account("b", 5)];
  expect(handOrder(pool, "f", 0)).toBeUndefined();
  const changes = handOrder(pool, "b", 0);
  expect(changes?.some((c) => c.id === "f")).toBe(false);
  expect(placed(pool, changes)).toEqual(["b", "a", "f"]);
  const walls = [
    account("x", 5, { source: "config" }),
    account("y", 5, { source: "config" }),
    account("b", 5),
  ];
  expect(handOrder(walls, "b", 1)).toBeUndefined();
});

test("a move never lets the API keys take over from the subscriptions", () => {
  const key = account("k", 5, { kind: "api_key" });
  const pool = [account("a", 10), account("b", 0)];
  for (const changes of [handOrder(pool, "a", 1, [key]), groupStep(pool, "a", "down", [key])]) {
    const after = pool.map((a) => changes?.find((c) => c.id === a.id)?.priority ?? a.priority ?? 0);
    expect(Math.max(...after)).toBeGreaterThan(5);
  }
});

test("dropping on an edge makes a group of its own, and on a group joins it", () => {
  const pool = [account("a", 1), account("b", 1), account("c")];
  expect(groupDrop(pool, "b", { edge: "first" })).toEqual([{ id: "b", priority: 2 }]);
  expect(groupDrop(pool, "b", { edge: "last" })).toEqual([{ id: "b", priority: -1 }]);
  expect(groupDrop(pool, "c", { group: 1 })).toEqual([{ id: "c", priority: 1 }]);
  expect(groupDrop(pool, "c", { group: 0 })).toBeUndefined();
});

test("use first goes above every account that serves now", () => {
  expect(putFirst(account("k"), [account("a", 4), account("b")])).toEqual({ id: "k", priority: 5 });
});
