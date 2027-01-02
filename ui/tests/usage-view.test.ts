import { afterEach, expect, test } from "bun:test";
import { h } from "preact";
import { renderToString } from "preact-render-to-string";
import type { UsageBucket, UsageClockHour, UsageEvent, UsageGroup, UsageSummary } from "../kit/api";
import { coreFilters, filtersOf, NO_FILTERS, queryOf, windowName } from "../kit/pages/activity";
import { chartView } from "../kit/pages/requestsChart";
import { matchesFilters } from "../kit/pages/requestsLive";
import { UsageMovers, UsagePaid, UsageWeek } from "../kit/pages/usageCards";
import { delayedComputers } from "../kit/pages/usageComputers";
import { namesOf } from "../kit/pages/usageNames";
import { dayNotice } from "../kit/pages/usageRead";
import {
  addressOf,
  chartOf,
  columnFilters,
  columnWindow,
  comparable,
  computerByKey,
  costDriver,
  hourName,
  movedBy,
  moversOf,
  queriesOf,
  spanOf,
  viewOf,
  weekOf,
  withPick,
  yesterdayCosts,
} from "../kit/pages/usageView";
import { formatTime, hourRange } from "../kit/time";
import { all, button, mountIn, restoreDom, settle } from "./fakeDom";

const zone = process.env.TZ;
afterEach(() => {
  if (zone === undefined) delete process.env.TZ;
  else process.env.TZ = zone;
});
const inZone = (name: string) => {
  process.env.TZ = name;
};

const bucket = (start: string, requests: number, more: Partial<UsageBucket> = {}): UsageBucket => ({
  start,
  requests,
  failure_count: 0,
  total_tokens: requests * 10,
  ...more,
});
const hourOf = (weekday: number, hour: number, requests: number): UsageClockHour => ({
  weekday,
  hour,
  requests,
  failure_count: 0,
  total_tokens: 0,
  cost_usd: 0,
  subscription_cost_usd: 0,
});
const group = (name: string, requests: number): UsageGroup => ({
  name,
  total_requests: requests,
  success_count: requests,
  failure_count: 0,
  success_rate: 1,
});
const summary = (fields: Partial<UsageSummary> = {}): UsageSummary => ({
  enabled: true,
  total_requests: 0,
  success_count: 0,
  failure_count: 0,
  success_rate: 1,
  average_latency_ms: 0,
  tokens: {
    input_tokens: 0,
    output_tokens: 0,
    reasoning_tokens: 0,
    cached_tokens: 0,
    cache_creation_tokens: 0,
    total_tokens: 0,
  },
  models: [],
  providers: [],
  accounts: [],
  keys: [],
  bucket_seconds: 86_400,
  series: [],
  ...fields,
});

const now = new Date(2026, 11, 25, 9, 30);
const view = (query: string) => viewOf(new URLSearchParams(query), now);

test("what Usage shows is in its address, and only what differs from the usual", () => {
  expect(addressOf(view(""))).toBe("");
  for (const query of [
    "range=30d&by=model&show=tokens&account=acc_a",
    "day=2026-12-20",
    "range=day",
    "range=90d&show=inPlan&key=k1&device=dev",
  ])
    expect(addressOf(view(query))).toBe(query);
  expect(addressOf(view("range=1y&by=mood&show=fun&day=2027-01-01"))).toBe("");
  expect(addressOf(view("day=2026-12-25"))).toBe("range=day");
});

test("picking one row filters by it and breaks the rest down by something else", () => {
  const picked = withPick(view("range=30d"), "key", "k1");
  expect(picked).toMatchObject({ by: "account", picks: { key: "k1" } });
  expect(withPick(view("by=model"), "key", "k1").by).toBe("model");
  expect(withPick(picked, "key").by).toBe("account");
});

