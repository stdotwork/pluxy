import { describe, expect, test } from "bun:test";
import { elapsedShare, leftOf, paceOf, poolMaths, runsOutAt, segmentOf } from "../kit/base/pool";

const HOUR = 3_600_000;
const FIVE_HOURS = 5 * HOUR;
const now = 1_800_000_000_000;

describe("one window", () => {
  test("left is what is not used, clamped and rounded", () => {
    expect(leftOf({ usedPercent: 42 })).toBe(58);
    expect(leftOf({ usedPercent: 42.6 })).toBe(57);
    expect(leftOf({ usedPercent: 130 })).toBe(0);
    expect(leftOf({ usedPercent: -4 })).toBe(100);
    expect(leftOf({})).toBeUndefined();
  });

  test("the elapsed share comes from the reset and the window length", () => {
    expect(elapsedShare({ resetsAt: now + 2 * HOUR, windowMs: FIVE_HOURS }, now)).toBeCloseTo(0.6);
    expect(elapsedShare({ resetsAt: now + 6 * HOUR, windowMs: FIVE_HOURS }, now)).toBe(0);
    expect(elapsedShare({ resetsAt: now - HOUR, windowMs: FIVE_HOURS }, now)).toBe(1);
    expect(elapsedShare({ resetsAt: now + HOUR }, now)).toBeUndefined();
  });

  test("pace compares what was used with how much of the window passed, with 5 points of slack", () => {
    expect(paceOf(70, 0.6)).toBe("ahead");
    expect(paceOf(65, 0.6)).toBe("on");
    expect(paceOf(55, 0.6)).toBe("on");
    expect(paceOf(54, 0.6)).toBe("under");
  });

  test("a segment refills what was used when its reset is ahead, and puts the pace tick at the time left", () => {
    expect(
      segmentOf({ id: "a", usedPercent: 40, resetsAt: now + 2 * HOUR, windowMs: FIVE_HOURS }, now),
    ).toEqual({
      id: "a",
      left: 60,
      refill: 40,
      paceAt: 40,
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
    { id: "max", usedPercent: 20, resetsAt: now + 3 * HOUR, windowMs: FIVE_HOURS },
    { id: "max-2", usedPercent: 70, resetsAt: now + HOUR, windowMs: FIVE_HOURS },
    { id: "pro", usedPercent: 100, resetsAt: now + 2 * HOUR, windowMs: FIVE_HOURS },
  ];

  test("one segment per account, in the given order", () => {
    expect(poolMaths(members, now).segments.map((s) => [s.id, s.left, s.refill, s.paceAt])).toEqual([
      ["max", 80, 20, 60],
      ["max-2", 30, 70, 20],
      ["pro", 0, 100, 40],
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

  test("the pooled pace weighs every timed account the same: used 63.3 against 60 elapsed", () => {
    const maths = poolMaths(members, now);
    expect(maths.pace).toBe("on");
    expect(maths.paceAt).toBe(40);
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
    const full = poolMaths([{ id: "a", usedPercent: 0, resetsAt: now + HOUR, windowMs: FIVE_HOURS }], now);
    expect(full.left).toBe(100);
    expect(full.nextRefill).toBeUndefined();
  });
});

describe("when quota runs out", () => {
  const at = (usedPercent: number, resetsInH: number, more = {}) => ({
    usedPercent,
    resetsAt: now + resetsInH * HOUR,
    windowMs: FIVE_HOURS,
    ...more,
  });

  test("one account burning faster than its window empties before the reset", () => {
    expect(runsOutAt([at(75, 2)], now)).toBe(now + HOUR);
  });

  test("an account that reaches its reset with quota left has no run-out time", () => {
    expect(runsOutAt([at(50, 2)], now)).toBeUndefined();
    expect(runsOutAt([at(60, 2)], now)).toBeUndefined();
  });

  test("a window that has just started, is unused, used up or untimed says nothing", () => {
    expect(runsOutAt([at(4, 4.95)], now)).toBeUndefined();
    expect(runsOutAt([at(0, 2)], now)).toBeUndefined();
    expect(runsOutAt([at(100, 2)], now)).toBeUndefined();
    expect(runsOutAt([{ usedPercent: 90 }], now)).toBeUndefined();
    expect(runsOutAt([{}], now)).toBeUndefined();
    expect(runsOutAt([], now)).toBeUndefined();
  });

  test("accounts share the load: what the others have left carries the pool past one's reset", () => {
    expect(runsOutAt([at(90, 2), at(10, 2)], now)).toBeUndefined();
    expect(runsOutAt([at(90, 2), at(75, 2)], now)).toBe(now + (35 / 165) * 3 * HOUR);
  });

  test("the next refill counts as relief, and an account held out adds load but no quota", () => {
    expect(runsOutAt([at(75, 2), at(75, 0.5)], now)).toBeUndefined();
    const held = runsOutAt([at(60, 2, { exhausted: true }), at(60, 2)], now);
    expect(held).toBe(now + HOUR);
  });
});
