import { expect, test } from "bun:test";
import type { UsageEvent } from "../kit/api/usageEvents";
import { filtersOf, matchesSearch, queryOf, searchOf, withSearch } from "../kit/pages/activity";

const event = (more: Partial<UsageEvent> = {}): UsageEvent => ({
  seq: 1,
  id: "20261201030000-aaaabbbbccccdddd",
  timestamp: "2026-12-01T03:00:00Z",
  endpoint: "/v1/chat/completions",
  model: "claude-sonnet",
  provider: "pluxy/claude",
  account: "work",
  failed: false,
  latency_ms: 10,
  tokens: {},
  ...more,
});

const shown = { model: "claude-sonnet", account: "Work account", source: "Zed" };
const name = (extension: string) => (extension === "pluxy/claude" ? "Claude" : extension);
const find = (search: string, e = event()) => matchesSearch(e, search, shown, name);

test("a search matches the model, account, tool, provider, endpoint and trace ID a row carries, in any case", () => {
  for (const word of ["sonnet", "WORK ACCOUNT", "zed", "claude", "chat/completions", "aaaabbbb"])
    expect(find(word)).toBe(true);
  expect(find("gemini")).toBe(false);
});

test("every word must match, in any order, and an empty search matches everything", () => {
  expect(find("zed sonnet")).toBe(true);
  expect(find("zed gemini")).toBe(false);
  expect(find("   ")).toBe(true);
});

test("a failed request matches its error text and code, and a good one does not", () => {
  const failed = event({ failed: true, error_code: "rate_limited", status: 429 });
  expect(find("rate", failed)).toBe(true);
  expect(find("429", failed)).toBe(true);
  expect(find("rate", event())).toBe(false);
});

test("the search lives in the address next to the filters, and leaving it out leaves them alone", () => {
  const filters = filtersOf(new URLSearchParams("failed=1&model=m"));
  expect(withSearch(queryOf(filters), "boom")).toBe("failed=1&model=m&q=boom");
  expect(withSearch(queryOf(filters), "  ")).toBe("failed=1&model=m");
  expect(searchOf(new URLSearchParams("q=boom&failed=1"))).toBe("boom");
  expect(searchOf(new URLSearchParams(""))).toBe("");
  expect(filtersOf(new URLSearchParams("q=boom"))).toEqual(filtersOf(new URLSearchParams("")));
});
