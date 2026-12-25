import { type Journey, openDestination, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, expect, step, core } = j;
  const label = `verify ${Date.now()}`;
  await step("sign-in", () => signIn(j));
  await step("open-add-account", async () => {
    await openDestination(j, "Accounts");
    await page.locator('[data-part="header-actions"]').getByRole("link", { name: "Add an account" }).click();
    await expect(page.getByRole("heading", { level: 1, name: "Add an account" })).toBeVisible();
  });
  await step("pick-alpha", async () => {
    await page.locator('[data-part="provider-tile"][data-extension="test/alpha"]').click();
    await expect(page.locator('[data-extension="test/alpha"] [data-part="method"]').first()).toBeVisible();
  });
  await step("enter-key", async () => {
    await page
      .locator('[data-extension="test/alpha"] [data-part="method"]')
      .filter({ hasText: "Test API key" })
      .getByRole("button", { name: "Start" })
      .click();
    await page.getByLabel("API key", { exact: true }).fill("test-verify-key");
  });
  await step("added", async () => {
    await page.getByRole("button", { name: "Continue", exact: true }).click();
    await expect(page.getByRole("status").filter({ hasText: "Added Test account" })).toBeVisible();
  });
  await step("named", async () => {
    await page.getByLabel("Name", { exact: true }).fill(label);
    await page.getByRole("button", { name: "Save name" }).click();
    await expect(page.getByText("Saved.", { exact: true })).toBeVisible();
  });
  const listed = await core.mgmt("GET", "/accounts");
  const added = listed.body.accounts.find((a: { label?: string }) => a.label === label);
  expect(added, "core lists the new account under its name").toBeTruthy();
  j.note(`GET /accounts lists ${added.id} labelled "${label}" (kind ${added.kind})`);
  await step("on-accounts-list", async () => {
    await openDestination(j, "Accounts");
    await expect(page.getByText(label).first()).toBeVisible();
  });
}
