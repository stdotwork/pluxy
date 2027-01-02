import { expect, test } from "@playwright/test";
import { closeSettings, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ pool: true });
const device = "ab".repeat(16);

test.beforeAll(async () => {
  const request = {
    timestamp: new Date().toISOString(),
    model: "fake-model",
    provider: "test/alpha",
    device,
    device_name: "Studio",
    account_kind: "oauth",
    status: 200,
  };
  const events = [
    { account: "plan", cost_usd: 50 },
    { account: "studio-plan", cost_usd: 12, key_id: "Avery" },
    { account: "studio-plan", cost_missing: "no_price", key_id: "Avery" },
    { account: "studio-plan", cost_usd: 1, paid_extra: true, key_id: "Avery" },
    { account: "build-api", cost_usd: 3, account_kind: "api_key", key_id: "Marcus" },
    { account: "build-api", cost_missing: "no_price", account_kind: "api_key", key_id: "Marcus" },
    { account: "other-api", cost_usd: 25, account_kind: "api_key", device: "cd".repeat(16) },
    { account: "missing-plan", cost_missing: "no_price" },
    { account: "free", cost_usd: 0, account_kind: "api_key", model: "free" },
    { account: "unpriced", cost_missing: "no_price", account_kind: "api_key", model: "custom" },
  ].map((event, i) => ({ ...request, id: `usage-${i}`, ...event }));
  const added = await core.mgmt("POST", "/usage/import", { events });
  expect(added.body).toMatchObject({ imported: events.length });
});

test("Paid per use ranks imported charges independently of plans and preserves filters", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await openPanel(page, core);
  await signIn(page, core);
  const url = `${core.base}/panel/#/usage?range=30d&model=fake-model&device=${device}`;
  await page.goto(url);
  await page.getByRole("radio", { name: /^Paid per use/ }).check();
  const charges = page.getByRole("region", { name: "Estimated charges by account" });
  const links = charges.getByRole("link");
  await expect(links).toHaveCount(2);
  await expect(links.first()).toHaveAccessibleName(/build-api.*75%.*\$3\.00/);
  await expect(links.last()).toHaveAccessibleName(/studio-plan.*25%.*\$1\.00/);
  await expect(links.last()).toBeInViewport({ ratio: 1 });
  await page.keyboard.press("Tab");
  await expect(links.first()).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(page.getByText("No request pluxy keeps fits these filters.")).toBeVisible();
  const query = new URLSearchParams(new URL(page.url()).hash.split("?")[1]);
  expect(Object.fromEntries(query)).toEqual({
    account: "build-api",
    model: "fake-model",
    device,
    since: expect.any(String),
  });
  await page.goBack();
  await expect(links).toHaveCount(2);
  await goTo(page, "General");
  await page.getByRole("switch", { name: "Hide names" }).check();
  await closeSettings(page);
  await expect(links.first()).toHaveAccessibleName(/\*\*\*.*75%/);
  await expect(charges).not.toContainText("build-api");
  await expect(links.first()).not.toHaveAttribute("title", /build-api/);
  await links.first().click();
  await expect(page.getByText("No request pluxy keeps fits these filters.")).toBeVisible();
  expect(new URLSearchParams(new URL(page.url()).hash.split("?")[1]).get("account")).toBe("build-api");
});

