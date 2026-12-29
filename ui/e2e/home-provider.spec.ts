import { expect, type Page, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });

const homeRow = (page: Page, provider: string) =>
  page.locator(`[data-part="home-provider"][data-provider="demo/${provider}"]`);
const sections = (page: Page) => page.locator('[data-part="account-provider"] h2');
const pick = (page: Page) => page.locator('[data-part="account-provider-pick"]');
const all = (page: Page) => page.getByRole("button", { name: "All 14", exact: true });
const find = (page: Page) => page.getByRole("searchbox", { name: "Find an account", exact: true });
const EVERY = ["ChatGPT (Codex)", "Antigravity", "Claude", "Gemini", "Grok (xAI)"];

async function openHome(page: Page) {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Overview");
  await expect(homeRow(page, "xai")).toBeVisible();
}

for (const [size, viewport] of [
  ["desktop", { width: 1440, height: 900 }],
  ["phone", { width: 390, height: 844 }],
] as const)
  test(`a provider on Overview opens its own accounts, and Back returns to it, on a ${size}`, async ({
    page,
  }) => {
    await page.setViewportSize(viewport);
    await openHome(page);
    for (const [provider, name] of [
      ["claude", "Claude"],
      ["gemini", "Gemini"],
      ["xai", "Grok (xAI)"],
    ] as const) {
      const row = homeRow(page, provider);
      await row.scrollIntoViewIfNeeded();
      const top = (await row.boundingBox())?.y ?? Number.NaN;
      await row.click();
      await expect(page).toHaveURL(new RegExp(`#/accounts\\?provider=demo%2F${provider}$`));
      await expect(sections(page)).toHaveText([name]);
      await expect(sections(page)).toBeInViewport();
      await expect(pick(page)).toBeInViewport();
      await expect(pick(page)).toHaveAttribute("aria-pressed", "true");
      await expect(pick(page)).toContainText(name);
      await expect(all(page)).toHaveAttribute("aria-pressed", "false");
      expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBe(0);

      await page.goBack();
      await expect(row).toBeFocused();
      await expect(row).toBeInViewport();
      await expect
        .poll(async () => Math.abs(((await row.boundingBox())?.y ?? Number.NaN) - top))
        .toBeLessThan(24);
    }
  });

