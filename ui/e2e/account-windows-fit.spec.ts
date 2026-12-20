import { expect, type Page, test } from "@playwright/test";
import { goTo, inHeader, openPanel, signIn, useCore } from "./support";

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

test("Home keeps pace markers clear of account percentages", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.getByRole("radio", { name: "By provider" }).check();
  for (const [width, name] of [
    [1280, /^Side project: (?:[^,]+, )?93% left/],
    [390, /^Spare: 12% left/],
  ] as const) {
    await page.setViewportSize({ width, height: 800 });
    const segment = page.getByRole("button", { name });
    const window = page.locator('[data-part="home-window"]').filter({ has: segment });
    const label = await window.locator(".hm-win-num").boundingBox();
    const tick = await segment.locator(".hm-seg-tick").boundingBox();
    if (!label || !tick) throw new Error(`Missing percentage or marker at ${width}px`);
    expect
      .soft(
        tick.y + tick.height <= label.y ||
          tick.y >= label.y + label.height ||
          tick.x + tick.width <= label.x ||
          tick.x >= label.x + label.width,
        `Marker covers the percentage at ${width}px`,
      )
      .toBe(true);
  }
});

test("a focused account shows its whole quota card over the narrow sidebar", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core);
  await signIn(page, core);
  const spare = page.getByRole("button", { name: /^Spare: 12% left/ });
  await spare.focus();
  const card = page.getByRole("dialog", { name: "Spare", exact: true });
  await expect(card).toBeVisible();
  const uncovered = await card.evaluate((panel) => {
    const { left, top } = panel.getBoundingClientRect();
    return panel.contains(document.elementFromPoint(left + 12, top + 12));
  });
  expect(uncovered).toBe(true);
  await page.keyboard.press("Escape");
  await expect(card).toBeHidden();
  await expect(spare).toBeFocused();
});

test("the bar key appears once on Home by provider and on the account, without hovering", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  const stripes = page.getByText(/The lighter part shows what comes back at reset/);
  const pace = page.getByText(/The line shows how much would be left at an even pace/);
  const key = page.getByRole("list", { name: "How to read the meters", exact: true });
  await expect(key).toHaveCount(1);
  await expect(key).toBeVisible();
  await expect(key.getByRole("listitem")).toHaveText(["Left now", "Back at reset", "Even pace"]);
  await page.getByRole("radio", { name: "By account" }).check();
  await expect(key).toBeHidden();
  const quota = page.getByRole("region", { name: "Quota", exact: true });
  await quota.getByRole("link", { name: /^Side project\b/ }).click();
  await expect(page.locator('[data-part="account-page"][data-status="exhausted"]')).toBeVisible();
  await expect(stripes).toBeVisible();
  await expect(pace).toBeVisible();
  await expect(quota).not.toContainText("Running out fast");
});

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

const RESETS = ".al-window-reset, .hq-mini-reset";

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
    const heads = [...document.querySelectorAll(".al-head-reset")].filter(
      (h) => h.getBoundingClientRect().width > 0,
    );
    return [...document.querySelectorAll(selector)]
      .filter((el) => el.querySelector(":scope > svg") !== null && el.getBoundingClientRect().width > 0)
      .map((el) => {
        const box = el.getBoundingClientRect();
        const shown = [...el.childNodes].filter((n) =>
          n instanceof Element ? !n.classList.contains("sr-only") : (n.textContent ?? "").trim() !== "",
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
        const cell = el.closest(".al-window, .hq-mini")?.getBoundingClientRect() ?? box;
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
  if (shows) expect(fits.map((f) => f.text).join("|"), where).toMatch(shows);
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
  const positions = await page.locator(".accounts-pool:has(> .al-rows[data-headed])").evaluateAll((groups) =>
    groups.map((group) => {
      const edges = (selector: string) =>
        [...group.querySelectorAll(selector)].slice(0, 2).map((el) => {
          const { left, right } = el.getBoundingClientRect();
          return [left, right];
        });
      return {
        labels: edges(".al-head-window"),
        headings: edges(".al-head-reset"),
        bars: edges(".al-window-track"),
        left: edges(".al-window-left"),
        resets: edges(".al-window-reset"),
      };
    }),
  );
  expect(positions.length).toBeGreaterThan(1);
  for (const group of positions) {
    for (const columns of Object.values(group)) expect(columns).toHaveLength(2);
    expect(group.headings).toEqual(group.resets);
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
      test(`reset times show whole in the Accounts list, Cards and Home by account at ${view.width}: ${name}, ${locale}`, async ({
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

          await (await inHeader(page, page.getByRole("radio", { name: "Cards", exact: true }))).check();
          await expect(page.locator(".ac-card").first()).toBeVisible();
          await expectWhole(page, "Accounts cards");
          await (await inHeader(page, page.getByRole("radio", { name: "List", exact: true }))).check();

          await goTo(page, "Home");
          await (await inHeader(page, page.getByRole("radio", { name: "By account", exact: true }))).check();
          await expect(page.locator(".hq-mini").first()).toBeVisible();
          await expectWhole(page, "Home by account");
        } finally {
          await context.close();
        }
      });
    }
  }
}
