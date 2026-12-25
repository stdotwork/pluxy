import { expect, test } from "bun:test";
import { api } from "../kit/api";
import type { Account } from "../kit/api/accounts";
import type { Host, Method } from "../kit/host";
import {
  accountsOf,
  addStep,
  canMove,
  changeStep,
  type DropTarget,
  draftOf,
  draftProblem,
  dropOf,
  groupTiers,
  kindOption,
  kindsOf,
  MAX_STEPS,
  moveOf,
  movePriority,
  moveStep,
  newDraft,
  orderOf,
  providerOfModel,
  removeStep,
  servingKind,
  servingProviders,
  skipsItself,
  stepParts,
  stepsOf,
  tierNames,
  withName,
} from "../kit/pages/routing.helpers";

const account = (
  id: string,
  priority?: number,
  extension = "pluxy/claude",
  source: "login" | "config" = "login",
): Account => ({
  id,
  priority,
  extension,
  source,
  state: "active",
  refreshable: false,
});

test("tiers group equal priorities highest first, including default zero", () => {
  const items = [account("a", -4), account("b", 8), account("c"), account("d", 8)];
  expect(groupTiers(items).map((t) => [t.priority, t.accounts.map((a) => a.id)])).toEqual([
    [8, ["b", "d"]],
    [0, ["c"]],
    [-4, ["a"]],
  ]);
  expect(items.map((a) => a.id)).toEqual(["a", "b", "c", "d"]);
  expect(groupTiers([])).toEqual([]);
});

test("moves join adjacent groups or create one beyond the edge without renumbering", () => {
  const tiers = groupTiers([account("a", -4), account("b", 8), account("c")]);
  expect(movePriority(tiers, 0, "up")).toBe(8);
  expect(movePriority(tiers, 0, "down")).toBe(-4);
  expect(movePriority(tiers, 8, "up")).toBe(9);
  expect(movePriority(tiers, 8, "down")).toBe(0);
  expect(movePriority(tiers, -4, "up")).toBe(0);
  expect(movePriority(tiers, -4, "down")).toBe(-5);
  const single = groupTiers([account("only")]);
  expect(movePriority(single, 0, "up")).toBe(1);
  expect(movePriority(single, 0, "down")).toBe(-1);
});

test("a sole member of the first or last group cannot move further out", () => {
  const tiers = groupTiers([account("a", 8), account("b", 0), account("c", 0), account("d", -4)]);
  expect(canMove(tiers, 8, "up")).toBe(false);
  expect(canMove(tiers, 8, "down")).toBe(true);
  expect(canMove(tiers, 0, "up")).toBe(true);
  expect(canMove(tiers, 0, "down")).toBe(true);
  expect(canMove(tiers, -4, "up")).toBe(true);
  expect(canMove(tiers, -4, "down")).toBe(false);
  const shared = groupTiers([account("a", 8), account("b", 8)]);
  expect(canMove(shared, 8, "up")).toBe(true);
  expect(canMove(shared, 8, "down")).toBe(true);
});

const two = [
  account("c1", 5),
  account("c2", 0),
  account("c3", 0),
  account("g1", 3, "pluxy/gemini"),
  account("g2", -3, "pluxy/gemini"),
  account("solo", 7, "pluxy/devin"),
];

test("the order is per provider: a provider's groups come from its own accounts alone", () => {
  const { sections, single } = orderOf(two);
  expect(sections.map((s) => [s.name, s.tiers.map((t) => t.accounts.map((a) => a.id))])).toEqual([
    ["Claude", [["c1"], ["c2", "c3"]]],
    ["Gemini", [["g1"], ["g2"]]],
  ]);
  expect(single).toEqual(["Devin"]);
  expect(orderOf([account("a"), account("b", 1, "pluxy/gemini")]).sections).toEqual([]);
});

const sub = (id: string, priority?: number): Account => ({ ...account(id, priority), kind: "oauth" });
const key = (id: string, priority?: number): Account => ({ ...account(id, priority), kind: "api_key" });

