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

async function manyAccounts(page: Page, count = COUNT, named = (i: number) => `Many ${i}`) {
  const quota = { used: 10, broken: new Set<string>(), silent: new Set<string>(), asked: [] as string[] };
  await page.route(/\/v0\/management\/accounts$/, async (route) => {
    const reply = await route.fetch();
    const { accounts } = await reply.json();
    const { quota: _, no_quota: __, ...one } = accounts.find((a: { id: string }) => a.id === "work-max");
    const many = Array.from({ length: count }, (_, i) => ({
      ...one,
      id: `many-${i}`,
      name: named(i),
      label: named(i),
    }));
    await route.fulfill({ response: reply, json: { accounts: many } });
  });
  await page.route(/\/accounts\/many-\d+\/quota/, async (route) => {
    const id = new URL(route.request().url()).pathname.split("/").at(-2) ?? "";
    quota.asked.push(id);
    if (quota.silent.has(id)) return;
    if (quota.broken.has(id))
      return route.fulfill({ status: 502, json: { error: { code: "unavailable", message: "down" } } });
    const limits = [{ id: "five", window_seconds: 18_000, used_percent: quota.used }];
    return route.fulfill({ json: { quota: { limits }, fetched_at: new Date().toISOString() } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await expect(page.locator('[data-part="account-row"]')).toHaveCount(count);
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
    await page.clock.install();
    const quota = await manyAccounts(page);
    await scroller(page).evaluate((e) => {
      e.scrollTop = 3000;
    });
    const at = await scroller(page).evaluate((e) => e.scrollTop);
    quota.broken.add("many-77");
    quota.used = 60;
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

const manyIds = (count: number) => Array.from({ length: count }, (_, i) => `many-${i}`);

test("accounts asked first that never answer do not keep the others from being read", async ({ page }) => {
  test.setTimeout(120_000);
  const quota = await manyAccounts(page);
  const first = ["many-0", "many-1", "many-2"];
  for (const id of first) quota.silent.add(id);
  quota.used = 60;
  for (const again of [refresh(page), notice(page).getByRole("button", { name: "Try again" })]) {
    quota.asked.length = 0;
    await again.click();
    await expect(said(page)).toHaveText("");
    await expect(said(page)).toHaveText("Could not refresh quota for Many 0, Many 1, Many 2.", {
      timeout: LATE_MS,
    });
    expect([...quota.asked].sort()).toEqual(manyIds(COUNT).sort());
    await expect(marks(page)).toHaveCount(first.length);
    await expect(left(page, "many-3")).toHaveAttribute("aria-label", /40% left/);
    await expect(left(page, "many-149")).toHaveAttribute("aria-label", /40% left/);
  }
  expect(quota.asked.slice(-first.length)).toEqual(first);
  quota.silent.clear();
  await notice(page).getByRole("button", { name: "Try again" }).click();
  await expect(said(page)).toHaveText("Page refreshed", { timeout: 60_000 });
  await expect(marks(page)).toHaveCount(0);
});

test("a provider that never answers stops being asked after a few of its accounts", async ({ page }) => {
  test.setTimeout(120_000);
  const quota = await manyAccounts(page);
  for (const id of manyIds(COUNT)) quota.silent.add(id);
  quota.asked.length = 0;
  await refresh(page).click();
  await expect(notice(page)).toContainText("and 147 more", { timeout: 60_000 });
  expect(quota.asked.length).toBeLessThan(9);
  await expect(marks(page)).toHaveCount(COUNT);
});

const email = (i: number) => `person${i}@example.com`;

test.describe("Refresh on a landscape phone", () => {
  test.use({ viewport: { width: 568, height: 320 }, hasTouch: true });

  test("reading every failure and retrying keeps the scrolled page in view", async ({ page }) => {
    const quota = await manyAccounts(page, 12, email);
    for (const id of manyIds(12)) quota.broken.add(id);
    const pane = scroller(page);
    const before = await pane.evaluate((e) => {
      e.scrollTop = 300;
      return { height: e.clientHeight, top: e.scrollTop };
    });
    await refresh(page).tap();
    await notice(page).getByRole("button", { name: "and 9 more" }).tap();
    const last = notice(page).getByRole("link", { name: email(11) });
    await last.scrollIntoViewIfNeeded();
    await expect(last).toBeInViewport({ ratio: 1 });
    expect(await pane.evaluate((e) => e.clientHeight)).toBeGreaterThanOrEqual(before.height / 2);
    const retry = notice(page).getByRole("button", { name: "Try again" });
    await expect(retry).toBeInViewport({ ratio: 1 });
    expect((await retry.boundingBox())?.height).toBeGreaterThanOrEqual(44);
    quota.broken.clear();
    quota.asked.length = 0;
    await retry.tap();
    await expect(notice(page)).toHaveCount(0);
    await expect(refresh(page)).toBeFocused();
    expect([...quota.asked].sort()).toEqual(manyIds(12).sort());
    expect(await pane.evaluate((e) => e.scrollTop)).toBe(before.top);
  });
});

for (const { count, width, height } of [
  { count: 150, width: 1280, height: 800 },
  { count: 20, width: 390, height: 844 },
  { count: 12, width: 844, height: 390 },
  { count: 12, width: 568, height: 320 },
  { count: 12, width: 390, height: 667 },
]) {
  test(`all ${count} failed accounts can be read from the first, by keyboard, at ${width}x${height}`, async ({
    page,
  }) => {
    test.setTimeout(120_000);
    await page.setViewportSize({ width, height });
    const quota = await manyAccounts(page, count, email);
    for (const id of manyIds(count)) quota.broken.add(id);
    const more = notice(page).getByRole("button", { name: `and ${count - 3} more` });
    const tryAgain = notice(page).getByRole("button", { name: "Try again" });
    const text = notice(page).locator("p");
    await page.keyboard.press("r");
    await expect(more).toHaveAttribute("aria-expanded", "false", { timeout: 60_000 });

    await more.focus();
    await page.keyboard.press("Enter");
    await expect(notice(page).getByRole("link", { name: email(3), exact: true })).toBeFocused();
    await expect(notice(page).getByRole("link")).toHaveCount(count);
    await text.evaluate((e) => {
      e.scrollTop = 0;
    });
    await expect(notice(page).getByRole("link", { name: email(0), exact: true })).toBeInViewport({
      ratio: 1,
    });
    const seen = await text.evaluate((e) => {
      const box = e.closest('[data-part="refresh-notice"]')?.getBoundingClientRect();
      const range = document.createRange();
      range.selectNodeContents(e);
      const words = range.getClientRects()[0];
      return { above: (box?.top ?? 0) - (words?.top ?? 0), share: (box?.height ?? 0) / innerHeight };
    });
    expect(seen.above).toBeLessThanOrEqual(0);
    expect(seen.share).toBeLessThan(0.5);
    await expect(tryAgain).toBeInViewport({ ratio: 1 });

    const fewer = notice(page).getByRole("button", { name: "Show fewer" });
    await fewer.focus();
    await expect(fewer).toBeInViewport({ ratio: 0.9 });
    await page.keyboard.press("Enter");
    await expect(more).toBeFocused();

    await page.keyboard.press("Enter");
    await expect(notice(page).getByRole("link")).toHaveCount(count);
    await page.keyboard.press("r");
    await expect(said(page)).toHaveText("");
    await expect(said(page)).toHaveText(/and \d+ more/, { timeout: 60_000 });
    await expect(more).toHaveAttribute("aria-expanded", "false");
    expect(await notice(page).evaluate((e) => e.contains(document.activeElement))).toBe(true);

    await tryAgain.focus();
    quota.broken.clear();
    await page.keyboard.press("Enter");
    await expect(notice(page)).toHaveCount(0, { timeout: 60_000 });
    await expect(refresh(page)).toBeFocused();
  });
}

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
