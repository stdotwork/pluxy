import { expect, test } from "bun:test";
import { endWhen } from "../kit/pages/requests";

const now = new Date(2026, 10, 27, 15, 0).getTime();
const at = (day: number, hour: number, minute: number) => new Date(2026, 10, day, hour, minute).toISOString();

test("a request from today is called today, not by today's weekday", () => {
  expect(endWhen(at(27, 14, 3), now, "en-US")).toBe("2:03 PM today");
});

test("a request from yesterday says yesterday", () => {
  expect(endWhen(at(26, 9, 5), now, "en-US")).toBe("yesterday 9:05 AM");
});

test("a request from the last week says its weekday and clock, and an older one only its date", () => {
  expect(endWhen(at(23, 14, 5), now, "en-US")).toBe("Mon 2:05 PM");
  expect(endWhen(at(21, 14, 5), now, "en-US")).toBe("Sat 2:05 PM");
  expect(endWhen(at(20, 14, 5), now, "en-US")).toBe("Nov 20");
});

test("the clock follows the locale's own, 24-hour in en-GB", () => {
  expect(endWhen(at(27, 14, 3), now, "en-GB")).toBe("14:03 today");
  expect(endWhen(at(26, 9, 5), now, "en-GB")).toBe("yesterday 09:05");
  expect(endWhen(at(23, 14, 5), now, "en-GB")).toBe("Mon 14:05");
  expect(endWhen(at(20, 14, 5), now, "en-GB")).toBe("20 Nov");
});

test("a time that cannot be read is shown as it came", () => {
  expect(endWhen("not a time", now, "en-US")).toBe("not a time");
});
