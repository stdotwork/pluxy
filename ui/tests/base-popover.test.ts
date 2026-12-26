import { expect, test } from "bun:test";
import { place, placeClear } from "../kit/base";

const view = { width: 1280, height: 800 };
const panel = { width: 288, height: 140 };
const box = (left: number, top: number, width: number, height: number) => ({
  left,
  top,
  width,
  right: left + width,
  bottom: top + height,
});

test("a popover kept clear of its card opens beside the card, level with its anchor", () => {
  const card = box(258, 298, 320, 395);
  const anchor = box(274, 490, 64, 8);
  expect(placeClear(anchor, card, panel, view)).toEqual({ top: 490, left: 578 + 6, side: "right" });
});

test("with no room on the right it opens on the left of the card", () => {
  const card = box(926, 298, 320, 395);
  const anchor = box(942, 490, 64, 8);
  expect(placeClear(anchor, card, panel, view)).toEqual({ top: 490, left: 926 - 6 - 288, side: "left" });
});

test("with no room beside the card it opens below or above the whole card", () => {
  const phone = { width: 390, height: 844 };
  const card = box(16, 300, 358, 300);
  const anchor = box(40, 480, 80, 8);
  const at = placeClear(anchor, card, panel, phone);
  expect(at?.side).toBe("below");
  expect(at?.top).toBe(600 + 6);
});

test("a card taller than the room around it falls back to placing by the anchor alone", () => {
  const phone = { width: 390, height: 844 };
  const card = box(16, 40, 358, 760);
  const anchor = box(40, 480, 80, 8);
  expect(placeClear(anchor, card, panel, phone)).toBeUndefined();
  expect(place(anchor, panel, phone).side).toBe("below");
});
