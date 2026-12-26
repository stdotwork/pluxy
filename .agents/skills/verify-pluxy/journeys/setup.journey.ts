import { type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await setHeight(page, 900);
  const screen = (step: string) => page.locator(`[data-part="setup-step"][data-step="${step}"]`);
  const primary = () => page.locator('[data-part="setup-foot"] [data-variant="primary"]');

  const kind = page.locator('[data-part="setup-provider"][data-provider="claude"]');

  await step("accounts", async () => {
    await signIn(j);
    await expect(screen("accounts")).toBeVisible();
    await expect(kind).toContainText("Claude Code is installed on this computer");
  });
  await step("installed", async () => {
    await kind.getByRole("button", { name: "Add", exact: true }).click();
    await expect(kind.locator('[data-part="method"]').first()).toBeVisible({ timeout: 20000 });
  });
  const packages = await core.mgmt("GET", "/packages");
  j.note(
    `GET /packages: ${packages.body.packages.map((p: { id: string; enabled: boolean }) => `${p.id} enabled=${p.enabled}`).join(", ")}`,
  );

  const addKey = async (key: string) => {
    await page
      .locator('[data-part="method"]')
      .filter({ hasText: "Test API key" })
      .getByRole("button", { name: /Start/ })
      .click();
    await page.getByLabel("API key", { exact: true }).fill(key);
    await page
      .getByRole("list", { name: "Ways to add it" })
      .getByRole("button", { name: "Continue" })
      .click();
  };
  await step("one-account", async () => {
    await addKey("test-good-key");
    await expect(page.locator('[data-part="setup-pool"] li')).toHaveCount(1);
  });
  await step("two-accounts", async () => {
    await page.getByRole("button", { name: "Add another", exact: true }).first().click();
    await addKey("test-good-key-2");
    await expect(page.locator('[data-part="setup-pool"] li')).toHaveCount(2);
  });
  await step("pooled", async () => {
    await expect(page.locator('[data-part="setup-pooled"]')).toBeVisible({ timeout: 15000 });
  });
  const accounts = await core.mgmt("GET", "/accounts");
  j.note(
    `GET /accounts: ${accounts.body.accounts.map((a: { name?: string; id: string }) => a.name ?? a.id).join(", ")}`,
  );
  const setup = await core.mgmt("GET", "/setup");
  j.note(`GET /setup pools: ${JSON.stringify(setup.body.pools)}`);

  await step("tools", async () => {
    await primary().click();
    await expect(screen("tools")).toBeVisible();
  });
  await step("connected", async () => {
    const row = screen("tools").locator('[data-part="tool-row"]').filter({ hasText: "Claude Code" });
    await row.getByRole("button", { name: "Connect", exact: true }).click();
    await expect(row.getByRole("button", { name: "Disconnect", exact: true })).toBeVisible();
  });
  await step("proven", async () => {
    await primary().click();
    await expect(screen("done").locator('[data-part="setup-proof"]')).toHaveAttribute(
      "data-state",
      "passed",
      { timeout: 20000 },
    );
    await expect(page.getByRole("heading", { level: 2, name: "pluxy is working" })).toBeVisible();
  });
  await step("home", async () => {
    await page.getByRole("button", { name: "Go to Overview" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Overview" })).toBeVisible();
  });
  const after = await core.mgmt("GET", "/setup");
  j.note(
    `after: first_run=${after.body.first_run} clients=${after.body.found.clients
      .filter((c: { state: string }) => c.state === "configured")
      .map((c: { id: string }) => c.id)
      .join(",")}`,
  );
}
