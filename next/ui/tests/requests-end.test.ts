import { expect, test } from "bun:test";
import { endWhen } from "../kit/pages/requests";

const now = new Date(2026, 10, 27, 15, 0).getTime();
const at = (day: number, hour: number, minute: number) => new Date(2026, 10, day, hour, minute).toISOString();

test("a request from today is called today, not by today's weekday", () => {
  expect(endWhen(at(27, 14, 3), now)).toBe("2:03 PM today");
});

test("a request from yesterday says yesterday", () => {
  expect(endWhen(at(26, 9, 5), now)).toBe("yesterday 9:05 AM");
});

test("a request from the last week says its weekday and clock, and an older one only its date", () => {
  expect(endWhen(at(23, 14, 5), now)).toBe("Mon 2:05 PM");
  expect(endWhen(at(21, 14, 5), now)).toBe("Sat 2:05 PM");
  expect(endWhen(at(20, 14, 5), now)).toBe("Nov 20");
});

test("a time that cannot be read is shown as it came", () => {
  expect(endWhen("not a time", now)).toBe("not a time");
});