test("only offline computers that could affect this period and these filters have a delay notice", () => {
  inZone("UTC");
  const seen = "2026-12-21T00:00:00Z";
  const desk = {
    id: "d",
    name: "Desk",
    match: "one-two-three",
    linked_at: seen,
    online: false,
    last_seen: seen,
  };
  const devices = [
    desk,
    { ...desk, id: "s", name: "Server", last_seen: "2026-12-20T23:59:59Z" },
    { ...desk, id: "m", name: "Mini", online: true },
    { ...desk, id: "n", name: "New", last_seen: undefined },
    { ...desk, id: "b", name: "Backup", last_seen: "unknown" },
  ];
  const delayed = (query: string) => {
    const selected = view(query);
    return delayedComputers(devices, {
      key: query,
      view: selected,
      span: spanOf(selected, now),
      now: summary({ devices: [group("d", 3)] }),
    }).map((d) => d.id);
  };
  expect(delayed("day=2026-12-19")).toEqual([]);
  expect(delayed("day=2026-12-20")).toEqual(["s"]);
  expect(delayed("day=2026-12-22")).toEqual(["d", "s"]);
  expect(delayed("device=s")).toEqual(["s"]);
  expect(delayed("device=m")).toEqual([]);
  for (const filter of ["key", "account", "model", "provider"])
    expect(delayed(`${filter}=chosen`)).toEqual(["d"]);
});

test("a day has 24 hours, 23 or 25 where the clocks change, and today is compared up to this time", () => {
  inZone("Europe/London");
  const at = new Date("2026-12-25T09:30:00Z");
  expect(spanOf({ range: "day", day: "2026-12-20" }, at).starts).toHaveLength(24);
  expect(spanOf({ range: "day", day: "2026-03-29" }, at).starts).toHaveLength(23);
  expect(spanOf({ range: "day", day: "2026-10-25" }, at).starts).toHaveLength(25);
  const today = spanOf({ range: "day" }, at);
  expect(today.until).toBeUndefined();
  expect(today.before.since.toISOString()).toBe("2026-12-24T00:00:00.000Z");
  expect(today.before.until.toISOString()).toBe("2026-12-24T09:30:00.000Z");
});

test("longer charts start at local midnight, even partway through a UTC hour", () => {
  inZone("Australia/Sydney");
  const sydney = spanOf({ range: "30d" }, new Date("2026-11-25T23:00:00Z"));
  expect(sydney.starts).toHaveLength(30);
  expect(dayNotice({ key: "", view: view("range=30d"), span: sydney, now: summary() })).toBeUndefined();
  expect(sydney.starts[29]?.toISOString()).toBe("2026-11-25T13:00:00.000Z");
  expect(sydney.starts[0]?.toISOString()).toBe("2026-10-27T13:00:00.000Z");
  inZone("Asia/Kolkata");
  const india = spanOf({ range: "7d" }, new Date("2026-12-25T09:30:00Z"));
  expect(india.starts[0]?.toISOString()).toBe("2026-12-18T18:30:00.000Z");
  expect(india.since.toISOString()).toBe("2026-12-18T18:30:00.000Z");
});

test("a period is compared with the same weekdays before it", () => {
  for (const range of ["7d", "30d", "90d"] as const) {
    const span = spanOf({ range }, now);
    expect(span.back % 7).toBe(0);
    expect(span.back).toBeGreaterThanOrEqual(span.starts.length);
    expect(span.before.since.getDay()).toBe(span.starts[0]?.getDay() ?? -1);
  }
});

test("one read asks for the days, the split and the week; the period before asks for days alone", () => {
  const v = view("range=30d&by=model&account=acc_a");
  const { now: main, before } = queriesOf(v, spanOf(v, now));
  const q = new URLSearchParams(main);
  expect([q.get("split"), q.get("clock"), q.get("bucket"), q.get("account")]).toEqual([
    "model",
    "true",
    "24h",
    "acc_a",
  ]);
  expect(q.get("day_basis")).toBe("local");
  expect(new URLSearchParams(before).get("day_basis")).toBe("local");
  expect(new URLSearchParams(before).has("split")).toBe(false);
  expect(new URLSearchParams(before).get("account")).toBe("acc_a");
  expect(q.has("groups")).toBe(false);
  expect(new URLSearchParams(before).has("groups")).toBe(false);
  const requests = new URLSearchParams(queriesOf(v, spanOf(v, now), false).now);
  expect(requests.get("groups")).toBe("false");
  expect(requests.has("split")).toBe(false);
  expect(requests.get("account")).toBe("acc_a");
  expect(requests.get("day_basis")).toBe("local");
  const day = view("day=2026-12-20");
  for (const query of Object.values(queriesOf(day, spanOf(day, now)))) {
    const hourly = new URLSearchParams(query);
    expect(hourly.get("bucket")).toBe("1h");
    expect(hourly.has("day_basis")).toBe(false);
  }
});

