import { type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await setHeight(page, 900);
  const screen = (step: string) => page.locator(`[data-part="setup-step"][data-step="${step}"]`);
  const primary = () => page.locator('[data-part="setup-foot"] [data-variant="primary"]');

  await step("found", async () => {
    await signIn(j);
    await expect(screen("found")).toBeVisible();
    await expect(screen("found").getByText("Claude Code")).toBeVisible();
  });
  await step("install", async () => {
    await primary().click();
    await expect(screen("install")).toBeVisible();
    await expect(page.locator('[data-pick="pluxy/claude"] input')).toBeChecked();
  });
  await step("installed", async () => {
    await page.getByRole("button", { name: "Install Claude" }).click();
    await expect(screen("accounts")).toBeVisible();
  });
  const packages = await core.mgmt("GET", "/packages");
  j.note(`GET /packages: ${packages.body.packages.map((p: { id: string; enabled: boolean }) => `${p.id} enabled=${p.enabled}`).join(", ")}`);

  const addKey = async (key: string) => {
    await page
      .locator('[data-part="method"]')
      .filter({ hasText: "Test API key" })
      .getByRole("button", { name: /Start/ })
      .click();
    await page.getByLabel("API key", { exact: true }).fill(key);
    await page.getByRole("list", { name: "Ways to add it" }).getByRole("button", { name: "Continue" }).click();
  };
  await step("sign-in-open", async () => {
    const signInButton = page.locator('[data-part="setup-provider"]').getByRole("button", { name: "Sign in" });
    if (await signInButton.count()) await signInButton.click();
    await expect(page.locator('[data-part="method"]').first()).toBeVisible();
  });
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
    await page.getByRole("button", { name: "Done adding" }).click();
    await expect(page.locator('[data-part="setup-pooled"]')).toBeVisible({ timeout: 15000 });
  });
  const accounts = await core.mgmt("GET", "/accounts");
  j.note(`GET /accounts: ${accounts.body.accounts.map((a: { name?: string; id: string }) => a.name ?? a.id).join(", ")}`);
  const setup = await core.mgmt("GET", "/setup");
  j.note(`GET /setup pools: ${JSON.stringify(setup.body.pools)}`);

  await step("tools", async () => {
    await primary().click();
    await expect(screen("tools")).toBeVisible();
  });
  await step("connected", async () => {
    await page.locator('[data-part="tool-row"]').filter({ hasText: "Claude Code" }).getByRole("button", { name: "Connect" }).click();
    await expect(page.getByText(/Connected\. Start Claude Code again/)).toBeVisible();
  });
  await step("done", async () => {
    await primary().click();
    await expect(screen("done")).toBeVisible();
  });
  await step("tested", async () => {
    await page.getByRole("button", { name: "Send a test message" }).click();
    await expect(page.locator('[data-part="setup-test"][data-state="passed"]')).toBeVisible({ timeout: 20000 });
  });
  await step("home", async () => {
    await page.getByRole("button", { name: "Go to Home" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Home" })).toBeVisible();
  });
  const after = await core.mgmt("GET", "/setup");
  j.note(`after: first_run=${after.body.first_run} clients=${after.body.found.clients.filter((c: { state: string }) => c.state === "configured").map((c: { id: string }) => c.id).join(",")}`);
}
