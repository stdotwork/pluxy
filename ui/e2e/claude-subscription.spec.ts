import { expect, test } from "@playwright/test";
import { openAccount, openPanel, signIn, useCore } from "./support";

const core = useCore({ firstRun: true });

test("Claude subscription checks read limits during setup and on the account page", async ({
  page,
}, info) => {
  await openPanel(page, core);
  await signIn(page, core);
  const primary = page.locator('[data-part="setup-foot"] [data-variant="primary"]');
  const accounts = page.locator('[data-part="setup-step"][data-step="accounts"]');
  await accounts
    .locator('[data-part="setup-provider"][data-provider="claude"]')
    .getByRole("button", { name: "Sign in", exact: true })
    .click();
  const browser = accounts.locator('[data-part="method"]').filter({ hasText: "Test browser" });
  await browser.getByRole("button", { name: /^Start/ }).click();
  await accounts.getByLabel("Address the browser ended on").fill("http://localhost/callback?code=ok");
  await accounts.getByRole("button", { name: "Continue", exact: true }).click();
  await accounts.getByRole("button", { name: "Done adding", exact: true }).click();
  await expect(accounts.locator('[data-part="setup-pool"] li')).toHaveCount(1);
  await primary.click();
  await page.getByRole("button", { name: "Skip for now", exact: true }).click();

  const setupCheck = page.locator('[data-part="setup-test"]');
  await setupCheck.getByRole("button", { name: "Check subscription quota", exact: true }).click();
  await expect(setupCheck.getByRole("status")).toContainText("Quota checked");
  await expect(setupCheck).toContainText("5-hour limit · 58% left");
  await expect(setupCheck).toContainText("Weekly limit · 93% left");
  await setupCheck.screenshot({ path: info.outputPath("setup-quota.png") });
  const made = await core.mgmt<{ accounts: { id: string; kind: string }[] }>("GET", "/accounts");
  const subscription = made.body.accounts.find((a) => a.kind === "oauth");
  if (!subscription) throw new Error("setup did not add the Claude subscription");
  await page.getByRole("button", { name: "Go to Home", exact: true }).click();
  await openAccount(page, subscription.id);
  const tools = page.locator('[data-part="account-more"]');
  await tools.locator("summary").click();
  await expect(tools.getByLabel("Test with")).toHaveCount(0);
  await tools.getByRole("button", { name: "Check subscription quota", exact: true }).click();
  const result = tools.locator('[data-part="account-test-result"]');
  await expect(result).toContainText("Quota checked");
  await expect(result).toContainText("5-hour limit · 58% left");
  await expect(result.locator('[data-part="account-test-reply"]')).toHaveCount(0);
  await result.screenshot({ path: info.outputPath("account-quota.png") });
});