test("a paying account opens the saved requests behind its estimate", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/usage?show=perUse&provider=demo%2Fclaude`);
  const charges = page.getByRole("region", { name: "Estimated charges by account" });
  await charges.getByRole("link", { name: /Claude API key/ }).click();
  await expect(page.getByRole("button", { name: /^Account is Claude API key/ })).toBeVisible();
  const priced = page.locator('[data-part="request-row"]').filter({ hasText: "$" }).first();
  await priced.click();
  await expect(page.locator('[data-part="detail"]')).toContainText("Paid per use");
});

test("unpriced or plan-only usage never suggests a charge", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/usage?show=perUse&model=custom`);
  await expect(page.getByText("No known price", { exact: true })).toBeVisible();
  await expect(page.getByRole("region", { name: "Estimated charges by account" })).toHaveCount(0);
  const card = page.getByRole("region", { name: "Paid and included" });
  await expect(card.getByRole("link", { name: /1 unpriced Paid per use/ })).toBeVisible();
  await page.goto(`${core.base}/panel/#/usage?model=free`);
  await expect(card.getByRole("definition").first()).toHaveText("$0.00");
  await expect(card).not.toContainText("unpriced");
  await page.goto(`${core.base}/panel/#/usage?show=perUse&account=plan`);
  await expect(page.getByText("No pay-per-use charges recorded.")).toBeVisible();
  await expect(page.getByRole("region", { name: "Estimated charges by account" })).toHaveCount(0);
});