test("the picked provider goes with one press, and the keyboard keeps its place", async ({ page }) => {
  await openHome(page);
  await homeRow(page, "gemini").focus();
  await page.keyboard.press("Enter");
  await expect(sections(page)).toHaveText(["Gemini"]);

  await pick(page).focus();
  await page.keyboard.press("Enter");
  await expect(sections(page)).toHaveText(EVERY);
  await expect(page).toHaveURL(/#\/accounts$/);
  await expect(pick(page)).toHaveCount(0);
  await expect(all(page)).toBeFocused();

  await page.goBack();
  await expect(homeRow(page, "gemini")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(sections(page)).toHaveText(["Gemini"]);
  await page.locator('[data-part="account-fact"][data-show="needs"]').click();
  await expect(page).toHaveURL(/#\/accounts\?show=needs$/);
  await expect(sections(page)).toHaveText(["ChatGPT (Codex)"]);
});

test("Sort, an account and a reload keep the provider, and Search reaches past it", async ({ page }) => {
  await openHome(page);
  await homeRow(page, "claude").click();
  await expect(sections(page)).toHaveText(["Claude"]);
  await page.getByRole("combobox", { name: "Sort", exact: true }).click();
  await page.getByRole("option", { name: "Name" }).click();
  await expect(page).toHaveURL(/#\/accounts\?provider=demo%2Fclaude&sort=name$/);
  await page.reload();
  await expect(sections(page)).toHaveText(["Claude"]);

  await page.locator('[data-part="account-row"]').getByRole("link", { name: "Work", exact: true }).click();
  await expect(page).toHaveURL(/#\/accounts\?provider=demo%2Fclaude&sort=name&pick=work-max$/);
  await page.goBack();
  await expect(sections(page)).toHaveText(["Claude"]);

  await find(page).fill("grok");
  await expect(page.getByText('No account matches "grok".')).toBeVisible();
  await page.getByRole("button", { name: "Search all accounts", exact: true }).click();
  await expect(sections(page)).toHaveText(["Grok (xAI)"]);
  await expect(find(page)).toHaveValue("grok");
  await expect(find(page)).toBeFocused();
});

test("Accounts opened from the menu or All accounts shows every provider", async ({ page }) => {
  await openHome(page);
  await homeRow(page, "claude").click();
  await expect(sections(page)).toHaveText(["Claude"]);
  await goTo(page, "Accounts");
  await expect(sections(page)).toHaveText(EVERY);
  await goTo(page, "Overview");
  await expect(page.locator("h1")).toBeFocused();
  await page.getByRole("link", { name: "All accounts", exact: true }).click();
  await expect(sections(page)).toHaveText(EVERY);
});

test("a provider picked among accounts that all serve goes too, and one with none left says so", async ({
  page,
}) => {
  await openHome(page);
  await page.route("**/v0/management/accounts", async (route) => {
    const response = await route.fetch();
    const body = (await response.json()) as { accounts: { id: string }[] };
    const accounts = body.accounts.filter((a) => ["work-max", "gemini-free"].includes(a.id));
    await route.fulfill({ response, json: { ...body, accounts } });
  });
  await page.reload();
  await homeRow(page, "gemini").click();
  await expect(sections(page)).toHaveText(["Gemini"]);
  await pick(page).focus();
  await page.keyboard.press("Enter");
  await expect(sections(page)).toHaveText(["Claude", "Gemini"]);
  await expect(page.locator("h1")).toBeFocused();

  await page.goto(`${core.base}/panel/#/accounts?provider=demo%2Fxai`);
  await expect(pick(page)).toContainText("Grok (xAI)0");
  await page.getByRole("button", { name: "Show all accounts", exact: true }).click();
  await expect(sections(page)).toHaveText(["Claude", "Gemini"]);
  await page.unrouteAll({ behavior: "wait" });
});

test("Back returns to the same place on Overview while the figures are still being read", async ({
  page,
}) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openHome(page);
  await expect(page.locator('[data-part="home-figure"]').first()).toBeVisible();
  const row = homeRow(page, "xai");
  await row.evaluate((el) => el.scrollIntoView({ block: "center" }));
  const top = (await row.boundingBox())?.y ?? Number.NaN;
  await row.click();
  await expect(sections(page)).toHaveText(["Grok (xAI)"]);

  const held = Promise.withResolvers<void>();
  await page.route(/\/v0\/management\/usage/, async (route) => {
    await held.promise;
    await route.continue();
  });
  await page.goBack();
  await expect(row).toBeFocused();
  await expect(page.locator('[data-part="home-figure"]')).toHaveCount(0);
  held.resolve();
  await expect(page.locator('[data-part="home-figure"]').first()).toBeVisible();
  await expect.poll(async () => Math.abs(((await row.boundingBox())?.y ?? Number.NaN) - top)).toBeLessThan(2);
});

test("Home left by another link after a return is not taken back to the provider", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openHome(page);
  const row = homeRow(page, "xai");
  await row.click();
  await expect(sections(page)).toHaveText(["Grok (xAI)"]);
  await page.goBack();
  await expect(row).toBeFocused();
  await page.goForward();
  await expect(sections(page)).toHaveText(["Grok (xAI)"]);
  await page.goBack();
  await expect(row).toBeFocused();

  const allAccounts = page.getByRole("link", { name: "All accounts", exact: true });
  for (const leave of [
    () => allAccounts.click(),
    async () => {
      await allAccounts.focus();
      await page.keyboard.press("Enter");
    },
  ]) {
    await leave();
    await expect(sections(page)).toHaveText(EVERY);
    await page.goBack();
    await expect(row).toBeVisible();
    await expect(page.locator("h1")).toBeFocused();
    await row.click();
    await expect(sections(page)).toHaveText(["Grok (xAI)"]);
    await page.goBack();
    await expect(row).toBeFocused();
  }
});

test("Overview opens an hour of requests and reveals all quota windows without another read", async ({
  page,
}) => {
  await page.setViewportSize({ width: 320, height: 700 });
  await openHome(page);
  const quota = page.locator('[data-part="home-quota"]');
  const work = quota.locator('[data-part="home-account"]').filter({ hasText: "Work" });
  await expect(work.getByRole("meter")).toHaveCount(1);
  const reads: string[] = [];
  page.on("request", (r) => {
    if (new URL(r.url()).pathname.endsWith("/quota")) reads.push(r.url());
  });
  const limits = page.getByRole("button", { name: "All limits" });
  await limits.focus();
  await page.keyboard.press("Space");
  await expect(work.getByRole("meter")).toHaveCount(2);
  await expect(work).toContainText("Weekly");
  await page.keyboard.press("Space");
  await expect(work.getByRole("meter")).toHaveCount(1);
  expect(reads).toEqual([]);
  const chart = page.getByRole("group", { name: "Requests by hour" });
  const columns = chart.locator(".ch-column");
  await expect(columns.first()).toBeVisible();
  for (const column of await columns.all()) {
    await column.focus();
    await expect(page.getByRole("tooltip")).toBeInViewport({ ratio: 1 });
  }
  const hour = chart.getByRole("link").last();
  await hour.focus();
  await page.keyboard.press("Enter");
  await expect(page).toHaveURL(/#\/requests\?since=/);
  const query = new URLSearchParams(new URL(page.url()).hash.split("?")[1]);
  expect(Date.parse(query.get("until") ?? "") - Date.parse(query.get("since") ?? "")).toBe(3_600_000);
});
