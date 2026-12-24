import { expect, test } from "bun:test";
import { renderToString } from "preact-render-to-string";
import { Meter, resetWhen } from "../kit/base";
import { formatTime } from "../kit/time";
import { type Kit, KitContext } from "../kit/ui";

const NOW = Date.parse("2026-12-01T12:00:00Z");
const HOUR = 3_600_000;

const attr = (html: string, name: string) => html.match(new RegExp(`${name}="([^"]*)"`))?.[1];
const plain = (html: string) => html.replace(/<[^>]+>/g, "");
const tone = (html: string) => attr(html, "data-tone");

test("a meter is a label, a bar, the percentage left and the reset", () => {
  const html = renderToString(<Meter label="5h" left={42} resetsAt={NOW + 90 * 60_000} now={NOW} />);
  expect(html).toContain('class="b-meter-label">5h<');
  expect(html).toContain('role="meter"');
  expect(attr(html, "aria-label")).toBe("5h: 42% left");
  expect(attr(html, "aria-valuenow")).toBe("42");
  expect(attr(html, "aria-valuetext")).toMatch(/^42% left, Resets in 1h 30m, /);
  expect(html).toContain("width:42%");
  expect(html).toContain('class="b-meter-value" aria-hidden="true">42%<');
  expect(html).toContain('class="b-meter-reset"');
  expect(plain(html)).toBe(`5h42%${formatTime(NOW + 90 * 60_000, "clock")}`);
});

test("the fill is neutral, amber under 20% and red under 5%", () => {
  const at = (left: number) => tone(renderToString(<Meter left={left} now={NOW} />));
  expect(at(100)).toBe("ok");
  expect(at(20)).toBe("ok");
  expect(at(19)).toBe("warn");
  expect(at(5)).toBe("warn");
  expect(at(4)).toBe("danger");
  expect(at(0)).toBe("danger");
});

test("a theme moves the colour changes with meter.mid-below and meter.low-below", () => {
  const themes = {
    resolved: { tokens: { "meter.mid-below": "50", "meter.low-below": "15" } },
    subscribe: () => () => {},
  };
  const kit = { themes } as unknown as Kit;
  const at = (left: number) =>
    tone(
      renderToString(
        <KitContext.Provider value={kit}>
          <Meter left={left} now={NOW} />
        </KitContext.Provider>,
      ),
    );
  expect(at(50)).toBe("ok");
  expect(at(49)).toBe("warn");
  expect(at(15)).toBe("warn");
  expect(at(14)).toBe("danger");
});

test("a used-up limit draws no fill and keeps its reset", () => {
  const html = renderToString(<Meter label="5h" left={0} resetsAt={NOW + 2 * HOUR} now={NOW} />);
  expect(tone(html)).toBe("danger");
  expect(html).not.toContain("<i ");
  expect(attr(html, "aria-label")).toBe("5h: 0% left");
  expect(plain(html)).toBe(`5h0%${formatTime(NOW + 2 * HOUR, "clock")}`);
});

test("what is left is rounded and kept between 0 and 100", () => {
  expect(attr(renderToString(<Meter left={41.6} now={NOW} />), "aria-valuenow")).toBe("42");
  expect(attr(renderToString(<Meter left={-3} now={NOW} />), "aria-valuenow")).toBe("0");
  expect(renderToString(<Meter left={140} now={NOW} />)).toContain("width:100%");
});

test("an unread limit shows a dash and says Not read", () => {
  const html = renderToString(<Meter label="wk" now={NOW} />);
  expect(tone(html)).toBe("unread");
  expect(attr(html, "aria-label")).toBe("wk: Not read");
  expect(attr(html, "aria-valuetext")).toBe("Not read");
  expect(html).toContain('class="b-meter-value" aria-hidden="true">—<');
  expect(html).not.toContain("<i ");
});

test("a note replaces the bar and the percentage", () => {
  const html = renderToString(<Meter label="5h" note="No limit" tone="ok" now={NOW} />);
  expect(tone(html)).toBe("ok");
  expect(html).not.toContain('role="meter"');
  expect(html).not.toContain("b-meter-value");
  expect(plain(html)).toBe("5hNo limit");
  expect(tone(renderToString(<Meter note="Paused" now={NOW} />))).toBe("off");
});

test("a reset that has passed says Resets now and shows no countdown", () => {
  const html = renderToString(<Meter left={60} resetsAt={NOW - 1000} now={NOW} />);
  expect(attr(html, "aria-valuetext")).toBe("60% left, Resets now");
  expect(html).not.toContain("b-meter-reset");
});

test("the reset is a clock time within a day, a weekday within a week and a date after", () => {
  const noon = new Date(2026, 11, 1, 12).getTime();
  expect(resetWhen(noon + 5 * HOUR, noon, "en-US")).toMatch(/^5:00\sPM$/);
  expect(resetWhen(noon + 23 * HOUR, noon, "en-US")).toMatch(/^11:00\sAM$/);
  expect(resetWhen(noon + 3 * 24 * HOUR, noon, "en-US")).toBe("Fri");
  expect(resetWhen(noon + 7 * 24 * HOUR, noon, "en-US")).toBe("Dec 8");
  expect(resetWhen(noon + 5 * HOUR, noon, "de-DE")).toBe("17:00");
});

test("a stacked meter names its window for screen readers and says what the numbers are", () => {
  const html = renderToString(
    <Meter stacked name="Weekly" left={42} resetsAt={NOW + 3 * 24 * HOUR} now={NOW} />,
  );
  expect(attr(html, "aria-label")).toBe("Weekly: 42% left");
  expect(plain(html)).toBe(`42% leftresets ${formatTime(NOW + 3 * 24 * HOUR, "weekday")}`);
});
