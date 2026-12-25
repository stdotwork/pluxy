import { expect, test } from "bun:test";
import type { UsageGroup, UsageSummary } from "../kit/api/usage";
import type { UsageEvent } from "../kit/api/usageEvents";
import { localDays } from "../kit/pages/activity";
import { costTile } from "../kit/pages/requestPane";
import { reasonCounts } from "../kit/pages/requests";
import { remainderOf } from "../kit/pages/usage";
import { barFigures } from "../kit/pages/usageChart";
import { exactMoney, money, priceLine, priceText, requestCost } from "../kit/parts/cost";
import { failureGroupCodes, failureGroupOf, failureReason, failureWord } from "../kit/states";

test("money shows cents, and two significant digits only below a cent", () => {
  expect(money(0)).toBe("$0.00");
  expect(money(0.000043)).toBe("<$0.0001");
  expect(money(0.0001)).toBe("$0.0001");
  expect(money(0.012345)).toBe("$0.01");
  expect(money(0.0042)).toBe("$0.0042");
  expect(money(1234.5)).toBe("$1,234.50");
  expect(money(0.5)).toBe("$0.50");
  expect(money(2.175912775)).toBe("$2.18");
  for (const near of [0.996, 0.999]) expect(money(near)).toBe("$1.00");
  expect(exactMoney(0.000123456)).toBe("$0.000123456");
});

test("a request's cost says whether a key was charged, a subscription was used, or no price is known", () => {
  expect(requestCost({ cost_usd: 0.02, account_kind: "api_key" })).toEqual({ kind: "charged", usd: 0.02 });
  expect(requestCost({ cost_usd: 0.02 })).toEqual({ kind: "charged", usd: 0.02 });
  expect(requestCost({ cost_usd: 0.02, account_kind: "oauth" })).toEqual({ kind: "subscription", usd: 0.02 });
  expect(requestCost({ cost_missing: "no_price", account_kind: "oauth" })).toEqual({ kind: "unpriced" });
  expect(requestCost({ cost_missing: "no_tokens" })).toEqual({ kind: "none" });
  expect(requestCost({})).toEqual({ kind: "none" });
});

test("the price line names the rates per million tokens, the long-prompt tier and the source", () => {
  expect(priceText({ model: "m", source: "models.dev", input: 3, output: 15 })).toBe(
    "$3.00 in · $15.00 out per million tokens, from models.dev",
  );
  expect(
    priceText({
      model: "m",
      source: "models.dev",
      input: 6,
      output: 22.5,
      cache_read: 0.6,
      above_tokens: 200000,
    }),
  ).toBe(
    "$6.00 in · $22.50 out · $0.60 cached per million tokens, the rate for prompts over 200,000 tokens, from models.dev",
  );
});

const failed = (error_code: string, extra: Partial<UsageEvent> = {}): UsageEvent => ({
  seq: 0,
  timestamp: "2026-12-01T00:00:00Z",
  model: "m",
  failed: true,
  error_code,
  latency_ms: 1,
  tokens: {},
  ...extra,
});

test("failure reasons group error codes the way their words do, and count each group", () => {
  expect(failureGroupOf("permission")).toBe("auth");
  expect(failureGroupOf("toString")).toBeUndefined();
  expect(failureGroupCodes("auth")).toEqual(["auth", "permission"]);
  expect(failureReason(failed("auth"))).toBe("keyRefused");
  expect(failureReason(failed("auth", { account: "a" }))).toBe("auth");
  expect(failureWord(failed("upstream", { status: 529, account: "a" }))).toBe("Overloaded");
  const out = (...states: string[]) => ({ left_out: states.map((state) => ({ account: state, state })) });
  expect(failureWord(failed("unavailable", out("needs_login", "disabled", "other_pool")))).toBe(
    "Needs sign-in",
  );
  expect(failureWord(failed("unavailable", out("needs_login", "cooling")))).toBe("Provider unavailable");
  expect(failureWord(failed("unavailable", out("disabled")))).toBe("Provider unavailable");
  expect(failureWord(failed("unavailable", { ...out("needs_login"), account: "a" }))).toBe(
    "Provider unavailable",
  );
  expect(failureWord(failed("pkg_custom", { status: 418 }))).toBe("Failed 418");
  expect(
    reasonCounts([
      failed("rate_limit"),
      failed("auth"),
      failed("permission"),
      failed("rate_limit"),
      failed("rate_limit"),
      failed("pkg_custom"),
      { ...failed("quota"), failed: false },
    ]),
  ).toEqual([
    { group: "rate_limit", count: 3 },
    { group: "auth", count: 2 },
  ]);
});

