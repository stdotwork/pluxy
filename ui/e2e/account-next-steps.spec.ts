import { expect, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore();

test("Add an account with no provider says a provider comes first and links to Extensions", async ({
  page,
}) => {
  await page.route("**/v0/management/login-methods", (route) => route.fulfill({ json: { extensions: [] } }));
  await openPanel(page, core);
  await signIn(page, core);
  await goTo(page, "Add an account");
  await expect(page.getByText("There is no AI service to sign in with yet.")).toBeVisible();
  await page.getByRole("main").getByRole("link", { name: "Open Extensions", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Extensions" })).toBeVisible();
});

test("Home with no account links to Add an account", async ({ page }) => {
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await route.fulfill({ json: { accounts: [] } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  await expect(page.getByText("Which AI account should pluxy use?")).toBeVisible();
  await page.getByRole("link", { name: "More", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Add an account" })).toBeVisible();
});

test("Home with every account out says so and leads to each fix", async ({ page }) => {
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    const out = { source: "login", refreshable: false, extension: "test/alpha" };
    await route.fulfill({
      json: {
        accounts: [
          { ...out, id: "a", state: "active", health: { state: "banned" } },
          { ...out, id: "b", state: "reauth_required" },
        ],
      },
    });
  });
  await openPanel(page, core);
  await signIn(page, core);
  const status = page.locator('[data-part="home-status"][data-verdict="nothing-serving"]');
  await expect(status).toContainText("Nothing is serving.");
  const band = page.getByRole("region", { name: "Needs you", exact: true });
  await expect(band.getByRole("listitem")).toHaveCount(2);
  const entry = (id: string) =>
    band.getByRole("listitem").filter({ has: page.getByRole("link", { name: id, exact: true }) });
  await expect(page.locator('[data-part="home-quota"]')).toContainText("0 of 2 serving");
  await expect(entry("a").getByRole("button", { name: "Turn back on: a", exact: true })).toBeVisible();
  const signInAgain = entry("b").getByRole("link", { name: "Sign in again: b", exact: true });
  await expect(signInAgain).toHaveAttribute("href", "#/accounts/b/sign-in");
  await signInAgain.click();
  await expect(page.getByRole("heading", { level: 1, name: "b", exact: true })).toBeVisible();
  await expect(page.getByRole("region", { name: "Sign in again", exact: true })).toBeVisible();
});
