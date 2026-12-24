import { expect, type Page, test } from "@playwright/test";
import { accountRow, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const COUNT = 150;
const LATE_MS = 20_000;

const refresh = (page: Page) => page.getByRole("button", { name: "Refresh", exact: true });
const said = (page: Page) => page.locator('[data-part="page-refresh"]:not([inert] *) [role="status"]');
const notice = (page: Page) => page.locator('[data-part="refresh-notice"]:not([inert] *)');
const marks = (page: Page) => page.locator('[data-part="quota-missed"]');
const left = (page: Page, id: string) => accountRow(page, id).getByRole("meter").first();
const scroller = (page: Page) => page.locator('[data-part="main"]');

async function manyAccounts(page: Page) {
  const quota = { used: 10, broken: new Set<string>(), silent: new Set<string>() };
  await page.route(/\/v0\/management\/accounts$/, async (route) => {
    const reply = await route.fetch();
    const { accounts } = await reply.json();
    const { quota: _, no_quota: __, ...one } = accounts.find((a: { id: string }) => a.id === "work-max");
    const many = Array.from({ length: COUNT }, (_, i) => ({
      ...one,
      id: `many-${i}`,
      name: `Many ${i}`,
      label: `Many ${i}`,
    }));
    await route.fulfill({ response: reply, json: { accounts: many } });
  });
  await page.route(/\/accounts\/many-\d+\/quota/, async (route) => {
    const id = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    if (quota.silent.has(id)) return;
    if (quota.broken.has(id))
      return route.fulfill({ status: 502, json: { error: { code: "unavailable", message: "down" } } });
    const limits = [{ id: "five", window_seconds: 18_000, used_percent: quota.used }];
    return route.fulfill({ json: { quota: { limits }, fetched_at: new Date().toISOString() } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await expect(page.locator('[data-part="account-row"]')).toHaveCount(COUNT);
  await refresh(page).click();
  await expect(said(page)).toHaveText("Page refreshed", { timeout: 60_000 });
  return quota;
}

for (const { name, size } of [
  { name: "a wide window", size: { width: 1280, height: 800 } },
  { name: "a phone", size: { width: 390, height: 844 } },
]) {
  test(`one quota read of 150 that fails is named, marked and tried again on ${name}`, async ({ page }) => {
    test.setTimeout(120_000);
    await page.setViewportSize(size);
    const quota = await manyAccounts(page);
    await scroller(page).evaluate((e) => {
      e.scrollTop = 3000;
    });
    const at = await scroller(page).evaluate((e) => e.scrollTop);
    quota.broken.add("many-77");
    quota.used = 60;
    await page.clock.install();
    await page.keyboard.press("r");
    await expect(notice(page)).toContainText("Could not refresh quota for Many 77.", { timeout: 60_000 });
    await expect(said(page)).toHaveText("Could not refresh quota for Many 77.");
    await expect(notice(page)).toBeInViewport({ ratio: 1 });
    expect(await scroller(page).evaluate((e) => e.scrollTop)).toBe(at);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await expect(left(page, "many-76")).toHaveAttribute("aria-label", /40% left/);
    await expect(left(page, "many-77")).toHaveAttribute("aria-label", /90% left/);
    await expect(marks(page)).toHaveCount(1);
    await expect(accountRow(page, "many-77").locator('[data-part="quota-missed"]')).toHaveText(
      /^Not refreshed, read \d/,
    );
    await page.clock.runFor(30_000);
    await expect(notice(page)).toBeVisible();

    await notice(page).getByRole("button", { name: "Try again" }).click();
    await expect(said(page)).toHaveText("Could not refresh quota for Many 77.", { timeout: 60_000 });
    await expect(marks(page)).toHaveCount(1);

    quota.broken.clear();
    quota.used = 70;
    await notice(page).getByRole("button", { name: "Try again" }).click();
    await expect(said(page)).toHaveText("Page refreshed", { timeout: 60_000 });
    await expect(notice(page)).toHaveCount(0);
    await expect(marks(page)).toHaveCount(0);
    await expect(left(page, "many-77")).toHaveAttribute("aria-label", /30% left/);
  });
}

test("many failed quota reads name three and open to all, and each leads to its account", async ({
  page,
}) => {
  test.setTimeout(120_000);
  const quota = await manyAccounts(page);
  for (const i of [3, 40, 77, 100, 149]) quota.broken.add(`many-${i}`);
  await refresh(page).click();
  await expect(notice(page)).toContainText("quota for Many 3, Many 40, Many 77 and 2 more.", {
    timeout: 60_000,
  });
  await notice(page).getByRole("button", { name: "and 2 more" }).click();
  await expect(notice(page).getByRole("link")).toHaveCount(5);
  await notice(page).getByRole("link", { name: "Many 149" }).click();
  await expect(page).toHaveURL(/#\/accounts\/many-149/);
  await expect(notice(page)).toHaveCount(0);
  await expect(marks(page)).toHaveText(/^Not refreshed, read /);
});

test("a quota read that never answers is named, and the other accounts are still read", async ({ page }) => {
  test.setTimeout(120_000);
  const quota = await manyAccounts(page);
  quota.silent.add("many-5");
  quota.used = 60;
  await refresh(page).click();
  await expect(notice(page)).toContainText("Could not refresh quota for Many 5.", { timeout: LATE_MS });
  await expect(left(page, "many-149")).toHaveAttribute("aria-label", /40% left/);
  await expect(marks(page)).toHaveCount(1);
  quota.silent.clear();
  await notice(page).getByRole("button", { name: "Try again" }).click();
  await expect(said(page)).toHaveText("Page refreshed", { timeout: 60_000 });
  await expect(marks(page)).toHaveCount(0);
});

test("the names of accounts that failed are hidden when names are hidden", async ({ page }) => {
  test.setTimeout(120_000);
  const quota = await manyAccounts(page);
  quota.broken.add("many-77");
  await refresh(page).click();
  await expect(notice(page)).toContainText("Many 77", { timeout: 60_000 });
  await goTo(page, "General");
  await page.getByRole("switch", { name: "Hide names" }).click();
  await page.keyboard.press("Escape");
  await expect(notice(page)).toContainText("Could not refresh quota for");
  await expect(notice(page)).not.toContainText("Many 77");
  await expect(said(page)).not.toContainText("Many 77");
});