test("a provider's accounts are served by one kind: the first group's, sign-ins before API keys", () => {
  expect(servingKind([key("k", 0), sub("s", 0)])).toBe("oauth");
  expect(servingKind([sub("s", 0), key("k", 1)])).toBe("api_key");
  expect(servingKind([key("k1"), key("k2")])).toBe("api_key");
  expect(servingKind([account("bare"), key("k")])).toBe("api_key");
  const unweighted = { ...sub("s", 10), weight: 0 };
  expect(servingKind([unweighted, key("k", 0)], true)).toBe("api_key");
  expect(servingKind([unweighted, key("k", 0)])).toBe("oauth");
  const { sections } = orderOf([key("k", 1), sub("s1", 1), key("k2", 0), sub("s2", -1)]);
  const [claude] = sections;
  expect(claude?.kind).toBe("oauth");
  expect(tierNames(claude?.tiers ?? [], claude?.kind)).toEqual(["First", "API keys", "Backup 1"]);
});

test("under weighted routing a group of weight 0 takes no requests and is not counted", () => {
  const idle = { ...sub("idle", 10), weight: 0 };
  const accounts = [idle, sub("s", 0), key("k", -1)];
  const kind = servingKind(accounts, true);
  expect(kind).toBe("oauth");
  expect(tierNames(orderOf(accounts, true).sections[0]?.tiers ?? [], kind, true)).toEqual([
    "Takes no requests",
    "First",
    "API keys",
  ]);
  const none = [idle, { ...key("k0", 0), weight: 0 }];
  expect(servingKind(none, true)).toBeNull();
  expect(tierNames(orderOf(none, true).sections[0]?.tiers ?? [], null, true)).toEqual([
    "Takes no requests",
    "Takes no requests",
  ]);
});

test("a quota-only account takes no requests: it sets no kind, gets no order word, and no fallback offers it", () => {
  const watched: Account = { ...sub("watched", 10), quota_only: true };
  const accounts = [watched, key("k", 0)];
  expect(servingKind(accounts)).toBe("api_key");
  const [claude] = orderOf(accounts).sections;
  expect(claude?.kind).toBe("api_key");
  expect(tierNames(claude?.tiers ?? [], claude?.kind)).toEqual(["Takes no requests", "First"]);
  expect(servingKind([watched])).toBeNull();
  expect(accountsOf(accounts, "pluxy/claude").map((a) => a.id)).toEqual(["k"]);
  expect(accountsOf(accounts, "pluxy/claude", ["watched"]).map((a) => a.id)).toEqual(["k", "watched"]);
});

test("a step's kind narrows the accounts a fallback offers, but never hides one already chosen", () => {
  const accounts = [sub("s"), key("k"), account("bare")];
  const ids = (kind?: string, chosen: string[] = []) =>
    accountsOf(accounts, "pluxy/claude", chosen, kind).map((a) => a.id);
  expect(ids()).toEqual(["bare", "k", "s"]);
  expect(ids("api_key")).toEqual(["k"]);
  expect(ids("oauth")).toEqual(["s"]);
  expect(ids("service_account")).toEqual([]);
  expect(ids("api_key", ["s"])).toEqual(["k", "s"]);
});

test("the kinds a step can pick are those of the provider's accounts that take requests, with a saved one kept", () => {
  const watched: Account = { ...sub("watched"), quota_only: true, extension: "pluxy/devin" };
  const vertex: Account = { ...account("v", 0, "pluxy/gemini"), kind: "service_account" };
  const accounts = [key("k"), sub("s"), vertex, { ...key("gk"), extension: "pluxy/gemini" }, watched];
  expect(kindsOf(accounts, "pluxy/claude")).toEqual(["oauth", "api_key"]);
  expect(kindsOf(accounts, "pluxy/gemini")).toEqual(["api_key", "service_account"]);
  expect(kindsOf(accounts, "pluxy/devin")).toEqual([]);
  expect(kindsOf(accounts, "")).toEqual(["oauth", "api_key", "service_account"]);
  expect(kindsOf(accounts, "pluxy/claude", "retired")).toEqual(["oauth", "api_key", "retired"]);
  expect(kindOption("oauth")).toBe("Subscriptions");
  expect(kindOption("api_key")).toBe("API keys");
  expect(kindOption("service_account")).toBe("service_account");
});

test("a provider with only quota-only accounts is neither listed as having one account nor offered for fallbacks", () => {
  const watched: Account = { ...account("watched"), quota_only: true };
  const accounts = [
    watched,
    account("g1", 1, "pluxy/gemini"),
    account("g2", 0, "pluxy/gemini"),
    account("x", 0, "pluxy/xai"),
  ];
  const { sections, single } = orderOf(accounts);
  expect(sections.map((p) => p.extension)).toEqual(["pluxy/gemini"]);
  expect(single).toEqual(["Grok (xAI)"]);
  expect(servingProviders(accounts).sort()).toEqual(["pluxy/gemini", "pluxy/xai"]);
});

