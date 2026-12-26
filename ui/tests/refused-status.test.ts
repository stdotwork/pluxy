import { expect, test } from "bun:test";
import type { Account } from "../kit/api/accounts";
import { accountStatus } from "../kit/parts/status";
import { failureGroupOf, failureGroupWord } from "../kit/states";

const NOW = new Date(2026, 11, 22, 9, 0).getTime();
const at = (minutes: number) => new Date(NOW + minutes * 60_000).toISOString();

const status = (more: Partial<Account>) =>
  accountStatus(
    {
      id: "work",
      source: "login",
      state: "active",
      refreshable: false,
      extension: "pluxy/claude",
      kind: "api_key",
      cooldowns: [],
      ...more,
    },
    { now: NOW },
  );

const failures = (count: number, said: string) => ({
  count,
  since: at(-5),
  last: at(-1),
  code: "permission",
  said,
});

test("an account whose last request was refused says what the provider said", () => {
  const s = status({ health: { state: "ok", failures: failures(1, "Your credit balance is too low") } });
  expect(s.kind).toBe("serving");
  expect(s.sentence).toBe("Claude refused its last request: Your credit balance is too low.");
});

test("an account taken out says why", () => {
  const s = status({
    health: { state: "banned", failures: failures(3, "This organization has been disabled.") },
  });
  expect(s.word).toBe("Refused");
  expect(s.sentence).toStartWith(
    "Claude says: This organization has been disabled. It was refused 3 times in a row.",
  );
});

test("an account out of credit is not waiting for a reset", () => {
  const health = { state: "cooling", source: "backoff", until: at(1) };
  const last_error = { code: "quota", scope: "credential", message: "Your prepayment credits are depleted." };
  const cooldowns = [{ scope: "account", kind: "quota", until: at(1) }];
  const s = status({ health, last_error, cooldowns });
  expect(s.word).toBe("Out of credit");
  expect(s.sentence).toBe("Claude says: Your prepayment credits are depleted.");
  const between = status({ health: { state: "ok" }, last_error });
  expect(between.sentence).toBe("Claude refused its last request: Your prepayment credits are depleted.");
  expect(status({ health: { ...health, source: "provider" }, last_error, cooldowns }).word).toBe(
    "Limit used up",
  );
});

test("a refused account is not called a refused sign-in", () => {
  const group = failureGroupOf("permission");
  expect(group && failureGroupWord(group)).toBe("Account refused");
});

test("a model the provider refuses says why", () => {
  const error = { code: "permission", message: "The free tier does not include opus" };
  const s = status({
    health: { state: "ok" },
    cooldowns: [{ scope: "model", model: "opus", kind: "cooldown", until: at(30), error }],
  });
  expect(s.sentence).toBe(
    "Claude refuses opus: The free tier does not include opus. Its other models still work.",
  );
});
