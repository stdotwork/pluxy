import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const bars = (page: Page) => page.locator('[data-part="usage-panel"] .ch-column');
const requests = (page: Page) => page.locator('.usage-tile[data-metric="requests"] .usage-tile-value');
const stepper = (page: Page) => page.locator('[data-part="usage-day"]');
const count = async (page: Page) => Number(((await requests(page).textContent()) ?? "").replace(/\D/g, ""));

for (const timezoneId of ["Australia/Melbourne", "Asia/Kolkata"])
  test.describe(timezoneId, () => {
    test.use({ timezoneId });
    test("the day before is one step back from today, and holds what its column in the week says", async ({
      page,
    }) => {
      await openPanel(page, core);
      await signIn(page, core);
      await goTo(page, "Usage");
      await expect(bars(page)).toHaveCount(7);
      const label = (await bars(page).nth(5).getAttribute("aria-label")) ?? "";
      const said = Number(/: ([\d,]+)/.exec(label)?.[1]?.replace(/,/g, ""));
      expect(said).toBeGreaterThan(0);

      await page.getByRole("radio", { name: "Day", exact: true }).check();
      await expect(stepper(page).getByRole("button", { name: "The day after" })).toBeDisabled();
      await stepper(page).getByRole("button", { name: "The day before" }).click();
      await expect(requests(page)).toHaveText(said.toLocaleString("en-US"));
      await expect.poll(() => bars(page).count()).toBeGreaterThanOrEqual(23);

      await page
        .locator('[data-part="usage-breakdown"]')
        .getByRole("button", { name: "Claude Code", exact: true })
        .click();
      await expect(page.getByRole("button", { name: /^Tool is Claude Code/ })).toBeFocused();
      await expect(page.getByRole("radio", { name: "Account", exact: true })).toBeChecked();
      await expect.poll(() => count(page)).toBeLessThan(said);
      const used = await count(page);
      expect(used).toBeGreaterThan(0);

      await page.reload();
      await expect(requests(page)).toHaveText(used.toLocaleString("en-US"));
      await page.getByRole("radio", { name: "7 days", exact: true }).check();
      await expect(bars(page)).toHaveCount(7);
      await expect(stepper(page)).toHaveCount(0);
      await expect(page.getByRole("button", { name: /^Tool is Claude Code/ })).toBeVisible();
    });
  });
