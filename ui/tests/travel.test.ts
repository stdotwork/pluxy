import { expect, test } from "bun:test";
import { framesAlong } from "../kit/charts/travel";

const straight = () => ({ length: 100, at: (x: number) => ({ x, y: 20 }) });

test("a dot is carried by its middle from one end of the line to the other, at one speed", () => {
  const frames = framesAlong("M0,20H100", false, straight);
  expect(frames[0]).toEqual({ offset: 0, transform: "translate(-5.0px, 15.0px)" });
  expect(frames.at(-1)).toEqual({ offset: 1, transform: "translate(95.0px, 15.0px)" });
  expect(frames[12]).toEqual({ offset: 0.5, transform: "translate(45.0px, 15.0px)" });
});

test("a dot that grows is small at both ends and whole between them, in order", () => {
  const frames = framesAlong("M0,20H100", true, straight);
  const offsets = frames.map((f) => f.offset);
  expect(offsets).toEqual([...offsets].sort((a, b) => a - b));
  const size = (at: number) => frames.find((f) => f.offset === at)?.transform.match(/scale\((.+)\)/)?.[1];
  expect([size(0), size(0.08), size(0.5), size(1)]).toEqual(["0.40", "1.00", "1.00", "0.40"]);
});
