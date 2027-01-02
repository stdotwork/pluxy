import { afterEach, expect, test } from "bun:test";
import { act } from "preact/test-utils";
import type { Piece } from "../kit/api";
import { PieceCard } from "../kit/extensions/pieces";
import {
  defaultRange,
  envelope,
  nearest,
  type Point,
  rangesFor,
  segments,
  ticks,
  valueAt,
} from "../kit/extensions/timeChart.helpers";
import { all, button, type FakeNode, mountIn, restoreDom, settle } from "./fakeDom";

const HOUR = 3600;
const DAY = 24 * HOUR;
const NOW = 1_765_000_000;

const unmounts: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const u of unmounts.splice(0)) await u();
  restoreDom();
});

const attr = (n: FakeNode, name: string) => n.attributes.find((a) => a.name === name)?.value;

const every = (from: number, to: number, step: number, value: (at: number) => number): Point[] => {
  const out: Point[] = [];
  for (let at = from; at <= to; at += step) out.push([at, value(at)]);
  return out;
};

test("ranges grow with the span of the readings", () => {
  expect(rangesFor(NOW - 20 * HOUR, NOW)).toEqual([]);
  expect(rangesFor(NOW - 3 * DAY, NOW)).toEqual(["24h", "7d"]);
  expect(rangesFor(NOW - 20 * DAY, NOW)).toEqual(["24h", "7d", "30d"]);
});

test("a line breaks where readings stop for much longer than around them", () => {
  const before = every(NOW - 10 * HOUR, NOW - 6 * HOUR, 15 * 60, () => 10);
  const after = every(NOW - 2 * HOUR, NOW, 15 * 60, () => 20);
  const runs = segments([...before, ...after]);
  expect(runs.map((r) => r.length)).toEqual([before.length, after.length]);
  expect(valueAt(runs, NOW - 4 * HOUR)).toBeUndefined();
  expect(valueAt(runs, NOW - 7 * HOUR)).toBe(10);
  expect(valueAt(runs, NOW)).toBe(20);
});

test("a coarser stretch of readings does not break the line", () => {
  const old = every(NOW - 3 * DAY, NOW - DAY, 2 * HOUR, () => 30);
  const recent = every(NOW - DAY + 12 * 60, NOW, 12 * 60, () => 40);
  expect(segments([...old, ...recent])).toHaveLength(1);
});

test("min and max pairs inside buckets do not break the line", () => {
  const pairs: Point[] = [];
  for (let at = NOW - 6 * HOUR; at <= NOW; at += 12 * 60) pairs.push([at, 5], [at + 30, 9]);
  expect(segments(pairs)).toHaveLength(1);
});

test("the value under the cursor is the last reading at or before it", () => {
  const runs = segments([
    [100, 1],
    [200, 2],
    [300, 3],
  ]);
  expect(valueAt(runs, 250)).toBe(2);
  expect(valueAt(runs, 50)).toBeUndefined();
  expect(nearest([100, 200, 300], 260)).toBe(300);
});

test("ticks fall on local hours for a day and on local midnights for longer", () => {
  const day = ticks(NOW - DAY, NOW);
  expect(day.length).toBeGreaterThanOrEqual(3);
  expect(day.every((t) => t.style === "clock" && new Date(t.at * 1000).getHours() % 6 === 0)).toBe(true);
  const week = ticks(NOW - 7 * DAY, NOW);
  expect(week).toHaveLength(7);
  expect(week.every((t) => t.style === "weekday" && new Date(t.at * 1000).getHours() === 0)).toBe(true);
  const month = ticks(NOW - 30 * DAY, NOW);
  expect(month.length).toBeGreaterThanOrEqual(4);
  expect(month.every((t) => t.style === "date")).toBe(true);
});

const chartPiece = (points: { label: string; points: Point[] }[]): Piece => ({
  package: "pluxy/quota-history",
  package_title: "Quota history",
  id: "history",
  title: "Quota history",
  shape: "chart",
  source: "quota.history",
  refresh_seconds: 300,
  data: { kind: "line", unit: "%", series: points },
});

const mount = async (piece: Piece) => {
  const m = await mountIn(<PieceCard piece={piece} now={NOW * 1000} />);
  unmounts.push(m.unmount);
  return m;
};

const lines = (root: FakeNode) => all(root, "polyline");
const radios = (root: FakeNode) => all(root, "input").filter((n) => attr(n, "type") === "radio");

test("a line chart of a month offers 24 hours, 7 days and 30 days, 7 days first", async () => {
  const fiveHour = every(NOW - 29 * DAY, NOW, HOUR, (at) => ((at % (5 * HOUR)) / (5 * HOUR)) * 100);
  const weekly = every(NOW - 29 * DAY, NOW, HOUR, (at) => ((at % (7 * DAY)) / (7 * DAY)) * 100);
  const m = await mount(
    chartPiece([
      { label: "5-hour", points: fiveHour },
      { label: "Weekly", points: weekly },
    ]),
  );
  const chart = all(m.root, "div").find((n) => attr(n, "data-part") === "time-chart");
  expect(chart && attr(chart, "data-range")).toBe("7d");
  expect(radios(m.root).map((n) => n.value || attr(n, "value"))).toEqual(["24h", "7d", "30d"]);
  expect(lines(m.root)).toHaveLength(2);
  expect(m.text()).toContain("100%");
  expect(m.text()).toContain("5-hour");
  expect(m.text()).toContain("Weekly");
  expect(m.text()).toContain("Latest, ");

  const day = radios(m.root).find((n) => (n.value || attr(n, "value")) === "24h");
  if (!day) throw new Error("no 24 hours choice");
  await act(async () => {
    day.dispatchEvent(new Event("change"));
  });
  await settle();
  expect(chart && attr(chart, "data-range")).toBe("24h");
});

