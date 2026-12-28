import { readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { expect, test } from "@playwright/test";
import { nav, openPanel, setupFocus, signIn, useCore } from "./support";

const core = useCore({ firstRun: true });

test("with no account, Accounts names the page that adds one", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);
  await page.goto(`${core.base}/panel/#/accounts`);
  await expect(page.getByRole("heading", { level: 1, name: "Accounts" })).toBeVisible();
  const empty = page.locator('main [data-part="empty"]');
  await expect(empty).toContainText("Which accounts do you pay for?");
  await expect(empty).toContainText("Add a subscription or an API key.");
  await empty.getByRole("link", { name: "Add an account", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Add an account" })).toBeVisible();
});

test("with names hidden, Setup's focused window says so and shows them again, as the header strip does", async ({
  page,
}) => {
  await openPanel(page, core);
  await page.evaluate(() => localStorage.setItem("pluxy.privacy", "on"));
  await page.reload();
  await signIn(page, core);
  const hidden = setupFocus(page).locator('[data-part="privacy-toggle"]');
  await expect(hidden).toHaveText("Names hidden");
  await expect(hidden).toHaveAttribute("aria-pressed", "true");
  await hidden.click();
  await expect(hidden).toHaveCount(0);
  expect(await page.evaluate(() => localStorage.getItem("pluxy.privacy"))).toBeNull();
});

test("Control K in Setup's focused window opens no menu, there or once the person leaves it", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  await expect(setupFocus(page)).toBeVisible();
  await page.keyboard.press("Control+k");
  await expect(page.locator('[data-part="command"]')).toHaveCount(0);
  await page.goto(`${core.base}/panel/#/accounts`);
  await expect(page.getByRole("heading", { level: 1, name: "Accounts" })).toBeVisible();
  await expect(page.locator('[data-part="command"]')).toHaveCount(0);
  await page.keyboard.press("Control+k");
  await expect(page.getByRole("combobox")).toBeFocused();
});

