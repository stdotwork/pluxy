import { expect, test } from "bun:test";
import { renderToString } from "preact-render-to-string";
import { Meter, outShort, resetShort } from "../kit/base";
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
  expect(plain(html)).toBe("5h42%1h 30m");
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
  expect(plain(html)).toBe("5h0%2h");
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

test("the short reset counts hours and minutes under a day, and whole days after", () => {
  expect(resetShort(NOW + 45 * 60_000, NOW)).toBe("45m");
  expect(resetShort(NOW + 5 * HOUR + 10 * 60_000, NOW)).toBe("5h 10m");
  expect(resetShort(NOW + 3 * 24 * HOUR + 5 * HOUR, NOW)).toBe("3d");
  expect(resetShort(NOW + 3 * 24 * HOUR + 13 * HOUR, NOW)).toBe("4d");
  expect(resetShort(NOW - HOUR, NOW)).toBe("0s");
});

test("quota that runs out before it resets says when, in place of the reset time, and keeps both in words", () => {
  const html = renderToString(
    <Meter label="5h" left={25} resetsAt={NOW + 2 * HOUR} runsOutAt={NOW + 40 * 60_000} now={NOW} />,
  );
  expect(html).toMatch(/class="b-meter-reset" data-out[^>]*>Out in 40m</);
  const words = attr(html, "aria-valuetext") ?? "";
  expect(words).toContain("25% left, Runs out at this pace in 40m, ");
  expect(words).toContain("Resets in 2h, ");
});

test("the run-out time is rounded down to the hour or day", () => {
  expect(outShort(NOW + 59 * 60_000, NOW)).toBe("Out in 59m");
  expect(outShort(NOW + 119 * 60_000, NOW)).toBe("Out in 1h");
  expect(outShort(NOW + 47 * HOUR, NOW)).toBe("Out in 1d");
  expect(outShort(NOW + 1_000, NOW)).toBe("Out in 1m");
});
