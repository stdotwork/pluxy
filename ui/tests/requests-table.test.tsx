import { afterEach, expect, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import type { UsageEvent } from "../kit/api/usageEvents";
import { dayRuns, RequestsTable, stepKey } from "../kit/pages/requestsTable";
import { formatRange } from "../kit/time";
import { all, type FakeNode, mountIn, restoreDom } from "./fakeDom";

afterEach(restoreDom);

const NOW = Date.parse("2026-12-01T12:00:00Z");
const attr = (node: FakeNode | undefined, name: string) =>
  node?.attributes.find((a) => a.name === name)?.value;

const event = (seq: number, minutesAgo: number, more: Partial<UsageEvent> = {}): UsageEvent => ({
  seq,
  id: `trace-${seq}`,
  timestamp: new Date(NOW - minutesAgo * 60_000).toISOString(),
  model: "opus",
  key_id: "k1",
  label: "Codex",
  account: "home",
  provider: "pluxy/claude",
  account_kind: "oauth",
  failed: false,
  latency_ms: 1_000,
  tokens: { total_tokens: 100 },
  cost_usd: 0.1,
  ...more,
});

async function table(events: UsageEvent[], more: { expanded?: number; priced?: boolean } = {}) {
  const opened: [number, boolean][] = [];
  const toggled: [number, boolean][] = [];
  const tree = (events: UsageEvent[]) => (
    <RequestsTable
      days={dayRuns(events, NOW)}
      names={{ account: (id) => id }}
      priced={more.priced ?? true}
      isExpanded={(run) => run.key === more.expanded}
      keys={{ onStep: () => {}, onEnter: () => {} }}
      onOpen={(seq, open) => opened.push([seq, open])}
      onExpand={(run, open) => toggled.push([run.key, open])}
    />
  );
  const page = await mountIn(tree(events));
  const show = (events: UsageEvent[]) =>
    act(async () => render(tree(events), page.root as unknown as Element));
  const rows = () =>
    all(page.root, "tr").flatMap((tr) => {
      const part = attr(tr, "data-part");
      return part ? [{ part, text: all(tr, "td").map((td) => td.textContent), tr }] : [];
    });
  return { ...page, show, rows, opened, toggled };
}

test("a paid run marks estimates even when the newest amount came from the provider", async () => {
  const page = await table(
    [
      event(2, 0, { account_kind: "api_key", cost_source: "upstream" }),
      event(1, 1, {
        account_kind: "api_key",
        price: { model: "opus", source: "config", input: 3, output: 15 },
      }),
    ],
    { expanded: 1 },
  );
  expect(page.rows().map((row) => row.text.at(-1))).toEqual(["≈ $0.20", "$0.10", "≈ $0.10"]);
});

test("a linked estimate needs no rates and older costs have an unknown source", async () => {
  const device = { device: "studio", account_kind: "api_key" };
  const page = await table([
    event(2, 0, { ...device, cost_estimated: true }),
    event(1, 1, { ...device, model: "older" }),
  ]);
  expect(page.rows().map((row) => row.text.at(-1))).toEqual(["≈ $0.10", "? $0.10"]);
});

test("one unknown cost in a group stays distinct from provider reports", async () => {
  const paid = { account_kind: "api_key" };
  const page = await table([event(2, 0, { ...paid, cost_source: "upstream" }), event(1, 1, paid)], {
    expanded: 1,
  });
  expect(page.rows().map((row) => row.text.at(-1))).toEqual(["? $0.20", "$0.10", "? $0.10"]);
  const group = page.rows()[0];
  expect(group && attr(all(group.tr, "td").at(-1), "aria-label")).toContain("source unknown");
});

test("a group with a token total and missing costs says the cost was not recorded", async () => {
  const page = await table([
    event(2, 0, { cost_usd: undefined }),
    event(1, 1, { cost_usd: undefined, tokens: {} }),
  ]);
  const row = page.rows()[0];
  expect(row && attr(all(row.tr, "td").at(-1), "aria-label")).toContain("not recorded");
});

test("request durations round up to a whole minute without displaying 60 seconds", async () => {
  const times = [1_000, 60_000, 119_499, 119_500, 120_000];
  const page = await table(
    times.map((latency_ms, i) => event(times.length - i, i, { model: `model-${i}`, latency_ms })),
  );
  expect(page.rows().map((row) => row.text[4])).toEqual(["1.0 s", "1m 0s", "1m 59s", "2m 0s", "2m 0s"]);
});

test("a linked request still names the computer when no tool name came through", async () => {
  const page = await table([
    event(1, 0, { key_id: undefined, label: undefined, device: "opaque-id", device_name: "Study laptop" }),
  ]);
  expect(page.rows()[0]?.text[1]).toBe("Study laptop");
});

const click = (node: FakeNode | undefined) => node?.dispatchEvent(new Event("click"));

test("repeated requests are one row with a count, sums and an average; opening it lists each one", async () => {
  const events = [event(3, 0), event(2, 1), event(1, 2, { latency_ms: 4_000 })];
  const shut = await table(events);
  expect(shut.rows().map((r) => r.part)).toEqual(["request-run"]);
  const [run] = shut.rows();
  expect(run?.text.slice(1)).toEqual(["Codex", "opus×3", "home", "avg 2.0 s", "300", "$0.30"]);
  click(run && all(run.tr, "button")[0]);
  expect(shut.toggled).toEqual([[1, true]]);

  const wide = await table(events, { expanded: 1 });
  expect(wide.rows().map((r) => [r.part, r.text.at(-3)])).toEqual([
    ["request-run", "avg 2.0 s"],
    ["request-row", "1.0 s"],
    ["request-row", "1.0 s"],
    ["request-row", "4.0 s"],
  ]);
  click(wide.rows().map((r) => all(r.tr, "button")[0])[2]);
  expect(wide.opened).toEqual([[2, true]]);
});

test("a failed request says why where its figures would be, and that no account took it", async () => {
  const page = await table([
    event(1, 0, {
      failed: true,
      error_code: "rate_limit",
      status: 429,
      account: undefined,
      provider: undefined,
    }),
  ]);
  const [row] = page.rows();
  expect(row?.text.slice(1)).toEqual(["Codex", "opus", "NoneNo account took it", "Rate limited"]);
  expect(attr(row?.tr as FakeNode, "data-failed")).toBe("");
});

test("a day counts its requests, and only the failed ones when all of them failed", async () => {
  const failed = { failed: true, error_code: "rate_limit", status: 429 };
  const day = async (...events: UsageEvent[]) => {
    const page = await table(events);
    return all(page.root, "th").find((n) => attr(n, "scope") === "colgroup")?.textContent;
  };
  expect(await day(event(2, 0), event(1, 1, failed))).toBe("Today2 requests1 failed");
  expect(await day(event(2, 0, failed), event(1, 1, failed))).toBe("Today2 failed");
});

test("no Cost column while no price is known", async () => {
  const page = await table([event(1, 0, { cost_usd: undefined })], { priced: false });
  const heads = all(page.root, "th").filter((n) => attr(n, "scope") === "col");
  expect(heads.map((n) => n.textContent)).toEqual(["Time", "Tool", "Model", "Account", "Took", "Tokens"]);
});

test("a run shows its first and last minute in the reader's clock, once when they are the same", () => {
  const at = (h: number, m: number) => new Date(2026, 11, 1, h, m);
  const text = (from: Date, to: Date, locale: string) => formatRange(from, to, locale).replace(/\s/g, " ");
  expect(text(at(14, 31), at(14, 40), "en-US")).toBe("2:31 – 2:40 PM");
  expect(text(at(14, 31), at(14, 31), "en-US")).toBe("2:31 PM");
  expect(text(at(14, 31), at(14, 40), "en-GB").replaceAll(" ", "")).toBe("14:31–14:40");
});

test("the arrow keys and j and k step through the list", () => {
  expect(["ArrowDown", "j", "ArrowUp", "k", "x"].map(stepKey)).toEqual([1, 1, -1, -1, undefined]);
});

test("a row that a newer request joins keeps its button, so the keyboard stays where it was", async () => {
  const page = await table([event(1, 1)]);
  const button = () => all(page.root, "button")[0];
  const before = button();
  await page.show([event(2, 0), event(1, 1)]);
  expect(page.rows().map((r) => r.part)).toEqual(["request-run"]);
  expect(button()).toBe(before);
});
