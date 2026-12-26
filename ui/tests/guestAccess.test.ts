import { expect, test } from "bun:test";
import { guestLimits, guestMatches } from "../kit/pages/guestAccess";

test("a guest needs a selection and a fixed duration of at most a week", () => {
  expect(guestLimits([], 1, 0)).toBeUndefined();
  for (const invalid of [0, -1, NaN, 169, Infinity]) expect(guestLimits(["a"], invalid, 0)).toBeUndefined();
  expect(guestLimits(["a"], 168, 0)).toEqual({ accounts: ["a"], ends_at: "1970-01-08T00:00:00.000Z" });
});

test("show only a guest key that kept both limits, allowing core to sort and round down to seconds", () => {
  const limits = guestLimits(["b", "a"], 1, 777);
  if (!limits) throw Error();
  const key = { id: "guest", masked: "masked", accounts: ["a", "b"], ends_at: "1970-01-01T01:00:00Z" };
  expect(guestMatches(key, limits)).toBe(true);
  for (const change of [
    { accounts: undefined },
    { accounts: ["a", "c"] },
    { accounts: ["a", "b", "c"] },
    { ends_at: undefined },
    { ends_at: "1970-01-01T01:00:00.900Z" },
    { ended: true },
  ])
    expect(guestMatches({ ...key, ...change }, limits)).toBe(false);
});
