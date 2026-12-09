import { expect, test } from "bun:test";
import type { Account, Chain } from "../kit/api";
import { accountStatus } from "../kit/parts/status";

const account = (id: string, extension: string, kind: string): Account => ({
  id,
  source: "login",
  state: "active",
  refreshable: false,
  extension,
  kind,
});

const aside = (a: Account, chains: Chain[]) =>
  accountStatus(a, { now: Date.now(), servingKind: "oauth", chains });

const chain = (...steps: Chain["steps"]): Chain[] => [{ name: "claude-sonnet-4-6", steps }];

test("a key kept aside is told it is in a fallback when a step names its kind on its provider", () => {
  const claudeKey = account("ck", "pluxy/claude", "api_key");
  const s = aside(
    claudeKey,
    chain({ model: "claude-sonnet-4-6", provider: "pluxy/claude", kind: "api_key" }),
  );
  expect(s.kind).toBe("kept_aside");
  expect(s.chain).toBe("claude-sonnet-4-6");
  expect(s.sentence).toContain("Your fallback for claude-sonnet-4-6 uses it.");
});

test("a step naming a kind alone, or another provider's kind, does not claim an account of another provider", () => {
  const codexKey = account("xk", "pluxy/codex", "api_key");
  for (const steps of [
    chain({ model: "claude-sonnet-4-6", kind: "api_key" }),
    chain({ model: "claude-sonnet-4-6", provider: "pluxy/claude", kind: "api_key" }),
    chain({ model: "claude-sonnet-4-6", provider: "pluxy/codex", kind: "oauth" }),
  ]) {
    const s = aside(codexKey, steps);
    expect(s.kind).toBe("kept_aside");
    expect(s.chain).toBeUndefined();
    expect(s.sentence).not.toContain("Your fallback");
  }
});

test("a step naming accounts claims exactly those, by ID or public ID", () => {
  const claudeKey = { ...account("ck", "pluxy/claude", "api_key"), public_id: "acct-ck" };
  expect(aside(claudeKey, chain({ model: "m", accounts: ["acct-ck"] })).chain).toBe("claude-sonnet-4-6");
  expect(aside(claudeKey, chain({ model: "m", accounts: ["other"] })).chain).toBeUndefined();
});
