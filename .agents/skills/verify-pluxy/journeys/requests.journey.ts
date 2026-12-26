import { type Journey, openDestination, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, expect, step, core } = j;
  const ok = await core.chat("fake-model", "verify request");
  expect(ok.status, ok.body).toBe(200);
  const bad = await core.chat("server-error", "verify failure");
  j.note(
    `sent fake-model -> ${ok.status} trace ${ok.trace}; server-error -> ${bad.status} trace ${bad.trace}`,
  );
  await step("sign-in", () => signIn(j));
  await step("requests", async () => {
    await openDestination(j, "Requests");
    await expect(page.locator('[data-part="request-row"]').first()).toBeVisible();
    for (const run of await page.locator('[data-part="request-run"] button').all()) await run.click();
    await expect(page.locator(`[data-trace="${ok.trace}"]`)).toBeVisible();
    await expect(page.locator(`[data-trace="${bad.trace}"]`)).toBeVisible();
  });
  await step("request-detail", async () => {
    await page.locator(`[data-trace="${ok.trace}"] [data-part="request-row"]`).click();
    await expect(page.locator('[data-part="detail"]')).toBeVisible();
  });
  await step("failed-filter", async () => {
    await page.goto(`${core.base}/panel/#/requests?failed=1`);
    await expect(page.locator(`[data-trace="${bad.trace}"]`)).toBeVisible();
    await expect(page.locator(`[data-trace="${ok.trace}"]`)).toHaveCount(0);
  });
}
