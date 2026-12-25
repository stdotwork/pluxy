import { expect, test } from "bun:test";
import type { RoutePlan, RouteStep } from "../kit/api";
import type { UsageGroup } from "../kit/api/usage";
import { MODELS_ASKED, modelsAsked, nextOf, placesOf, turnsOf } from "../kit/pages/turns";

const step = (id: string, more: Partial<RouteStep> = {}): RouteStep => ({
  id,
  account: id,
  provider: "pluxy/claude",
  model: "opus",
  priority: 0,
  pick: "soonest-reset",
  ...more,
});

const plan = (order: RouteStep[], more: Partial<RoutePlan> = {}): RoutePlan => ({
  model: "opus",
  strategy: "soonest-reset",
  affinity: false,
  order,
  left_out: [],
  ...more,
});

const resets = (id: string, reset?: string) => step(id, { rank: reset ? { reset } : {} });
const groups = (p: RoutePlan) => turnsOf([p]).get("pluxy/claude")?.groups;

test("accounts whose limits reset together take turns, and the others follow in core's order", () => {
  expect(groups(plan([resets("a", "10:00"), resets("b", "11:00"), resets("c", "11:00")]))).toEqual([
    ["a"],
    ["b", "c"],
  ]);
  expect(groups(plan([resets("a", "10:00"), resets("k1"), resets("k2")]))).toEqual([["a"], ["k1", "k2"]]);
});

test("filling one first gives each account its place; taking turns gives a group one", () => {
  const order = [step("a"), step("b"), step("c", { priority: -1 })];
  expect(groups(plan(order, { strategy: "fill-first" }))).toEqual([["a"], ["b"], ["c"]]);
  expect(groups(plan(order, { strategy: "round-robin" }))).toEqual([["a", "b"], ["c"]]);
  expect(groups(plan(order, { strategy: "fill-first", decided_by: "acme/router/pick" }))).toEqual([
    ["a", "b"],
    ["c"],
  ]);
});

test("each provider's order comes from the first model that reaches it", () => {
  const codex = step("x", { provider: "pluxy/codex" });
  const turns = turnsOf([
    plan([resets("a", "10:00")]),
    plan([codex, resets("b", "10:00")], { model: "auto" }),
    plan([]),
  ]);
  expect([...turns].map(([id, t]) => [id, t.model, t.groups])).toEqual([
    ["pluxy/claude", "opus", [["a"]]],
    ["pluxy/codex", "auto", [["x"]]],
  ]);
});

test("next is the first account that is not in use, and nothing when several share that turn", () => {
  const turns = { model: "opus", groups: [["a"], ["b", "c"], ["d"]] };
  const using = (...ids: string[]) => nextOf(turns, (id) => ids.includes(id));
  expect(using()).toBe("a");
  expect(using("a")).toBeUndefined();
  expect(using("a", "b")).toBe("c");
  expect(using("a", "b", "c")).toBe("d");
  expect(using("a", "b", "c", "d")).toBeUndefined();
  expect(nextOf(undefined, () => false)).toBeUndefined();
  expect([...placesOf(turns)]).toEqual([
    ["a", 0],
    ["b", 1],
    ["c", 1],
    ["d", 2],
  ]);
});

test("the models asked about are the most used ones that went through", () => {
  const used = (name: string, total: number, success = total): UsageGroup => ({
    name,
    total_requests: total,
    success_count: success,
    failure_count: total - success,
    success_rate: 1,
  });
  expect(modelsAsked([used("small", 2), used("never", 50, 0), used("big", 9)])).toEqual(["big", "small"]);
  expect(modelsAsked(Array.from({ length: 20 }, (_, i) => used(`m${i}`, i + 1)))).toHaveLength(MODELS_ASKED);
  expect(modelsAsked(undefined)).toEqual([]);
});
