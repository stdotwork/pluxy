import { describe, expect, test } from "bun:test";
import { leftOf, poolMaths, segmentOf } from "../kit/base/pool";

const HOUR = 3_600_000;
const now = 1_800_000_000_000;

describe("one window", () => {
  test("left is what is not used, clamped and rounded", () => {
    expect(leftOf({ usedPercent: 42 })).toBe(58);
    expect(leftOf({ usedPercent: 42.6 })).toBe(57);
    expect(leftOf({ usedPercent: 130 })).toBe(0);
    expect(leftOf({ usedPercent: -4 })).toBe(100);
    expect(leftOf({})).toBeUndefined();
  });

  test("a segment refills what was used when its reset is ahead", () => {
    expect(segmentOf({ id: "a", usedPercent: 40, resetsAt: now + 2 * HOUR }, now)).toEqual({
      id: "a",
      left: 60,
      refill: 40,
    });
  });

  test("a segment whose reset passed or is unknown refills nothing", () => {
    expect(segmentOf({ id: "a", usedPercent: 40, resetsAt: now - 1 }, now).refill).toBe(0);
    expect(segmentOf({ id: "a", usedPercent: 40 }, now)).toEqual({ id: "a", left: 60, refill: 0 });
  });

  test("a segment that was not read has no left and no refill", () => {
    expect(segmentOf({ id: "a", resetsAt: now + HOUR }, now)).toEqual({ id: "a", refill: 0 });
  });
});

describe("a pool of accounts", () => {
  const members = [
    { id: "max", usedPercent: 20, resetsAt: now + 3 * HOUR },
    { id: "max-2", usedPercent: 70, resetsAt: now + HOUR },
    { id: "pro", usedPercent: 100, resetsAt: now + 2 * HOUR },
  ];

  test("one segment per account, in the given order", () => {
    expect(poolMaths(members, now).segments.map((s) => [s.id, s.left, s.refill])).toEqual([
      ["max", 80, 20],
      ["max-2", 30, 70],
      ["pro", 0, 100],
    ]);
  });

  test("the pooled left is the mean of the accounts read: (80 + 30 + 0) / 3", () => {
    expect(poolMaths(members, now).left).toBe(37);
  });

  test("a pool shows zero only when every account read is out", () => {
    const left = (usedPercent: number) =>
      poolMaths(
        [
          { id: "a", usedPercent: 100 },
          { id: "b", usedPercent: 100 },
          { id: "c", usedPercent },
        ],
        now,
      ).left;
    expect(left(100)).toBe(0);
    expect(left(99)).toBe(1);
  });

  test("the next refill is the soonest reset's share of the pool: 70 of 300 points", () => {
    expect(poolMaths(members, now).nextRefill).toEqual({ at: now + HOUR, gain: 23 });
  });

  test("accounts resetting at the same moment add up", () => {
    const together = members.map((m) => ({ ...m, resetsAt: now + HOUR }));
    expect(poolMaths(together, now).nextRefill).toEqual({ at: now + HOUR, gain: 63 });
  });

  test("an account that was not read keeps its segment but leaves the sums", () => {
    const maths = poolMaths([...members, { id: "unread" }], now);
    expect(maths.segments).toHaveLength(4);
    expect(maths.segments[3]).toEqual({ id: "unread", refill: 0 });
    expect(maths.left).toBe(37);
    expect(maths.nextRefill?.gain).toBe(23);
  });

  test("a pool where nothing was read has segments and nothing else", () => {
    expect(poolMaths([{ id: "a" }, { id: "b" }], now)).toEqual({
      segments: [
        { id: "a", refill: 0 },
        { id: "b", refill: 0 },
      ],
    });
  });

  test("a full pool has nothing to refill", () => {
    const full = poolMaths([{ id: "a", usedPercent: 0, resetsAt: now + HOUR }], now);
    expect(full.left).toBe(100);
    expect(full.nextRefill).toBeUndefined();
  });
});