test("daily links use the grouping core returned, including when an older core omits it", () => {
  for (const [name, minutes] of [
    ["Asia/Kolkata", 30],
    ["Asia/Kathmandu", 45],
  ] as const) {
    inZone(name);
    const at = new Date(2026, 11, 25, 12);
    for (const range of ["7d", "30d", "90d"] as const) {
      const v = viewOf(new URLSearchParams({ range, show: "failed", key: "k1" }), at);
      const span = spanOf(v, at);
      const read = { key: "", view: v, span };
      const first = formatTime(new Date(2026, 11, 24, 0, minutes), "clock");
      expect(dayNotice({ ...read, now: summary() })).toContain(first);
      expect(dayNotice({ ...read, now: summary({ day_basis: "local" }) })).toBeUndefined();
      const end = span.starts.length - 1;
      const query = queriesOf(v, span);
      expect(columnFilters(v, span, 0).since).toBe(new URLSearchParams(query.now).get("since") ?? "");
      expect(new URLSearchParams(query.now).has("until")).toBe(false);
      expect(new URLSearchParams(query.before).get("since")).toBe(
        new Date(2026, 11, 25 - end - span.back).toISOString().replace(".000Z", "Z"),
      );
      for (const basis of ["local", "approximate"] as const) {
        const bounds = {
          since: new Date(2026, 11, 24).toISOString().replace(".000Z", "Z"),
          until: new Date(2026, 11, 25).toISOString().replace(".000Z", "Z"),
        };
        const day = columnWindow(span, end - 1, basis);
        expect(day).toEqual(bounds);
        expect(chartView({ ...NO_FILTERS, ...day }, "", at)).toMatchObject({
          range: "day",
          day: "2026-12-24",
        });
        expect(columnFilters(v, span, end - 1, basis)).toMatchObject({ ...bounds, key: "k1", failed: true });
      }
      const yesterday = columnFilters(v, span, end - 1);
      expect(yesterday).toMatchObject({
        key: "k1",
        failed: true,
        since: "2026-12-23T19:00:00Z",
        until: "2026-12-24T19:00:00Z",
      });
      expect(columnFilters(v, span, end).since).toBe(yesterday.until);
      expect(columnWindow(span, end - 1)).toEqual({ since: yesterday.since, until: yesterday.until });
      const legacy = { ...NO_FILTERS, ...yesterday };
      expect(chartView(legacy, "", at).range).toBe("7d");
      const chip = windowName(legacy, at.getTime());
      expect(chip).toContain("Dec 24");
      expect(chip).toContain("Dec 25");
      expect(chip).toContain(first);
      const start = new Date(2026, 11, 24).toISOString();
      const was = new Date(2026, 11, 24 - span.back).toISOString();
      const chart = chartOf(
        summary({ series: [bucket(start, 3)], split: [{ name: "m", series: [bucket(start, 3)] }] }),
        summary({ series: [bucket(was, 4)] }),
        span,
        "requests",
      );
      expect(chart.series[0]?.values[end - 1]).toBe(3);
      expect(chart.before[end - 1]).toBe(4);
    }
  }
});

test("the notice covers approximate totals in either visible period", () => {
  inZone("Asia/Kathmandu");
  const v = view("");
  const span = spanOf(v, now);
  const read = { key: "", view: v, span };
  const before = summary({ day_basis: "approximate" });
  expect(dayNotice({ ...read, now: before })).toContain("approximate");
  const exact = summary({ day_basis: "local" });
  expect(dayNotice({ ...read, now: exact, before })).toBeUndefined();
  const compared = summary({ day_basis: "local", kept_since: span.before.since.toISOString() });
  expect(dayNotice({ ...read, now: compared, before })).toContain("approximate");
  const day = view("range=day");
  expect(dayNotice({ ...read, view: day, span: spanOf(day, now), now: summary() })).toContain(
    "hourly totals",
  );
});

