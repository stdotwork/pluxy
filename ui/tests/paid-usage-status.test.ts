import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import type { Account } from "../kit/api";
import { accountStatus } from "../kit/parts/status";

const coreAction = () => {
  const go = readFileSync(join(import.meta.dir, "../../internal/route/takeout.go"), "utf8");
  return go.match(/ActionAllowPaid\s*=\s*"(\w+)"/)?.[1];
};

const held = (action?: string): Account => ({
  id: "cx",
  source: "login",
  state: "active",
  refreshable: false,
  extension: "pluxy/codex",
  kind: "oauth",
  health: { state: "exhausted", until: new Date(Date.now() + 2 * 3_600_000).toISOString(), action },
});

test("an account held back so it does not spend paid usage says so, and how to allow it", () => {
  const action = coreAction();
  expect(action).toBe("allow_paid_usage");
  const s = accountStatus(held(action), { now: Date.now() });
  expect(s.kind).toBe("paid_usage");
  expect(s.group).toBe("waiting");
  expect(s.word).toBe("Held: would cost money");
  expect(s.sentence).toContain("would bill more requests to its paid usage");
  expect(s.sentence).toContain("Use paid extra usage when the plan runs out");
  expect(s.fix).toEqual({ kind: "link", label: "See what to do", href: "#/accounts/cx", primary: false });
});

test("a used-up limit with nothing to pay for stays a used-up limit", () => {
  expect(accountStatus(held(), { now: Date.now() }).kind).toBe("exhausted");
});

test("a held account with one model cooling down still says it is held", () => {
  const later = new Date(Date.now() + 600_000).toISOString();
  const a = {
    ...held(coreAction()),
    cooldowns: [{ scope: "model", model: "m", kind: "rate_limit", until: later }],
  };
  expect(accountStatus(a, { now: Date.now() }).kind).toBe("paid_usage");
});