test("older cores with only a period count cannot locate a missing price by day or hour", async ({
  page,
}) => {
  await page.route("**/v0/management/usage?*", async (route) => {
    const response = await route.fetch();
    const data = await response.json();
    for (const bucket of [
      ...data.series,
      ...(data.clock ?? []),
      ...(data.split ?? []).flatMap((s: { series: unknown[] }) => s.series),
    ]) {
      delete bucket.unpriced_requests;
      delete bucket.unpriced_subscription_requests;
    }
    await route.fulfill({ response, json: data });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/usage?show=perUse&model=custom`);
  await expect(page.locator('[data-metric="perUse"]')).toContainText("No known price");
  await expect(page.locator(".ch-column").last()).toHaveAttribute("aria-label", /—$/);
  await expect(page.locator(".ch-heat-cell[aria-label]").first()).toHaveAttribute("aria-label", /—$/);
  await expect(page.locator(".ch-incomplete-key")).toHaveCount(0);
});

test("missing prices stay beside the affected tool and account estimates", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/usage?show=perUse&model=fake-model&device=${device}`);
  const table = page.locator('[data-part="usage-breakdown"]');
  const paid = table.getByRole("row").filter({ hasText: "Marcus" });
  const plan = table.getByRole("row").filter({ hasText: "Avery" });
  await expect(paid.locator('[data-label="Paid per use"]')).toContainText(/\$3\.00.*1 unpriced/);
  await expect(plan.locator('[data-label="Paid per use"]')).not.toContainText("unpriced");
  await expect(plan.locator('[data-label="Covered by plans"]')).toContainText(/\$12\.00.*1 unpriced/);
  const charges = page.getByRole("region", { name: "Estimated charges by account" });
  await expect(charges.getByRole("link", { name: /build-api/ })).toHaveAccessibleName(/1 unpriced/);
  await expect(charges.getByRole("link", { name: /studio-plan/ })).not.toContainText("unpriced");
  const card = page.getByRole("region", { name: "Paid and included" });
  const missing = card.getByRole("link", { name: /missing-plan/ });
  await expect(missing).toHaveAccessibleName(/1 unpriced Covered by plans/);
  await expect(missing).not.toContainText("$");
  await expect(card.getByRole("link", { name: /build-api/ })).toContainText(/\$3\.00.*1 unpriced/);
  await expect(card.getByRole("link", { name: /studio-plan/ })).toContainText(/\$12\.00.*1 unpriced/);
});

test("a missing price on either side of a comparison cannot imply a change in spending", async ({ page }) => {
  const events: object[] = [];
  function record(account: string, daysAgo: number, cost: number | null) {
    events.push({
      id: `comparison-${events.length}`,
      timestamp: new Date(Date.now() - daysAgo * 86_400_000).toISOString(),
      model: "studio-text",
      provider: "test/alpha",
      device,
      account,
      account_kind: "api_key",
      status: 200,
      ...(cost === null ? { cost_missing: "no_price" } : { cost_usd: cost }),
    });
  }
  record("Design", 14, 2);
  record("Research", 9, 11);
  record("Research", 2, null);
  record("Build", 9, null);
  record("Build", 2, 8);
  record("Design", 9, 4);
  record("Design", 2, 2);
  for (const account of ["Support", "Nightly", "Office"]) record(account, 2, 3);
  const added = await core.mgmt("POST", "/usage/import", { events });
  expect(added.body).toMatchObject({ imported: events.length });

  await openPanel(page, core);
  await signIn(page, core);
  const url = `${core.base}/panel/#/usage?range=7d&show=perUse&by=account&model=studio-text&device=${device}`;
  await page.goto(url);
  const table = page.locator('[data-part="usage-breakdown"]');
  const change = (account: string) =>
    table.getByRole("row").filter({ hasText: account }).locator('[data-label="Change"]');
  await expect(change("Design")).toHaveText("50% down");
  await expect(change("Research")).toHaveText("—");
  await expect(change("Build")).toHaveText("—");
  const columns = page.locator(".ch-column");
  await expect(columns.nth(4)).toHaveAttribute("aria-label", /1 unpriced/);
  await expect(columns.nth(3)).toHaveAttribute("aria-label", /\$0\.00/);
  await expect(page.locator(".ch-heat-cell[aria-label*='1 unpriced']")).toHaveCount(1);
  const movers = page.getByRole("region", { name: "What changed most" });
  await expect(movers).toContainText("Design");
  await expect(movers).not.toContainText(/Research|Build/);
  await page.getByRole("radio", { name: "Day", exact: true }).check();
  const back = page.getByRole("button", { name: "The day before" });
  await back.click();
  await back.click();
  const driver = page.locator('[data-part="cost-driver"]');
  await expect(driver).toContainText("One request has no price.");
  await expect(driver).not.toContainText("peaked");
  await expect(driver).toContainText("known prices");
  await page.goto(url);

  await page.setViewportSize({ width: 390, height: 844 });
  const paid = page.getByRole("region", { name: "Paid and included" });
  await paid.getByRole("button", { name: /Show all/ }).click();
  const missing = paid.getByRole("link", { name: /Research.*1 unpriced/ });
  await expect(missing).toBeVisible();
  const query = new URLSearchParams((await missing.getAttribute("href"))?.split("?")[1]);
  expect(Object.fromEntries(query)).toMatchObject({ account: "Research", model: "studio-text", device });
  await paid.getByRole("button", { name: "Show fewer" }).click();
  await expect(missing).not.toBeVisible();

  const tile = page.locator('[data-metric="perUse"]');
  await page.goto(`${url}&account=Research`);
  await expect(tile).toContainText("No known price");
  await expect(tile).not.toContainText("$0.00");
  await expect(columns.nth(4)).toHaveAttribute("aria-label", /1 unpriced/);
  await expect(columns.nth(4)).not.toHaveAttribute("aria-label", /\$0\.00/);
  await expect(columns.nth(4).locator(".ch-incomplete")).toBeVisible();
  const hour = page.locator(".ch-heat-cell[data-incomplete]");
  await expect(hour).toHaveRole("link");
  await hour.focus();
  await expect(page.locator(".ch-heat .ch-tip")).toContainText("1 unpriced");
  await expect(movers).not.toContainText(/100% down|Nothing moved/);
  await page.goto(`${url}&account=Build`);
  await expect(tile).toContainText("$8.00");
  await expect(tile).toContainText("Some earlier prices are missing");
  await expect(tile).not.toContainText("New");
  await paid.getByRole("link", { name: "Yesterday’s costs" }).click();
  const day = new URLSearchParams(new URL(page.url()).hash.split("?")[1]);
  expect(Object.fromEntries(day)).toMatchObject({
    day: expect.any(String),
    show: "perUse",
    model: "studio-text",
    account: "Build",
    device,
  });
});