test("a gap in the readings draws two lines, and the numbers table lists each reading", async () => {
  const before = every(NOW - 10 * HOUR, NOW - 6 * HOUR, 15 * 60, () => 10);
  const after = every(NOW - 2 * HOUR, NOW, 15 * 60, () => 20);
  const m = await mount(chartPiece([{ label: "5-hour", points: [...before, ...after] }]));
  expect(radios(m.root)).toHaveLength(0);
  expect(lines(m.root)).toHaveLength(2);
  await act(async () => {
    button(m.root, "Show the numbers").dispatchEvent(new Event("click"));
  });
  await settle();
  expect(all(m.root, "tbody")[0]?.childNodes).toHaveLength(before.length + after.length);
});

test("a chart whose series have no points yet says there is nothing to show", async () => {
  const m = await mount(chartPiece([{ label: "5-hour", points: [] }]));
  const card = all(m.root, "article")[0];
  expect(card && attr(card, "data-state")).toBe("ok");
  expect(m.text()).toContain("Nothing to show yet.");
});

test("a dense line keeps each column's low and high, and its first and last reading", () => {
  const run: Point[] = [
    [0, 5],
    [10, 50],
    [20, 7],
    [100, 9],
    [110, 80],
    [115, 0],
    [120, 3],
  ];
  expect(envelope(run, 0, 100)).toEqual([
    [0, 5],
    [10, 50],
    [110, 80],
    [115, 0],
    [120, 3],
  ]);
  expect(
    envelope(
      [
        [0, 5],
        [1, 9],
        [2, 3],
        [3, 9],
      ],
      0,
      10,
    ),
  ).toEqual([
    [0, 5],
    [1, 9],
    [2, 3],
    [3, 9],
  ]);
  expect(envelope(run, 0, 1)).toEqual(run);
});

test("data older than a month gets All, and opens on a range that holds its newest point", () => {
  expect(rangesFor(NOW - 90 * DAY, NOW)).toEqual(["24h", "7d", "30d", "all"]);
  expect(rangesFor(NOW - 30 * DAY - 5 * 60, NOW)).toEqual(["24h", "7d", "30d"]);
  const ranges = rangesFor(NOW - 90 * DAY, NOW);
  expect(defaultRange(ranges, NOW - HOUR, NOW)).toBe("7d");
  expect(defaultRange(ranges, NOW - 20 * DAY, NOW)).toBe("30d");
  expect(defaultRange(ranges, NOW - 60 * DAY, NOW)).toBe("all");
});

test("points out of order are drawn in time order", async () => {
  const m = await mount(
    chartPiece([
      {
        label: "5-hour",
        points: [
          [NOW - 2 * HOUR, 20],
          [NOW - 4 * HOUR, 10],
          [NOW - 3 * HOUR, 15],
        ],
      },
    ]),
  );
  expect(lines(m.root)).toHaveLength(1);
  expect(m.text()).toContain("Latest, ");
  expect(m.text()).toContain("5-hour 20%");
});

test("pooled meters explain the average and the next reset once per card", async () => {
  const items = [
    { label: "Claude · 5-hour limit", used_percent: 73, resets_at: NOW + HOUR },
    { label: "Claude · Weekly limit", used_percent: 43, resets_at: NOW + DAY },
  ];
  const m = await mount({ ...chartPiece([]), source: "quota.pool", shape: "meters", data: { items } });
  expect(m.text()).toContain("73% used");
  expect(m.text().match(/average/gi)).toHaveLength(1);
  expect(m.text()).toContain("next reset");
});

test("a pool with no readings links to Accounts", async () => {
  const m = await mount({ ...chartPiece([]), source: "quota.pool", shape: "meters", data: { items: [] } });
  expect(m.text()).toContain("No quota readings yet.");
  expect(all(m.root, "a").some((a) => attr(a, "href") === "#/accounts")).toBe(true);
});

test("Latest shows only readings present at the newest time", async () => {
  const m = await mount(
    chartPiece([
      { label: "5-hour", points: [[NOW, 42]] },
      { label: "Weekly", points: [[NOW - HOUR, 17]] },
    ]),
  );
  const svg = all(m.root, "svg").find((n) => attr(n, "role") === "group");
  const caption = all(m.root, "p").find((n) => attr(n, "aria-hidden") === "true");
  const live = all(m.root, "p").find((n) => attr(n, "aria-live") === "polite");
  if (!svg || !caption) throw new Error("no chart or caption");
  const latest = caption.textContent;
  const press = async (key: string) => {
    await act(async () => {
      svg.dispatchEvent(Object.assign(new Event("keydown"), { key }));
    });
    await settle();
  };
  await press("ArrowLeft");
  expect(caption.textContent).toContain("5-hour no reading, Weekly 17%");
  expect(live?.textContent).toBe(caption.textContent);
  await press("End");
  expect(caption.textContent).toContain("5-hour 42%, Weekly no reading");
  expect(live?.textContent).toBe(caption.textContent);
  await act(async () => {
    button(m.root, "Show the numbers").dispatchEvent(new Event("click"));
  });
  await settle();
  expect(all(m.root, "td").map((cell) => cell.textContent)).toEqual(["42%", "—", "—", "17%"]);
  expect(latest).toBe(`Latest, ${caption.textContent}`);
  expect(attr(svg, "aria-label")).toContain(latest);
  await press("Escape");
  expect(caption.textContent).toBe(latest);
});
