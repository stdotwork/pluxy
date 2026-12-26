import { expect, test } from "bun:test";
import type { Account } from "../kit/api";
import { groupedIds, sharedProblems, thingsNeeding } from "../kit/parts/problems";
import { accountStatus } from "../kit/parts/status";

const now = Date.UTC(2026, 11, 25, 12);
const packages = [{ id: "pluxy/codex", enabled: false, kinds: ["provider"] }];

const line = (id: string, extension: string, health?: Account["health"]) => {
  const account: Account = { id, source: "login", state: "active", refreshable: false, extension, health };
  return { account, name: id, status: accountStatus(account, { now, packages }) };
};
const missing = (id: string, extension: string) =>
  line(id, extension, { state: "no_provider", action: "install_extension" });
const paused = (id: string, extension: string) => {
  const account: Account = {
    id,
    source: "login",
    state: "active",
    refreshable: false,
    extension,
    cooldowns: [{ scope: "provider", kind: "overloaded", until: new Date(now + 240_000).toISOString() }],
  };
  return { account, name: id, status: accountStatus(account, { now, packages: [] }) };
};

test("accounts stopped by one cause make one problem, however many providers it covers", () => {
  const lines = [
    missing("a", "pluxy/claude"),
    missing("b", "pluxy/gemini"),
    missing("c", "pluxy/claude"),
    line("fine", "pluxy/claude", { state: "ok" }),
  ];
  const problems = sharedProblems(lines);
  expect(problems.map((p) => [p.cause, p.lines.length, p.extensions])).toEqual([
    ["missing", 3, ["pluxy/claude", "pluxy/gemini"]],
  ]);
  expect([...groupedIds(problems)]).toEqual(["a", "b", "c"]);
});

test("a cause that holds back one account stays on its row", () => {
  expect(sharedProblems([missing("a", "pluxy/claude"), paused("b", "pluxy/gemini")])).toEqual([]);
});

test("a provider that keeps failing is its own problem, apart from another that fails too", () => {
  const lines = ["a", "b"].flatMap((id) => [
    paused(`${id}1`, "pluxy/claude"),
    paused(`${id}2`, "pluxy/gemini"),
  ]);
  expect(sharedProblems(lines).map((p) => [p.cause, p.extensions])).toEqual([
    ["paused", ["pluxy/claude"]],
    ["paused", ["pluxy/gemini"]],
  ]);
});

test("the badge counts one missing service once, and each ended sign-in by itself", () => {
  const signIn = (id: string) => line(id, "pluxy/claude", { state: "needs_login" });
  expect(
    thingsNeeding([
      missing("a", "pluxy/claude"),
      missing("b", "pluxy/gemini"),
      signIn("c"),
      signIn("d"),
      line("fine", "pluxy/claude", { state: "ok" }),
    ]),
  ).toBe(3);
});

test("a provider turned off here can be turned on here, and one your home turned off cannot", () => {
  const off = line("a", "pluxy/codex", { state: "no_provider" }).status;
  expect([off.shared, off.fix?.kind === "run" && off.fix.run]).toEqual(["off", "enableService"]);
  const account = line("a", "pluxy/codex", { state: "no_provider" }).account;
  const atHome = accountStatus(account, {
    now,
    packages: [{ id: "pluxy/codex", enabled: false, kinds: ["provider"], home: "example-home" }],
  });
  expect([atHome.shared, atHome.fix]).toEqual(["off_at_home", undefined]);
});

test("pluxy installing a provider by itself asks nothing of the person", () => {
  const { status } = line("a", "pluxy/claude", { state: "no_provider", action: "wait" });
  expect([status.kind, status.group, status.fix]).toEqual(["service_installing", "waiting", undefined]);
});