test("the two edges of a day follow different offsets when clocks move by half an hour", () => {
  inZone("Australia/Lord_Howe");
  const at = new Date(2026, 3, 6, 12);
  const span = spanOf({ range: "7d" }, at);
  expect(dayNotice({ key: "", view: view(""), span, now: summary() })).toContain("12:00 AM or 12:30 AM");
  const day = { ...NO_FILTERS, ...columnFilters(view(""), span, 5, "local") };
  expect(chartView(day, "", at)).toMatchObject({ range: "day", day: "2026-04-05" });
  expect(coreFilters(day)).toMatchObject({
    since: "2026-04-04T13:00:00Z",
    until: "2026-04-05T13:30:00Z",
  });
  const legacy = { ...NO_FILTERS, ...columnFilters(view(""), span, 5) };
  expect(chartView(legacy, "", at).range).toBe("7d");
  expect(coreFilters(legacy)).toMatchObject({
    since: "2026-04-04T13:00:00Z",
    until: "2026-04-05T14:00:00Z",
  });
});

test("today compares the same local time even in the first partial hour", () => {
  inZone("Asia/Kathmandu");
  const today = spanOf({ range: "day" }, new Date(2026, 11, 25, 0, 4));
  expect(today.until).toBeUndefined();
  expect(today.before.until).toEqual(new Date(2026, 11, 24, 0, 4));
});

test("a picked date clips both ends of the chart, including the split series and clicks", () => {
  for (const [zone, day, first, last, count] of [
    ["Asia/Kolkata", "2026-12-24", 30, 30, 25],
    ["Asia/Kathmandu", "2026-12-24", 45, 45, 25],
    ["Australia/Adelaide", "2026-10-04", 30, 30, 24],
    ["Australia/Adelaide", "2026-04-05", 30, 30, 26],
    ["Australia/Lord_Howe", "2026-10-04", 30, 0, 24],
    ["Australia/Lord_Howe", "2026-04-05", 0, 30, 25],
  ] as const) {
    inZone(zone);
    const v = view(`day=${day}`);
    const span = spanOf(v, now);
    const start = new Date(`${day}T00:00:00`),
      end = new Date(start);
    end.setDate(end.getDate() + 1);
    expect(span.since).toEqual(start);
    expect(span.until).toEqual(end);
    expect(span.starts).toHaveLength(count);
    expect(span.before.until).toEqual(start);
    const firstEnd = new Date(start.getTime() + (first || 60) * 60000);
    const lastStart = new Date(end.getTime() - (60 - last) * 60000);
    const a = columnFilters(v, span, 0);
    const b = columnFilters(v, span, count - 1);
    expect([a.since, a.until, b.since, b.until].map((x) => new Date(x))).toEqual([
      start,
      firstEnd,
      lastStart,
      end,
    ]);
    if (first) {
      expect(hourName(start)).toContain(formatTime(firstEnd, "clock"));
      expect(windowName({ ...NO_FILTERS, ...a })).toContain(hourName(start));
    }
    if (last) expect(windowName({ ...NO_FILTERS, ...b })).toContain(hourName(lastStart));
    const series = [
      bucket(new Date(start.getTime() - ((60 - first) % 60) * 60000).toISOString(), 1),
      bucket(lastStart.toISOString(), 2),
    ];
    const chart = chartOf(summary({ series, split: [{ name: "m", series }] }), undefined, span, "requests");
    expect(chart.total).toBe(3);
    expect(chart.series[0]?.values[0]).toBe(1);
    expect(chart.series[0]?.values.at(-1)).toBe(2);
    for (let i = 1; i < count; i++)
      expect(columnFilters(v, span, i - 1).until).toBe(columnFilters(v, span, i).since);
  }
});