test("an arrow sets the priority within the account's provider and ignores another provider's", () => {
  expect(moveOf(two, "c2", "up")).toBe(5);
  expect(moveOf(two, "c1", "up")).toBeUndefined();
  expect(moveOf(two, "c1", "down")).toBe(0);
  expect(moveOf(two, "c3", "down")).toBe(-1);
  expect(moveOf(two, "g2", "up")).toBe(3);
  expect(moveOf(two, "g1", "down")).toBe(-3);
  expect(moveOf(two, "g2", "down")).toBeUndefined();
  expect(moveOf(two, "nobody", "up")).toBeUndefined();
});

test("an account set in the settings file cannot be moved", () => {
  const list = [account("a", 1), account("file", 0, "pluxy/claude", "config")];
  expect(moveOf(list, "file", "up")).toBeUndefined();
  expect(dropOf(list, "file", { edge: "first" })).toBeUndefined();
});

test("a drop joins a group, or starts a new first or last group", () => {
  const to = (id: string, target: DropTarget) => dropOf(two, id, target);
  expect(to("c2", { group: 5 })).toBe(5);
  expect(to("c1", { group: 0 })).toBe(0);
  expect(to("c2", { group: 0 })).toBeUndefined();
  expect(to("c2", { group: 3 })).toBeUndefined();
  expect(to("c2", { edge: "first" })).toBe(6);
  expect(to("c1", { edge: "first" })).toBeUndefined();
  expect(to("c1", { edge: "last" })).toBe(-1);
  expect(to("c2", { edge: "last" })).toBe(-1);
  expect(to("c3", { edge: "last" })).toBe(-1);
});

test("a new fallback starts with its own model as step 1 and an empty step 2", () => {
  const d = withName(newDraft(), "claude-opus-4-7");
  expect(d.steps.map((s) => [s.model, s.provider])).toEqual([
    ["claude-opus-4-7", ""],
    ["", ""],
  ]);
  expect(withName(d, "claude-opus-4-8").steps[0]?.model).toBe("claude-opus-4-8");
  const edited = changeStep(d, 0, { model: "gpt-5.5" });
  expect(withName(edited, "claude-sonnet-4-6").steps[0]?.model).toBe("gpt-5.5");
  const existing = draftOf("m", [{ model: "x" }]);
  expect(withName(existing, "n").steps[0]?.model).toBe("x");
});

test("a fallback with nothing to try but itself says it never reaches its own model", () => {
  const d = changeStep(withName(newDraft(), "m"), 0, { model: "other" });
  expect(skipsItself(d)).toBe(true);
  expect(skipsItself(withName(newDraft(), "m"))).toBe(false);
  expect(skipsItself(newDraft())).toBe(false);
});

test("a draft is checked for the mistakes core would refuse, in order", () => {
  const ok = changeStep(withName(newDraft(), "claude-opus-4-7"), 1, {
    model: "gpt-5.5",
    provider: "pluxy/codex",
  });
  expect(draftProblem(ok, [])).toBeUndefined();
  expect(draftProblem(newDraft(), [])).toBe("Enter the model a tool asks for.");
  expect(draftProblem(withName(newDraft(), "  "), [])).toBe("Enter the model a tool asks for.");
  expect(draftProblem(ok, ["claude-opus-4-7"])).toBe(
    "There is already a fallback for claude-opus-4-7. Edit it instead.",
  );
  expect(draftProblem({ ...ok, existing: true }, ["claude-opus-4-7"])).toBeUndefined();
  expect(draftProblem(removeStep(removeStep(ok, 0), 1), [])).toBe("Add at least one step.");
  expect(draftProblem(withName(newDraft(), "m"), [])).toBe("Each step needs a model.");
  const repeated = changeStep(ok, 1, { model: "claude-opus-4-7", provider: "" });
  expect(draftProblem(repeated, [])).toBe("Step 2 repeats step 1.");
  expect(draftProblem(changeStep(repeated, 1, { provider: "pluxy/claude" }), [])).toBeUndefined();
  expect(draftProblem(changeStep(repeated, 1, { kind: "api_key" }), [])).toBeUndefined();
  expect(draftProblem(changeStep(repeated, 1, { accounts: ["a"] }), [])).toBeUndefined();
  const sameKind = changeStep(changeStep(repeated, 0, { kind: "api_key" }), 1, { kind: "api_key" });
  expect(draftProblem(sameKind, [])).toBe("Step 2 repeats step 1.");
});

