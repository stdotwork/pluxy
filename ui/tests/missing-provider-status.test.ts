import { expect, test } from "bun:test";
import type { Account } from "../kit/api";
import { accountProblems } from "../kit/pages/homeProblems";

const lent = (id: string, extension: string, source: Account["source"] = "home"): Account => ({
  id,
  source,
  state: "active",
  refreshable: false,
  extension,
  kind: "oauth",
});

const context = {
  now: Date.now(),
  running: new Set<string>(),
  packages: [{ id: "pluxy/kimi", enabled: true }],
};

test("providers a linked computer lacks are one problem, whatever number of accounts and providers", () => {
  const needs = [lent("a", "pluxy/claude"), lent("b", "pluxy/claude"), lent("c", "pluxy/codex")];
  const problems = accountProblems(needs, context);
  expect(problems.map((p) => [p.title, p.accounts.length, p.fix?.label])).toEqual([
    ["This computer lacks 2 of its home's providers", 3, "See how it goes"],
  ]);
});

test("an account of this computer, and a provider that is installed but stopped, keep their own fix", () => {
  const needs = [lent("a", "pluxy/claude", "login"), lent("b", "pluxy/kimi")];
  expect(accountProblems(needs, context).map((p) => p.status.kind)).toEqual([
    "service_stopped",
    "service_stopped",
  ]);
});