test("the comparison combines yesterday's repeated hour and keeps its last hour", () => {
  inZone("America/New_York");
  const span = spanOf({ range: "day", day: "2026-11-02" }, now);
  const before = summary({
    series: [
      bucket("2026-11-01T05:00:00Z", 2),
      bucket("2026-11-01T06:00:00Z", 3),
      bucket("2026-11-02T04:00:00Z", 1),
    ],
  });
  const chart = chartOf(summary({ series: [] }), before, span, "requests");
  expect(chart.before).toHaveLength(24);
  expect(chart.before[1]).toBe(5);
  expect(chart.before[23]).toBe(1);
  expect(chart.before.reduce((sum, n) => sum + n, 0)).toBe(6);
});

test("a column opens the requests of its own day", () => {
  inZone("UTC");
  const v = view("show=failed&key=k1");
  const span = spanOf(v, new Date(2026, 11, 25, 9, 30));
  const f = columnFilters(v, span, 5);
  expect(f).toMatchObject({ key: "k1", failed: true });
  expect(Date.parse(f.since ?? "")).toBe(new Date(2026, 11, 24).getTime());
  expect(Date.parse(f.until ?? "")).toBe(new Date(2026, 11, 25).getTime());
});

test("the chart keeps the seven largest, folds the others and lines the period before up by day", () => {
  const v = view("range=7d");
  const span = spanOf(v, now);
  const day = (i: number, back = 0) => new Date(2026, 11, 19 + i - back).toISOString();
  const split = Array.from({ length: 10 }, (_, i) => ({
    name: `m${i}`,
    series: [bucket(day(3), 10 - i)],
  }));
  const chart = chartOf(
    summary({ series: [bucket(day(3), 60)], split }),
    summary({ series: [bucket(day(0, 7), 4), bucket(day(6, 7), 9)] }),
    span,
    "requests",
  );
  expect(chart.series.map((s) => s.id)).toEqual(["m0", "m1", "m2", "m3", "m4", "m5", "m6"]);
  expect(chart.rest).toEqual({ values: [0, 0, 0, 60 - 49, 0, 0, 0], folded: 3 });
  expect(chart.before).toEqual([4, 0, 0, 0, 0, 0, 9]);
  expect(chart.total).toBe(60);
});

test("a period is compared only when pluxy kept all of the one before it", () => {
  const span = spanOf(view(""), now);
  const kept = (days: number) =>
    summary({ kept_since: new Date(span.before.since.getTime() + days * 86_400_000).toISOString() });
  expect(comparable(kept(0), summary(), span)).toBe(true);
  expect(comparable(kept(3), summary(), span)).toBe(false);
  expect(comparable(kept(0), undefined, span)).toBe(false);
  expect(comparable(summary(), summary(), span)).toBe(false);
});

test("what changed most is ranked by movement, counts what stopped, and says each move once", () => {
  const movers = moversOf(
    summary({ models: [group("big", 900), group("new", 40)], keys: [group("k1", 940)] }),
    summary({ models: [group("big", 890), group("gone", 300)], keys: [group("k1", 1190)] }),
    "requests",
  );
  expect(movers.map((m) => [m.by, m.id, m.now - m.before])).toEqual([
    ["model", "gone", -300],
    ["key", "k1", -250],
    ["model", "new", 40],
    ["model", "big", 10],
  ]);
  const one = summary({ providers: [group("p", 5)], accounts: [group("a", 5)] });
  expect(moversOf(one, summary(), "requests")).toHaveLength(1);
  expect(moversOf(one, summary(), "requests", { account: "a", provider: "p" })).toEqual([]);
});

const nameOf = namesOf({ account: (id) => id, device: (id) => id, mask: (id) => id });

