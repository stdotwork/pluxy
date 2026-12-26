import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

test.describe.configure({ timeout: 300_000 });

const core = useCore({ pool: true });

const WIDTHS = [
  { width: 390, height: 800 },
  { width: 1280, height: 800 },
  { width: 2560, height: 1080 },
];

const MINUTE = 60_000;
const HOUR = 60 * MINUTE;
const DAY = 24 * HOUR;

interface Moment {
  now: number;
  timezone: string;
  shows?: RegExp;
}

const zone = (offsetHours: number) =>
  offsetHours === 0 ? "UTC" : `Etc/GMT${offsetHours > 0 ? "-" : "+"}${Math.abs(offsetHours)}`;

const MOMENTS = [
  {
    name: "the 5-hour reset the same day",
    at: (reset: number): Moment => ({ now: reset - 30 * MINUTE, timezone: "UTC" }),
  },
  {
    name: "the 5-hour reset tomorrow",
    at: (reset: number): Moment => {
      const midnight = reset - HOUR;
      const hour = Math.floor((midnight % DAY) / HOUR);
      const offset = (24 - hour) % 24;
      return {
        now: reset - 4 * HOUR,
        timezone: zone(offset > 12 ? offset - 24 : offset),
        shows: /tomorrow|morgen/,
      };
    },
  },
  {
    name: "the weekly reset a full date away",
    at: (reset: number): Moment => ({ now: reset - 2 * HOUR - 4.1 * DAY, timezone: "UTC" }),
  },
];

const RESETS = ".b-meter-reset";

interface Fit {
  text: string;
  clippedLeft: number;
  clippedRight: number;
  outsideWindow: number;
  outsideView: number;
  headed: boolean;
  headedOver: boolean;
}

function measure(page: Page): Promise<Fit[]> {
  return page.evaluate((selector) => {
    const heads = [...document.querySelectorAll(".al-head-window")].filter(
      (h) => h.getBoundingClientRect().width > 0,
    );
    return [...document.querySelectorAll(selector)]
      .filter((el) => el.getBoundingClientRect().width > 0)
      .map((el) => {
        const box = el.getBoundingClientRect();
        const shown = [...el.childNodes].filter((n) =>
          n instanceof Element
            ? !n.classList.contains("sr-only") && n.getClientRects().length > 0
            : (n.textContent ?? "").trim() !== "",
        );
        const rects = shown.map((n) => {
          const range = document.createRange();
          range.selectNode(n);
          return range.getBoundingClientRect();
        });
        const text = {
          left: Math.min(...rects.map((r) => r.left)),
          right: Math.max(...rects.map((r) => r.right)),
        };
        const cell = el.closest(".al-window")?.getBoundingClientRect() ?? box;
        const headed = el.closest(".al-rows[data-headed]") !== null && heads.length > 0;
        const over = heads.some((h) => {
          const r = h.getBoundingClientRect();
          return r.left < box.right && r.right > box.left;
        });
        return {
          text: shown.map((n) => (n.textContent ?? "").trim()).join(" "),
          clippedLeft: Math.max(0, box.left - text.left),
          clippedRight: Math.max(0, text.right - box.right),
          outsideWindow: Math.max(0, cell.left - box.left, box.right - cell.right),
          outsideView: Math.max(0, -text.left, text.right - document.documentElement.clientWidth),
          headed,
          headedOver: over,
        };
      });
  }, RESETS);
}

async function expectWhole(page: Page, where: string, shows?: RegExp) {
  const fits = await measure(page);
  if (shows) {
    const titles = await page
      .locator(RESETS)
      .evaluateAll((els) => els.map((el) => el.getAttribute("title") ?? "").join("|"));
    expect(titles, where).toMatch(shows);
  }
  expect(fits.length, where).toBeGreaterThan(0);
  for (const f of fits) {
    const at = `${where}: "${f.text}"`;
    expect.soft(f.clippedLeft, `${at} clipped on the left`).toBeLessThanOrEqual(0.5);
    expect.soft(f.clippedRight, `${at} clipped on the right`).toBeLessThanOrEqual(0.5);
    expect.soft(f.outsideWindow, `${at} outside its window`).toBeLessThanOrEqual(0.5);
    expect.soft(f.outsideView, `${at} outside the page`).toBeLessThanOrEqual(0.5);
    if (f.headed) expect.soft(f.headedOver, `${at} has no heading over it`).toBe(true);
  }
}

