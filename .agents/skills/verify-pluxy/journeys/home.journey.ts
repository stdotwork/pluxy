import { type Journey, finishSetupLater, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, step, expect, core } = j;
  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  await page.setViewportSize({ width: 1280, height: 1600 });
  const accounts = await core.mgmt("GET", "/accounts");
  if (accounts.body.accounts.length === 0) {
    await step("empty", async () => {
      await expect(page.getByText("Which AI account should pluxy use?")).toBeVisible();
    });
    await step("tile-claude", async () => {
      await page.locator('[data-part="home-start"]').filter({ hasText: "Claude" }).first().click();
      await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
    });
    j.note(`Claude tile led to ${page.url()}`);
    return;
  }
  await step("quota", async () => {
    await expect(page.locator('[data-part="home-quota"]')).toBeVisible();
    await expect(page.locator('[data-part="home-account"]').first()).toBeVisible();
  });
  j.note(`map: ${(await page.locator('[data-part="home-map"]').innerText()).replace(/\s+/g, " ")}`);
  j.note(`today: ${(await page.locator('[data-part="home-today"]').innerText()).replace(/\s+/g, " ")}`);
  j.note(`quota: ${(await page.locator('[data-part="home-quota"]').innerText()).replace(/\s+/g, " ")}`);
  const status = page.locator('[data-part="home-status"]');
  j.note(`status: ${(await status.count()) ? await status.innerText() : "(none: nothing serious)"}`);
  const band = page.locator('[data-part="needs-band"]');
  if (await band.count()) j.note(`needs you: ${await band.innerText()}`);
  await step("narrow-home", async () => {
    await page.setViewportSize({ width: 390, height: 844 });
    await expect(page.locator('[data-part="home-provider"]').first()).toBeInViewport();
    await expect(page.locator('[data-part="home-quota"]').getByRole("meter").first()).toBeVisible();
  });
  await page.setViewportSize({ width: 1280, height: 1600 });
  await step("provider-opens-accounts", async () => {
    await page.locator('[data-part="home-provider"]').first().click();
    await expect(page).toHaveURL(/#\/accounts\?provider=/);
    await page.goBack();
  });
  await step("latest-requests", () => expect(page.locator('[data-part="home-requests"]')).toBeVisible());
  const failed = page.locator('[data-part="home-figure"][data-measure="failed"]');
  if (await failed.count()) {
    await step("failed-opens-requests", async () => {
      await failed.click();
      await expect(page).toHaveURL(/#\/requests\?failed=1/);
    });
  }
}
