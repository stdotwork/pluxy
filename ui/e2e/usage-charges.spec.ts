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
    { account: "studio-plan", cost_usd: 12 },
    { account: "studio-plan", cost_usd: 1, paid_extra: true },
    { account: "build-api", cost_usd: 3, account_kind: "api_key" },
    { account: "other-api", cost_usd: 25, account_kind: "api_key", device: "cd".repeat(16) },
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
  await page.goto(`${core.base}/panel/#/usage?show=perUse&account=plan`);
  await expect(page.getByText("No pay-per-use charges recorded.")).toBeVisible();
  await expect(page.getByRole("region", { name: "Estimated charges by account" })).toHaveCount(0);
});
