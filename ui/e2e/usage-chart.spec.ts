import { expect, test } from "@playwright/test";
import { goTo, inHeader, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

test.beforeEach(async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Usage");
});

test("API charges and subscription equivalents start at zero side by side", async ({ page }) => {
  await page.getByRole("radio", { name: /^Paid/ }).check();
  const chart = page.locator('[data-part="usage-chart"]');
  const bar = chart
    .locator('.chart-bar:has([data-outcome="charged"]):has([data-outcome="subscription"])')
    .first();
  await expect(bar).toBeVisible();
  const paid = await bar.locator('[data-outcome="charged"]').boundingBox();
  const covered = await bar.locator('[data-outcome="subscription"]').boundingBox();
  if (!paid || !covered) throw new Error("Missing spend bars");
  expect(paid.x + paid.width).toBeLessThanOrEqual(covered.x);
  expect(paid.y + paid.height).toBeCloseTo(covered.y + covered.height, 1);
  await bar.hover();
  const label = await bar.getAttribute("aria-label");
  expect(label).toMatch(/paid on API keys, .* covered by subscriptions/);
  await expect(chart.getByRole("tooltip")).toHaveText(label ?? "");
  await expect(chart.locator(".usage-readout")).toHaveText(label ?? "");
});

test("keyboard and hover share an exact readout and restore the focused day on pointer exit", async ({
  page,
}) => {
  const chart = page.locator('[data-part="usage-chart"]');
  const bars = chart.locator(".chart-bar");
  const tip = chart.getByRole("tooltip");
  const readout = chart.locator(".usage-readout");
  await bars.last().focus();
  await page.keyboard.press("ArrowLeft");
  const focus = bars.nth((await bars.count()) - 2);
  await expect(focus).toBeFocused();
  const text = await focus.getAttribute("aria-label");
  await expect(tip).toHaveText(text ?? "");
  await expect(readout).toHaveText(text ?? "");
  await bars.first().hover();
  await expect(tip).toHaveText((await bars.first().getAttribute("aria-label")) ?? "");
  await page.getByRole("heading", { level: 1 }).hover();
  await expect(readout).toHaveText(text ?? "");
  await page.keyboard.press("Escape");
  await expect(tip).toHaveCount(0);
  await expect(focus).toBeFocused();
});

test("a model used without a price is one press from its price form, and Cancel puts focus back", async ({
  page,
}) => {
  const prices = page.getByRole("region", { name: "Prices you set" });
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

test.describe("touch", () => {
  test.use({ hasTouch: true, viewport: { width: 320, height: 844 }, locale: "de-DE" });
  test("a tap on an hour leaves its time and count above the plot without a floating tooltip", async ({
    page,
  }) => {
    const chart = page.locator('[data-part="usage-chart"]');
    await expect(chart).toBeVisible();
    await page.evaluate(() => document.fonts.ready);
    const values = page.locator(".usage-tile-value");
    await expect(values).toHaveCount(4);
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
    const hours = await inHeader(page, page.getByRole("radio", { name: "24 hours" }));
    await hours.check();
    await expect.poll(() => chart.locator(".chart-bar").count()).toBeGreaterThanOrEqual(24);
    const hour = chart.getByRole("img").nth(3);
    await hour.tap();
    await expect(chart.locator(".usage-readout")).toHaveText((await hour.getAttribute("aria-label")) ?? "");
    await expect(chart.getByRole("tooltip")).toHaveCount(0);
    await expect(await inHeader(page, page.getByRole("radio", { name: "30 days" }))).toBeInViewport({
      ratio: 1,
    });
    expect(await page.getByRole("main").evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
  });
});