test("missing prices in either week exclude only the affected costs and groups", () => {
  const v = view("show=perUse");
  const span = spanOf(v, now);
  const priced = { ...group("Research", 2), cost_usd: 11, subscription_cost_usd: 9 };
  const other = { ...group("Other", 1), cost_usd: 3 };
  const previous = summary({
    ...priced,
    accounts: [priced],
    series: [bucket(span.before.since.toISOString(), 2, priced)],
  });
  const missing = { ...group("Research", 1), cost_usd: 0, unpriced_requests: 1 };
  const current = summary({ ...missing, accounts: [missing] });
  for (const [a, b] of [
    [current, previous],
    [previous, current],
  ] as const) {
    expect(moversOf(a, b, "perUse")).toEqual([]);
    expect(chartOf(a, b, span, "perUse").before).toEqual([]);
    expect(moversOf(a, b, "inPlan").map((m) => m.id)).toEqual(["Research"]);
    expect(moversOf(a, b, "requests").map((m) => m.id)).toEqual(["Research"]);
    const read = { key: "", view: v, span, now: a, before: b };
    const html = renderToString(h(UsageMovers, { read, nameOf, beforeName: "last week", onPick: () => {} }));
    expect(html).not.toContain("Nothing moved");
    expect(html).toContain("missing prices");
  }
  const partial = { ...group("Research", 2), unpriced_requests: 1, cost_usd: 1 };
  const mixed = summary({ total_requests: 3, cost_usd: 4, unpriced_requests: 1, accounts: [partial, other] });
  expect(moversOf(mixed, previous, "perUse").map((m) => m.id)).toEqual(["Other"]);
  const plan = { ...missing, unpriced_subscription_requests: 1 };
  const planOnly = summary({ ...plan, accounts: [plan] });
  expect(moversOf(planOnly, previous, "inPlan")).toEqual([]);
  expect(chartOf(planOnly, previous, span, "inPlan").before).toEqual([]);
  expect(chartOf(planOnly, previous, span, "perUse").before[0]).toBe(11);
  expect(moversOf(planOnly, previous, "perUse")).toMatchObject([{ now: 0, before: 11 }]);
});

test("Paid and included can reveal an unpriced sixth account and collapse again", async () => {
  const v = view("");
  const accounts = Array.from({ length: 5 }, (_, i) => ({ ...group(String(i), 1), cost_usd: 1 }));
  const last = { ...group("Research", 1), unpriced_requests: 1 };
  const data = summary({
    total_requests: 6,
    accounts: [...accounts, last],
    cost_usd: 5,
    unpriced_requests: 1,
  });
  const read = { key: "", view: v, span: spanOf(v, now), now: data };
  try {
    const { root, text } = await mountIn(h(UsagePaid, { read, nameOf }));
    expect(text()).not.toContain("Research");
    const toggle = button(root, "Show all 6 accounts");
    expect(toggle.attributes).toContainEqual({ name: "aria-expanded", value: "false" });
    toggle.dispatchEvent(new Event("click"));
    await settle();
    expect(toggle.attributes).toContainEqual({ name: "aria-expanded", value: "true" });
    const account = all(root, "a").find((link) => link.textContent.includes("Research"));
    expect(account?.textContent).toContain("1 unpriced");
    expect(account?.textContent).not.toContain("$0");
    button(root, "Show fewer").dispatchEvent(new Event("click"));
    await settle();
    expect(text()).not.toContain("Research");
  } finally {
    restoreDom();
  }
});

test("a change is a percentage until it triples, and has none from nothing", () => {
  expect(movedBy(5, 5)).toEqual({ kind: "same" });
  expect(movedBy(5, 0)).toEqual({ kind: "new" });
  expect(movedBy(0, 5)).toEqual({ kind: "percent", up: false, percent: 100 });
  expect(movedBy(15, 10)).toEqual({ kind: "percent", up: true, percent: 50 });
  expect(movedBy(45, 10)).toEqual({ kind: "times", times: 4.5 });
});

