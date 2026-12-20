import { expect, type Page, test } from "@playwright/test";
import { factsShown, goTo, inHeader, openPanel, signIn, useCore } from "./support";

const core = useCore();

const account = (id: string, more: Record<string, unknown> = {}) => ({
  id,
  label: id,
  extension: "test/alpha",
  source: "login",
  state: "active",
  refreshable: false,
  ...more,
});

const pool = [
  account("ok-b", { priority: 9 }),
  account("ok-a", { priority: 1 }),
  account("off-1", { disabled: true }),
  ...["out-1", "out-2", "out-3", "out-4", "out-5"].map((id) => account(id, { state: "reauth_required" })),
];

async function serve(page: Page) {
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET") return route.continue();
    return route.fulfill({
      status: 200,
      contentType: "application/json",
      body: JSON.stringify({ accounts: pool }),
    });
  });
}

const rows = (page: Page) => page.locator('[data-part="account-row"] .al-name');
const fact = (page: Page, text: string) =>
  page.locator('[data-part="account-facts"]').getByRole("button", { name: text, exact: true });

test("Home's needs list opens Accounts on those that need you; the facts line filters and Sort orders", async ({
  page,
}) => {
  await serve(page);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Home");
  const band = page.locator('[data-part="needs-band"]');
  await band.getByRole("link", { name: "2 more on Accounts", exact: true }).click();
  await expect(page).toHaveURL(/#\/accounts\?show=needs$/);
  await expect(rows(page)).toHaveText(["out-1", "out-2", "out-3", "out-4", "out-5"]);
  await expect(fact(page, "5 need you")).toHaveAttribute("aria-pressed", "true");

  await fact(page, "2 serving").click();
  await expect(rows(page)).toHaveText(["ok-b", "ok-a"]);
  await expect(page).toHaveURL(/#\/accounts\?show=serving$/);
  await fact(page, "2 serving").click();
  await expect(rows(page)).toHaveCount(8);
  await expect(page).toHaveURL(/#\/accounts$/);
  await expect
    .poll(() => factsShown(page))
    .toBe("8 accounts across 1 AI service · 5 need you · 2 serving · 1 turned off");

  const sort = page.getByRole("combobox", { name: "Sort", exact: true });
  await expect(sort).toHaveText(/Order pluxy uses/);
  await sort.click();
  await page.getByRole("option", { name: "Needs you first" }).click();
  await expect(sort).toHaveText(/Needs you first/);
  await expect(rows(page)).toHaveText(["out-1", "out-2", "out-3", "out-4", "out-5", "ok-b", "ok-a", "off-1"]);
  await sort.focus();
  await page.keyboard.press("ArrowDown");
  await expect(page.getByRole("listbox", { name: "Sort" })).toBeVisible();
  await page.keyboard.press("Home");
  await page.keyboard.press("ArrowDown");
  await page.keyboard.press("Enter");
  await expect(page.getByRole("listbox", { name: "Sort" })).toHaveCount(0);
  await expect(sort).toHaveText(/Name/);
  await expect(rows(page)).toHaveText(["off-1", "ok-a", "ok-b", "out-1", "out-2", "out-3", "out-4", "out-5"]);
  await expect(page).toHaveURL(/#\/accounts\?sort=name$/);
  await page.reload();
  await expect(page.getByRole("combobox", { name: "Sort", exact: true })).toHaveText(/Name/);
});

test("Select works in Cards, and the choice carries over to List", async ({ page }) => {
  await serve(page);
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Accounts");
  await page
    .getByRole("group", { name: "Show accounts as" })
    .getByRole("radio", { name: "Cards", exact: true })
    .check();
  await expect(page.locator('[data-part="account-card"]')).toHaveCount(8);
  await page.getByRole("button", { name: "Select", exact: true }).click();
  const bar = page.getByRole("toolbar", { name: "Actions for the selected accounts" });
  for (const id of ["out-1", "off-1"])
    await page.getByRole("checkbox", { name: `Select ${id}`, exact: true }).check();
  await expect(bar).toContainText("2 selected");
  await expect(page.locator('[data-part="account-card"][data-selected]')).toHaveCount(2);
  await page.setViewportSize({ width: 560, height: 800 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBe(0);
  await (
    await inHeader(
      page,
      page.getByRole("group", { name: "Show accounts as" }).getByRole("radio", { name: "List", exact: true }),
    )
  ).check();
  await expect(bar).toContainText("2 selected");
  await expect(page.getByRole("checkbox", { name: "Select out-1", exact: true })).toBeChecked();
});
