import { expect, test } from "bun:test";
import { renderToString } from "preact-render-to-string";
import { WindowMeter } from "../kit/base";

const NOW = Date.parse("2026-12-01T12:00:00Z");
const HOUR = 3_600_000;

test("a pooled meter says its number covers every account, and says in words when it runs out fast", () => {
  const html = renderToString(
    <WindowMeter
      label="5-hour"
      now={NOW}
      source={{
        kind: "pool",
        members: [
          { id: "a", name: "Work", usedPercent: 90, resetsAt: NOW + 4 * HOUR, windowMs: 5 * HOUR },
          { id: "b", name: "Home", usedPercent: 80, resetsAt: NOW + 4 * HOUR, windowMs: 5 * HOUR },
        ],
      }}
    />,
  );
  expect(html).toContain("left across 2 accounts");
  expect(html).toContain("Running out fast");
  expect(html).toContain("at this rate it runs out before it resets");
  expect(html).not.toContain("Ahead of pace");
});

test("one account's meter says only what is left", () => {
  const html = renderToString(
    <WindowMeter
      label="Weekly"
      now={NOW}
      source={{ kind: "one", reading: { usedPercent: 10, resetsAt: NOW + 24 * HOUR, windowMs: 168 * HOUR } }}
    />,
  );
  expect(html).toContain(">left<");
  expect(html).not.toContain("across");
  expect(html).not.toContain("Running out fast");
});

test("a used-up limit shows its reset without predicting that it will run out", () => {
  const html = renderToString(
    <WindowMeter
      label="5-hour"
      now={NOW}
      source={{ kind: "one", reading: { usedPercent: 100, resetsAt: NOW + 2 * HOUR, windowMs: 5 * HOUR } }}
    />,
  );
  expect(html).toContain(">0%<");
  expect(html).toContain("resets in 2h");
  expect(html).not.toContain("Running out fast");
});

test("a pooled meter counts only the accounts its number is the mean of", () => {
  const html = renderToString(
    <WindowMeter
      label="5-hour"
      now={NOW}
      source={{
        kind: "pool",
        members: [
          { id: "a", name: "Work", usedPercent: 0, resetsAt: NOW + HOUR, windowMs: 5 * HOUR },
          { id: "b", name: "Old", note: "Needs sign-in" },
          { id: "c", name: "Home", usedPercent: 80, resetsAt: NOW + HOUR, windowMs: 5 * HOUR },
        ],
      }}
    />,
  );
  expect(html).toContain("60%");
  expect(html).toContain("left across 2 of 3 accounts");
});
