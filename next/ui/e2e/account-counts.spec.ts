import { expect, test } from "@playwright/test";
import { accountRow, goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

const later = new Date(Date.now() + 3_600_000).toISOString();
const base = { source: "login", state: "active", refreshable: false, extension: "test/alpha" };
const accounts = [
  { ...base, id: "ok-1" },
  { ...base, id: "cool-1", cooldowns: [{ scope: "account", kind: "rate_limit", until: later }] },
  { ...base, id: "banned-1", health: { state: "banned", why: "the provider closed this account" } },
  { ...base, id: "off-1", disabled: true },
  { ...base, id: "err-1", last_error: { code: "rate_limit", message: "429 too many requests" } },
  { ...base, id: "ghost-1", extension: "ghost/gone" },
];

test.beforeEach(async ({ page }) => {
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await route.fulfill({ json: { accounts } });
  });
});

test("Accounts and Home give the same accounts the same numbers", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await expect(
    page.getByText("6 accounts at 2 providers · 2 need you · 2 serving · 1 waiting · 1 turned off"),
  ).toBeVisible();
  const ghost = accountRow(page.getByRole("region", { name: "Needs you" }), "ghost-1");
  await expect(ghost.getByRole("img", { name: "Provider stopped" })).toBeVisible();
  await expect(ghost).toContainText("Gone is not running, so nothing reaches this account.");
  await ghost.getByRole("link", { name: "ghost-1", exact: true }).click();
  await expect(page.getByRole("main")).toContainText("Gone is not running, so nothing reaches this account.");

  await goTo(page, "Home");
  await expect(page.getByRole("heading", { level: 2, name: "Gone has nothing serving." })).toBeVisible();
  await expect(page.locator('[data-part="home-status"]')).toContainText(
    /2 serving · 1 waiting until .+ · 2 need you · 1 turned off/,
  );
  const band = page.locator('[data-part="needs-band"]');
  await expect(band).toHaveAttribute("aria-label", "Needs you");
  await expect(band.getByRole("listitem")).toHaveCount(2);
  for (const id of ["banned-1", "ghost-1"])
    await expect(band.getByRole("link", { name: id, exact: true })).toBeVisible();
  await expect(band.getByRole("listitem").filter({ hasText: "ghost-1" })).toContainText("Open Extensions");
  const quota = page.locator('[data-part="home-quota"]');
  await expect(quota.getByRole("region", { name: "Alpha", exact: true })).toContainText("2 of 5 serving");
  await expect(quota.getByRole("region", { name: "Gone", exact: true })).toContainText("0 of 1 serving");

  await page
    .getByRole("group", { name: "Show quota" })
    .getByRole("radio", { name: "By account", exact: true })
    .check();
  const cards = quota
    .getByRole("region", { name: "Alpha", exact: true })
    .locator('[data-part="home-account"]');
  await expect(cards).toHaveCount(5);
  const expected = [
    ["ok-1", "serving"],
    ["err-1", "serving"],
    ["cool-1", "waiting"],
    ["banned-1", "needs"],
    ["off-1", "off"],
  ] as const;
  for (const [i, [id, group]] of expected.entries()) {
    await expect(cards.nth(i).locator(`a[href="#/accounts/${id}"]`)).toBeVisible();
    await expect(cards.nth(i)).toHaveAttribute("data-group", group);
  }
});