test("a ninth step cannot be added, and steps move and go", () => {
  let d = withName(newDraft(), "m");
  for (let i = 0; i < 10; i++) d = addStep(d);
  expect(d.steps).toHaveLength(MAX_STEPS);
  expect(addStep(d)).toBe(d);
  const moved = moveStep(d, 0, "down");
  expect(moved.steps.map((s) => s.id).slice(0, 2)).toEqual([1, 0]);
  expect(moveStep(d, 0, "up")).toBe(d);
  expect(removeStep(d, 0).steps).toHaveLength(MAX_STEPS - 1);
});

test("steps are sent without an empty provider, kind or account list", () => {
  const d = changeStep(
    changeStep(withName(newDraft(), " m "), 1, {
      model: " gpt-5.5 ",
      provider: "pluxy/codex",
      kind: "api_key",
    }),
    1,
    {
      accounts: ["work"],
    },
  );
  expect(stepsOf(d)).toEqual([
    { model: "m" },
    { model: "gpt-5.5", provider: "pluxy/codex", kind: "api_key", accounts: ["work"] },
  ]);
  expect(draftOf("m", stepsOf(d)).steps.map((s) => s.kind)).toEqual(["", "api_key"]);
});

test("a model picked from the served list gives the provider that serves it", () => {
  const served = [{ id: "gpt-5.5", extension: "pluxy/codex", upstream: "gpt-5.5", accounts: ["a"] }];
  expect(providerOfModel("gpt-5.5", served)).toBe("pluxy/codex");
  expect(providerOfModel("gpt-5", served)).toBeUndefined();
  expect(providerOfModel("gpt-5.5", undefined)).toBeUndefined();
});

test("stepParts separates the model from its qualifier", () => {
  const name = (id: string) => ({ work: "Work", home: "Home" })[id] ?? id;
  expect(stepParts({ model: "claude-opus-4-7" }, name)).toEqual({ model: "claude-opus-4-7" });
  expect(stepParts({ model: "gpt-5.5", provider: "pluxy/codex" }, name)).toEqual({
    model: "gpt-5.5",
    detail: "ChatGPT (Codex)",
  });
  expect(stepParts({ model: "gpt-5.5", provider: "pluxy/codex", kind: "api_key" }, name)).toEqual({
    model: "gpt-5.5",
    detail: "ChatGPT (Codex), API keys",
  });
  expect(stepParts({ model: "gpt-5.5", kind: "oauth" }, name)).toEqual({
    model: "gpt-5.5",
    detail: "subscriptions",
  });
  expect(stepParts({ model: "g", provider: "pluxy/gemini", kind: "service_account" }, name)).toEqual({
    model: "g",
    detail: "Gemini, service_account",
  });
  expect(stepParts({ model: "gpt-5.5", provider: "pluxy/codex", accounts: ["work", "home"] }, name)).toEqual({
    model: "gpt-5.5",
    detail: "ChatGPT (Codex), only Work, Home",
  });
});

test("stepParts names each account by its id alone, so a stored-name lookup never gets a list index", () => {
  const byId = (id: string, stored?: string) => stored?.trim() || id;
  expect(stepParts({ model: "gpt-5.5", accounts: ["work", "home"] }, byId)).toEqual({
    model: "gpt-5.5",
    detail: "only work, home",
  });
});

test("the fallback calls name the model as one path segment and send the steps as written", async () => {
  const calls: { method: Method; path: string; body?: unknown }[] = [];
  const host = {
    call: async (method: Method, path: string, body?: unknown) => {
      calls.push({ method, path, body });
      return { status: 200 };
    },
  } as unknown as Host;
  const a = api(host);
  await a.chains();
  await a.saveChain("models/gemini 3", [
    { model: "m" },
    { model: "n", provider: "pluxy/gemini", accounts: ["x"] },
  ]);
  await a.deleteChain("claude-opus-4-7");
  expect(calls).toEqual([
    { method: "GET", path: "/chains", body: undefined },
    {
      method: "PUT",
      path: "/chains/models%2Fgemini%203",
      body: { steps: [{ model: "m" }, { model: "n", provider: "pluxy/gemini", accounts: ["x"] }] },
    },
    { method: "DELETE", path: "/chains/claude-opus-4-7", body: undefined },
  ]);
});
