import { expect, type Page, test } from "@playwright/test";
import { goTo, inHeader, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

test.beforeEach(async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Usage");
});

const panel = (page: Page) => page.locator('[data-part="usage-panel"]');
const bars = (page: Page) => panel(page).locator(".ch-column");
const heading = (page: Page) => page.getByRole("heading", { level: 1, name: "Requests", exact: true });

test("a day opens its requests, and a part of it those of that tool", async ({ page }) => {
  const day = bars(page).nth(5);
  const said = Number(
    /: ([\d,]+)/.exec((await day.getAttribute("aria-label")) ?? "")?.[1]?.replace(/,/g, ""),
  );
  expect(said).toBeGreaterThan(0);
  await day.locator("path[data-series]").first().click();
  await expect(heading(page)).toBeVisible();
  await expect(page.getByRole("button", { name: /^Tool or key is / })).toBeVisible();
  await expect(page.getByRole("button", { name: /^When is / })).toBeVisible();
  await page.goBack();
  await expect(bars(page)).toHaveCount(7);
  await bars(page).last().focus();
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("Enter");
  await expect(heading(page)).toBeVisible();
  await expect(page.getByRole("button", { name: /^When is / })).toBeVisible();
  await expect(page.getByRole("button", { name: /^Tool or key is / })).toHaveCount(0);
  const query = new URLSearchParams(new URL(page.url()).hash.split("?")[1]);
  const inDay = await core.mgmt<{ total_requests: number }>(
    "GET",
    `/usage?since=${query.get("since")}&until=${query.get("until")}`,
  );
  expect(inDay.body.total_requests).toBe(said);
});

test("an hour of the week opens the requests made in it", async ({ page }) => {
  const week = page.locator('[data-part="usage-week"]');
  const cell = week.getByRole("link").first();
  const said = Number(
    /: ([\d,]+)$/.exec((await cell.getAttribute("aria-label")) ?? "")?.[1]?.replace(/,/g, ""),
  );
  await cell.click();
  await expect(heading(page)).toBeVisible();
  const rows = page.locator('[data-part="request-row"]');
  await expect(rows.first()).toBeVisible();
  const query = new URLSearchParams(new URL(page.url()).hash.split("?")[1]);
  expect(query.get("at")).toMatch(/^\d-\d+$/);
  expect(said).toBeGreaterThan(0);
});

test("what changed most and the legend filter the page", async ({ page }) => {
  await panel(page).locator(".ch-legend").getByRole("button").first().click();
  const chip = page.locator('[data-part="usage-chip"]');
  await expect(chip).toHaveCount(1);
  await expect(page.getByRole("heading", { name: "Requests by account" })).toBeVisible();
  await chip.click();
  await expect(chip).toHaveCount(0);
  await page.goto(`${core.base}/panel/#/usage?range=day`);
  const mover = page.locator('[data-part="usage-movers"]').getByRole("button").first();
  if ((await mover.count()) === 0) return;
  await mover.click();
  await expect(chip).toHaveCount(1);
});

test("keyboard and pointer share one tooltip, and Escape closes it", async ({ page }) => {
  const tip = panel(page).locator(".ch-tip");
  await bars(page).last().focus();
  await page.keyboard.press("ArrowLeft");
  const focus = bars(page).nth(5);
  await expect(focus).toBeFocused();
  const name = async (i: number) =>
    ((await bars(page).nth(i).getAttribute("aria-label")) ?? "").split(":")[0] ?? "";
  await expect(tip.locator(".ch-tip-title")).toHaveText(await name(5));
  await bars(page).first().hover();
  await expect(tip.locator(".ch-tip-title")).toHaveText(await name(0));
  await page.getByRole("heading", { level: 1 }).hover();
  await expect(tip.locator(".ch-tip-title")).toHaveText(await name(5));
  await page.keyboard.press("Escape");
  await expect(tip).toHaveCount(0);
  await expect(focus).toBeFocused();
});

test("the count of requests without a price leads to the price form, and Cancel puts focus back", async ({
  page,
}) => {
  const prices = page.getByRole("region", { name: "Model prices" });
  await page.getByRole("button", { name: /without a known price/ }).click();
  const set = prices.getByRole("list", { name: "Used without a price" }).getByRole("button").first();
  const model = ((await set.getAttribute("aria-label")) ?? "").replace(/^Set a price for /, "");
  expect(model).not.toBe("");
  await set.click();
  await expect(prices.getByLabel("Model", { exact: true })).toHaveValue(model);
  await expect(prices.getByLabel("Input", { exact: true })).toBeFocused();
  await prices.getByRole("button", { name: "Cancel" }).click();
  await expect(prices.getByRole("spinbutton")).toHaveCount(0);
  await expect(prices.getByRole("button", { name: "Add a price" })).toBeFocused();
});

test.describe("on a narrow phone", () => {
  test.use({ hasTouch: true, viewport: { width: 320, height: 844 }, locale: "de-DE" });
  test("nothing wraps, overflows or runs off the page", async ({ page }) => {
    await expect(panel(page)).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    const values = page.locator(".usage-tile-value");
    await expect(values).toHaveCount(5);
    expect
      .soft(
        await values.evaluateAll((items) =>
          items
            .filter((el) => el.clientHeight > 1.5 * Number.parseFloat(getComputedStyle(el).lineHeight))
            .map((el) => el.textContent),
        ),
      )
      .toEqual([]);
    const cells = page.locator('[data-part="usage-breakdown"] td');
    await expect(cells.first()).toBeVisible();
    expect
      .soft(
        await cells.evaluateAll((items) =>
          items
            .filter((el) => el.scrollWidth > el.clientWidth + 1)
            .map((el) => el.getAttribute("data-label")),
        ),
      )
      .toEqual([]);
    const day = await inHeader(page, page.getByRole("radio", { name: "Day", exact: true }));
    await day.check();
    await expect.poll(() => bars(page).count()).toBeGreaterThanOrEqual(23);
    await expect(await inHeader(page, page.getByRole("radio", { name: "30 days" }))).toBeInViewport({
      ratio: 1,
    });
    expect(await page.getByRole("main").evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
  });
});
