import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const bars = (page: Page) => page.locator('[data-part="usage-chart"] .chart-bar');
const names = (page: Page) => page.locator('[data-part="usage-breakdown"] tbody .usage-name');
const requests = (page: Page) => page.locator('.usage-tile[data-metric="requests"] .usage-tile-value');
const chip = (page: Page) => page.getByRole("button", { name: /^Day is Yesterday/ });
const count = async (page: Page) => Number(((await requests(page).textContent()) ?? "").replace(/\D/g, ""));

for (const timezoneId of ["Australia/Melbourne", "Asia/Kolkata"])
  test.describe(timezoneId, () => {
    test.use({ timezoneId });
    test("yesterday's bar opens yesterday, and a tool on it shows the accounts that answered", async ({
      page,
    }) => {
      await page.setViewportSize({ width: 1440, height: 900 });
      await openPanel(page, core);
      await signIn(page, core);
      await goTo(page, "Usage");
      await expect(bars(page)).toHaveCount(8);
      const yesterday = bars(page).nth(6);
      const said = Number(/: ([\d,]+) request/.exec((await yesterday.getAttribute("aria-label")) ?? "")?.[1]);
      expect(said).toBeGreaterThan(0);
      await yesterday.click();
      await expect(chip(page)).toBeVisible();
      await expect(requests(page)).toHaveText(said.toLocaleString());
      await expect.poll(() => bars(page).count()).toBeGreaterThanOrEqual(23);

      await names(page).filter({ hasText: "Claude Code" }).click();
      await expect(page.getByRole("button", { name: /^Tool is Claude Code/ })).toBeVisible();
      await expect(page.getByRole("radio", { name: "Account", exact: true })).toBeChecked();
      await expect.poll(() => names(page).count()).toBeGreaterThan(1);
      const used = await count(page);
      expect(used).toBeGreaterThan(0);
      expect(used).toBeLessThan(said);
      await expect(page.getByRole("link", { name: "See these requests" })).toHaveCount(0);

      await page.reload();
      await expect(chip(page)).toBeVisible();
      await expect(requests(page)).toHaveText(used.toLocaleString());

      await chip(page).click();
      await expect(bars(page)).toHaveCount(8);
      await expect(page.getByRole("button", { name: /^Tool is Claude Code/ })).toBeVisible();
    });
  });

test("a day opens by keyboard with focus on its range, and Back returns to the week", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Usage");
  await expect(bars(page)).toHaveCount(8);
  await bars(page).last().focus();
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("Enter");
  await expect(chip(page)).toBeFocused();
  const week = page.getByRole("radio", { name: "7 days", exact: true });
  await expect(week).not.toBeChecked();
  await week.check();
  await expect(chip(page)).toHaveCount(0);
  await expect(bars(page)).toHaveCount(8);
  await bars(page).last().focus();
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("Enter");
  await expect(chip(page)).toBeFocused();
  await page.goBack();
  await expect(bars(page)).toHaveCount(8);
  await page.getByRole("button", { name: "Show the numbers" }).click();
  await page.locator('[data-part="usage-numbers"]').getByRole("link").nth(-2).click();
  await expect(chip(page)).toBeVisible();
  await page.getByRole("radio", { name: "30 days", exact: true }).check();
  await expect(chip(page)).toHaveCount(0);
  await expect(bars(page)).toHaveCount(31);
});

test.describe("touch", () => {
  test.use({ hasTouch: true, viewport: { width: 390, height: 844 } });
  test("a tap opens a day on a phone, and nothing runs off the page", async ({ page }) => {
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Usage");
    await expect(bars(page)).toHaveCount(8);
    await bars(page).nth(6).tap();
    await expect.poll(() => bars(page).count()).toBeGreaterThanOrEqual(23);
    await expect(chip(page)).toBeInViewport({ ratio: 1 });
    await expect(page.locator('[data-part="usage-chart"]')).toContainText(/requests? yesterday, \d+ failed/);
    expect(await page.getByRole("main").evaluate((el) => el.scrollWidth - el.clientWidth)).toBe(0);
  });
});
