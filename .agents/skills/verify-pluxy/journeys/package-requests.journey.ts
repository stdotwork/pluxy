import { finishSetupLater, type Journey, openDestination, signIn } from "./lib.ts";

export default async function (j: Journey) {
  const { page, expect, step, note } = j;
  const title = "Keep the prompt cache warm";
  await page.setViewportSize({ width: 1600, height: 1000 });

  await step("sign-in", () => signIn(j));
  await finishSetupLater(page);
  const run = page.locator('[data-part="request-run"]').filter({ hasText: title }).first();
  const row = page
    .locator('[data-part="request-row"]')
    .filter({ hasText: title })
    .or(page.locator('[data-in-run] [data-part="request-row"]'))
    .first();
  await step("requests", async () => {
    await openDestination(j, "Requests");
    await expect(row.or(run).first()).toBeVisible({ timeout: 20000 });
    if (await run.count()) await run.locator("button.req-open").click();
    await expect(row).toBeVisible();
  });
  note(`warm-up row: ${(await row.innerText()).replace(/\s+/g, " ")}`);
  const own = page
    .locator('[data-part="request-row"], [data-part="request-run"]')
    .filter({ hasNotText: title })
    .first();
  await expect(own).toBeVisible();
  note(`client row: ${(await own.innerText()).replace(/\s+/g, " ")}`);
  await step("pane", async () => {
    await row.click();
    await expect(page.getByText(`${title}, an extension`).first()).toBeVisible();
  });
  note(
    `pane: ${(await page.locator('[data-part="detail"]').first().innerText()).replace(/\s+/g, " ").slice(0, 600)}`,
  );
}