test("the breakdown's last row holds the requests no group names, so the rows add up to the total", () => {
  const group = (
    name: string,
    requests: number,
    failed: number,
    tokens: number,
    cost: number,
  ): UsageGroup => ({
    name,
    total_requests: requests,
    success_count: requests - failed,
    failure_count: failed,
    success_rate: 0,
    tokens: {
      input_tokens: 0,
      output_tokens: 0,
      reasoning_tokens: 0,
      cached_tokens: 0,
      cache_creation_tokens: 0,
      total_tokens: tokens,
    },
    cost_usd: cost,
    subscription_cost_usd: 0,
  });
  const summary = (requests: number): UsageSummary => ({
    ...group("", requests, 5, 1000, 0.3),
    enabled: true,
    models: [],
    providers: [],
    accounts: [],
    keys: [],
    bucket_seconds: 3600,
    series: [],
  });
  const rest = remainderOf(summary(30), [group("a", 20, 3, 700, 0.1), group("b", 6, 1, 200, 0.05)]);
  expect(rest?.total_requests).toBe(4);
  expect(rest?.failure_count).toBe(1);
  expect(rest?.tokens?.total_tokens).toBe(100);
  expect(rest?.cost_usd).toBe(0.15);
  expect(
    remainderOf(summary(26), [group("a", 20, 3, 700, 0.1), group("b", 6, 1, 200, 0.05)]),
  ).toBeUndefined();
});

test("the price line names cache-write and thinking rates when the price has them", () => {
  expect(
    priceText({ model: "m", source: "models.dev", input: 3, output: 15, cache_write: 3.75, reasoning: 60 }),
  ).toBe("$3.00 in · $15.00 out · $3.75 cache writes · $60.00 thinking per million tokens, from models.dev");
});

test("a request with tokens but no recorded cost does not say no tokens were used", () => {
  const old = { account: "a", tokens: { input_tokens: 100, output_tokens: 50 } } as UsageEvent;
  expect(costTile(old).sub).toBe("pluxy did not record a cost for this request");
  const empty = { account: "a", cost_missing: "no_tokens", tokens: {} } as UsageEvent;
  expect(costTile(empty).sub).toBe("no tokens were used");
});

test("a spend bar in a range with no known price says so instead of $0.00", () => {
  const bar = { start: new Date(2026, 11, 3), requests: 4, failed: 0, tokens: 400, cost: 0, subscription: 0 };
  expect(barFigures(bar, "day", "spend", true)).toMatch(/: no price$/);
  expect(barFigures(bar, "day", "spend")).toMatch(/: \$0\.00 paid on API keys/);
});

test("an hourly bucket that starts before the first local day counts in that day", () => {
  const now = new Date(2026, 11, 3, 12);
  const firstDay = new Date(2026, 10, 26);
  const bucket = {
    start: new Date(firstDay.getTime() - 30 * 60_000).toISOString(),
    requests: 2,
    failure_count: 0,
    total_tokens: 10,
    cost_usd: 5,
    subscription_cost_usd: 1,
  };
  const bars = localDays([bucket], 7, now);
  expect(bars[0]?.start.getTime()).toBe(firstDay.getTime());
  expect(bars[0]?.cost).toBe(5);
  expect(bars[0]?.requests).toBe(2);
});

test("a request costed by the upstream's own figure says so where a price would be", () => {
  expect(priceLine({ cost_source: "upstream" })).toBe("the cost the upstream reported");
  expect(priceLine({ price: { model: "m", source: "config", input: 2, output: 8 } })).toBe(
    "$2.00 in · $8.00 out per million tokens, from config",
  );
  expect(priceLine({})).toBeUndefined();
});
