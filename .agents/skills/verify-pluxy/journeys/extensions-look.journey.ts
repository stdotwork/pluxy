import { finishSetupLater, type Journey, setHeight, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, core, expect, step, note } = j;
  await setHeight(page, 900);
  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  await step("list", async () => {
    await page.goto(`${core.base}/panel/#/extensions`);
    await expect(page.locator('[data-part="ext-page"]')).toBeVisible();
    await page.waitForTimeout(1200);
  });
  note(`list: ${(await page.locator("main").innerText()).replace(/\s+/g, " ").slice(0, 1500)}`);
  for (const id of [
    "acme/quota-pacing",
    "jo/low-quota-ping",
    "acme/sunset-themes",
    "pluxy/quota-alerts",
    "acme/auto-model",
  ]) {
    await step(`detail-${id.replace("/", "-")}`, async () => {
      await page.goto(`${core.base}/panel/#/extensions/${id}`);
      await expect(page.locator('[data-part="ext-detail"]')).toBeVisible();
      await page.waitForTimeout(800);
    });
    note(`${id}: ${(await page.locator("main").innerText()).replace(/\s+/g, " ").slice(0, 1200)}`);
  }
  await step("remove-asks", async () => {
    await page.goto(`${core.base}/panel/#/extensions/acme/sunset-themes`);
    await page.getByRole("button", { name: "Remove", exact: true }).click();
    await expect(page.getByRole("button", { name: "Yes, remove" })).toBeVisible();
  });
  await step("home", async () => {
    await page.goto(`${core.base}/panel/#/`);
    await page.waitForTimeout(2500);
  });
  note(`home: ${(await page.locator("main").innerText()).replace(/\s+/g, " ").slice(0, 1500)}`);
  await step("detail-test-pieces", async () => {
    await page.goto(`${core.base}/panel/#/extensions/test/pieces`);
    await expect(page.locator('[data-part="ext-detail"]')).toBeVisible();
    await page.waitForTimeout(2000);
  });
  note(`test/pieces: ${(await page.locator("main").innerText()).replace(/\s+/g, " ").slice(0, 1500)}`);
  await step("search-quota", async () => {
    await page.goto(`${core.base}/panel/#/extensions?q=quota`);
    await expect(page.locator('[data-part="ext-page"]')).toBeVisible();
    await page.waitForTimeout(1200);
  });
  await step("add-dialog", async () => {
    await page.goto(`${core.base}/panel/#/extensions`);
    await page.getByRole("button", { name: "Add from a link, folder or file" }).click();
    await expect(page.getByRole("dialog")).toBeVisible();
  });
}
