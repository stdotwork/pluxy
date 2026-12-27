import { expect, test } from "@playwright/test";
import { goTo, openPanel, signIn, useCore } from "./support";

const core = useCore({ tools: "none" });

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

test("without services or tools, Overview offers one direct way to add an account", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 720 });
  await page.route("**/v0/management/accounts", async (route) => {
    if (route.request().method() !== "GET") return route.fallback();
    await route.fulfill({ json: { accounts: [] } });
  });
  await openPanel(page, core);
  await signIn(page, core);
  const add = page.getByRole("link", { name: "Add an account", exact: true });
  await expect(add).toBeInViewport();
  await expect(page.getByRole("main").getByRole("link", { name: /^More|^Connect a tool/ })).toHaveCount(0);
  await expect(page.getByRole("link", { name: "Guided setup" })).toBeVisible();
  await add.press("Enter");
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
  await expect(status).toContainText("No account is ready.");
  const band = page.getByRole("region", { name: "Needs you", exact: true });
  await expect(band.getByRole("listitem")).toHaveCount(2);
  const entry = (id: string) =>
    band.getByRole("listitem").filter({ has: page.getByRole("link", { name: id, exact: true }) });
  await expect(page.locator('[data-part="home-quota"]')).toContainText("None ready");
  await expect(entry("a").getByRole("button", { name: "Turn back on: a", exact: true })).toBeVisible();
  const signInAgain = entry("b").getByRole("link", { name: "Sign in again: b", exact: true });
  await expect(signInAgain).toHaveAttribute("href", "#/accounts/b/sign-in");
  await signInAgain.click();
  await expect(page.getByRole("heading", { level: 1, name: "b", exact: true })).toBeVisible();
  await expect(page.getByRole("region", { name: "Sign in again", exact: true })).toBeVisible();
});
