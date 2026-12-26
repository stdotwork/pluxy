import { type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  const id = process.env.PV_ACCOUNT ?? "work-max";
  await setHeight(page, 1100);
  const chip = page.locator('[data-part="state-chip"]', { hasText: "Quota only" });
  const row = page
    .locator('[data-part="account-row"]')
    .filter({ has: page.locator(`a.al-name[href$="pick=${encodeURIComponent(id)}"]`) });
  const quotaGroup = page.locator('[data-part="account-pool"][data-pool="quota"]').filter({ has: row });
  const listed = async () =>
    ((await core.mgmt("GET", "/accounts")).body.accounts as { id: string; quota_only?: boolean }[]).find(
      (a) => a.id === id,
    );

  await step("sign-in", () => signIn(j));
  await step("accounts", async () => {
    await page.getByRole("link", { name: "Accounts", exact: true }).first().click();
    await expect(quotaGroup).toBeVisible({ timeout: 20000 });
    await expect(row).toHaveAttribute("data-status", "quota_only");
  });
  note(`quota-only group: ${(await quotaGroup.innerText()).replace(/\s+/g, " ")}`);
  await step("account-page", async () => {
    await page.goto(`${core.base}/panel/#/accounts/${encodeURIComponent(id)}`);
    await expect(chip.first()).toBeVisible({ timeout: 20000 });
  });
  await step("switch-on", async () => {
    await page.locator("[data-part=segment]", { hasText: "Use for requests" }).click();
    await expect.poll(async () => (await listed())?.quota_only ?? false, { timeout: 15000 }).toBe(false);
    await expect(chip).toHaveCount(0, { timeout: 15000 });
  });
  await step("switch-off", async () => {
    await page.locator('[data-part="account-more"] summary').click();
    await page.locator("[data-part=segment]", { hasText: "Only show its quota" }).click();
    await expect.poll(async () => (await listed())?.quota_only ?? false, { timeout: 15000 }).toBe(true);
    await expect(chip.first()).toBeVisible({ timeout: 15000 });
  });
}
