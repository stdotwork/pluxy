import { expect, test } from "bun:test";
import type { Account, AccountCooldown, AccountHealth } from "../kit/api/accounts";
import { accountStatus } from "../kit/parts/status";

const NOW = new Date(2026, 11, 22, 9, 0).getTime();
const at = (minutes: number) => new Date(NOW + minutes * 60_000).toISOString();

const status = (health: AccountHealth, cooldowns: AccountCooldown[] = []) => {
  const a: Account = {
    id: "work",
    source: "login",
    state: "active",
    refreshable: false,
    extension: "pluxy/claude",
    kind: "oauth",
    health,
    cooldowns,
  };
  return accountStatus(a, { now: NOW });
};

const paused = (minutes: number, kind: string): AccountCooldown => ({
  scope: "model",
  model: "opus",
  kind,
  until: at(minutes),
});

test("an account that did not answer says until when it is used last", () => {
  const s = status({
    state: "ok",
    why: "it did not answer",
    source: "backoff",
    action: "wait",
    until: at(1),
  });
  expect(s.kind).toBe("serving");
  expect(s.sentence).toMatch(
    /^Claude did not answer in time\. Until .+ pluxy uses this account only when no other can take a request\.$/,
  );
  expect(s.fix).toMatchObject({ run: "clearCooldown" });
});

test("while one request tries an account that did not answer, it says so", () => {
  const s = status({ state: "ok", why: "it did not answer", source: "backoff", action: "wait" });
  expect(s.sentence).toBe(
    "Claude did not answer in time. pluxy is trying it with one request, and the others go elsewhere.",
  );
});

test("a model at its own limit is shown with its reset, not with pluxy's next try", () => {
  const health = {
    state: "ok",
    model: "opus",
    why: "model opus: its limit",
    source: "provider",
    action: "wait",
    until: at(6 * 24 * 60),
  };
  for (const cooldowns of [[], [paused(0.05, "rate_limit")]]) {
    const s = status(health, cooldowns);
    expect(s.kind).toBe("serving");
    expect(s.until).toBe(NOW + 6 * 24 * 3_600_000);
    expect(s.sentence).toMatch(
      /^opus has used up its own limit, which resets .+\. Its other models still work\.$/,
    );
  }
});

test("a model the account lacks reads as paused until pluxy asks again", () => {
  const s = status(
    {
      state: "ok",
      model: "opus",
      why: "model opus: no such model",
      source: "backoff",
      action: "wait",
      until: at(720),
    },
    [paused(720, "cooldown")],
  );
  expect(s.sentence).toMatch(/^opus is paused until .+\. Its other models still work\.$/);
});

test("a reset that has passed, or refusals so far, say nothing", () => {
  expect(status({ state: "ok", model: "opus", why: "x", action: "wait", until: at(-1) }).sentence).toBe(
    undefined,
  );
  expect(status({ state: "ok" }).sentence).toBe(undefined);
});
