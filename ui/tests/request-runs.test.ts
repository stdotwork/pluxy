import { expect, test } from "bun:test";
import type { UsageEvent } from "../kit/api/usageEvents";
import { figuresFor, RUN_GAP_MS, runsOf } from "../kit/pages/requestRuns";

const NOW = Date.parse("2026-12-01T12:00:00Z");

const event = (seq: number, minutesAgo: number, more: Partial<UsageEvent> = {}): UsageEvent => ({
  seq,
  timestamp: new Date(NOW - minutesAgo * 60_000).toISOString(),
  model: "opus",
  key_id: "k1",
  account: "home",
  provider: "pluxy/claude",
  failed: false,
  latency_ms: 1,
  tokens: {},
  ...more,
});

const shape = (events: UsageEvent[]) => runsOf(events).map((r) => r.events.map((e) => e.seq));

test("requests from one tool for one model on one account are one run, also when others come between", () => {
  const small = { model: "haiku" };
  expect(shape([event(9, 0), event(8, 1, small), event(7, 2), event(6, 3, small), event(5, 4)])).toEqual([
    [9, 7, 5],
    [8, 6],
  ]);
});

test("a run ends after a pause", () => {
  const gap = RUN_GAP_MS / 60_000;
  expect(shape([event(9, 0), event(8, gap), event(7, 2 * gap + 1)])).toEqual([[9, 8], [7]]);
});

test("another account, tool or outcome is another run", () => {
  expect(
    shape([
      event(9, 0),
      event(8, 1, { account: "work" }),
      event(7, 1, { key_id: "k2" }),
      event(6, 1, { failed: true, error_code: "rate_limit", status: 429 }),
      event(5, 1, { failed: true, error_code: "upstream", status: 502 }),
      event(4, 1, {
        tried: [
          { account: "work", provider: "pluxy/claude", result: "rate_limit" },
          { account: "home", provider: "pluxy/claude", result: "ok" },
        ],
      }),
      event(3, 2, { failed: true, error_code: "rate_limit", status: 429 }),
    ]),
  ).toEqual([[9], [8], [7], [6, 3], [5], [4]]);
});

test("a run keeps its key when a newer request joins it", () => {
  const before = runsOf([event(8, 1), event(7, 2)]);
  const after = runsOf([event(9, 0), event(8, 1), event(7, 2)]);
  expect(after[0]?.key).toBe(before[0]?.key ?? -1);
  expect([after[0]?.newest.seq, after[0]?.oldest.seq]).toEqual([9, 7]);
});

test("a run adds up tokens and costs and averages how long each request took", () => {
  const paid = { account_kind: "api_key" as const };
  const figures = figuresFor([
    event(3, 0, { ...paid, latency_ms: 100, tokens: { total_tokens: 10 }, cost_usd: 0.25 }),
    event(2, 1, { ...paid, latency_ms: 300, tokens: { total_tokens: 5 }, cost_usd: 0.5 }),
    event(1, 2, { ...paid, latency_ms: 200 }),
  ]);
  expect(figures).toEqual({ took: 200, tokens: 15, cost: { kind: "charged", usd: 0.75 } });
});

test("a run with no known price or tokens says so instead of showing zero", () => {
  expect(figuresFor([event(2, 0), event(1, 1, { cost_missing: "no_price" })])).toEqual({
    took: 1,
    tokens: undefined,
    cost: { kind: "unpriced" },
  });
  expect(figuresFor([event(1, 0)]).cost).toEqual({ kind: "none" });
});