test("retrying a failed first run puts keyboard focus on the recovered step", async ({ page }) => {
  const accountsRead = "**/v0/management/accounts";
  await page.route(accountsRead, (route) => route.abort());
  await openPanel(page, core);
  await signIn(page, core);

  const alert = setupFocus(page).getByRole("alert");
  await expect(alert).toContainText("Could not read setup.");
  await page.unroute(accountsRead);
  await alert.getByRole("button", { name: "Try again" }).press("Enter");

  await expect(page.getByRole("heading", { level: 2, name: "Connect an AI account" })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(page.getByRole("link", { name: "Use accounts from another computer" })).toBeFocused();
  await page.keyboard.press("Tab");
  await expect(
    page.locator('[data-part="setup-provider"][data-provider="claude"]').getByRole("button", {
      name: "Add",
      exact: true,
    }),
  ).toBeFocused();
});

test("the browser's Back goes to the step before, a reload stays, and a computer with accounts elsewhere can link", async ({
  page,
}) => {
  await openPanel(page, core);
  await signIn(page, core);
  const at = (step: string) =>
    expect(page.locator(`[data-part="setup-step"][data-step="${step}"]`)).toBeVisible();
  const open = (step: string) =>
    page.locator(`[data-part="setup-rail"] li[data-step="${step}"] button`).click();
  await at("accounts");
  await open("tools");
  await at("tools");
  await expect(page.getByText("Tools need a working AI account to send messages.")).toBeVisible();
  await page.reload();
  await at("tools");
  await open("done");
  await at("done");
  await page.goBack();
  await at("tools");
  await page.goBack();
  await at("accounts");
  await expect(page).toHaveURL(/#\/setup$/);
  await page.getByRole("link", { name: "Use accounts from another computer", exact: true }).click();
  await expect(page.getByLabel("Join code or address")).toBeFocused();
  await expect(page.getByRole("button", { name: "Add a computer" })).toHaveCount(0);
  await expect(setupFocus(page)).toBeVisible();
  await page.reload();
  await expect(page.getByLabel("Join code or address")).toBeFocused();
  await page.goBack();
  await at("accounts");
});

test("a first run opens Setup, and its steps lead from an account to a tool to Home", async ({ page }) => {
  await openPanel(page, core);
  await signIn(page, core);

  await expect(page.getByRole("heading", { level: 1, name: "Set up pluxy" })).toBeVisible();
  await expect(page).toHaveURL(/#\/setup$/);
  await expect(page.locator("html")).toHaveAttribute("data-page", "setup");
  await expect(setupFocus(page)).toBeVisible();
  await expect(nav(page)).toHaveCount(0);
  const rail = page.locator('[data-part="setup-rail"] li');
  await expect(rail).toHaveCount(3);
  await expect(rail.nth(0)).toHaveAttribute("data-state", "now");
  const screen = (step: string) => page.locator(`[data-part="setup-step"][data-step="${step}"]`);
  const primary = page.locator('[data-part="setup-foot"] [data-variant="primary"]');
  await expect(page.locator('[data-part="setup-step"]')).toHaveCount(1);

  await expect(screen("accounts")).toBeVisible();
  const kind = page.locator('[data-part="setup-provider"][data-provider="claude"]');
  await expect(kind).toContainText("Claude Code is installed on this computer");
  await kind.getByRole("button", { name: "Add", exact: true }).click();
  await expect(kind.locator('[data-part="method"]').first()).toBeVisible({ timeout: 20_000 });
  const packages = await core.mgmt<{ packages: { id: string; enabled: boolean }[] }>("GET", "/packages");
  expect(packages.body.packages).toContainEqual(
    expect.objectContaining({ id: "pluxy/claude", enabled: true }),
  );

  const accounts = screen("accounts");
  const addKey = async (key: string) => {
    const tile = accounts.locator('[data-part="method"]').filter({ hasText: "Test API key" });
    await tile.getByRole("button", { name: /^Start/ }).click();
    await expect(accounts.getByLabel("ID", { exact: true })).toHaveCount(0);
    await accounts.getByLabel("API key", { exact: true }).fill(key);
    await accounts
      .getByRole("list", { name: "Ways to add it" })
      .getByRole("button", { name: "Continue", exact: true })
      .click();
  };
  await addKey("test-good-key");
  await expect(accounts.locator('[data-part="setup-pool"] li')).toHaveCount(1);
  await expect(accounts.locator('[data-part="account-check"]')).toHaveText(
    "pluxy checked it with the service, and it works.",
  );
  await expect(accounts.getByLabel("Name", { exact: true })).toHaveCount(0);
  await expect(primary).toBeFocused();
  await expect(accounts).toContainText("If you add another Claude account, pluxy can switch to it");
  await accounts.getByRole("button", { name: "Add another", exact: true }).click();
  await addKey("test-good-key-2");
  await expect(accounts.locator('[data-part="setup-pool"] li')).toHaveCount(2);
  await expect(accounts.locator('[data-part="setup-pooled"]')).toBeVisible({ timeout: 15_000 });
  const made = await core.mgmt<{ accounts: { extension: string }[] }>("GET", "/accounts");
  expect(made.body.accounts.map((a) => a.extension)).toEqual(["pluxy/claude", "pluxy/claude"]);
  const pools = await core.mgmt<{ pools: { provider: string; accounts: string[] }[] }>("GET", "/setup");
  expect(pools.body.pools).toEqual([expect.objectContaining({ provider: "pluxy/claude" })]);
  expect(pools.body.pools[0]?.accounts).toHaveLength(2);
  await primary.click();

  await expect(screen("tools")).toBeVisible();
  await expect(page.getByRole("heading", { level: 2, name: "Connect your coding tools" })).toBeFocused();
  await expect(screen("tools")).toContainText(
    "Connect changes a tool’s settings so it uses your accounts through pluxy. Disconnect restores its previous settings.",
  );
  await screen("tools").getByRole("link", { name: "Set up another tool by hand" }).press("Enter");
  const back = page.getByRole("link", { name: "Back to setup" });
  await expect(back).toBeVisible();
  await page.reload();
  await expect(back).toBeVisible();
  await back.press("Enter");
  await expect(screen("tools")).toBeVisible();
  const row = screen("tools").locator('[data-part="tool-row"]').filter({ hasText: "Claude Code" });
  await row.getByRole("button", { name: "Connect", exact: true }).click();
  await expect(row).toContainText("Connected");
  await expect(row.getByRole("button", { name: "Disconnect", exact: true })).toBeVisible();
  const keys = await core.mgmt<{ keys: { id: string; label?: string }[] }>("GET", "/client-keys");
  expect(keys.body.keys.map((k) => k.label)).toContain("Claude Code");
  const found = await core.mgmt<{ found: { clients: { id: string; state: string }[] } }>("GET", "/setup");
  expect(found.body.found.clients.find((c) => c.id === "claude-code")?.state).toBe("configured");
  const served = await core.mgmt<{ models: { id: string }[] }>("GET", "/models");
  const written = JSON.parse(
    readFileSync(join(dirname(core.config), "home", ".claude", "settings.json"), "utf8"),
  ) as { model?: string; env?: Record<string, string> };
  expect(written.model).toBe("opus");
  const opus = written.env?.ANTHROPIC_DEFAULT_OPUS_MODEL;
  expect(served.body.models.map((m) => m.id)).toContain(opus);
  expect(written.env?.ANTHROPIC_DEFAULT_SONNET_MODEL).toBe(opus);
  expect(written.env?.ANTHROPIC_DEFAULT_HAIKU_MODEL).toBe(opus);
  await expect(primary).toHaveText("Check connection");
  await page.setViewportSize({ width: 320, height: 568 });
  await primary.scrollIntoViewIfNeeded();
  await expect(screen("tools").getByText(/cost money/)).toBeInViewport({ ratio: 1 });
  await expect(primary).toHaveAccessibleDescription(/cost money/);
  await primary.click();

  await expect(screen("done")).toBeVisible();
  const proof = screen("done").locator('[data-part="setup-proof"]');
  await expect(proof).toHaveAttribute("data-state", "passed", { timeout: 20_000 });
  await expect(proof).toContainText(" answered in ");
  await expect(page.getByRole("heading", { level: 2, name: "pluxy is working" })).toBeVisible();
  await expect(page.locator('[data-part="setup-map"]')).toContainText("Claude Code");

  await page.getByRole("button", { name: "Go to Overview", exact: true }).click();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  await expect(page).toHaveURL(/#\/$/);
  const setup = await core.mgmt<{ first_run: boolean }>("GET", "/setup");
  expect(setup.body.first_run).toBe(false);
  await expect(page.locator('[data-part="setup-later"]')).toHaveCount(0);
  await openPanel(page, core);
  await expect(nav(page)).toBeVisible();
  await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  await expect(page.getByRole("heading", { level: 1, name: "Set up pluxy" })).toBeHidden();
});