test("shifted clock cells link to the UTC hour counted, even across a week boundary", () => {
  for (const [zone, minutes, at] of [
    ["Asia/Kathmandu", 45, "6-19Z"],
    ["Asia/Kolkata", 30, "6-19Z"],
    ["America/St_Johns", 30, "0-4Z"],
    ["Europe/London", 0, "0-0"],
  ] as const) {
    inZone(zone);
    const v = view("show=failed&key=k1");
    const now = new Date(2026, 11, 25, 12);
    const span = spanOf(v, now);
    const data = summary({ clock: [{ ...hourOf(0, 0, 3), failure_count: 2 }] });
    const html = renderToString(h(UsageWeek, { read: { key: "week", view: v, span, now: data } }));
    const href = html.match(/data-href="([^"]+)"/)?.[1]?.replaceAll("&amp;", "&");
    expect(href).toContain(`at=${at}`);
    expect(href).toContain("failed=1&key=k1");
    const query = href?.split("?")[1] ?? "";
    const f = filtersOf(new URLSearchParams(query));
    expect(queryOf(f)).toBe(query);
    const label = `Sun, ${hourRange(new Date(2026, 11, 20, 0, minutes))}`;
    expect(html).toContain(`${label}: 2`);
    expect(windowName(f, now.getTime())).toStartWith(label);
    if (minutes) expect(coreFilters(f).zone).toBe("UTC");
  }
});

test("a clock link selects the UTC hours starting in the cell on both sides of a clock change", () => {
  for (const [zone, first, second, label] of [
    ["Australia/Lord_Howe", "2026-10-01T14:00Z", "2026-10-08T13:00Z", "12:00 AM or 12:30 AM"],
    ["America/St_Johns", "2026-10-30T03:00Z", "2026-11-06T04:00Z", "12:30 AM"],
    ["Australia/Melbourne", "2026-10-01T14:00Z", "2026-10-08T13:00Z", "12:00 – 1:00 AM"],
    ["Europe/London", "2026-10-01T23:00Z", "2026-10-30T00:00Z", "12:00 – 1:00 AM"],
  ] as const) {
    inZone(zone);
    const v = view("range=90d&show=failed&key=k1");
    const now = new Date(2026, 11, 20, 12);
    const span = spanOf(v, now);
    const data = summary({ clock_basis: "utc_hour", clock: [{ ...hourOf(5, 0, 7), failure_count: 4 }] });
    const html = renderToString(h(UsageWeek, { read: { key: "week", view: v, span, now: data } }));
    const href = html.match(/data-href="([^"]+)"/)?.[1]?.replaceAll("&amp;", "&");
    const query = href?.split("?")[1] ?? "";
    const filters = filtersOf(new URLSearchParams(query));
    expect(queryOf(filters)).toBe(query);
    const selected = coreFilters(filters);
    expect(selected).toMatchObject({ weekday: "5", hour: "0", failed: "true", key_id: "k1" });
    for (const start of [first, second]) {
      for (const delta of [-1, 0, 3599999, 3600000]) {
        const timestamp = new Date(Date.parse(start) + delta).toISOString();
        const e: UsageEvent = {
          seq: 1,
          model: "m",
          timestamp,
          failed: true,
          key_id: "k1",
          latency_ms: 100,
          tokens: {},
        };
        expect(matchesFilters(e, selected)).toBe(delta >= 0 && delta < 3600000);
      }
    }
    expect(html).toContain(`${label}: 4`);
    expect(html).not.toContain("About");
    expect(windowName(filters, now.getTime())).toContain(label);
  }
});

test("an older core falls back to local hours across offset changes even when both start at :30", () => {
  for (const zone of ["America/St_Johns", "Australia/Lord_Howe"]) {
    inZone(zone);
    const v = view("range=90d");
    const now = new Date(2026, 11, 25, 12);
    const span = spanOf(v, now);
    const data = summary({ clock: [hourOf(6, 0, 3)] });
    const html = renderToString(h(UsageWeek, { read: { key: "week", view: v, span, now: data } }));
    expect(html).toContain('at=6-0"');
    expect(html).toContain("exact local hour");
    expect(html).toContain("About");
    const f = filtersOf(new URLSearchParams("since=2026-09-29T03:00:00Z&at=6-4Z"));
    expect(windowName(f, now.getTime())).toContain("UTC");
    expect(coreFilters(f)).toMatchObject({ weekday: "6", hour: "4", zone: "UTC" });
  }
});

