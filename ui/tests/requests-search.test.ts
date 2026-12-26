import { expect, test } from "bun:test";
import type { UsageEvent } from "../kit/api/usageEvents";
import {
  filtersOf,
  matchesSearch,
  queryOf,
  searchOf,
  wantedOf,
  withRequest,
  withSearch,
} from "../kit/pages/activity";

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

test("a computer matches its displayed name, never its hidden name or internal ID", () => {
  const remote = event({ device: "opaque-device-id", device_name: "My laptop" });
  const display = { ...shown, computer: "M***p" };
  expect(matchesSearch(remote, "m***p", display, name)).toBe(true);
  expect(matchesSearch(remote, "laptop", display, name)).toBe(false);
  expect(matchesSearch(remote, "opaque-device-id", display, name)).toBe(false);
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
  expect(withSearch("failed=1&q=boom", "")).toBe("failed=1");
  expect(searchOf(new URLSearchParams("q=boom&failed=1"))).toBe("boom");
  expect(searchOf(new URLSearchParams(""))).toBe("");
  expect(filtersOf(new URLSearchParams("q=boom"))).toEqual(filtersOf(new URLSearchParams("")));
});

test("the open request lives in the address beside the filters and the search", () => {
  const open = withRequest("failed=1&q=boom", { id: "t1", seq: 7 });
  expect(open).toBe("failed=1&q=boom&trace=t1&seq=7");
  expect(withRequest(open, { seq: 8 })).toBe("failed=1&q=boom&seq=8");
  expect(withRequest(open)).toBe("failed=1&q=boom");
  const wanted = (query: string) => wantedOf(new URLSearchParams(query));
  expect(wanted(open)).toEqual({ trace: "t1", seq: 7 });
  expect(wanted("trace=t1")).toEqual({ trace: "t1" });
  expect(wanted("seq=7")).toEqual({ trace: "", seq: 7 });
  for (const none of ["", "failed=1", "seq=", "seq=0", "seq=-1", "seq=1.5", "seq=x"])
    expect(wanted(none)).toBeUndefined();
});
