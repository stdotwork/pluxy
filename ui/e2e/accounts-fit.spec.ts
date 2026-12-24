import { expect, type Locator, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const box = async (at: Locator) => {
  const found = await at.boundingBox();
  if (!found) throw new Error(`${at} is not on the page`);
  return found;
};
const overflow = (page: Page) =>
  page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);

for (const width of [1440, 1280, 1024, 768, 600, 390, 320])
  test(`search, Sort and Select fill their rows on Accounts at ${width} px`, async ({ page }) => {
    await page.setViewportSize({ width, height: 844 });
    await openPanel(page, core);
    await signIn(page, core);
    await goTo(page, "Accounts");
    const list = await box(page.locator(".al-sections"));
    const filter = await box(page.locator('[data-part="account-facts"]'));
    const find = await box(page.getByRole("searchbox", { name: "Find an account" }));
    const sort = await box(page.getByRole("combobox", { name: "Sort", exact: true }));
    const select = await box(page.getByRole("button", { name: "Select", exact: true }));
    expect(select.x + select.width).toBeCloseTo(list.x + list.width, 0);
    expect(select.y).toBe(sort.y);
    const first = find.y === sort.y ? find : sort;
    if (first.y >= filter.y + filter.height) expect(first.x).toBeCloseTo(list.x, 0);
    if (find.y < sort.y) expect(find.width).toBeCloseTo(list.width, 0);
    expect(await overflow(page)).toBe(0);
  });
