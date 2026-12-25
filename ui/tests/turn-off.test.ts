import { expect, test } from "bun:test";
import type { Account } from "../kit/api";
import { staysFor } from "../kit/base/toasts";
import { accountSwitches, rank } from "../kit/commands";
import { accountStatus } from "../kit/parts/status";
import { backOnToast, fullestReset, offChoices, turnedBackOn } from "../kit/parts/turnOff";

const NOW = new Date(2026, 11, 26, 17, 30).getTime();
const seconds = (hours: number) => NOW / 1000 + hours * 3600;
const work = {
  id: "work",
  label: "Work",
  source: "login",
  state: "active",
  extension: "pluxy/claude",
  quota: {
    quota: {
      limits: [
        { id: "week", used_percent: 40, resets_at: seconds(90) },
        { id: "five", used_percent: 95, resets_at: seconds(1) },
        { id: "past", used_percent: 99, resets_at: seconds(-1) },
      ],
    },
  },
} as unknown as Account;

test("an account can be off until tomorrow, until its fullest limit resets, or until it is turned on", () => {
  expect(offChoices(work, NOW).map((c) => [c.kind, c.until?.getTime()])).toEqual([
    ["tomorrow", new Date(2026, 11, 27).getTime()],
    ["reset", seconds(1) * 1000],
    ["mine", undefined],
  ]);
  expect(offChoices({ ...work, quota: undefined }, NOW).map((c) => c.kind)).toEqual(["tomorrow", "mine"]);
  expect(fullestReset([], NOW)).toBeUndefined();
});

test("an account that is off says when it comes back", () => {
  const off = { ...work, disabled: true, disabled_until: new Date(NOW + 3_600_000).toISOString() };
  const said = accountStatus(off, { now: NOW });
  expect(said.word).toStartWith("Off until ");
  expect(said.sentence).toContain("turns it on again by itself");
  expect(accountStatus({ ...work, disabled: true }, { now: NOW }).word).toBe("Turned off");
});

test("search turns an account off until tomorrow, and stays out of the way of its name", async () => {
  const turned: unknown[] = [];
  const list = accountSwitches(
    [work],
    () => "Work",
    async (a, off, until) => {
      turned.push([a.id, off, until?.getTime()]);
      return undefined;
    },
    NOW,
  );
  const found = (query: string) => list.filter((c) => rank(query, c) !== undefined).map((c) => c.label);
  expect(found("work")).toEqual([]);
  expect(found("tomorrow")).toEqual(["Turn off Work until tomorrow"]);
  expect(found("pause work")).toHaveLength(3);
  expect(await list[0]?.run?.()).toEqual({ done: "Turned off" });
  expect(turned).toEqual([["work", true, new Date(2026, 11, 27).getTime()]]);
});

test("the notice that an account is on again stays until it is read, and only core's own turn makes one", () => {
  expect(turnedBackOn({ id: "a", name: "Work", turned_back_on: true })).toBe("Work");
  expect(turnedBackOn({ id: "a", name: "Work", old_state: "disabled", state: "ok" })).toBeUndefined();
  expect(staysFor(backOnToast("Work"))).toBeUndefined();
});
