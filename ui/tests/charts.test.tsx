import { afterEach, expect, test } from "bun:test";
import { StackedBars } from "../kit/charts/bars";
import { type FlowColumn, type FlowLink, flowBoxes, flowPaths } from "../kit/charts/flow";
import { Heatmap } from "../kit/charts/heatmap";
import { changeOf, heatLevel, niceTop, portsOn } from "../kit/charts/scale";
import { all, button, mountIn, restoreDom, settle } from "./fakeDom";

afterEach(restoreDom);

test("the axis ends on a round number at or above the tallest bar", () => {
  expect([0, 1, 3, 85, 265, 412, 565_200].map((n) => niceTop(n))).toEqual([2, 2, 4, 100, 300, 500, 600_000]);
  expect(niceTop(0.37, 2, false)).toBeCloseTo(0.4);
});

test("a small value still shows on the heatmap, and none does not", () => {
  expect([0, 1, 100, 400, 1000].map((n) => heatLevel(n, 1000))).toEqual([0, 1, 2, 3, 4]);
});

test("there is no change to name when nothing came before", () => {
  expect(changeOf(5, 0)).toBeUndefined();
  expect(changeOf(15, 10)).toBeCloseTo(0.5);
});

const node = (id: string, height = 40) => ({ id, height, body: id });
const columns: FlowColumn[] = [
  { name: "tools", share: 0.3, nodes: [node("a"), node("b")] },
  { name: "pluxy", share: 0.2, nodes: [node("hub", 80)] },
  { name: "providers", share: 0.3, nodes: [node("x"), node("y"), node("z")] },
];

test("flow nodes stay inside the drawing and never overlap", () => {
  const { boxes, height } = flowBoxes(columns, 1000);
  expect(height).toBe(136);
  for (const column of columns) {
    let end = 0;
    for (const n of column.nodes) {
      const box = boxes.get(n.id);
      expect(box && box.y >= end && box.y + box.height <= height && box.x + box.width <= 1000.001).toBe(true);
      end = (box?.y ?? 0) + (box?.height ?? 0);
    }
  }
});

test("links to a thing that is not drawn are left out, and more work is a thicker link", () => {
  const { boxes } = flowBoxes(columns, 1000);
  const link = (id: string, from: string, to: string, value: number): FlowLink => ({
    id,
    from,
    to,
    value,
    colour: "red",
  });
  const paths = flowPaths(
    [link("1", "a", "hub", 100), link("2", "b", "hub", 1), link("3", "gone", "hub", 5)],
    boxes,
  );
  expect(paths.map((p) => p.link.id)).toEqual(["1", "2"]);
  expect((paths[0]?.width ?? 0) > (paths[1]?.width ?? 0)).toBe(true);
});

test("many links share one side of a node without leaving it", () => {
  const ports = portsOn({ y: 10, height: 60 }, 9);
  expect(Math.min(...ports)).toBeGreaterThanOrEqual(10);
  expect(Math.max(...ports)).toBeLessThanOrEqual(70);
});

const series = [
  { id: "a", name: "Claude Code", colour: "red" },
  { id: "b", name: "Codex", colour: "blue" },
];

test("each bar says its total and parts, and the numbers open as a table", async () => {
  const { root } = await mountIn(
    <StackedBars
      label="Requests"
      step="Day"
      series={series}
      columns={[
        { key: "1", name: "Monday", values: [3, 0], before: 2 },
        { key: "2", name: "Tuesday", values: [4, 9] },
      ]}
      format={String}
      onPick={() => {}}
    />,
  );
  const bars = all(root, "g").filter((n) => n.attributes.some((a) => a.name === "aria-label"));
  expect(bars.map((b) => b.attributes.find((a) => a.name === "aria-label")?.value)).toEqual([
    "Monday: 3. Claude Code 3, Previous period 2",
    "Tuesday: 13. Codex 9, Claude Code 4",
  ]);
  button(root, "Show the numbers").dispatchEvent(new Event("click"));
  await settle();
  const cells = all(root, "td").map((n) => n.textContent);
  expect(cells).toEqual(["3", "2", "3", "0", "13", "—", "4", "9"]);
});

test("a heatmap names every hour and lets one of them take focus", async () => {
  const { root } = await mountIn(
    <Heatmap
      label="Requests"
      corner="Hour"
      rows={[{ key: "mon", name: "Monday" }]}
      columns={[
        { key: "0", name: "12 AM" },
        { key: "1", name: "1 AM" },
      ]}
      values={[[0, 7]]}
      format={(n) => `${n} requests`}
    />,
  );
  const cells = all(root, "button").filter((n) => n.attributes.some((a) => a.name === "data-level"));
  const read = (name: string) => cells.map((c) => c.attributes.find((a) => a.name === name)?.value);
  expect(read("aria-label")).toEqual(["Monday, 12 AM: 0 requests", "Monday, 1 AM: 7 requests"]);
  expect(read("tabindex")).toEqual(["0", "-1"]);
});

test("an hour with requests links to them, and an empty one does not", async () => {
  const { root } = await mountIn(
    <Heatmap
      label="Requests"
      corner="Hour"
      rows={[{ key: "mon", name: "Monday" }]}
      columns={[
        { key: "0", name: "12 AM" },
        { key: "1", name: "1 AM" },
      ]}
      values={[[0, 7]]}
      format={String}
      hrefOf={(row, column) => `#/requests?at=${row}-${column}`}
    />,
  );
  const cells = all(root, "button").filter((n) => n.attributes.some((a) => a.name === "data-level"));
  const hrefs = cells.map((c) => c.attributes.find((a) => a.name === "data-href")?.value);
  expect(hrefs).toEqual([undefined, "#/requests?at=0-1"]);
});
