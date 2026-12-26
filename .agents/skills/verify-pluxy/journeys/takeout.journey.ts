import { type Journey, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, expect, step } = j;
  await step("sign-in", () => signIn(j));
  await step("accounts", async () => {
    await page.goto(`${j.core.base}/panel/#/accounts`);
    await expect(page.locator('[data-status="key_refused"]').first()).toBeVisible();
  });
  for (const id of ["alpha", "beta"]) {
    await step(`account-${id}`, async () => {
      await page.goto(`${j.core.base}/panel/#/accounts/${id}`);
      await expect(page.locator('[data-part="account-callout"]')).toBeVisible();
      j.note(`${id}: ${await page.locator('[data-part="account-callout"]').innerText()}`);
    });
  }
}