test("live events respect marked UTC links and existing local hour links", () => {
  inZone("Asia/Kathmandu");
  const utc = filtersOf(new URLSearchParams("at=5-19Z"));
  const local = filtersOf(new URLSearchParams("at=6-0"));
  expect(queryOf(local)).toBe("at=6-0");
  expect(coreFilters(local).zone).not.toBe("UTC");
  expect(windowName(local)).toBe("Sat, 12:00 – 1:00 AM");
  for (const [time, inUTC, inLocal] of [
    ["18:59", false, true],
    ["19:00", true, true],
    ["19:59", true, false],
    ["20:00", false, false],
  ] as const) {
    const e = { timestamp: `2026-12-25T${time}:00Z`, failed: false } as UsageEvent;
    expect(matchesFilters(e, coreFilters(utc))).toBe(inUTC);
    expect(matchesFilters(e, coreFilters(local))).toBe(inLocal);
  }
});

test("the week starts on Monday", () => {
  const week = weekOf(
    summary({
      clock: [hourOf(0, 23, 2), hourOf(1, 0, 7)],
    }),
    "requests",
  );
  expect(week[0]?.[0]).toBe(7);
  expect(week[6]?.[23]).toBe(2);
});

test("an hour of the week and a span of days travel in the Requests address and reach core", () => {
  const f = {
    ...NO_FILTERS,
    since: "2026-12-19T00:00:00Z",
    until: "2026-12-20T00:00:00Z",
    at: { weekday: 1, hour: 14 },
  };
  expect(filtersOf(new URLSearchParams(queryOf(f)))).toEqual(f);
  expect(coreFilters(f)).toMatchObject({ since: f.since, until: f.until, weekday: "1", hour: "14" });
  expect(windowName({ ...NO_FILTERS, at: { weekday: 1, hour: 14 } })).toMatch(/^Mon, 2.*3/);
  expect(windowName({ ...NO_FILTERS, at: { weekday: 0, hour: 23 } })).toBe("Sun, 11:00 PM – 12:00 AM");
  expect(windowName(NO_FILTERS)).toBeUndefined();
});

test("a request that arrives while a window is open joins the list only inside it", () => {
  inZone("UTC");
  const e = { timestamp: "2026-12-21T14:20:00Z", failed: false } as UsageEvent;
  expect(matchesFilters(e, { weekday: "1", hour: "14" })).toBe(true);
  expect(matchesFilters(e, { weekday: "0" })).toBe(false);
  expect(matchesFilters(e, { hour: "15" })).toBe(false);
  expect(matchesFilters(e, { until: "2026-12-21T14:20:00Z" })).toBe(false);
  expect(matchesFilters(e, { since: "2026-12-21T14:20:00Z" })).toBe(true);
});

test("yesterday's cost explanation separates the biggest increase from the biggest total", () => {
  const u = summary({
    cost_usd: 13,
    models: [
      { ...group("flat", 100), cost_usd: 9 },
      { ...group("new", 2), cost_usd: 4 },
      { ...group("plan", 10), subscription_cost_usd: 200 },
    ],
    series: [
      bucket("2026-12-24T12:00:00Z", 1, { cost_usd: 1 }),
      bucket("2026-12-24T13:00:00Z", 3, { cost_usd: 12 }),
    ],
  });
  const before = summary({ cost_usd: 10, models: [{ ...group("flat", 100), cost_usd: 10 }] });
  expect(costDriver(u, before)).toMatchObject({ model: "new", amount: 4, increase: 4, peak: 1 });
  expect(costDriver(u)).toMatchObject({ model: "flat", amount: 9, peak: 1 });
  expect(costDriver(summary({ subscription_cost_usd: 41 }))).toBeUndefined();
  expect(yesterdayCosts(new Date(2027, 0, 1, 1))).toBe("#/usage?day=2026-12-31&by=model&show=perUse");
});

test("a key only one computer uses is named after it; one shared with this pluxy is not", () => {
  const flow = (key: string, device?: string) => ({
    key,
    device,
    requests: 1,
    failure_count: 0,
    total_tokens: 0,
  });
  const flows = [
    flow("a", "studio"),
    flow("a", "studio"),
    flow("b", "studio"),
    flow("b", "air"),
    flow("c"),
    flow("d", "air"),
    flow("d"),
  ];
  expect([...computerByKey(summary({ flows }))]).toEqual([["a", "studio"]]);
});