async function expectAligned(page: Page) {
  const positions = await page.locator(".al-section:has(> .al-rows[data-headed])").evaluateAll((groups) =>
    groups.map((group) => {
      const edges = (selector: string) =>
        [...group.querySelectorAll(selector)].slice(0, 2).map((el) => {
          const { left, right } = el.getBoundingClientRect();
          return [left, right];
        });
      return {
        labels: edges(".al-head-window"),
        bars: edges(".b-meter-bar"),
        left: edges(".b-meter-value"),
        resets: edges(".b-meter-reset"),
      };
    }),
  );
  expect(positions.length).toBeGreaterThan(1);
  for (const group of positions) {
    for (const columns of Object.values(group)) expect(columns).toHaveLength(2);
    expect(group).toEqual(positions[0]);
  }
}

test("quota columns align across providers with different actions, including during keyboard selection", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await expect(page.locator(".al-head").first()).toBeVisible();
  await expectAligned(page);
  await page.getByRole("button", { name: "Select", exact: true }).press("Enter");
  const pick = page.getByRole("checkbox", { name: "Select Studio" });
  await pick.press("Space");
  await expect(pick).toBeChecked();
  await expectAligned(page);
  await expectWhole(page, "Selecting");
  await page.setViewportSize({ width: 1184, height: 800 });
  await expectAligned(page);
  await expectWhole(page, "Selecting in a narrower list");
  await page.getByRole("button", { name: "Done", exact: true }).press("Enter");
  await expect(pick).toHaveCount(0);
  await expectAligned(page);
});

for (const view of WIDTHS) {
  for (const { name, at } of MOMENTS) {
    for (const locale of ["en-US", "de-DE"]) {
      test(`reset times show whole in the Accounts list, Cards and Home at ${view.width}: ${name}, ${locale}`, async ({
        browser,
      }) => {
        const moment = at(Date.now() + 2 * HOUR);
        const context = await browser.newContext({ viewport: view, locale, timezoneId: moment.timezone });
        const page = await context.newPage();
        try {
          await page.clock.setFixedTime(new Date(moment.now));
          await openPanel(page, core);
          await signIn(page, core);

          await goTo(page, "Accounts");
          await expect(page.locator('[data-part="account-window"]').first()).toBeVisible();
          await expectWhole(page, "Accounts list", moment.shows);

          await core.mgmt("PATCH", "/appearance", { layout: { list: "cards" } });
          try {
            await page.reload();
            await expect(page.locator(".ac-card").first()).toBeVisible();
            await expectWhole(page, "Accounts cards");
          } finally {
            await core.mgmt("PATCH", "/appearance", { layout: { list: "table" } });
          }

          await goTo(page, "Overview");
          await expect(page.locator('[data-part="home-account"] .b-meter-reset').first()).toBeVisible();
          await expectWhole(page, "Overview");
          const cut = await page
            .locator('[data-part="home-account"] :is(.ha-word, .ha-when, .b-meter-value, .b-meter-reset)')
            .evaluateAll((ends) =>
              ends.filter((end) => end.scrollWidth > end.clientWidth).map((end) => end.textContent),
            );
          expect(cut, "Home").toEqual([]);
        } finally {
          await context.close();
        }
      });
    }
  }
}

for (const width of [390, 1280]) {
  test(`sign-in choices and a subscription's end sit inside their cards at ${width}px wide`, async ({
    page,
  }) => {
    await page.setViewportSize({ width, height: 800 });
    await openPanel(page, core, "/panel/#/accounts/codex-old/sign-in");
    await signIn(page, core);
    const choices = page.getByRole("list", { name: "How to sign in" }).getByRole("listitem");
    await expect(choices).toHaveCount(3);
    const look = await choices.evaluateAll((items) =>
      items.map((item) => {
        const row = item.querySelector(".method-row");
        if (!row) throw new Error("no sign-in choice row");
        const outer = item.getBoundingClientRect();
        const inner = row.getBoundingClientRect();
        return {
          inset: inner.left - outer.left >= 12 && outer.right - inner.right >= 12,
          divider: getComputedStyle(item).borderTopWidth,
        };
      }),
    );
    expect(look).toEqual([
      { inset: true, divider: "0px" },
      { inset: true, divider: "1px" },
      { inset: true, divider: "1px" },
    ]);

    await page.goto(`${core.base}/panel/#/accounts/home-max`);
    const limits = page.locator('[data-part="limits"]');
    const ends = limits.getByText("Subscription ends");
    await expect(ends).toBeVisible();
    const foot = limits.locator(".account-limits-foot");
    await expect(foot).toHaveCSS("border-top-width", "1px");
    const [card, line, label] = await Promise.all([
      limits.boundingBox(),
      ends.boundingBox(),
      limits.getByText("Weekly limit").first().boundingBox(),
    ]);
    if (!card || !line || !label) throw new Error("the quota card is not drawn");
    expect(line.x).toBeCloseTo(label.x, 0);
    expect(card.y + card.height - (line.y + line.height)).toBeGreaterThanOrEqual(12);
  });
}
